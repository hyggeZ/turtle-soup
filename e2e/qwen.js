// 只模拟百炼的外部响应，浏览器和 Go 仍使用真实的应用接口。
import { once } from 'node:events'
import { createServer } from 'node:http'
import { setTimeout as delay } from 'node:timers/promises'

export const qwenPort = 18081
export const qwenKey = 'fixture-only'
export const qwenModel = 'e2e-qwen'
export const modelQuestion = '门是死者自己锁上的吗？'
export const clarifyQuestion = '死者锁上门了吗，而且他有旧病吗？'
export const lockFact = '死者自己锁了门'
export const illnessFact = '他因旧病发作倒地'
export const modelRestore = `${lockFact}，随后${illnessFact}。`
export const qaSuggestion = '可以加一条说明室内没有第二个人的线索。'

function fixtureDecision(input, prompt) {
  if (prompt.startsWith('你是海龟汤的作者审题助手。') &&
      input.title?.startsWith('上锁的房间 ') &&
      input.truth?.facts?.some(fact => fact.text === lockFact && fact.required)) {
    return { verdict: 'revise', issues: [{ code: 'insufficient_clues', severity: 'warning', detail: '锁门的人仍有歧义。', suggestion: qaSuggestion }] }
  }
  if (input.input === clarifyQuestion) return { result: '澄清' }
  if (input.input === modelQuestion || input.input === '门是否由死者本人锁上？') {
    return input.soup?.truth?.facts?.length ? { result: '是', evidence: [1] } : { result: '是' }
  }
  if (![lockFact, modelRestore].includes(input.input)) return null
  if (prompt.startsWith('你是一局海龟汤的主持人。') && 'history' in input) return { result: '正确' }
  if (!prompt.startsWith('你负责独立核对海龟汤的通关。') || 'history' in input) return null
  // 模型声称部分还原也能通关，Go 应根据缺少的必需事实将其降为不完整。
  const matches = [{ fact: 1, span: lockFact }]
  if (input.input === modelRestore) matches.push({ fact: 2, span: illnessFact })
  return { result: '正确', matches }
}

export async function startQwen(port = qwenPort, modelDelay = 0) {
  const server = createServer(async (req, res) => {
    res.setHeader('Content-Type', 'application/json')
    if (req.method !== 'POST' || req.url !== '/chat/completions') {
      res.writeHead(404).end('{}')
      return
    }
    if (req.headers.authorization !== `Bearer ${qwenKey}`) {
      res.writeHead(401).end('{}')
      return
    }

    try {
      const parts = []
      for await (const part of req) parts.push(part)
      const body = JSON.parse(Buffer.concat(parts).toString('utf8'))
      const input = JSON.parse(body.messages.find(message => message.role === 'user').content)
      const prompt = body.messages.find(message => message.role === 'system').content
      if (body.model === qwenModel && prompt.startsWith('你是第一次玩这道海龟汤的玩家。') &&
          input.title?.startsWith('上锁的房间 ') && !('answer' in input) && !('truth' in input)) {
        const message = { content: JSON.stringify({ questions: [modelQuestion, clarifyQuestion, '门是否由死者本人锁上？'], guess: modelRestore }) }
        res.end(JSON.stringify({ choices: [{ finish_reason: 'stop', message }], usage: { prompt_tokens: 20, completion_tokens: 4 } }))
        return
      }
      if (body.model === qwenModel && prompt.startsWith('你是海龟汤作者的创作助手。')) {
        const toolResult = body.messages.find(message => message.role === 'tool')
        if (input.publicQuery) {
          const message = toolResult ? { content: JSON.stringify({
            advice: '按公开题面核对参考结果。',
            referenceIds: (JSON.parse(toolResult.content).references || []).slice(0, 1).map(ref => ref.id),
          }) } : { tool_calls: [{ id: 'fixture-reference', type: 'function', function: {
            name: 'search_public', arguments: JSON.stringify({ query: input.publicQuery }),
          } }] }
          res.end(JSON.stringify({
            choices: [{ finish_reason: message.tool_calls ? 'tool_calls' : 'stop', message }],
            usage: { prompt_tokens: 20, completion_tokens: 4 },
          }))
          return
        }
        const readDraft = body.tools?.some(tool => tool.function.name === 'read_draft')
        const jsonOnly = body.response_format?.type === 'json_object' && !body.tools?.length
        const message = !toolResult && readDraft
          ? { tool_calls: [{ id: 'fixture-draft', type: 'function', function: { name: 'read_draft', arguments: '{}' } }] }
          : !jsonOnly ? { content: '这里是普通文本建议。' } : { content: JSON.stringify({
            advice: '可以围绕钟表的时间差安排线索。',
            proposal: { title: '停摆的钟', surface: '这只钟每天正午都停一次。', answer: '店主在正午断开了测试电源。' },
            hints: ['注意事件发生的时间。'],
          }) }
        res.end(JSON.stringify({
          choices: [{ finish_reason: message.tool_calls ? 'tool_calls' : 'stop', message }],
          usage: { prompt_tokens: 20, completion_tokens: 4 },
        }))
        return
      }
      const decision = fixtureDecision(input, prompt)
      if (body.model !== qwenModel || !decision) {
        res.writeHead(422).end(JSON.stringify({ error: '模型或提问与测试夹具不符' }))
        return
      }
      if (modelDelay) await delay(modelDelay)
      res.end(JSON.stringify({
        model: qwenModel,
        choices: [{ finish_reason: 'stop', message: { content: JSON.stringify(decision) } }],
        usage: { prompt_tokens: 20, completion_tokens: 4 },
      }))
    } catch {
      res.writeHead(400).end(JSON.stringify({ error: '无法解析模型请求' }))
    }
  })
  server.listen(port, '127.0.0.1')
  await once(server, 'listening')
  return server
}
