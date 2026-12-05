// 同步部署直接返回报告，启用队列后用同一次操作标识查询后台任务。
import { request } from '../../api.js'

export function reviewOperation() {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  return Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('')
}

function pause(ms, signal) {
  return new Promise((resolve, reject) => {
    signal.throwIfAborted()
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', abort)
      resolve()
    }, ms)
    function abort() {
      clearTimeout(timer)
      reject(signal.reason)
    }
    signal.addEventListener('abort', abort, { once: true })
  })
}

export async function reviewDraft(body, operation, signal, progress) {
  const timeout = AbortSignal.timeout(65_000)
  const active = AbortSignal.any([signal, timeout])
  try {
    let result = await request('/api/soups/qa', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Prefer: 'respond-async',
        'Idempotency-Key': operation,
      },
      body,
      signal: active,
    })
    if (!Number.isSafeInteger(result?.id) || result.id < 1) return result
    const path = '/api/soups/qa/jobs/' + result.id
    let interval = 400
    while (result.status === 'queued' || result.status === 'running') {
      progress(result.status === 'queued' ? '正在排队…' : '正在检查草稿…')
      await pause(interval, active)
      result = await request(path, { signal: active })
      interval = Math.min(interval * 2, 1600)
    }
    if (result.status === 'succeeded') return result.report
    const error = new Error(result.error || '检查未完成，请重试。')
    error.finished = true
    throw error
  } catch (err) {
    if (timeout.aborted && !signal.aborted) {
      throw new Error('检查仍在后台处理，可再次点击查看进度。')
    }
    throw err
  }
}
