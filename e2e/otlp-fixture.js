// 本地 OTLP/HTTP 接收桩，用于测量启用真实 exporter 的开销并确认链路跨进程。
import { once } from 'node:events'
import { createServer } from 'node:http'
import { setTimeout as delay } from 'node:timers/promises'

const host = '127.0.0.1'
const maxBatchBytes = 4 << 20
const maxRetainedBytes = 16 << 20

export async function startOTLPFixture() {
  const batches = []
  let bytes = 0
  const server = createServer(async (req, res) => {
    if (req.method !== 'POST' || req.url !== '/v1/traces' || req.headers['content-type'] !== 'application/x-protobuf') {
      res.writeHead(400).end()
      return
    }
    let length = 0
    const parts = []
    try {
      for await (const part of req) {
        length += part.length
        if (length <= maxBatchBytes && bytes + length <= maxRetainedBytes) parts.push(part)
      }
    } catch {
      res.destroy()
      return
    }
    if (!length || length > maxBatchBytes || bytes + length > maxRetainedBytes) {
      res.writeHead(413).end()
      return
    }
    batches.push(Buffer.concat(parts, length))
    bytes += length
    res.writeHead(200, { 'Content-Type': 'application/x-protobuf' }).end()
  })
  server.listen(0, host)
  await once(server, 'listening')

  // 同一 SDK 批次只有一个服务资源，二进制载荷原样包含该服务名和 16 字节 Trace ID。
  function covered(ids, service) {
    const sent = batches.filter(body => body.includes(service))
    return ids.filter(id => sent.some(body => body.includes(id))).length
  }

  async function check(traceIds, split) {
    if (traceIds.some(id => !/^[a-f0-9]{32}$/.test(id))) throw new Error('OTLP 验证未获得有效 Trace ID。')
    const ids = traceIds.map(id => Buffer.from(id, 'hex'))
    for (let attempt = 0; attempt < 60; attempt++) {
      const main = covered(ids, 'turtle-soup-server')
      const runtime = covered(ids, 'turtle-soup-ai-runtime')
      if (main === ids.length && (!split || runtime === ids.length)) {
        return { finalBatchRequests: ids.length, main, runtime, receivedBatches: batches.length, bytes }
      }
      await delay(100)
    }
    throw new Error('接收桩未从预期的服务收到全部末轮 AI Trace ID。')
  }

  return {
    endpoint: `http://${host}:${server.address().port}/v1/traces`, check,
    close() {
      server.close()
      server.closeAllConnections()
    },
  }
}
