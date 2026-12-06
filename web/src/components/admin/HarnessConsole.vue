<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { request } from '../../api'

const data = ref(null)
const busy = ref(false)
const error = ref('')
const filter = ref('')
const selected = ref(0)
const playtests = ref([])
const playtestError = ref('')
const rows = computed(() => (data.value?.runs || []).filter(run => !filter.value || run.status === filter.value))
const detail = computed(() => rows.value.find(run => run.id === selected.value))
const labels = { running: '运行中', completed: '已完成', failed: '失败', canceled: '已取消' }
const playtestLabels = { ...labels, queued: '排队中', review: '等待作者验收' }
const skills = { compose: '构思新题', review: '审查草稿', hints: '设计提示', reference: '查找参考' }
const date = new Intl.DateTimeFormat('zh-CN', { dateStyle: 'short', timeStyle: 'medium' })
let controller

async function load() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  controller = new AbortController()
  playtestError.value = ''
  try {
    const [runs, jobs] = await Promise.allSettled([
      request('/api/admin/harness/runs', { signal: controller.signal }),
      request('/api/admin/harness/playtests', { signal: controller.signal }),
    ])
    if (jobs.status === 'fulfilled') playtests.value = jobs.value
    else if (jobs.reason.name !== 'AbortError') playtestError.value = jobs.reason.message
    if (runs.status === 'rejected') throw runs.reason
    data.value = runs.value
    if (!detail.value) selected.value = rows.value[0]?.id || 0
  } catch (cause) {
    if (cause.name !== 'AbortError') error.value = cause.message
  } finally {
    busy.value = false
  }
}

function usage(events) {
  return events.reduce((sum, event) => sum + (event.promptTokens || 0) + (event.completionTokens || 0), 0)
}

onMounted(load)
onUnmounted(() => controller?.abort())
</script>

<template>
  <main class="harness-console">
    <header>
      <a class="back-ticket" href="/admin">← 管理后台</a>
      <h1>Agent Harness 控制台</h1>
      <p v-if="data">创作助手{{ data.ready ? '已启用' : '未启用' }} · 向量检索{{ data.semanticSearch ? '已配置' : '未配置' }}</p>
    </header>
    <div class="harness-controls">
      <label>运行状态
        <select v-model="filter" @change="selected = rows[0]?.id || 0">
          <option value="">全部</option>
          <option v-for="(label, status) in labels" :key="status" :value="status">{{ label }}</option>
        </select>
      </label>
      <button type="button" class="action-button" :disabled="busy" @click="load">{{ busy ? '正在读取…' : '刷新' }}</button>
    </div>
    <section class="harness-card harness-playtests" aria-label="试玩任务状态">
      <h2>试玩任务</h2>
      <p v-if="playtestError" role="alert">{{ playtestError }}</p>
      <p v-else-if="!playtests.length">暂无试玩任务。</p>
      <ul v-else class="harness-events">
        <li v-for="item in playtests" :key="item.id">
          <strong>#{{ item.id }} · {{ playtestLabels[item.status] }}</strong>
          <span>{{ item.steps }} 个已保存步骤 · 手动恢复 {{ item.resumes }} 次<span v-if="item.errorCode"> · {{ item.errorCode }}</span></span>
        </li>
      </ul>
    </section>
    <p v-if="error" class="admin-error" role="alert">{{ error }}</p>
    <div class="harness-layout">
      <section class="harness-card" aria-label="最近任务">
        <h2>最近任务</h2>
        <p v-if="data && !rows.length">没有符合条件的记录。</p>
        <ul v-else class="harness-runs">
          <li v-for="run in rows" :key="run.id">
            <button type="button" :aria-pressed="selected === run.id" @click="selected = run.id">
              <strong>#{{ run.id }} {{ skills[run.skill] }}</strong>
              <span>{{ labels[run.status] }} · {{ date.format(new Date(run.createdAt)) }}</span>
            </button>
          </li>
        </ul>
      </section>
      <section v-if="detail" class="harness-card" aria-label="任务轨迹">
        <h2>任务 #{{ detail.id }}</h2>
        <p>{{ labels[detail.status] }} · {{ usage(detail.events) }} Token<span v-if="detail.errorCode"> · {{ detail.errorCode }}</span></p>
        <p v-if="detail.traceId">请求 ID <code>{{ detail.traceId }}</code></p>
        <p v-if="!detail.events.length">暂无执行步骤。</p>
        <ol v-else class="harness-events">
          <li v-for="(event, index) in detail.events" :key="index">
            <strong>{{ event.kind === 'model' ? '模型' : '工具' }} · {{ event.name || '未知' }}</strong>
            <span>{{ event.status === 'ok' ? '成功' : '失败' }} · {{ event.ms }} ms<span v-if="event.kind === 'model'"> · {{ usage([event]) }} Token</span></span>
          </li>
        </ol>
      </section>
    </div>
  </main>
</template>

<style scoped>
.harness-console { max-width: 1140px; margin: 0 auto; padding: 32px 24px 64px; position: relative; color: #fff6e6; }
.harness-console h1 { margin: 26px 0 8px; font-size: clamp(28px, 5vw, 52px); }
.harness-controls { display: flex; gap: 14px; align-items: center; margin: 18px 0; }
.harness-controls select { margin-left: 8px; }
.harness-layout { display: grid; grid-template-columns: minmax(225px, 1fr) minmax(0, 2fr); gap: 16px; align-items: start; }
.harness-card { min-width: 0; background: #fff4e0; color: #302332; border: 1px solid #bc9878; border-radius: 12px; padding: 20px; overflow-wrap: anywhere; }
.harness-card h2 { margin: 0 0 14px; }
.harness-runs { list-style: none; padding: 0; margin: 0; }
.harness-runs button { text-align: left; display: grid; gap: 4px; width: 100%; padding: 10px; border-radius: 6px; color: inherit; background: transparent; border: 1px solid transparent; }
.harness-runs button[aria-pressed=true] { background: #f0ddbf; border-color: #9b7356; }
.harness-events li { padding: 10px 0; border-bottom: 1px solid #ddc8b0; }
.harness-events span { display: block; }
.harness-playtests { margin-top: 16px; }
@media (max-width: 700px) { .harness-layout { grid-template-columns: 1fr; } }
</style>
