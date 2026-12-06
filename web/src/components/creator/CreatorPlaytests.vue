<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { request } from '../../api'
import ConfirmDialog from '../shared/ConfirmDialog.vue'

const props = defineProps({ draft: { type: Object, required: true } })
const jobs = ref([])
const job = ref(null)
const ready = ref(false)
const error = ref('')
const busy = ref(false)
const cancelOpen = ref(false)
const labels = { queued: '排队中', running: '试玩中', failed: '需要重试', review: '等待作者验收', completed: '已验收', canceled: '已取消' }
const stages = { blind_plan: '生成盲试玩问题', question: '模拟主持答复', restore: '校验还原', review: '生成草稿质检报告' }
const failure = { invalid_output: '模型返回格式不符合要求', output_limit: '模型达到输出上限', timeout: '本步骤执行超时', upstream_unavailable: '模型暂不可用', interrupted: '执行器中断' }
const checkpoint = computed(() => job.value?.checkpoint || {})
const reportHasGaps = computed(() => checkpoint.value.events?.some(event => event.errorCode))
const validDraft = computed(() => props.draft.title?.trim().length >= 2 && props.draft.surface?.trim().length >= 5 && props.draft.answer?.trim().length >= 5)
let selection = 0
let timer
let unmounted = false
let pendingCreate

function schedule() {
  clearTimeout(timer)
  if (!unmounted && ['queued', 'running'].includes(job.value?.status)) {
    timer = setTimeout(() => read(job.value.id, selection), 1500)
  }
}

async function list() {
  const data = await request('/api/creator/playtests')
  if (unmounted) return
  ready.value = data.ready
  jobs.value = data.jobs
}

function show(data) {
  job.value = data
  const previous = jobs.value.filter(item => item.id !== data.id)
  jobs.value = [data, ...previous].sort((a, b) => b.id - a.id)
  schedule()
}

async function read(id, generation = ++selection) {
  clearTimeout(timer)
  error.value = ''
  try {
    const data = await request(`/api/creator/playtests/${id}`)
    if (!unmounted && generation === selection) show(data)
  } catch (cause) {
    if (!unmounted && generation === selection) error.value = cause.message
  }
}

async function start() {
  if (busy.value || !validDraft.value) return
  const body = JSON.stringify(props.draft)
  if (pendingCreate?.body !== body) pendingCreate = { body, key: crypto.randomUUID() }
  const generation = ++selection
  busy.value = true
  error.value = ''
  try {
    const data = await request('/api/creator/playtests', {
      method: 'POST', headers: { 'Content-Type': 'application/json', 'Idempotency-Key': pendingCreate.key },
      body: pendingCreate.body,
    })
    pendingCreate = null
    if (!unmounted && generation === selection) show(data)
  } catch (cause) {
    if (!unmounted && generation === selection) error.value = cause.message
  } finally { busy.value = false }
}

async function action(name) {
  if (!job.value || busy.value) return
  const { id } = job.value
  const generation = ++selection
  clearTimeout(timer)
  busy.value = true
  error.value = ''
  try {
    const data = await request(`/api/creator/playtests/${id}/${name}`, { method: 'POST' })
    if (!unmounted && generation === selection) show(data)
  } catch (cause) {
    if (!unmounted && generation === selection) {
      error.value = cause.message
      schedule()
    }
  } finally { busy.value = false }
}

onMounted(async () => {
  try {
    await list()
    if (!unmounted && jobs.value.length) await read(jobs.value[0].id)
  } catch (cause) {
    if (!unmounted) error.value = cause.message
  }
})
onUnmounted(() => { unmounted = true; clearTimeout(timer) })
</script>

<template>
  <section class="playtest" aria-labelledby="playtest-title">
    <h3 id="playtest-title">AI 试玩</h3>
    <p>模拟玩家只看汤面，生成三个问题和一个猜测。随后由主持判定，并附上草稿质检。退出页面后可回来查看。</p>
    <div class="actions">
      <button type="button" class="game-stamp game-stamp--small" :disabled="!ready || busy || !validDraft" @click="start">用当前草稿开始试玩</button>
      <span v-if="!validDraft">先写好标题、汤面与汤底。</span>
    </div>
    <p v-if="error" class="game-feed-error" role="alert">{{ error }}</p>
    <div v-if="jobs.length" class="playtest-layout">
      <nav aria-label="试玩记录" class="history">
        <button v-for="item in jobs" :key="item.id" type="button" :aria-pressed="job?.id === item.id" :disabled="busy" @click="read(item.id)">
          <strong>{{ item.title }}</strong>
          <small>#{{ item.id }} · {{ labels[item.status] }}</small>
        </button>
      </nav>
      <article v-if="job" class="playtest-report" aria-label="试玩报告">
        <h4>{{ job.title }} <small>#{{ job.id }}</small></h4>
        <p role="status">{{ labels[job.status] }} · 已保存 {{ checkpoint.events?.length || 0 }}/6 个步骤</p>
        <p v-if="job.errorCode">{{ failure[job.errorCode] || '执行遇到问题' }}</p>
        <p v-if="reportHasGaps">部分结果需要人工检查，原因已标在相应步骤。</p>
        <ol v-if="checkpoint.events?.length" class="activity">
          <li v-for="(event, i) in checkpoint.events" :key="i">{{ stages[event.stage] }} <small>{{ event.elapsedMs }} ms<span v-if="event.tokens"> · {{ event.tokens }} Token</span><span v-if="event.errorCode"> · {{ failure[event.errorCode] }}</span></small></li>
        </ol>
        <section v-if="checkpoint.answers?.length">
          <h5>盲试玩问答</h5>
          <ul><li v-for="item in checkpoint.answers" :key="item.question">{{ item.question }} <b>{{ item.result }}</b></li></ul>
        </section>
        <section v-if="checkpoint.restore">
          <h5>基于汤面的猜测 · {{ checkpoint.restore }}</h5>
          <p>{{ checkpoint.plan.guess }}</p>
        </section>
        <section v-if="checkpoint.review || checkpoint.reviewError">
          <h5>草稿质检</h5>
          <p v-if="checkpoint.reviewError">本次未取得可用的质检报告。</p>
          <p v-else-if="!checkpoint.review.issues.length">质检没有报告问题。</p>
          <ul v-else><li v-for="(issue, i) in checkpoint.review.issues" :key="i">{{ issue.detail }} 建议：{{ issue.suggestion }}</li></ul>
        </section>
        <div class="actions">
          <button v-if="['queued', 'running'].includes(job.status)" type="button" class="game-text-link" @click="read(job.id)">刷新进度</button>
          <button v-if="job.status === 'failed' && job.resumes < 2" type="button" class="game-stamp game-stamp--small" :disabled="busy" @click="action('resume')">继续未完成步骤</button>
          <button v-if="job.status === 'review'" type="button" class="game-stamp game-stamp--small" :disabled="busy" @click="action('accept')">确认已查看</button>
          <button v-if="['queued', 'running', 'failed', 'review'].includes(job.status)" type="button" class="game-text-link" :disabled="busy" @click="cancelOpen = true">取消试玩</button>
        </div>
      </article>
    </div>
    <ConfirmDialog v-model:open="cancelOpen" title="取消这次试玩？" message="任务会停止，已生成的报告内容将从此任务移除。草稿编辑器中的内容仍可使用。" confirm-text="取消试玩" @confirm="action('cancel')" />
  </section>
</template>

<style scoped>
.playtest { display: grid; gap: 10px; }
.playtest h3, .playtest h4, .playtest p { margin: 0; }
.playtest-layout { display: grid; grid-template-columns: minmax(145px, 1fr) minmax(0, 3fr); gap: 14px; }
.history { display: grid; gap: 4px; align-content: start; max-height: 430px; overflow: auto; }
.history button { display: grid; gap: 4px; padding: 9px; text-align: left; background: #fff7ec; color: #30232a; border: 1px solid #ccb69a; border-radius: 5px; }
.history button[aria-pressed=true] { background: #ecddc9; border-color: #8f6c55; }
.history strong { overflow-wrap: anywhere; }
.playtest-report { background: #fff7ec; border: 1px solid #ccb69a; padding: 14px; display: grid; gap: 10px; overflow-wrap: anywhere; }
.playtest-report h5 { margin: 4px 0; font-size: 1em; }
.playtest-report ol, .playtest-report ul { padding-inline-start: 22px; margin: 0; }
.activity small { margin-left: 8px; }
.actions { display: flex; flex-wrap: wrap; gap: 12px; align-items: center; }
@media (max-width: 650px) { .playtest-layout { grid-template-columns: 1fr; } }
</style>
