import { randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { modelQuestion } from './qwen.js'

test('草稿高亮、差异确认、过期建议和分级提示预览', async ({ page }) => {
  await page.route('**/api/me', route => route.fulfill({ json: { id: 12, username: 'fixture' } }))
  await page.route('**/api/creator/capabilities', route => route.fulfill({ json: {
    ready: true, skills: [{id:'review', label:'审查草稿'}, {id:'hints', label:'设计提示'}],
  } }))
  const draft = { title:'门铃', surface:'每当门铃响起，他就打开窗户。', answer:'有人提前约好了信号。' }
  const proposal = { ...draft, answer: draft.answer + '他在等楼下的朋友。' }
  await page.route('**/api/creator/runs', route => {
    const { skill } = route.request().postDataJSON()
    const result = skill === 'review'
      ? { advice:'请说明“门铃响起”的意义。', proposal }
      : { advice:'从时间入手。', hints:['注意发生的时间。','谁在楼下？','想想他们的约定。'] }
    return route.fulfill({ json: { runId: 18, result } })
  })
  await page.goto('/')
  const button = name => page.getByRole('button', { name, exact: true })
  await button('发布题目').click()
  for (const [key, label] of Object.entries({title:'标题',surface:'汤面',answer:'汤底'})) {
    await page.getByLabel(label, { exact: true }).fill(draft[key])
  }
  await button('运行创作助手').click()
  await expect(page.locator('mark')).toHaveText('门铃响起')
  await button('查看修改对比').click()
  await expect(page.getByRole('dialog').locator('ins')).toHaveText('他在等楼下的朋友。')
  await page.keyboard.press('Escape')
  await page.getByLabel('标题', { exact:true }).fill('新的门铃')
  await expect(button('查看修改对比')).toBeDisabled()
  await expect(page.locator('mark')).toHaveCount(0)
  await expect(page.getByLabel('汤底', {exact:true})).toHaveValue(draft.answer)
  await button('设计提示').click()
  await button('生成分级提示').click()
  await page.getByRole('button', { name:/谁在楼下/ }).click()
  await expect(page.locator('.trial')).toContainText('谁在楼下？')
  await expect(page.locator('.trial')).not.toContainText(draft.answer)
  await button('填入提示栏').click()
  await button('填入编辑器').click()
  await expect(page.getByLabel('第 2 档')).toHaveValue('谁在楼下？')
  await expect(page.getByLabel('标题', {exact:true})).toHaveValue('新的门铃')
})

test('创作助手通过 MCP 子进程引用公开题面', async ({ page, browser, baseURL }) => {
  const id = randomBytes(4).toString('hex')
  const user = { username: `e2e_mcp_${id}`, password: 'local-creator-mcp-2026' }
  expect((await page.request.post('/api/register', { data: user })).status()).toBe(201)
  expect((await page.request.post('/api/login', { data: user })).ok()).toBeTruthy()
  const title = `题库联调标识${id}`
  const answer = `私有汤底标识${id}`
  const published = await page.request.post('/api/soups', { data: {
    title, surface: '主人把展签留在了封闭的柜子里。', answer, genre: '本格', difficulty: 2, horror: 0,
  } })
  expect(published.status(), await published.text()).toBe(201)
  const { id: soupId } = await published.json()
  await page.goto('/')
  await page.getByRole('button', { name: '发布题目', exact: true }).click()
  await page.getByRole('button', { name: '查找参考' }).click()
  await page.getByLabel(/公开参考检索词/).fill(title)
  const [response] = await Promise.all([
    page.waitForResponse(res => res.url().endsWith('/api/creator/runs') && res.request().method() === 'POST'),
    page.getByRole('button', { name: '检索', exact: true }).click(),
  ])
  expect(response.status(), await response.text()).toBe(200)
  const { result } = await response.json()
  expect(result).toMatchObject({ searchSource: 'mcp', references: [{ id: soupId, title }] })
  expect(JSON.stringify(result)).not.toContain(answer)
  const cited = page.getByRole('button', { name: new RegExp(title) })
  await expect(cited).toContainText(`#${soupId}`)
  await cited.click()
  await expect(page.getByRole('dialog')).toContainText('主人把展签留在了封闭的柜子里。')
  await expect(page.getByRole('dialog')).not.toContainText(answer)
  await page.getByRole('button', {name:'返回列表'}).click()
  const group = page.getByRole('group', {name:'评价《'+title+'》'})
  const yes = group.getByRole('button', {name:'有帮助'})
  await yes.click()
  await expect(page.getByRole('dialog')).not.toContainText(answer)
  const consent = page.getByRole('checkbox', {name:/管理员审核/})
  await expect(consent).not.toBeChecked()
  await consent.check()
  await page.getByRole('button', {name:'确认反馈'}).click()
  await expect(yes).toHaveAttribute('aria-pressed','true')
  const api = '/api/admin/harness/learning'
  expect((await page.request.get(api)).status()).toBe(403)
  const reviewer = await browser.newPage({ baseURL })
  try {
    expect((await reviewer.request.get(api)).status()).toBe(401)
    expect((await reviewer.request.post('/api/admin/login', { data:{username:'king',password:process.env.E2E_ADMIN_PASSWORD} })).ok()).toBeTruthy()
    const before = await (await reviewer.request.get(api)).json()
    const index = before.queue.findIndex(item => item.soupId === soupId)
    expect(index).toBeGreaterThanOrEqual(0)
    await reviewer.goto('/admin/harness')
    await reviewer.getByRole('button', {name:'学习实验室'}).click()
    for (let i=0; i<index; i++) await reviewer.getByRole('button',{name:'下一条'}).click()
    await expect(reviewer.locator('.story').getByRole('heading', {name:title,exact:true})).toBeVisible()
    await expect(reviewer.locator('main')).not.toContainText(answer)
    await reviewer.getByRole('button', {name:'通过审核'}).click()
    await expect(reviewer.getByRole('status')).toContainText('操作成功')
    const after = await (await reviewer.request.get(api)).json()
    expect(after.approved).toBe(before.approved+1)
    if (!after.report.ready) await expect(reviewer.getByRole('button', {name:'发布候选'})).toBeDisabled()
  } finally { await reviewer.close() }
  await page.getByLabel('公开参考检索词').fill('另一种叙事')
  await expect(yes).toBeDisabled()
  await expect(page.getByText(/检索词已改变/)).toBeVisible()
  await page.getByRole('button', {name:'我的反馈'}).click()
  await expect(page.getByRole('dialog')).toContainText(title)
  await page.getByRole('button', {name:'撤回'}).click()
  await expect(page.getByRole('dialog')).toContainText('还没有反馈记录')
})

test('创作建议人工采纳，后台有脱敏轨迹，玩家只读主动选择的提示', async ({ browser, page, baseURL }) => {
  test.setTimeout(75_000)
  const id = randomBytes(4).toString('hex')
  const password = 'local-creator-e2e-2026'
  async function login(actor, role) {
    const data = { username: `e2e_${role}_${id}`, password }
    const registered = await actor.request.post('/api/register', { data })
    expect(registered.status(), await registered.text()).toBe(201)
    expect((await actor.request.post('/api/login', { data })).ok()).toBeTruthy()
  }
  const player = await browser.newPage({ baseURL })
  const admin = await browser.newPage({ baseURL })
  try {
    expect((await page.request.get('/api/admin/harness/runs')).status()).toBe(401)
    await login(page, 'author')
    expect((await page.request.get('/api/admin/harness/runs')).status()).toBe(403)
    await page.goto('/')
    await page.getByRole('button', { name: '发布题目', exact: true }).click()
    await page.getByRole('button', { name: '构思新题' }).click()
    await page.getByLabel('创作要求').fill(`给我一个关于钟表的原创谜题 ${id}`)
    const [runResponse] = await Promise.all([
      page.waitForResponse(response => response.url().endsWith('/api/creator/runs')),
      page.getByRole('button', { name: '生成题稿' }).click(),
    ])
    expect(runResponse.status()).toBe(200)
    const { runId } = await runResponse.json()
    await expect(page.getByLabel('标题', { exact: true })).toHaveValue('')
    await page.getByRole('button', { name: '填入编辑器', exact: true }).click()
    await page.getByRole('dialog').getByRole('button', { name: '填入编辑器' }).click()
    await expect(page.getByLabel('标题', { exact: true })).toHaveValue('停摆的钟')
    await page.getByRole('button', { name: '构思新题' }).click()
    await page.getByRole('button', { name: '填入提示栏' }).click()
    await page.getByRole('dialog').getByRole('button', { name: '填入编辑器' }).click()
    await expect(page.getByLabel('第 1 档')).toHaveValue('注意事件发生的时间。')

    const [publish] = await Promise.all([
      page.waitForResponse(response => response.url().endsWith('/api/soups') && response.request().method() === 'POST'),
      page.getByRole('button', { name: /^发布题目/ }).click(),
    ])
    expect(publish.status()).toBe(201)
    const { id: soupId } = await publish.json()
    await login(player, 'player')
    const publicSoup = await (await player.request.get(`/api/soups/${soupId}`)).json()
    expect(publicSoup).not.toHaveProperty('truth')
    expect(publicSoup).not.toHaveProperty('answer')
    const game = await player.request.post('/api/ai/solo', { data: { soupId } })
    expect(game.status()).toBe(201)
    const { id: gameId } = await game.json()
    const guidePath = `/api/ai/solo/${gameId}/guide`
    expect((await page.request.get(guidePath)).status()).toBe(404)
    const guide = await (await player.request.get(guidePath)).json()
    expect(guide.hintLevels).toBe(1)
    expect(guide).not.toHaveProperty('hint')
    const action = await player.request.post(`/api/ai/solo/${gameId}/actions`, {
      data: { type: 'question', body: modelQuestion, operationId: `creator-guide-${id}` },
    })
    expect(action.ok()).toBeTruthy()
    const withHint = await (await player.request.get(`${guidePath}?level=1`)).json()
    expect(withHint.hint).toBe('注意事件发生的时间。')
    expect(withHint.entries[0]).toMatchObject({ question: modelQuestion, result: '是' })
    expect(JSON.stringify(withHint)).not.toContain('测试电源')
    await player.goto('/')
    await player.getByRole('button', { name: /^单人模式/ }).click()
    await player.getByRole('button', { name: '继续', exact: true }).click()
    await player.getByRole('button', { name: '推理笔记与提示' }).click()
    await expect(player.getByRole('link', { name: '查看相关问答' })).toHaveAttribute('href', `#solo-event-${withHint.entries[0].eventId}`)
    await expect(player.getByText('注意事件发生的时间。', { exact: false })).toHaveCount(0)
    await player.getByRole('button', { name: '查看第 1 档' }).click()
    await expect(player.getByText('第 1 档：注意事件发生的时间。')).toBeVisible()

    expect((await admin.request.post('/api/admin/login', { data: { username: 'king', password: process.env.E2E_ADMIN_PASSWORD } })).ok()).toBeTruthy()
    await admin.goto('/admin/harness')
    await expect(admin.getByRole('heading', { name: 'Harness 控制台' })).toBeVisible()
    await admin.getByRole('button', { name: new RegExp(`#${runId} 构思新题`) }).click()
    await expect(admin.getByText('工具 · read_draft')).toBeVisible()
    await expect(admin.getByText(/实测起点相对 Harness/)).toBeVisible()
    await expect(admin.getByRole('region', { name: '任务汇总' })).toContainText(/72\s*Token/)
    await expect(admin.getByText('测试电源', { exact: false })).toHaveCount(0)
    await admin.getByRole('button', { name: 'Harness 控制台' }).click()
    await admin.getByLabel('运行状态').selectOption('failed')
    await admin.getByRole('button', { name: '性能分析' }).click()
    await admin.getByLabel('筛选技能').selectOption('compose')
    await expect(admin.getByRole('table')).toContainText('read_draft')
    await expect(admin.getByText('测试电源', { exact: false })).toHaveCount(0)
    for (const width of [320, 768, 1280]) {
      await admin.setViewportSize({ width, height: 900 })
      expect(await admin.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
    }
    await admin.getByRole('button', { name: new RegExp('#' + runId + '\\s') }).press('Enter')
    await expect(admin.getByRole('heading', { name: '任务详情' })).toBeVisible()
    await admin.getByRole('button', { name: '性能分析' }).click()
    await expect(admin.getByLabel('筛选技能')).toHaveValue('compose')
    await admin.getByRole('button', { name: 'Harness 控制台' }).click()
    await expect(admin.getByLabel('运行状态')).toHaveValue('failed')
  } finally {
    await player.close()
    await admin.close()
  }
})
