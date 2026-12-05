// 使用后台生产构建和合成 Trace，区分首个记录到的失败与时间线排序。
import { expect, test } from '@playwright/test'
import { resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const origin = 'http://127.0.0.1:14286'
const traceId = '0123456789abcdef0123456789abcdef'
const firstLabel = '首个记录到的失败阶段'
const noFailure = '本次请求未记录失败阶段。'

async function openTrace(page, status, spans) {
  const trace = {
    traceId, status, spans, time: '2026-01-01T00:00:00Z', method: 'POST', route: '/api/ai/solo/:id/actions',
    durationMs: 11, authMs: 1, dbMs: 2, dbCount: 1,
  }
  await openLogs(page, { errorCount: Number(status >= 400), recent: [trace] })
  const row = page.getByRole('table', { name: '最近请求' }).getByRole('row')
    .filter({ has: page.getByRole('cell', { name: `POST ${trace.route}`, exact: true }) })
  await row.getByRole('button', { name: '查看链路', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '链路详情', exact: true })
  await expect(dialog).toContainText(traceId)
  return { dialog, timeline: dialog.getByRole('region', { name: '阶段时间线', exact: true }) }
}

async function openLogs(page, fixture) {
  const dist = resolve(process.env.ROOM_OFFLINE_WEB_DIST || fileURLToPath(new URL('../web/dist', import.meta.url)))
  const responses = new Map([
    ['/api/me', { id: 3, username: '测试管理员', role: 'super_admin', isAdmin: true }],
    ['/api/admin/ai-metrics', []],
    ['/api/admin/telemetry', {
      logBytes: 8192, maxLogBytes: 20_971_520, recentCount: 1, errorCount: 0,
      connections: 0, routes: [], recent: [], ...fixture,
    }],
  ])
  await page.route(`${origin}/**`, route => {
    const { pathname } = new URL(route.request().url())
    if (responses.has(pathname)) return route.fulfill({ json: responses.get(pathname) })
    const file = resolve(dist, pathname === '/admin' ? 'index.html' : pathname.slice(1))
    if (!file.startsWith(dist + sep)) return route.fulfill({ status: 404 })
    return route.fulfill({ path: file })
  })
  await page.goto(`${origin}/admin`)
  await page.getByRole('link', { name: /查看运行日志/ }).click()
}

function firstFailureStage(dialog) {
  return dialog.getByText(firstLabel, { exact: true }).locator('..').locator('strong')
}

function failureMark(timeline, stage) {
  return timeline.getByTitle(stage, { exact: true }).locator('em')
}

test('子阶段先记录失败，即使父阶段在时间线更早开始', async ({ page }) => {
  const { dialog, timeline } = await openTrace(page, 502, [
    { name: 'auth.session', startMs: 0, durationMs: 1 },
    { name: 'ai.history', startMs: 2, durationMs: 1 },
    { name: 'ai.model', startMs: 3, durationMs: 5, failed: true },
    { name: 'ai.decision', startMs: 1, durationMs: 8, failed: true },
  ])
  await expect(timeline.locator('[title]').nth(1)).toHaveAttribute('title', 'ai.decision')
  await expect(timeline.locator('[title]').nth(3)).toHaveAttribute('title', 'ai.model')
  await expect.soft(firstFailureStage(dialog), '首个记录的失败应显示模型调用').toHaveText('模型调用', { timeout: 1000 })
  await expect.soft(failureMark(timeline, 'ai.model'), '模型时间线行应突出首个失败').toHaveText('首个失败', { timeout: 1000 })
  await expect(failureMark(timeline, 'ai.decision')).toHaveText('失败')
})

test('旧链路缺少阶段起点也能从记录顺序识别数据库取连接失败', async ({ page }) => {
  const { dialog, timeline } = await openTrace(page, 503, [
    { name: 'auth.session', durationMs: 1 },
    { name: 'db.acquire', durationMs: 2, failed: true },
    { name: 'ai.decision', durationMs: 7, failed: true },
  ])
  await expect(dialog.getByText('旧记录没有阶段起点，暂时只能查看各段耗时。', { exact: true })).toBeVisible()
  await expect.soft(firstFailureStage(dialog), '旧记录也应指出第一个失败').toHaveText('数据库取连接', { timeout: 1000 })
  await expect.soft(failureMark(timeline, 'db.acquire')).toHaveText('首个失败', { timeout: 1000 })
  await expect(failureMark(timeline, 'ai.decision')).toHaveText('失败')
})

test('错误响应没有失败标记时明确说明遥测未记录阶段', async ({ page }) => {
  const { dialog } = await openTrace(page, 404, [{ name: 'auth.session', startMs: 0, durationMs: 1 }])
  await expect(dialog.getByText(firstLabel, { exact: true })).toHaveCount(0)
  await expect(dialog.getByText(noFailure, { exact: true })).toBeVisible({ timeout: 1000 })
})

test('成功且无失败记录的链路保持简洁', async ({ page }) => {
  const { dialog, timeline } = await openTrace(page, 200, [{ name: 'db.query', startMs: 2, durationMs: 3, failed: false }])
  await expect(timeline.getByTitle('db.query', { exact: true })).toBeVisible()
  await expect(dialog.getByText(firstLabel, { exact: true })).toHaveCount(0)
  await expect(dialog.getByText(noFailure, { exact: true })).toHaveCount(0)
})

test('浏览器禁用剪贴板时仍可选中链路 ID', async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: () => Promise.reject(new Error('disabled')) } })
  })
  const { dialog } = await openTrace(page, 200, [])
  const copy = dialog.getByRole('button', { name: '复制 ID', exact: true })
  await page.keyboard.press('Tab')
  await expect(copy).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(dialog.getByRole('status')).toHaveText('已选中，请手动复制')
  expect(await page.evaluate(() => window.getSelection().toString())).toBe(traceId)
  await page.keyboard.press('Tab')
  await expect(dialog.getByRole('button', { name: '关闭弹窗' })).toBeFocused()
})

test('阶段分布显示样本数和分位数，可按接口切换', async ({ page }) => {
  const model = { name: 'ai.model', count: 1, errors: 0, avgMs: 87, p50Ms: 87, p95Ms: 87, p99Ms: 87 }
  const query = { name: 'db.query', count: 101, errors: 1, avgMs: 7, p50Ms: 6, p95Ms: 11, p99Ms: 18.34 }
  await openLogs(page, {
    stages: [model, query],
    stageRoutes: [{ method: 'POST', route: '/api/ai/solo/:id/actions', stages: [model] }],
  })
  const table = page.getByRole('table', { name: '阶段分布', exact: true })
  const queryRow = table.getByRole('row').filter({ hasText: '数据库查询' })
  await expect(queryRow.getByText('101', { exact: true })).toBeVisible()
  await expect(queryRow.getByText('18.34 ms', { exact: true })).toBeVisible()
  await page.getByRole('combobox', { name: '接口' }).selectOption('POST /api/ai/solo/:id/actions')
  await expect(queryRow).toHaveCount(0)
  await expect(table.getByText('模型调用', { exact: true })).toBeVisible()
})
