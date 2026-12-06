import { randomUUID, randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { illnessFact, lockFact, modelQuestion, modelRestore } from './qwen.js'

test('试玩任务离开页面后可回看，报告只向作者展示', async ({ browser, page, baseURL }) => {
  test.setTimeout(60_000)
  const suffix = randomBytes(4).toString('hex')
  const password = 'local-playtest-e2e-2026'
  const title = `上锁的房间 ${suffix}`
  const draft = {
    title, surface: '门从里面锁着。倒在房内的人没有把钥匙交给任何人。', answer: modelRestore,
    genre: '本格', difficulty: 3, horror: 0,
    truth: { facts: [{ text: lockFact, required: true }, { text: illnessFact, required: true }] },
  }
  async function login(actor, name) {
    const data = { username: `${name}_${suffix}`, password }
    expect((await actor.request.post('/api/register', { data })).status()).toBe(201)
    expect((await actor.request.post('/api/login', { data })).ok()).toBeTruthy()
  }
  await login(page, 'test_author')
  await page.goto('/')
  await page.getByRole('button', { name: '发布题目', exact: true }).click()
  await page.getByLabel('标题', { exact: true }).fill(draft.title)
  await page.getByLabel('汤面', { exact: true }).fill(draft.surface)
  await page.getByLabel('汤底', { exact: true }).fill(draft.answer)
  for (const [index, fact] of draft.truth.facts.entries()) {
    await page.getByRole('button', { name: '添加事实' }).click()
    await page.getByLabel(`事实 ${index + 1}`, { exact: true }).fill(fact.text)
  }
  await page.getByRole('button', { name: '创作工作台' }).click()
  await page.getByRole('button', { name: 'AI 试玩', exact: true }).click()
  const [created] = await Promise.all([
    page.waitForResponse(r => r.url().endsWith('/api/creator/playtests') && r.request().method() === 'POST'),
    page.getByRole('button', { name: '用当前草稿开始试玩' }).click(),
  ])
  expect(created.status()).toBe(202)
  const { id } = await created.json()
  await page.goto('/')
  await page.getByRole('button', { name: '发布题目', exact: true }).click()
  await page.getByRole('button', { name: '创作工作台' }).click()
  await page.getByRole('button', { name: 'AI 试玩', exact: true }).click()
  const report = page.getByRole('article', { name: '试玩报告' })
  await expect(report.getByRole('status')).toContainText('已保存 6/6 个步骤', { timeout: 20_000 })
  await expect(report.getByText(modelQuestion, {exact:false})).toBeVisible()
  await expect(report.getByText('基于汤面的猜测 · 正确')).toBeVisible()
  await report.getByRole('button', { name: '确认已查看' }).click()
  await expect(report.getByRole('status')).toContainText('已验收')
  const visitor = await browser.newPage({ baseURL })
  try {
    await login(visitor, 'test_other')
    expect((await visitor.request.get(`/api/creator/playtests/${id}`)).status()).toBe(404)
    expect((await visitor.request.get('/api/admin/harness/playtests')).status()).toBe(403)
    const key = randomUUID()
    const options = { data: draft, headers: { 'Idempotency-Key': key } }
    const first = await visitor.request.post('/api/creator/playtests',options)
    const second = await visitor.request.post('/api/creator/playtests',options)
    expect(first.status()).toBe(202)
    expect((await first.json()).id).toBe((await second.json()).id)
  } finally {
    await visitor.close()
  }
})
