// 对照同步质检与异步任务，分别测 HTTP 返回和用户拿到完整结果的时间。
import { randomBytes } from 'node:crypto'
import { setTimeout as delay } from 'node:timers/promises'
import { distribution } from './performance.js'
import { illnessFact, lockFact, qaSuggestion } from './qwen.js'

export const qaModelDelay = 200

const draft = JSON.stringify({
  title: '上锁的房间 队列压测', surface: '门从里面锁着。房里的人倒在门后。',
  answer: `${lockFact}，随后${illnessFact}。`, genre: '本格', difficulty: 2, horror: 0,
  truth: { facts: [{ text: lockFact, required: true }, { text: illnessFact, required: true }], alternatives: [] },
})

async function call(url, path, status, options) {
  const response = await fetch(url + path, { redirect: 'manual', signal: AbortSignal.timeout(8000), ...options })
  if (response.status !== status) {
    await response.body?.cancel()
    throw new Error(`队列压测请求 ${path} 返回 ${response.status}，预期 ${status}。`)
  }
  return response
}

async function player(url, index) {
  const headers = { 'Content-Type': 'application/json' }
  const body = JSON.stringify({ username: `queue_fixture_${index}`, password: randomBytes(16).toString('hex') })
  const options = { method: 'POST', headers, body }
  await (await call(url, '/api/register', 201, options)).arrayBuffer()
  const login = await call(url, '/api/login', 200, options)
  const cookie = login.headers.get('set-cookie')?.split(';', 1)[0]
  await login.arrayBuffer()
  if (!cookie) throw new Error('测试账号登录后没有会话。')
  return cookie
}

async function check(url, cookie, queued) {
  const headers = { Cookie: cookie, 'Content-Type': 'application/json' }
  if (queued) {
    headers.Prefer = 'respond-async'
    headers['Idempotency-Key'] = randomBytes(16).toString('hex')
  }
  const start = performance.now()
  const response = await call(url, '/api/soups/qa', queued ? 202 : 200, { method: 'POST', headers, body: draft })
  let result = await response.json()
  const accepted = performance.now() - start
  if (queued) {
    if (!Number.isSafeInteger(result.id) || result.id < 1) throw new Error('没有取得有效的任务号。')
    const path = `/api/soups/qa/jobs/${result.id}`
    while (result.status === 'queued' || result.status === 'running') {
      if (performance.now() - start > 8000) throw new Error('审题任务未在 8 秒内完成。')
      await delay(25)
      result = await (await call(url, path, 200, { headers: { Cookie: cookie } })).json()
    }
    if (result.status !== 'succeeded') throw new Error('审题任务未成功。')
    result = result.report
  }
  if (result.verdict !== 'revise' || result.issues?.[0]?.suggestion !== qaSuggestion) {
    throw new Error('模拟审题判词不匹配。')
  }
  return { accepted, complete: performance.now() - start }
}

export async function measureQueue(url, metricsURL) {
  const sync = []
  const async = []
  // 每个账号四次请求，保留真实限流和每日额度。首个账号仅预热。
  for (let i = 0; i < 7; i++) {
    const cookie = await player(url, i)
    for (const queued of (i % 2 === 0 ? [false, true, true, false] : [true, false, false, true])) {
      const result = await check(url, cookie, queued)
      if (i) (queued ? async : sync).push(result)
    }
  }
  const response = await fetch(metricsURL, { signal: AbortSignal.timeout(5000) })
  if (!response.ok) throw new Error('无法抓取队列阶段指标。')
  const text = await response.text()
  const stages = Object.fromEntries(['publish', 'wait', 'claim', 'settle'].map(stage => {
    const prefix = `turtle_stage_duration_seconds_count{outcome="ok",stage="ai.qa.${stage}"} `
    const count = Number(text.split('\n').find(line => line.startsWith(prefix))?.slice(prefix.length))
    if (count < 14 || !Number.isFinite(count)) throw new Error(`队列缺少 ${stage} 的阶段观测。`)
    return [stage, count]
  }))
  for (const [mode, samples] of Object.entries({ sync, async })) {
    console.log('QUEUE_PERF ' + JSON.stringify({
      mode, modelDelayMs: qaModelDelay, accepted: distribution(samples.map(sample => sample.accepted)),
      complete: distribution(samples.map(sample => sample.complete)),
    }))
  }
  console.log('QUEUE_METRICS ' + JSON.stringify(stages))
}
