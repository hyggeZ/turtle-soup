import assert from 'node:assert/strict'
import test from 'node:test'
import { copyTruth, prepareTruth, truthProblem } from './soupDraft.js'

test('旧题与清空草稿都提交显式的空事实表', () => {
  const empty = { facts: [], alternatives: [] }
  assert.deepEqual(copyTruth(undefined), empty)
  assert.deepEqual(prepareTruth({ facts: [{ text: '  ', required: true }], alternatives: ['  '] }), empty)
  assert.equal(truthProblem(empty), '')
})

test('事实表整理草稿并保留顺序，不回写草稿内容', () => {
  const draft = {
    facts: [{ text: ' 先关灯 ', required: true }, { text: ' 后关门 ', required: false }],
    alternatives: [' 先熄灯再关门 ', ' '],
  }
  const form = copyTruth(draft)
  assert.deepEqual(prepareTruth(form), {
    facts: [{ text: '先关灯', required: true }, { text: '后关门', required: false }],
    alternatives: ['先熄灯再关门'],
  })
  assert.equal(form.facts[0].text, ' 先关灯 ')
  form.facts.shift()
  assert.equal(draft.facts.length, 2)
})

test('事实表按 Unicode 字符限制并要求一条必需事实', () => {
  const required = { text: '🧩'.repeat(240), required: true }
  assert.equal(truthProblem({ facts: [required], alternatives: [] }), '')
  assert.match(truthProblem({ facts: [{ ...required, text: required.text + '🧩' }], alternatives: [] }), /240/)
  assert.match(truthProblem({ facts: [required, required], alternatives: [] }), /重复/)
  assert.match(truthProblem({ facts: [], alternatives: ['同一真相'] }), /必须还原/)
  assert.match(truthProblem({ facts: [required], alternatives: ['🧩'.repeat(501)] }), /500/)
})
