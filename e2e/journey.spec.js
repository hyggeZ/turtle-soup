import { randomBytes } from 'node:crypto'
import { expect, test as base } from '@playwright/test'
import { clarifyQuestion, illnessFact, lockFact, modelQuestion, modelRestore, qaSuggestion } from './qwen.js'

const playerPassword = 'only-local-e2e-2026'

async function observeSitePolicy(context, baseURL, stats) {
  const origin = new URL(baseURL).origin
  await context.exposeBinding('recordCSPViolation', (_, directive) => { stats.violations.push(directive) })
  await context.addInitScript(() => {
    addEventListener('securitypolicyviolation', event => { void window.recordCSPViolation(event.effectiveDirective) })
  })
  context.on('response', response => {
    if (response.request().resourceType() !== 'document' || new URL(response.url()).origin !== origin) return
    stats.documents++
    if (response.headers()['content-security-policy']) stats.protected++
  })
}

// 每个角色使用独立的 Cookie 和会话存储，避免身份和房间恢复状态串用。
const test = base.extend({
  actors: async ({ page, browser, baseURL, viewport }, use) => {
    const pages = []
    const policyStats = { documents: 0, protected: 0, violations: [] }
    try {
      for (let i = 0; i < 3; i++) {
        pages.push(await browser.newPage({ baseURL, viewport }))
      }
      await Promise.all([page, ...pages].map(actor => observeSitePolicy(actor.context(), baseURL, policyStats)))
      const [player, solo, admin] = pages
      await use({ author: page, player, solo, admin })
      expect(policyStats.documents, '实际收到部署策略的页面数').toBeGreaterThanOrEqual(4)
      expect(policyStats.protected, '每份同源 HTML 导航响应都应带 CSP').toBe(policyStats.documents)
      expect(policyStats.violations, '正常页面和对局不应触发 CSP').toEqual([])
      console.log(`HTML 策略响应 ${policyStats.protected}/${policyStats.documents}，策略违规 ${policyStats.violations.length}`)
    } finally {
      await Promise.all(pages.map(page => page.close()))
    }
  },
})

async function registerAndLogin(page, username) {
  await page.goto('/')
  await page.getByRole('button', { name: '登录 / 注册' }).click()
  await page.getByRole('button', { name: '创建账号' }).click()
  await expect(page.getByRole('heading', { name: '加入海龟汤' })).toBeVisible()
  await page.getByLabel('用户名').fill(username)
  await page.getByLabel('密码').fill(playerPassword)
  await page.locator('form').getByRole('button', { name: '创建账号' }).click()
  await expect(page.getByRole('status')).toHaveText('注册成功，请登录')

  await page.getByLabel('密码').fill(playerPassword)
  await page.getByRole('button', { name: '登录', exact: true }).click()
  await expect(page.getByRole('button', { name: '我的主页' })).toBeVisible()
}

function chooseSoup(page, title) {
  return page.getByRole('group', { name: '选择题目' })
    .getByRole('button', { name: new RegExp(title) }).click()
}

async function openCommunity(page) {
  const [list] = await Promise.all([
    page.waitForResponse(res => res.request().method() === 'GET' && new URL(res.url()).pathname === '/api/soups'),
    page.getByRole('button', { name: /^题目社区/ }).click(),
  ])
  expect(list.ok(), '社区题目请求应成功').toBe(true)
  await expect(page.getByRole('heading', { name: '题目社区' })).toBeVisible()
  return list.json()
}

async function askInRoom(page, question) {
  await page.getByLabel('提出问题').fill(question)
  await page.getByRole('button', { name: '提问', exact: true }).click()
}

function memberStatus(page, username, status) {
  return page.getByRole('region', { name: '房间成员' }).getByRole('listitem')
    .filter({ has: page.getByText(username, { exact: true }) })
    .getByText(status, { exact: true })
}

test('注册、发题与编辑、多人重连、AI 主持和后台审核', async ({ actors }) => {
  test.setTimeout(75_000)
  const { author, player, solo, admin } = actors
  const id = randomBytes(5).toString('hex')
  const names = { author: `e2e_host_${id}`, player: `e2e_guest_${id}`, solo: `e2e_solo_${id}` }
  const title = `上锁的房间 ${id}`
  const surface = '门从里面锁着。倒在房内的人没有把钥匙交给任何人。'
  const answer = `汤底 ${id}：${modelRestore}`
  const truth = {
    facts: [{ text: lockFact, required: true }, { text: illnessFact, required: true }],
    alternatives: ['房内的人自己锁门，之后因原有疾病发作倒下。'],
  }
  const firstQuestion = '除了死者，当时屋里还有别人吗？'
  const nextQuestion = '钥匙还在屋里吗？'
  const adminPassword = process.env.E2E_ADMIN_PASSWORD
  expect(adminPassword, '应由本地测试夹具设置管理员密码').toBeTruthy()

  await test.step('分别注册并登录房主、多人玩家与单人玩家', async () => {
    await registerAndLogin(author, names.author)
    await registerAndLogin(player, names.player)
    await registerAndLogin(solo, names.solo)
  })

  await test.step('作者维护判定依据、检查草稿，再主动发布题目', async () => {
    await author.getByRole('button', { name: '发布题目', exact: true }).click()
    await author.getByLabel('标题').fill(title)
    await author.getByLabel('汤面').fill(surface)
    await author.getByLabel('汤底').fill(answer)
    for (let i = 0; i < truth.facts.length; i++) {
      const fact = truth.facts[i]
      await author.getByRole('button', { name: '添加事实' }).click()
      await author.getByLabel(`事实 ${i + 1}`, { exact: true }).fill(fact.text)
      await expect(author.getByRole('checkbox', { name: `事实 ${i + 1} 必须还原` })).toBeChecked()
    }
    await author.getByRole('button', { name: '添加等价表述' }).click()
    await author.getByLabel('等价表述 1', { exact: true }).fill(truth.alternatives[0])
    const [review] = await Promise.all([
      author.waitForResponse(res => res.request().method() === 'POST' && new URL(res.url()).pathname === '/api/soups/qa'),
      author.getByRole('button', { name: '检查草稿' }).click(),
    ])
    const queued = process.env.E2E_ASYNC_QA === '1'
    expect(review.status()).toBe(queued ? 202 : 200)
    expect(review.headers()['cache-control']).toBe('private, no-store')
    expect(review.request().postDataJSON()).toMatchObject({ title, surface, answer, truth })
    if (queued) {
      expect(review.headers()['preference-applied']).toBe('respond-async')
      const job = await review.json()
      expect(job.id).toBeGreaterThan(0)
      expect(job).not.toHaveProperty('draft')
      const denied = await player.request.get(`/api/soups/qa/jobs/${job.id}`)
      expect(denied.status()).toBe(404)
    }
    await expect(author.getByRole('region', { name: '检查结果' })).toContainText(qaSuggestion, { timeout: 15_000 })
    await expect(author.getByLabel('汤底')).toHaveValue(answer)
    expect((await (await player.request.get('/api/soups')).json()).map(soup => soup.title)).not.toContain(title)

    const [publish] = await Promise.all([
      author.waitForResponse(res => res.request().method() === 'POST' && new URL(res.url()).pathname === '/api/soups'),
      author.getByRole('button', { name: '发布题目', exact: true }).click(),
    ])
    expect(publish.status()).toBe(201)
    await expect(author.getByRole('heading', { name: title })).toBeVisible()
    await expect(author.getByText('题目已发布', { exact: true })).toBeVisible()
    const { id: soupId } = await publish.json()
    const authorDetail = await author.request.get(`/api/soups/${soupId}`)
    expect(authorDetail.headers()['cache-control']).toBe('private, no-store')
    expect(await authorDetail.json()).toMatchObject({ title, answer, version: 1, truth })
  })

  await test.step('社区玩家可以读汤面，私有事实和汤底均不可见', async () => {
    await openCommunity(player)
    const [detail] = await Promise.all([
      player.waitForResponse(res => res.request().method() === 'GET' && /^\/api\/soups\/\d+$/.test(new URL(res.url()).pathname)),
      player.getByRole('button', { name: title, exact: true }).click(),
    ])
    expect(detail.ok(), '普通玩家应能读取汤面').toBe(true)
    const publicSoup = await detail.json()
    expect(publicSoup).not.toHaveProperty('answer')
    expect(publicSoup).not.toHaveProperty('truth')
    expect(publicSoup).not.toHaveProperty('version')
    await expect(player.getByRole('heading', { name: title })).toBeVisible()
    await expect(player.getByText(surface, { exact: true })).toBeVisible()
    await expect(player.getByText(answer, { exact: true })).toHaveCount(0)
    await expect(player.getByText(lockFact, { exact: true })).toHaveCount(0)
  })

  await test.step('两个编辑页只保存一次，另一页保留冲突草稿', async () => {
    const twin = await author.context().newPage()
    const updated = `${surface}\n房间内的台灯还亮着。`
    const draft = `${surface}\n我先保留这段草稿。`
    const waitForEdit = page => page.waitForResponse(res => res.request().method() === 'PATCH'
      && /^\/api\/soups\/\d+$/.test(new URL(res.url()).pathname))
    try {
      await twin.goto('/')
      await expect(twin.getByRole('button', { name: '我的主页' })).toBeVisible()
      await openCommunity(twin)
      await twin.getByRole('button', { name: title, exact: true }).click()

      await author.getByRole('button', { name: '编辑题目' }).click()
      await twin.getByRole('button', { name: '编辑题目' }).click()
      await expect(author.getByLabel('汤面')).toHaveValue(surface)
      await expect(author.getByLabel('事实 1', { exact: true })).toHaveValue(lockFact)
      await expect(twin.getByLabel('汤面')).toHaveValue(surface)
      await author.getByLabel('汤面').fill(updated)
      await twin.getByLabel('汤面').fill(draft)

      const [saved] = await Promise.all([
        waitForEdit(author), author.getByRole('button', { name: '保存修改' }).click(),
      ])
      expect(saved.ok()).toBe(true)
      expect(await saved.json()).toMatchObject({ version: 2, truth })
      await expect(author.getByText('修改已保存', { exact: true })).toBeVisible()

      const [conflict] = await Promise.all([
        waitForEdit(twin), twin.getByRole('button', { name: '保存修改' }).click(),
      ])
      expect(conflict.status()).toBe(409)
      expect((await conflict.json()).code).toBe('SOUP_VERSION_CONFLICT')
      await expect(twin.getByLabel('汤面')).toHaveValue(draft)
      const current = await twin.request.get(new URL(saved.url()).pathname)
      expect(await current.json()).toMatchObject({ surface: updated, version: 2 })

      await twin.getByRole('button', { name: '查看最新版本' }).click()
      await expect(twin.getByRole('region', { name: '最新版本' })).toContainText('房间内的台灯还亮着。')
      await twin.getByRole('button', { name: '用最新版本替换草稿' }).click()
      const dialog = twin.getByRole('dialog', { name: '用最新版本替换草稿？' })
      await dialog.getByRole('button', { name: '保留草稿' }).click()
      await expect(twin.getByLabel('汤面')).toHaveValue(draft)
    } finally {
      await twin.close()
    }
  })

  await test.step('创建共探房，玩家用房间码加入，开局后发送提问', async () => {
    await author.getByRole('button', { name: '返回', exact: true }).click()
    await author.getByRole('button', { name: /^多人房间/ }).click()
    await author.getByRole('button', { name: /^创建房间/ }).click()
    await chooseSoup(author, title)
    await author.getByRole('button', { name: /^共探/ }).click()
    await author.getByRole('checkbox', { name: '我来主持' }).check()
    await author.getByRole('checkbox', { name: '在大厅公开' }).uncheck()
    await author.getByRole('button', { name: /^确认创建/ }).click()
    const code = author.getByText('房间码', { exact: true }).locator('..').locator('strong')
    await expect(code).toHaveText(/\S+/)
    await expect(author.getByText('实时连接正常')).toBeVisible()

    await player.goto('/')
    await expect(player.getByRole('button', { name: '我的主页' })).toBeVisible()
    await player.getByRole('button', { name: /^多人房间/ }).click()
    await player.getByRole('textbox', { name: '房间码' }).fill(await code.innerText())
    await player.getByRole('button', { name: /^加入房间/ }).click()
    await expect(player.getByRole('heading', { name: '共探房间' })).toBeVisible()
    await expect(player.getByText('实时连接正常')).toBeVisible()
    await expect(memberStatus(player, names.author, '在线')).toBeVisible()
    await expect(memberStatus(author, names.player, '在线')).toBeVisible()
    await author.getByRole('button', { name: /^开始游戏/ }).click()

    await askInRoom(player, firstQuestion)
    await expect(author.getByRole('region', { name: '对局记录' }).getByText(firstQuestion)).toBeVisible()
    await expect(player.getByText(answer, { exact: true })).toHaveCount(0)
  })

  await test.step('主持人断开 WebSocket 后恢复，记录不重复并可继续提问', async () => {
    // 导航离开会关闭真实连接，同一个页面回到站点时仍保留会话。
    await author.goto('about:blank')
    const paused = player.getByRole('heading', { name: '对局已暂停' })
    await expect(paused).toBeVisible({ timeout: 15_000 })
    await expect(memberStatus(player, names.author, '离线')).toBeVisible()
    await expect(player.getByRole('button', { name: '提问', exact: true })).toHaveCount(0)

    await author.goto('/')
    await expect(author.getByRole('heading', { name: '共探房间' })).toBeVisible()
    await expect(author.getByText('实时连接正常')).toBeVisible()
    await expect(paused).toHaveCount(0)
    await expect(memberStatus(player, names.author, '在线')).toBeVisible()
    const records = player.getByRole('region', { name: '对局记录' })
    await expect(records.getByText(firstQuestion)).toHaveCount(1)
    await askInRoom(player, nextQuestion)
    await expect(author.getByRole('region', { name: '对局记录' }).getByText(nextQuestion)).toBeVisible()
  })

  await test.step('单人提问可澄清，澄清文本保留在输入框且不记入对局', async () => {
    await solo.getByRole('button', { name: /^单人模式/ }).click()
    await chooseSoup(solo, title)
    await solo.getByRole('button', { name: /^开始推理/ }).click()
    const question = solo.getByLabel('输入一个可以回答是、否或无关的问题')
    await question.fill(clarifyQuestion)
    const [clarification] = await Promise.all([
      solo.waitForResponse(res => res.request().method() === 'POST' && /^\/api\/ai\/solo\/\d+\/actions$/.test(new URL(res.url()).pathname)),
      solo.getByRole('button', { name: /^提问/ }).click(),
    ])
    expect(clarification.status()).toBe(422)
    expect(await clarification.json()).toMatchObject({ code: 'AI_CLARIFY' })
    await expect(solo.getByRole('alert')).toHaveText('请把问题拆成一句可以用是或否回答的话')
    await expect(question).toHaveValue(clarifyQuestion)
    await expect(solo.getByText('还没有提问。', { exact: true })).toBeVisible()
    const game = await solo.request.get(new URL(clarification.url()).pathname.replace(/\/actions$/, ''))
    expect(await game.json()).toMatchObject({ status: 'active', events: [] })

    await question.fill(modelQuestion)
    await solo.getByRole('button', { name: /^提问/ }).click()
    await expect(solo.getByText(/^本次判定：是 ·/)).toBeVisible()
    await expect(solo.getByText(modelQuestion, { exact: true })).toBeVisible()
    await expect(solo.getByText(answer, { exact: true })).toHaveCount(0)
  })

  await test.step('独立复核拦截缺少必需事实的通关，完整还原后才揭底', async () => {
    const restore = solo.getByLabel('完整还原')
    await restore.fill(lockFact)
    await solo.getByRole('button', { name: /^提交还原/ }).click()
    await expect(solo.getByText(/^本次判定：不完整 ·/)).toBeVisible()
    await expect(solo.getByText(answer, { exact: true })).toHaveCount(0)

    await restore.fill(modelRestore)
    await solo.getByRole('button', { name: /^提交还原/ }).click()
    await expect(solo.getByRole('heading', { name: '本局结束' })).toBeVisible()
    await expect(solo.getByText(answer, { exact: true })).toBeVisible()
  })

  await test.step('后台审核、操作审计与社区可见性', async () => {
    await solo.goto('/admin')
    await solo.getByLabel('用户名').fill(names.solo)
    await solo.getByLabel('密码').fill(playerPassword)
    await solo.getByRole('button', { name: '登录后台' }).click()
    await expect(solo.getByRole('alert')).toHaveText('无后台登录权限')

    await admin.goto('/admin')
    await admin.getByLabel('用户名').fill('king')
    await admin.getByLabel('密码').fill(adminPassword)
    await admin.getByRole('button', { name: '登录后台' }).click()
    await admin.getByRole('link', { name: /进入题目管理/ }).click()
    const row = admin.getByRole('table', { name: '题目列表' }).getByRole('row').filter({ hasText: title })
    await row.getByRole('button', { name: '隐藏', exact: true }).click()
    const dialog = admin.getByRole('dialog', { name: '隐藏题目' })
    const [moderated] = await Promise.all([
      admin.waitForResponse(res => res.request().method() === 'PATCH' && /^\/api\/admin\/soups\/\d+$/.test(new URL(res.url()).pathname)),
      dialog.getByRole('button', { name: '确认隐藏' }).click(),
    ])
    expect(moderated.ok()).toBe(true)
    await expect(admin.getByRole('status')).toContainText('题目已隐藏')
    await expect(row.getByRole('button', { name: '恢复公开' })).toBeVisible()

    await admin.goto('/admin')
    await admin.getByRole('link', { name: '进入操作审计' }).click()
    const id = new URL(moderated.url()).pathname.split('/').at(-1)
    const audit = admin.getByRole('table', { name: '操作审计记录' }).getByRole('row')
      .filter({ hasText: '隐藏题目' }).filter({ has: admin.getByRole('cell', { name: `题目 #${id}`, exact: true }) })
    await expect(audit.getByText('@king', { exact: true })).toBeVisible()

    await solo.goto('/')
    await expect(solo.getByRole('button', { name: '我的主页' })).toBeVisible()
    expect((await solo.request.get('/api/admin/audit')).status()).toBe(403)
    const soups = await openCommunity(solo)
    expect(soups.map(soup => soup.title)).not.toContain(title)
    await expect(solo.getByText('正在加载题目…', { exact: true })).toHaveCount(0)
    await expect(solo.getByRole('button', { name: title, exact: true })).toHaveCount(0)
  })

  await test.step('后台显示日志占用和数据库取连接耗时', async () => {
    await admin.goto('/admin')
    const logs = admin.getByRole('link', { name: /查看运行日志/ })
    await expect(logs).toBeVisible()
    // 会话校验和账号列表都会取连接，读取日志前先完成这条业务请求。
    const users = await admin.request.get('/api/admin/users')
    expect(users.ok()).toBe(true)
    const traceId = users.headers()['x-trace-id']
    expect(traceId).toMatch(/^[a-f0-9]{32}$/)
    const [logsResponse] = await Promise.all([
      admin.waitForResponse(res => new URL(res.url()).pathname === '/api/admin/telemetry' && res.ok()),
      logs.click(),
    ])
    const { logBytes, recent } = await logsResponse.json()
    expect(logBytes).toBeGreaterThan(0)
    await expect(admin.getByText('日志占用', { exact: true }).locator('..').locator('strong')).toHaveText(/^\d+\.\d+ (KB|MB)$/)
    const record = recent.find(item => item.traceId === traceId)
    expect(record).toBeDefined()
    const acquire = record.spans.filter(span => span.name === 'db.acquire')
    expect(acquire.length).toBeGreaterThanOrEqual(2)
    const total = acquire.reduce((sum, span) => sum + span.durationMs, 0)
    const stages = admin.getByRole('region', { name: '阶段耗时' })
    await expect(stages).toContainText('GET /api/admin/users')
    const acquireStage = stages.getByText(`数据库取连接（${acquire.length} 次累计）`, { exact: true })
    await expect(acquireStage.locator('..')).toContainText(`${total.toFixed(2)} ms`)

    const requests = admin.getByRole('table', { name: '最近请求' })
    const row = requests.getByRole('row').filter({ has: admin.getByRole('cell', { name: 'GET /api/admin/users', exact: true }) }).first()
    await row.getByRole('button', { name: '查看链路' }).click()
    const dialog = admin.getByRole('dialog', { name: '链路详情' })
    await expect(dialog).toContainText(traceId)
    const timeline = dialog.getByRole('region', { name: '阶段时间线' })
    const entries = timeline.getByTitle('db.acquire')
    await expect(entries).toHaveCount(acquire.length)
    await expect(entries.first()).toContainText('数据库取连接')
    await dialog.getByRole('button', { name: '关闭弹窗' }).click()
    await expect(row.getByRole('button', { name: '查看链路' })).toBeFocused()
  })
})
