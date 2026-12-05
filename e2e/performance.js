// 用真实 Go HTTP、PostgreSQL 和模拟百炼负载，按服务端 Trace ID 关联阶段时间。
import { randomBytes } from 'node:crypto'
import { open, readFile } from 'node:fs/promises'
import { availableParallelism, platform, arch, totalmem } from 'node:os'
import { join } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { illnessFact, lockFact, modelQuestion } from './qwen.js'

const rounds = 3
const input = {
  surface: '门从里面锁着。房里的人倒在门后。',
  answer: `${lockFact}，随后${illnessFact}。`,
  genre: '本格', difficulty: 2, horror: 0,
  truth: { facts: [{ text: lockFact, required: true }, { text: illnessFact, required: true }], alternatives: [] },
}

function request(apiURL, path, body, cookie) {
  const headers = cookie ? { Cookie: cookie } : {}
  const options = { headers, redirect: 'manual', signal: AbortSignal.timeout(8_000) }
  if (body !== undefined) {
    options.method = 'POST'
    options.body = JSON.stringify(body)
    headers['Content-Type'] = 'application/json'
  }
  return fetch(apiURL + path, options)
}

async function setupCall(apiURL, path, status, body, cookie) {
  const response = await request(apiURL, path, body, cookie)
  if (response.status !== status) {
    await response.body?.cancel()
    throw new Error(`性能夹具 ${path} 返回 HTTP ${response.status}，预期 ${status}`)
  }
  return response
}

async function login(apiURL, username, password) {
  const details = { username, password }
  const registered = await setupCall(apiURL, '/api/register', 201, details)
  await registered.arrayBuffer()
  const loggedIn = await setupCall(apiURL, '/api/login', 200, details)
  const cookie = loggedIn.headers.get('set-cookie')?.split(';', 1)[0]
  await loggedIn.arrayBuffer()
  if (!cookie) throw new Error('性能夹具登录后没有会话。')
  return cookie
}

async function seed(apiURL) {
  const existing = await (await setupCall(apiURL, '/api/soups', 200)).json()
  if (!Array.isArray(existing) || existing.length) throw new Error('每次运行都需要全新的性能测试数据库。')

  const password = `fixture-${randomBytes(16).toString('hex')}`
  const author = await login(apiURL, 'perf_author', password)
  const players = []
  for (let i = 0; i < 4; i++) players.push(await login(apiURL, `perf_player_${i}`, password))

  const soups = []
  for (let i = 0; i < rounds; i++) {
    const response = await setupCall(apiURL, '/api/soups', 201, { ...input, title: `上锁的房间 性能测试 ${i}` }, author)
    soups.push((await response.json()).id)
  }
  return { soups, players }
}

// 成功延迟按响应体完整读取计时，响应验证放在计时之后。
async function sample(operation, verify) {
  const started = performance.now()
  const entry = {}
  try {
    const response = await operation()
    entry.headersMs = performance.now() - started
    entry.status = response.status
    entry.traceId = response.headers.get('x-trace-id')
    const body = await response.text()
    entry.totalMs = performance.now() - started
    if (entry.status !== 200) entry.failure = 'http_status'
    else if (!verify(body)) entry.failure = 'response_content'
  } catch (error) {
    entry.failure = error.name === 'TimeoutError' ? 'timeout' : entry.status ? 'response_body' : 'transport'
    entry.totalMs = performance.now() - started
  }
  return entry
}

// 每个 worker 串行发请求，所有 worker 并发，避免对同一 AI 对局争用租约。
async function batch(workers, count, send) {
  const samples = Array(count)
  const started = performance.now()
  await Promise.all(Array.from({ length: workers }, async (_, worker) => {
    for (let i = worker; i < count; i += workers) samples[i] = await send(worker, i)
  }))
  return { samples, elapsedMs: performance.now() - started }
}

function verified(body, predicate) {
  try { return predicate(JSON.parse(body)) } catch { return false }
}

async function scenarios(apiURL, { soups, players }) {
  const results = []
  const read = () => sample(() => request(apiURL, '/api/soups'), body => verified(body, value =>
    Array.isArray(value) && value.length === soups.length && soups.every(id => value.some(soup => soup.id === id))))
  for (const workers of [1, 4, 16]) {
    for (let round = 1; round <= rounds; round++) {
      const warmup = await batch(workers, 5 * workers, read)
      results.push({ scenario: 'public_feed', workers, round, warmup, ...(await batch(workers, 120, read)) })
    }
  }

  const workers = players.length
  for (let round = 1; round <= rounds; round++) {
    const games = []
    for (const cookie of players) {
      const response = await setupCall(apiURL, '/api/ai/solo', 201, { soupId: soups[round - 1] }, cookie)
      games.push((await response.json()).id)
    }
    const ask = (phase, worker, index) => sample(() => request(apiURL, `/api/ai/solo/${games[worker]}/actions`, {
      type: 'question', body: modelQuestion, operationId: `perf_${phase}_${round}_${index}`,
    }, players[worker]), body => verified(body, value => value?.result === '是' && !value.duplicate))
    const warmup = await batch(workers, workers * 2, (worker, index) => ask('warm', worker, index))
    const run = await batch(workers, 48, (worker, index) => ask('measured', worker, index))
    results.push({ scenario: 'ai_question', workers, round, warmup, ...run })
  }
  return results
}

// 使用最近秩计算分位，空样本返回 null。耗时保留 3 位小数。
export function distribution(values) {
  const sorted = [...values].sort((a, b) => a - b)
  const at = fraction => sorted.length ? Number(sorted[Math.ceil(sorted.length * fraction) - 1].toFixed(3)) : null
  return { count: sorted.length, p50Ms: at(.5), p95Ms: at(.95), p99Ms: at(.99), maxMs: at(1) }
}

function tally(values) {
  const counts = {}
  for (const value of values) counts[value] = (counts[value] ?? 0) + 1
  return counts
}

export function reportRun(run, traces) {
  const { scenario, workers, round, warmup, samples, elapsedMs } = run
  const successes = samples.filter(item => !item.failure)
  const matched = samples.flatMap(item => traces.has(item.traceId) ? [traces.get(item.traceId)] : [])
  const matchedSuccesses = successes.flatMap(item => traces.has(item.traceId) ? [traces.get(item.traceId)] : [])
  const stageGroups = new Map()
  for (const record of matched) {
    const totals = new Map()
    for (const span of record.spans) {
      const stage = stageGroups.get(span.name) ?? { times: [], totals: [], errors: 0 }
      stageGroups.set(span.name, stage)
      if (span.failed) stage.errors++
      else stage.times.push(span.durationMs)
      totals.set(span.name, (totals.get(span.name) ?? 0) + span.durationMs)
    }
    for (const [name, total] of totals) stageGroups.get(name).totals.push(total)
  }
  const stages = Object.fromEntries([...stageGroups.entries()].sort(([a], [b]) => a.localeCompare(b))
    .map(([name, stage]) => [name, { failures: stage.errors, successfulSpans: distribution(stage.times), perRequestSum: distribution(stage.totals) }]))
  const failures = samples.length - successes.length
  return {
    scenario, workers, round, elapsedMs: Number(elapsedMs.toFixed(3)), requests: samples.length,
    successes: successes.length, failures, errorRate: failures / samples.length,
    warmupRequests: warmup.samples.length, warmupFailures: warmup.samples.filter(item => item.failure).length,
    statusCounts: tally(samples.flatMap(item => item.status ? [item.status] : [])),
    failureTypes: tally(samples.flatMap(item => item.failure ? [item.failure] : [])),
    successfulRps: Number((successes.length * 1000 / elapsedMs).toFixed(2)),
    clientHeaders: distribution(successes.map(item => item.headersMs)),
    clientTotal: distribution(successes.map(item => item.totalMs)),
    tracesMatched: matched.length, sampleTraceId: matchedSuccesses[0]?.traceId,
    serverRequest: distribution(matchedSuccesses.map(item => item.durationMs)),
    stages,
  }
}

async function readTraces(dir, wanted) {
  const found = new Map()
  for (let attempt = 0; attempt < 12; attempt++) {
    for (const name of ['requests.previous.jsonl', 'requests.jsonl']) {
      let data
      try { data = await readFile(join(dir, name), 'utf8') } catch (error) {
        if (error.code !== 'ENOENT') throw error
        continue
      }
      // 活动日志最后一行尚未写完时，留到下一次读取。
      for (const line of data.split('\n').slice(0, -1)) {
        const record = JSON.parse(line)
        if (wanted.has(record.traceId)) found.set(record.traceId, record)
      }
    }
    if (found.size === wanted.size) break
    await delay(25)
  }
  return found
}

async function writeSamples(path, runs, traces) {
  const file = await open(path, 'wx')
  try {
    for (const { scenario, workers, round, samples } of runs) {
      const rows = samples.map(item => JSON.stringify({ scenario, workers, round, ...item, server: traces.get(item.traceId) }))
      await file.writeFile(rows.join('\n') + '\n')
    }
  } finally {
    await file.close()
  }
}

async function readMetrics(url) {
  const response = await fetch(url, { signal: AbortSignal.timeout(2_000) })
  const text = await response.text()
  if (!response.ok) throw new Error(`性能夹具的 Prometheus 接口返回 HTTP ${response.status}。`)
  return text
}

export async function measurePerformance({ apiURL, split, logDir, collector, metricsURL, runtimeMetricsURL, otlpEnabled }) {
  const allocated = await seed(apiURL)
  console.log('PERF_ENV ' + JSON.stringify({
    mode: split ? 'split' : 'direct', otlp: collector ? 'fixture' : otlpEnabled ? 'configured' : 'disabled',
    node: process.version, os: platform(), arch: arch(), cpu: availableParallelism(), memoryBytes: totalmem(),
    poolMaxConns: 16, rounds, soups: allocated.soups.length, provider: 'local_mock', prometheus: true,
  }))
  const runs = await scenarios(apiURL, allocated)
  const wanted = new Set(runs.flatMap(run => run.samples.flatMap(item => item.traceId ? [item.traceId] : [])))
  const traces = await readTraces(logDir, wanted)
  const reports = runs.map(run => reportRun(run, traces))
  for (const result of reports) console.log('PERF_RESULT ' + JSON.stringify(result))
  const mainMetrics = await readMetrics(metricsURL)
  const modelMetrics = runtimeMetricsURL ? await readMetrics(runtimeMetricsURL) : mainMetrics
  // 一局的提问请求只调用一次模拟模型，指标要覆盖预热和正式请求。
  const count = (text, stage) => Number(text.split('\n')
    .find(line => line.startsWith(`turtle_stage_duration_seconds_count{outcome="ok",stage="${stage}"} `))?.split(' ').at(-1))
  const modelCalls = count(modelMetrics, 'llm.request')
  const persistCalls = count(mainMetrics, 'ai.persist')
  const expectedCalls = runs.filter(run => run.scenario === 'ai_question').reduce((sum, run) =>
    sum + run.warmup.samples.length + run.samples.length, 0)
  console.log('PERF_METRICS ' + JSON.stringify({ expectedCalls, modelCalls, persistCalls }))
  const output = process.env.E2E_PERF_CAPTURE
  if (output) await writeSamples(output, runs, traces)
  if (collector) {
    const lastRun = runs.at(-1)
    const exported = await collector.check(lastRun.samples.map(item => item.traceId), split)
    console.log('PERF_OTLP ' + JSON.stringify(exported))
  }
  if (reports.some(result => result.failures || result.warmupFailures || result.tracesMatched !== result.requests)) {
    throw new Error('正式请求、预热请求或链路关联未全部通过，详见 PERF_RESULT。')
  }
  if (modelCalls !== expectedCalls || persistCalls !== expectedCalls) throw new Error('Prometheus 阶段计数与实测不一致。')
  for (const result of reports) {
    const expected = result.scenario === 'ai_question'
      ? ['ai.claim', 'ai.history', 'ai.model', 'ai.validate', 'ai.attempt', 'ai.persist']
      : ['db.acquire', 'db.query']
    if (expected.some(name => result.stages[name]?.perRequestSum.count !== result.requests)) {
      throw new Error(`${result.scenario} 第 ${result.round} 轮有请求缺少预期阶段，详见 PERF_RESULT。`)
    }
  }
}
