import test from 'node:test'
import assert from 'node:assert/strict'
import { change, changes } from './changes.js'

test('建议稿保留共同首尾，字符和标点可完整还原', () => {
  for (const [before, after] of [['天亮了。','天快亮了。'], ['门关了','门开了'], ['🌂🌃','🌂🌅'], ['abc','ab'], ['','新题']]) {
    const {prefix, suffix, removed, added} = change(before, after)
    assert.equal(prefix + removed + suffix, before)
    assert.equal(prefix + added + suffix, after)
  }
  assert.equal(change('🌂🌃', '🌂🌅').added, '🌅')
})

test('确认页只列出变化的字段，减少提示档位时保留被移除的原文', () => {
  const draft = { title:'风', surface:'风停了。', answer:'他关上了窗。', truth:{hints:['看窗户','注意风向']} }
  const result = { proposal:{...draft,answer:'他关上了窗。屋内无风。'}, hints:['看窗户'] }
  const rows = changes(draft, result, 'draft')
  assert.equal(rows.length, 1)
  assert.equal(rows[0].label, '汤底')
  assert.equal(rows[0].added, '屋内无风。')
  assert.equal(changes(draft, result, 'hints')[0].removed, '注意风向')
  assert.deepEqual(changes(draft, {proposal:draft}, 'draft'), [])
})
