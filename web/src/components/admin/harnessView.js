export const count = n => n.toLocaleString('en-US')
export const usage = events => (events || []).reduce((sum, event) =>
  sum + (event.promptTokens || 0) + (event.completionTokens || 0), 0)
export function elapsedMs(run) {
  if (!run.createdAt || !run.finishedAt) return null
  const ms = Date.parse(run.finishedAt) - Date.parse(run.createdAt)
  return Number.isFinite(ms) && ms >= 0 ? ms : null
}

export function duration(run) {
  const ms = elapsedMs(run)
  return ms === null ? null : (ms / 1000).toFixed(2)
}

export const statusClass = status => ({
  running: 'blue', failed: 'red', canceled: 'muted', review: 'gold', queued: 'muted',
})[status] || ''

// 旧记录没有起点。整条回退到串行估算，避免混用两种时间基准。
export function timeline(events = []) {
  const measured = events.length > 0 && events.every(e => Number.isSafeInteger(e.startMs) && e.startMs >= 0)
  let offset = 0, input = 0, output = 0, models = 0
  const rows = events.map(event => {
    const start = measured ? event.startMs : offset
    offset = Math.max(offset, start + event.ms)
    if (event.kind === 'model') {
      models++
      input += event.promptTokens || 0
      output += event.completionTokens || 0
    }
    return { ...event, start }
  })
  const unit = offset > 1000 ? 1000 : 100
  const step = Math.max(1, Math.ceil(offset / (5 * unit))) * unit
  return { rows, models, input, output, step, measured }
}
