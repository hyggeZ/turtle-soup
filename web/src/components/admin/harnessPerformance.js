import { elapsedMs } from './harnessView.js'

// Nearest rank. 只对原始毫秒排序，展示时再取整。
function percentile(sorted, p) {
  return sorted[Math.ceil(sorted.length * p) - 1] ?? null
}

export function performanceReport(runs, skill = '') {
  const samples = []
  const groups = new Map()
  let failed = 0
  for (const run of runs) {
    if (skill && run.skill !== skill) continue
    if (run.status === 'failed') failed++
    if (run.status !== 'completed') continue
    const ms = elapsedMs(run)
    if (ms === null) continue
    let longest = null
    for (const event of run.events || []) {
      if (!Number.isSafeInteger(event.ms) || event.ms < 0) continue
      if (!longest || event.ms > longest.ms) longest = event
      const key = event.kind + ':' + (event.name || '')
      if (!groups.has(key)) {
        groups.set(key, { key, kind: event.kind, name: event.name || '未知', times: [], failed: 0 })
      }
      const group = groups.get(key)
      group.times.push(event.ms)
      if (event.status === 'failed') group.failed++
    }
    samples.push({ id: run.id, skill: run.skill, ms, longest })
  }
  samples.sort((a, b) => a.ms - b.ms)
  const times = samples.map(s => s.ms)
  const calls = Array.from(groups.values(), ({ times, ...group }) => ({
    ...group, count: times.length, p95: percentile(times.sort((a, b) => a - b), 0.95),
  })).sort((a, b) => b.p95 - a.p95)
  return {
    size: samples.length, failed, p50: percentile(times, 0.5), p95: percentile(times, 0.95),
    slow: samples.slice(-5).reverse(), calls,
  }
}
