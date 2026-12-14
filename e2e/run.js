// 在临时目录构建测试服务。E2E_AI_RUNTIME=1 时使用独立的 AI 执行进程。
import { spawn } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { mkdtemp, rm } from 'node:fs/promises'
import { get } from 'node:http'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join, sep } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { measurePerformance } from './performance.js'
import { measureQueue, qaModelDelay } from './queue-performance.js'
import { startOTLPFixture } from './otlp-fixture.js'
import { illnessFact, lockFact, qwenKey, qwenModel, startQwen } from './qwen.js'

const here = fileURLToPath(new URL('.', import.meta.url))
const root = fileURLToPath(new URL('..', import.meta.url))
const web = join(root, 'web')
const vite = join(web, 'node_modules', 'vite', 'bin', 'vite.js')
const playwright = join(here, 'node_modules', '@playwright', 'test', 'cli.js')
const host = '127.0.0.1'
const webPort = 4173
const adminPassword = 'turtle-only-fixture-admin-26'
const programs = []
let scratch
let qwen
let collector
let stopping = false

function databaseURL(performance) {
  let url
  try { url = new URL(process.env.E2E_DATABASE_URL) } catch { /* 统一提示连接要求。 */ }
  const name = performance ? '全新的 turtle_perf_标签' : '专用 turtle_e2e'
  const validDatabase = performance ? /^\/turtle_perf_[a-z0-9_]{1,32}$/.test(url?.pathname) : url?.pathname === '/turtle_e2e'
  if (!url || !['postgres:', 'postgresql:'].includes(url.protocol) ||
      !['127.0.0.1', '[::1]'].includes(url.hostname) || !validDatabase ||
      !url.username || !url.password || !url.port || url.hash || url.search !== '?sslmode=disable') {
    throw new Error(`E2E_DATABASE_URL 必须指定本地回环地址、端口、${name}数据库及 ?sslmode=disable。`)
  }
  if (performance) url.searchParams.set('pool_max_conns', '16')
  return url.href
}

function middlewareURL(name, scheme, path) {
  const raw = process.env[name]
  if (!raw) return ''
  let url
  try { url = new URL(raw) } catch { /* 统一提示回环测试地址。 */ }
  if (!url || url.protocol !== scheme || !['127.0.0.1', '[::1]'].includes(url.hostname) ||
      !url.port || url.search || url.hash || (path && url.pathname !== path)) {
    throw new Error(`${name} 必须指定隔离的本机回环地址、端口${path ? `和 ${path}` : ''}。`)
  }
  return url.href
}

function start(name, file, args, options = {}) {
  if (stopping) throw new Error('测试正在退出。')
  const child = spawn(file, args, { cwd: root, stdio: 'inherit', windowsHide: true, ...options })
  const exit = new Promise(resolve => {
    child.once('error', error => resolve({ error }))
    child.once('exit', (code, signal) => resolve({ code, signal }))
  })
  const program = { name, child, exit }
  programs.push(program)
  return program
}

function exitError(name, { code, signal, error }) {
  return new Error(`${name}退出（${error?.message || signal || code}）。`)
}

async function run(name, file, args, options) {
  const { exit } = start(name, file, args, options)
  const result = await exit
  if (result.code !== 0) throw exitError(name, result)
}

async function availablePort(port) {
  const probe = createServer()
  probe.listen(port, host)
  await once(probe, 'listening')
  const actual = probe.address().port
  await new Promise(resolve => probe.close(resolve))
  return actual
}

async function ready(program, check) {
  async function poll() {
    for (let attempt = 0; attempt < 100 && !stopping; attempt++) {
      try {
        if (await check()) return
      } catch { /* 正在启动，继续等到就绪或进程退出。 */ }
      await delay(150)
    }
    throw new Error(`${program.name}没有在限定时间内启动。`)
  }
  await Promise.race([poll(), program.exit.then(result => { throw exitError(program.name, result) })])
}

async function httpReady(url) {
  const response = await fetch(url, { signal: AbortSignal.timeout(500) })
  await response.body?.cancel()
  return response.ok
}

// 开局要求主持人已上线。真实握手后保留连接，快照确认上线再开局。
function connectHost(apiURL, room, cookie) {
  return new Promise((resolve, reject) => {
    const upgrade = get(apiURL + room + '/ws', {
      signal: AbortSignal.timeout(5000),
      headers: {
        Cookie: cookie,
        Origin: apiURL,
        Connection: 'Upgrade',
        Upgrade: 'websocket',
        'Sec-WebSocket-Version': '13',
        'Sec-WebSocket-Key': randomBytes(16).toString('base64'),
      },
    })
    upgrade.once('upgrade', (_, socket) => {
      socket.on('error', () => {})
      socket.resume()
      resolve(socket)
    })
    upgrade.once('response', response => {
      response.resume()
      reject(new Error(`故障验收主持人连接失败（HTTP ${response.statusCode}）。`))
    })
    upgrade.once('error', () => reject(new Error('故障验收主持人连接失败。')))
  })
}

// 停止 AI 验证真人对局写入，恢复执行器后检查主站能继续质检。
async function checkRuntimeFailure(runtime, apiURL, startRuntime) {
  if (runtime.child.exitCode !== null || runtime.child.signalCode !== null) {
    throw new Error('AI 执行服务在故障检查前已退出。')
  }
  runtime.child.kill()
  const force = setTimeout(() => runtime.child.kill('SIGKILL'), 1500)
  try {
    await runtime.exit
  } finally {
    clearTimeout(force)
  }

  function call(path, options) {
    return fetch(apiURL + path, { signal: AbortSignal.timeout(5000), ...options })
  }
  const headers = { 'Content-Type': 'application/json' }
  function post(path, body, cookie) {
    return call(path, {
      method: 'POST', headers: cookie ? { ...headers, Cookie: cookie } : headers, body: JSON.stringify(body),
    })
  }
  async function read(response, status, step) {
    if (response.status !== status) {
      await response.body?.cancel()
      throw new Error(`故障验收${step}失败（HTTP ${response.status}）。`)
    }
    return response.json()
  }
  const suffix = randomBytes(4).toString('hex')
  async function playerSession(username) {
    const details = { username, password: `fault-e2e-${suffix}` }
    const user = await read(await post('/api/register', details), 201, '注册')
    const login = await post('/api/login', details)
    const cookie = login.headers.get('set-cookie')?.split(';', 1)[0]
    await login.body?.cancel()
    if (!login.ok || !cookie) throw new Error(`故障验收登录失败（HTTP ${login.status}）。`)
    return { id: user.id, cookie }
  }
  const hostSession = await playerSession(`e2e_fh_${suffix}`)
  const guest = await playerSession(`e2e_fg_${suffix}`)

  const draft = {
    title: `上锁的房间 故障验收 ${suffix}`,
    surface: '门从里面锁着。房里的人倒在门后。',
    answer: `${lockFact}，随后${illnessFact}。`,
    genre: '本格', difficulty: 2, horror: 0,
    truth: { facts: [{ text: lockFact, required: true }, { text: illnessFact, required: true }], alternatives: [] },
  }
  const checks = await Promise.all([
    call('/health'),
    call('/api/soups'),
    call('/api/rooms'),
    post('/api/soups/qa', draft, hostSession.cookie),
  ])
  const statuses = checks.map(response => response.status)
  await Promise.all(checks.map(response => response.body?.cancel()))
  if (statuses.join(',') !== '200,200,200,503') {
    throw new Error(`停止 AI 后的主站、社区、房间和质检状态不符（${statuses.join(' / ')}）。`)
  }
  const soup = await read(await post('/api/soups', draft, hostSession.cookie), 201, '发布题目')
  const room = await read(await post('/api/rooms', {
    soupId: soup.id, mode: 'casual', maxPlayers: 2, public: false, hostSelf: true,
  }, hostSession.cookie), 201, '创建房间')
  const joined = await read(await post('/api/rooms/join', { code: room.code }, guest.cookie), 200, '加入房间')
  if (joined.id !== room.id) throw new Error('故障验收加入了错误的房间。')
  const roomPath = `/api/rooms/${room.id}`
  async function snapshot() {
    return read(await call(roomPath, { headers: { Cookie: hostSession.cookie } }), 200, '读取房间快照')
  }
  const connection = await connectHost(apiURL, roomPath, hostSession.cookie)
  try {
    let online = false
    for (let attempt = 0; attempt < 20; attempt++) {
      online = (await snapshot()).members.some(member => member.id === hostSession.id && member.online)
      if (online) break
      await delay(100)
    }
    if (!online) throw new Error('故障验收主持人在线状态未更新。')
    await read(await post(roomPath + '/actions', { type: 'start', operationId: `start_${suffix}` }, hostSession.cookie), 200, '开局')
    const question = '房主是在房间里面锁的门吗？'
    await read(await post(roomPath + '/actions', { type: 'question', body: question, operationId: `ask_${suffix}` }, guest.cookie), 200, '提问')
    const current = await snapshot()
    if (current.status !== 'active' ||
        !current.events.some(event => event.kind === 'question' && event.body === question && event.userId === guest.id)) {
      throw new Error('故障验收主持人未在进行中的房间快照读到玩家提问。')
    }
  } finally {
    connection.destroy()
  }
  console.log('停止 AI 执行进程后，主站和社区返回 200，草稿质检返回 503，真人房间可正常创建、加入、开局及提问。')

  const restartedAt = Date.now()
  await startRuntime()
  // 执行器探活成功后，给主站复用的 gRPC 连接留出重新连上的时间。
  for (let attempt = 1; attempt <= 3; attempt++) {
    const result = await post('/api/soups/qa', draft, hostSession.cookie)
    if (result.status === 503 && attempt < 3) {
      await result.body?.cancel()
      await delay(750)
      continue
    }
    const report = await read(result, 200, '执行器重启后的质检')
    if (report.verdict !== 'revise') throw new Error('恢复后未收到预期的草稿质检判词。')
    console.log(`AI 执行器重启后，主站复用原进程，草稿质检恢复 200（本地模拟 ${Date.now() - restartedAt} ms）。`)
    break
  }
}

async function cleanup() {
  stopping = true
  if (qwen) {
    qwen.close()
    qwen.closeAllConnections()
  }
  const live = programs.filter(({ child }) => child.pid && child.exitCode === null && child.signalCode === null)
  for (const { child } of live) child.kill()
  const force = setTimeout(() => {
    for (const { child } of live) child.kill('SIGKILL')
  }, 1500)
  await Promise.all(live.map(({ exit }) => exit))
  clearTimeout(force)
  if (collector) collector.close()
  if (scratch) await rm(scratch, { recursive: true, force: true, maxRetries: 3 })
}

async function main() {
  const queuePerformance = process.argv[2] === '--queue-performance'
  const performance = process.argv[2] === '--performance' || queuePerformance
  const database = databaseURL(performance)
  const split = process.env.E2E_AI_RUNTIME === '1'
  const apiPort = await availablePort(0)
  const metricsAddr = performance ? `${host}:${await availablePort(0)}` : ''
  const runtimeMetricsAddr = performance && split ? `${host}:${await availablePort(0)}` : ''
  if (!performance) await availablePort(webPort)
  scratch = await mkdtemp(join(tmpdir(), 'turtle-e2e-'))
  const exe = process.platform === 'win32' ? '.exe' : ''
  qwen = await startQwen(0, queuePerformance ? qaModelDelay : 0)
  if (performance && process.env.E2E_PERF_OTLP === '1') collector = await startOTLPFixture()

  // 覆盖应用配置并清除 PG 环境变量，防止本机服务配置改变数据库目的地址。
  const config = {
    DATABASE_URL: database,
    SUPER_ADMIN_PASSWORD: adminPassword,
    SERVER_ADDR: `${host}:${apiPort}`,
    COOKIE_SECURE: 'false',
    LOG_DIR: join(scratch, 'logs'),
    METRICS_ADDR: metricsAddr,
    PPROF_ADDR: '',
    AI_RUNTIME_PPROF_ADDR: '',
    AI_RUNTIME_METRICS_ADDR: '',
    TRUSTED_PROXIES: '',
    AI_RUNTIME_ADDR: '',
    AI_RUNTIME_TOKEN: '',
    CREATOR_ENABLED: 'true',
    CREATOR_MODEL: qwenModel,
    CREATOR_API_KEY: split ? qwenKey : '',
    CREATOR_BASE_URL: split ? `http://${host}:${qwen.address().port}` : '',
    CREATOR_MCP_COMMAND: performance ? '' : join(scratch, `catalog-mcp${exe}`),
    CATALOG_DATABASE_URL: performance ? '' : database,
    EMBEDDING_API_KEY: '',
    EMBEDDING_MODEL: '',
    EMBEDDING_BASE_URL: '',
    REDIS_URL: middlewareURL('E2E_REDIS_URL', 'redis:'),
    RABBITMQ_URL: middlewareURL('E2E_RABBITMQ_URL', 'amqp:', '/turtle_e2e'),
    ...(collector ? { OTEL_EXPORTER_OTLP_TRACES_ENDPOINT: collector.endpoint } : {}),
  }
  if (queuePerformance && !config.RABBITMQ_URL) throw new Error('队列压测需要 E2E_RABBITMQ_URL。')
  const provider = {
    DASHSCOPE_API_KEY: qwenKey,
    QWEN_BASE_URL: `http://${host}:${qwen.address().port}`,
    QWEN_MODEL: qwenModel,
  }
  const overridden = { ...config, ...provider, E2E_DATABASE_URL: '' }
  const inherited = Object.fromEntries(Object.entries(process.env).filter(([name]) =>
    !/^PG/i.test(name) && !(name.toUpperCase() in overridden)))
  const appEnv = { ...inherited, ...config }

  const dist = join(scratch, 'web')
  if (!performance) await run('构建网页', process.execPath, [vite, 'build', '--outDir', dist], { cwd: web, env: inherited })
  const packages = ['./cmd/admin', './cmd/server']
  if (!performance) packages.push('./cmd/catalog-mcp')
  if (split) packages.push('./cmd/ai-runtime')
  await run('构建 Go 服务', 'go', ['build', '-mod=readonly', '-o', scratch + sep, ...packages], { env: inherited })
  await run('准备测试管理员', join(scratch, `admin${exe}`), [], { env: appEnv, timeout: 30_000 })
  let runtime
  let startRuntime
  if (split) {
    const port = await availablePort(0)
    const address = `${host}:${port}`
    const token = randomBytes(32).toString('hex')
    // 主持和质检走独立进程，创作助手使用另一路本地模型夹具。
    const file = join(scratch, `ai-runtime${exe}`)
    const env = {
      ...inherited, AI_RUNTIME_ADDR: address, AI_RUNTIME_TOKEN: token,
      AI_RUNTIME_METRICS_ADDR: runtimeMetricsAddr,
      ...(collector ? { OTEL_EXPORTER_OTLP_TRACES_ENDPOINT: collector.endpoint } : {}),
    }
    startRuntime = async () => {
      const program = start('AI 执行服务', file, [], { env: { ...env, ...provider } })
      await Promise.race([
        run('AI 执行服务探活', file, ['-check'], { env, timeout: 8000 }),
        program.exit.then(result => { throw exitError(program.name, result) }),
      ])
      return program
    }
    runtime = await startRuntime()
    appEnv.AI_RUNTIME_ADDR = address
    appEnv.AI_RUNTIME_TOKEN = token
  } else {
    Object.assign(appEnv, provider)
  }
  const apiURL = `http://${host}:${apiPort}`
  const api = start('Go API', join(scratch, `server${exe}`), [], { env: appEnv })
  await ready(api, () => httpReady(`${apiURL}/health`))
  if (queuePerformance) {
    await measureQueue(apiURL, `http://${metricsAddr}/metrics`)
    return
  }
  if (performance) {
    await measurePerformance({
      apiURL, split, logDir: config.LOG_DIR, collector, metricsURL: `http://${metricsAddr}/metrics`,
      runtimeMetricsURL: runtimeMetricsAddr ? `http://${runtimeMetricsAddr}/metrics` : '',
      otlpEnabled: Boolean(appEnv.OTEL_EXPORTER_OTLP_TRACES_ENDPOINT),
    })
    return
  }
  const preview = start('Vite 预览', process.execPath,
    [vite, 'preview', '--config', join(here, 'vite.preview.js'), '--host', host, '--port', String(webPort), '--strictPort', '--outDir', dist],
    { cwd: web, env: { ...inherited, E2E_PREVIEW_API: apiURL } })
  await ready(preview, () => httpReady(`http://${host}:${webPort}/`))

  const testEnv = {
    ...inherited, E2E_ADMIN_PASSWORD: adminPassword, ROOM_OFFLINE_WEB_DIST: dist,
    E2E_ASYNC_QA: config.RABBITMQ_URL ? '1' : '0',
  }
  await run('浏览器验收', process.execPath, [playwright, 'test', ...process.argv.slice(2)], { cwd: here, env: testEnv })
  if (runtime) await checkRuntimeFailure(runtime, apiURL, startRuntime)
}

for (const [signal, code] of [['SIGINT', 130], ['SIGTERM', 143]]) {
  process.once(signal, () => {
    process.exitCode = code
    stopping = true
    for (const { child } of programs) child.kill()
  })
}

try {
  await main()
} catch (error) {
  if (!stopping) console.error(error.message)
  process.exitCode ||= 1
} finally {
  await cleanup()
}
