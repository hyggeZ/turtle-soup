import { randomBytes } from 'node:crypto'
import { expect, test } from '@playwright/test'
import { modelQuestion } from './qwen.js'

test('创作助手通过 MCP 子进程引用公开题面', async ({ page }) => {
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
  await page.getByRole('button', { name: '创作工作台' }).click()
  await page.locator('select').filter({ has: page.locator('option[value="reference"]') }).selectOption('reference')
  await page.getByLabel(/公开参考检索词/).fill(title)
  await page.getByLabel('想让助手做什么').fill('检索并引用这道公开题面')
  const [response] = await Promise.all([
    page.waitForResponse(res => res.url().endsWith('/api/creator/runs') && res.request().method() === 'POST'),
    page.getByRole('button', { name: '运行创作助手' }).click(),
  ])
  expect(response.status(), await response.text()).toBe(200)
  const { result } = await response.json()
  expect(result).toMatchObject({ searchSource: 'mcp', references: [{ id: soupId, title }] })
  expect(JSON.stringify(result)).not.toContain(answer)
  await expect(page.getByText(`${title} · #${soupId}`, { exact: true })).toBeVisible()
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
    await page.getByRole('button', { name: '创作工作台' }).click()
    await page.getByLabel('想让助手做什么').fill(`给我一个关于钟表的原创谜题 ${id}`)
    const [runResponse] = await Promise.all([
      page.waitForResponse(response => response.url().endsWith('/api/creator/runs')),
      page.getByRole('button', { name: '运行创作助手' }).click(),
    ])
    expect(runResponse.status()).toBe(200)
    const { runId } = await runResponse.json()
    await expect(page.getByLabel('标题', { exact: true })).toHaveValue('')
    await page.getByRole('button', { name: '填入编辑器', exact: true }).click()
    await page.getByRole('dialog').getByRole('button', { name: '填入编辑器' }).click()
    await expect(page.getByLabel('标题', { exact: true })).toHaveValue('停摆的钟')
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
    await expect(admin.getByRole('heading', { name: 'Agent Harness 控制台' })).toBeVisible()
    await admin.getByRole('button', { name: new RegExp(`#${runId} 构思新题`) }).click()
    await expect(admin.getByText('工具 · read_draft')).toBeVisible()
    await expect(admin.getByText('72 Token', { exact: false })).toBeVisible()
    await expect(admin.getByText('测试电源', { exact: false })).toHaveCount(0)
  } finally {
    await player.close()
    await admin.close()
  }
})
