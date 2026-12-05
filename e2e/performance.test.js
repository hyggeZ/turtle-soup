import { deepStrictEqual, equal } from 'node:assert/strict'
import { test } from 'node:test'
import { distribution, reportRun } from './performance.js'

test('延迟使用最近秩，空样本不会误报为零耗时', () => {
  deepStrictEqual(distribution([9, 1, 2, 3]), { count: 4, p50Ms: 2, p95Ms: 9, p99Ms: 9, maxMs: 9 })
  deepStrictEqual(distribution([]), { count: 0, p50Ms: null, p95Ms: null, p99Ms: null, maxMs: null })
})

test('独立统计吞吐、失败、同一阶段的调用次数和每请求累计时间', () => {
  const run = {
    scenario: 'ai_question', workers: 2, round: 1, elapsedMs: 500,
    warmup: { samples: [{ failure: 'timeout' }] },
    samples: [
      { status: 200, traceId: 'first', headersMs: 15, totalMs: 17 },
      { status: 503, traceId: 'second', headersMs: 95, totalMs: 100, failure: 'http_status' },
      { failure: 'transport' },
    ],
  }
  const traces = new Map([
    ['first', { status: 200, durationMs: 12, spans: [{ name: 'db.query', durationMs: 2 }, { name: 'db.query', durationMs: 4 }] }],
    ['second', { status: 503, durationMs: 90, spans: [{ name: 'db.query', durationMs: 50, failed: true }] }],
  ])
  const result = reportRun(run, traces)
  equal(result.successfulRps, 2)
  equal(result.errorRate, 2 / 3)
  equal(result.warmupFailures, 1)
  equal(result.tracesMatched, 2)
  equal(result.clientTotal.p95Ms, 17)
  equal(result.serverRequest.p95Ms, 12)
  deepStrictEqual(result.statusCounts, { 200: 1, 503: 1 })
  deepStrictEqual(result.failureTypes, { http_status: 1, transport: 1 })
  deepStrictEqual(result.stages['db.query'], {
    failures: 1,
    successfulSpans: { count: 2, p50Ms: 2, p95Ms: 4, p99Ms: 4, maxMs: 4 },
    perRequestSum: { count: 2, p50Ms: 6, p95Ms: 50, p99Ms: 50, maxMs: 50 },
  })
})
