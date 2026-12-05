import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { Validator } from '@seriousme/openapi-schema-validator'
import Ajv2020 from 'ajv/dist/2020.js'
import addFormats from 'ajv-formats'

const spec = readJSON(new URL('./openapi.json', import.meta.url))
const fixture = new URL('../../internal/room/testdata/snapshot-contract-v1.json', import.meta.url)
const actualPath = process.env.SNAPSHOT_CONTRACT_OUTPUT
const componentID = 'urn:turtle-soup:openapi'

function readJSON(path) {
  return JSON.parse(readFileSync(path, 'utf8'))
}

function makeValidator() {
  const ajv = new Ajv2020({ allErrors: true, strictSchema: false })
  addFormats(ajv)
  // JavaScript 只精确表示安全整数，超出范围的样例不能可靠地比较。
  ajv.addFormat('int64', { type: 'number', validate: Number.isSafeInteger })
  return ajv
}

function schemaValidator(ajv, schema) {
  const { $ref, ...contents } = schema
  return ajv.compile($ref ? { ...contents, $ref: `${componentID}${$ref}` } : contents)
}

function makeContractValidator() {
  const ajv = makeValidator()
  // 把组件注册为内存文档，所有组件引用保持原来的 JSON Pointer。
  ajv.addSchema({ components: spec.components }, componentID)
  return { ajv, compile: schema => schemaValidator(ajv, schema) }
}

test('接口文档符合 OpenAPI 3.1 规范，内部引用可以解析', async () => {
  const validator = new Validator()
  const result = await validator.validate(spec)
  assert.equal(result.valid, true, JSON.stringify(result.errors))
  assert.equal(validator.version, '3.1')

  const api = makeContractValidator()
  for (const name of Object.keys(spec.components.schemas)) {
    api.compile({ $ref: `#/components/schemas/${name}` })
  }
})

test('规范本身缺失必填元数据时失败', async () => {
  const changed = structuredClone(spec)
  delete changed.info.version
  const result = await new Validator().validate(changed)
  assert.equal(result.valid, false)
  assert.ok(result.errors.some(error => error.instancePath === '/info' && error.params.missingProperty === 'version'))
})

function makeRoomValidator() {
  const { ajv, compile } = makeContractValidator()
  const operation = spec.paths['/api/rooms/{id}'].get
  const params = new Map(operation.parameters.map(({ name, schema, in: place }) => {
    const type = schema.$ref ? spec.components.schemas[schema.$ref.split('/').at(-1)].type : schema.type
    return [name, { type, place, verify: compile(schema) }]
  }))
  const responses = new Map(Object.entries(operation.responses).map(([code, entry]) =>
    [Number(code), compile(entry.content['application/json'].schema)]))

  function verifyCase({ query, status, response }) {
    const values = new URLSearchParams(query)
    // 参数分别校验。历史与增量的组合规则由实际 400 响应和 Go 契约用例验证。
    for (const name of new Set(values.keys())) {
      const param = params.get(name)
      assert.equal(param?.place, 'query', `文档未声明查询参数 ${name}`)
      assert.equal(values.getAll(name).length, 1, `查询参数 ${name} 重复`)
      const raw = values.get(name)
      const value = param.type === 'integer' && /^[+-]?\d+$/.test(raw) ? Number(raw) : raw
      assert.equal(param.verify(value), true, `参数 ${name} ${ajv.errorsText(param.verify.errors)}`)
    }

    const verify = responses.get(status)
    assert.ok(verify, `文档未声明状态 ${status}`)
    assert.equal(verify(response), true, `HTTP ${status} 响应 ${ajv.errorsText(verify.errors)}`)
  }

  return { compile, verifyCase }
}

test('实际房间快照和错误响应符合文档', {
  skip: actualPath ? false : '未设置 SNAPSHOT_CONTRACT_OUTPUT，仅验证 OpenAPI 文档'
}, async t => {
  const expected = readJSON(fixture)
  const actual = readJSON(actualPath)
  assert.equal(actual.version, expected.version)
  const keys = ({ name, query, status }) => ({ name, query, status })
  assert.deepEqual(actual.cases.map(keys), expected.cases.map(keys), 'Go 实际响应必须覆盖全部共享样例')

  const { verifyCase } = makeRoomValidator()
  for (const scenario of actual.cases) {
    await t.test(scenario.name, () => verifyCase(scenario))
  }

  const success = actual.cases.find(scenario => scenario.status === 200)
  assert.ok(success, '需要用于反证的真实成功响应')
  await t.test('拒绝将数字游标改成字符串', () => {
    const response = { ...success.response, eventCursor: String(success.response.eventCursor) }
    assert.throws(() => verifyCase({ ...success, response }), /eventCursor.*integer/)
  })
  await t.test('拒绝丢失必填字段', () => {
    const response = { ...success.response }
    delete response.events
    assert.throws(() => verifyCase({ ...success, response }), /required property 'events'/)
  })
  await t.test('拒绝未声明的状态码', () => {
    assert.throws(() => verifyCase({ ...success, status: 418 }), /文档未声明状态 418/)
  })
  await t.test('拒绝非整数查询参数', () => {
    const query = new URLSearchParams(success.query)
    query.set('after', '1e3')
    assert.throws(() => verifyCase({ ...success, query: query.toString() }), /参数 after.*integer/)
  })
})

const draft = {
  title: '钟楼停摆', surface: '他听见钟声后跑进了雨里。', answer: '钟声让他发现钟楼停了电。',
  genre: '本格', difficulty: 2, horror: 0
}
const truth = {
  facts: [{ text: '钟楼发生停电。', required: true }, { text: '雨不是直接原因。', required: false }],
  alternatives: ['电力中断导致钟楼停摆。']
}

function jsonSchema(entry) {
  return entry.content['application/json'].schema
}

test('题目发布、编辑与审题接受相同的可选判定依据', () => {
  const { compile } = makeContractValidator()
  const create = compile(jsonSchema(spec.paths['/api/soups'].post.requestBody))
  const edit = compile(jsonSchema(spec.paths['/api/soups/{id}'].patch.requestBody))
  const qa = compile(jsonSchema(spec.paths['/api/soups/qa'].post.requestBody))
  for (const input of [draft, { ...draft, truth }, { ...draft, truth: {} }, { ...draft, truth: null }]) {
    assert.equal(create(input), true)
    assert.equal(edit({ ...input, version: 1 }), true)
    assert.equal(qa(input), true)
  }
  for (const invalidTruth of [
    { alternatives: ['只有其他说法。'] },
    { facts: [{ text: '没有必需事实。', required: false }] },
    { facts: [{ text: ' ', required: true }] },
    { facts: [{ text: 'a'.repeat(241), required: true }] },
    { facts: Array.from({ length: 9 }, (_, index) => ({ text: `事实 ${index}`, required: true })) },
    { ...truth, alternatives: ['a', 'b', 'c', 'd', 'e'] }
  ]) {
    assert.equal(create({ ...draft, truth: invalidTruth }), false)
    assert.equal(edit({ ...draft, version: 1, truth: invalidTruth }), false)
    assert.equal(qa({ ...draft, truth: invalidTruth }), false)
  }
  assert.equal(edit(draft), false)
  assert.equal(edit({ ...draft, version: 0 }), false)
  assert.equal(qa({ ...draft, id: 4 }), false)
  assert.equal(qa({ ...draft, version: 1 }), false)
})

test('仅作者详情允许返回汤底、编辑版本和判定依据', () => {
  const detail = spec.paths['/api/soups/{id}']
  const { compile } = makeContractValidator()
  const getSoup = compile(jsonSchema(detail.get.responses[200]))
  const patchSoup = compile(jsonSchema(detail.patch.responses[200]))
  const publicSoup = compile({ $ref: '#/components/schemas/PublicSoup' })
  const { answer, ...publicDraft } = draft
  const publicView = {
    ...publicDraft, id: 7, authorId: 2, author: '作者', likes: 0, bookmarks: 0, comments: 0,
    liked: false, bookmarked: false, hidden: false, createdAt: '2026-01-02T03:04:05Z'
  }
  const authorView = { ...publicView, answer, version: 1 }
  assert.equal(getSoup(publicView), true)
  assert.equal(publicSoup(publicView), true)
  assert.equal(patchSoup(publicView), false)
  assert.equal(getSoup(authorView), true)
  assert.equal(patchSoup({ ...authorView, truth }), true)
  assert.equal(getSoup({ ...authorView, truth }), true)
  assert.equal(publicSoup({ ...authorView, truth }), false)
  for (const privateField of [{ truth }, { answer }, { version: 1 }]) {
    assert.equal(getSoup({ ...publicView, ...privateField }), false)
  }
  const missingVersion = compile(jsonSchema(detail.patch.responses[428]))
  assert.equal(missingVersion({ error: '请重新打开编辑器', code: 'SOUP_VERSION_REQUIRED' }), true)
  assert.equal(missingVersion({ error: '请重新打开编辑器' }), false)
})

test('草稿审题需要登录并返回受约束的报告与错误', () => {
  const operation = spec.paths['/api/soups/qa'].post
  assert.deepEqual(operation.security, [{ sessionCookie: [] }])
  assert.equal(operation.responses[200].headers['Cache-Control'].schema.const, 'private, no-store')
  const { compile } = makeContractValidator()
  for (const status of [400, 401, 429, 500, 502, 503]) {
    const verifyError = compile(jsonSchema(operation.responses[status]))
    assert.equal(verifyError({ error: '请求失败' }), true)
    assert.equal(verifyError({}), false)
  }
  const report = compile(jsonSchema(operation.responses[200]))
  const warning = { code: 'unclear_surface', severity: 'warning', detail: '时间线不清楚。', suggestion: '补充时间线。' }
  const error = { ...warning, severity: 'error' }
  assert.equal(report({ verdict: 'pass', issues: [] }), true)
  assert.equal(report({ verdict: 'pass', issues: [warning] }), true)
  assert.equal(report({ verdict: 'revise', issues: [error] }), true)
  assert.equal(report({ verdict: 'pass', issues: [error] }), false)
  assert.equal(report({ verdict: 'revise', issues: [] }), false)
  assert.equal(report({ verdict: 'revise', issues: Array(7).fill(warning) }), false)
  assert.equal(report({ verdict: 'pass', issues: [{ ...warning, code: 'unknown' }] }), false)
  assert.equal(report({ verdict: 'pass', issues: [], truth }), false)
})

test('异步草稿审题声明幂等受理、私有状态和阶段对应字段', () => {
  const submit = spec.paths['/api/soups/qa'].post
  const lookup = spec.paths['/api/soups/qa/jobs/{id}'].get
  const accepted = submit.responses[202]
  const { compile } = makeContractValidator()
  const key = compile(submit.parameters.find(param => param.name === 'Idempotency-Key').schema)
  const location = compile(accepted.headers.Location.schema)
  assert.equal(key('request-123'), true)
  assert.equal(key('short'), false)
  assert.equal(key('invalid/123'), false)
  assert.equal(accepted.headers['Preference-Applied'].schema.const, 'respond-async')
  assert.equal(accepted.headers['Cache-Control'].schema.const, 'private, no-store')
  assert.equal(lookup.responses[200].headers['Cache-Control'].schema.const, 'private, no-store')
  assert.equal(location('/api/soups/qa/jobs/1'), true)
  assert.equal(location('/api/soups/qa/jobs/0'), false)
  assert.deepEqual(lookup.security, [{ sessionCookie: [] }])
  assert.equal(compile(jsonSchema(submit.responses[409]))({ error: '幂等键已使用' }), true)
  assert.equal(compile(jsonSchema(lookup.responses[404]))({ error: '任务不存在' }), true)

  for (const schema of [jsonSchema(accepted), jsonSchema(lookup.responses[200])]) {
    const job = compile(schema)
    const report = { verdict: 'pass', issues: [] }
    const error = '检查任务已过期，请重新提交'
    assert.equal(job({ id: 1, status: 'queued' }), true)
    assert.equal(job({ id: 1, status: 'running' }), true)
    assert.equal(job({ id: 1, status: 'succeeded', report }), true)
    assert.equal(job({ id: 1, status: 'failed', error }), true)
    assert.equal(job({ id: 1, status: 'queued', draft }), false)
    assert.equal(job({ id: 1, status: 'running', report }), false)
    assert.equal(job({ id: 1, status: 'succeeded' }), false)
    assert.equal(job({ id: 1, status: 'succeeded', report, error }), false)
    assert.equal(job({ id: 1, status: 'failed', report }), false)
    assert.equal(job({ id: 0, status: 'failed', error }), false)
  }
})

test('单人提问的澄清响应使用明确的 422 业务代码', () => {
  const operation = spec.paths['/api/ai/solo/{id}/actions'].post
  const { compile } = makeContractValidator()
  const action = compile(jsonSchema(operation.requestBody))
  const clarification = compile(jsonSchema(operation.responses[422]))
  const question = { type: 'question', operationId: 'test_ask_1', body: '钟楼停电了吗？' }
  assert.equal(action(question), true)
  assert.equal(action({ ...question, body: 'a'.repeat(501) }), false)
  assert.equal(action({ type: 'reveal', operationId: question.operationId }), true)
  assert.equal(clarification({ error: '请把问题拆成一句可以用是或否回答的话', code: 'AI_CLARIFY' }), true)
  assert.equal(clarification({ error: '请把问题拆开' }), false)
  assert.equal(clarification({ error: '模型返回格式不合法', code: 'AI_INVALID_OUTPUT' }), false)
})
