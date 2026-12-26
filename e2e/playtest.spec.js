import { randomUUID, randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { illnessFact, lockFact, modelQuestion, modelRestore } from './qwen.js'

test('手机端从第 5 步恢复，保留问答并验收', async ({ page }) => {
  await page.setViewportSize({width: 360, height: 800})
  const answers = ['是','否','无关'].map((result,i) => ({question:'这是第 ' + (i+1) + ' 个问题吗？',result}))
  const plan = {questions:answers.map(a => a.question),guess:'他在等楼下的朋友。'}
  const job = { id: 13, title: '门铃', status: 'failed', resumes:0, errorCode:'timeout',
    checkpoint:{plan,answers,events:Array.from({length:4},()=>({elapsedMs:78}))} }
  await page.route('**/api/me', route => route.fulfill({json:{id:9,username:'fixture'}}))
  await page.route('**/api/creator/capabilities',route => route.fulfill({json:{ready:false}}))
  const actions = []
  await page.route('**/api/creator/playtests**', route => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/playtests')) return route.fulfill({json:{ready:true,jobs:[job]}})
    if (route.request().method() === 'POST') actions.push(path)
    if (path.endsWith('/resume')) {
      job.status = 'review'
      job.errorCode = ''
      job.resumes++
      job.checkpoint.events.push({elapsedMs:400},{elapsedMs:600})
      Object.assign(job.checkpoint,{restore:'正确',review:{issues:[]}})
    }
    if (path.endsWith('/accept')) job.status = 'completed'
    return route.fulfill({json:job})
  })
  await page.goto('/')
  const click = name => page.getByRole('button',{ name, exact:true }).click()
  await click('发布题目')
  await click('AI 试玩')
  await expect(page.getByText('校验还原时超时')).toBeVisible()
  await click('继续未完成步骤')
  await expect(page.getByText(answers[2].question)).toBeVisible()
  await click('确认已查看')
  await expect(page.getByRole('status')).toContainText('已验收')
  expect(actions).toEqual(['/api/creator/playtests/13/resume','/api/creator/playtests/13/accept'])
  expect(await page.locator('.agent-ui').evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
})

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
  await page.getByRole('button', { name: 'AI 试玩', exact: true }).click()
  const [created] = await Promise.all([
    page.waitForResponse(r => r.url().endsWith('/api/creator/playtests') && r.request().method() === 'POST'),
    page.getByRole('button', { name: '用当前草稿开始试玩' }).click(),
  ])
  expect(created.status()).toBe(202)
  const { id } = await created.json()
  await page.goto('/')
  await page.getByRole('button', { name: '发布题目', exact: true }).click()
  await page.getByRole('button', { name: 'AI 试玩', exact: true }).click()
  const report = page.getByRole('article', { name: '试玩报告' })
  await expect(report.getByRole('status')).toContainText('已保存 6 / 6 步', { timeout: 20_000 })
  await expect(report.getByText(modelQuestion, {exact:false})).toBeVisible()
  await expect(report.getByText('还原正确')).toBeVisible()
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
