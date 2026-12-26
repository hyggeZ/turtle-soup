<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { request } from '../../api'
import AgentHeader from './AgentHeader.vue'
import Icon from './AgentIcon.vue'
import ConfirmDialog from '../shared/ConfirmDialog.vue'

defineEmits(['back'])
const props = defineProps({ draft: { type: Object, required: true } })
const jobs = ref([])
const job = ref(null)
const ready = ref(false)
const error = ref('')
const busy = ref(false)
const cancelOpen = ref(false)
const labels = { queued: '排队中', running: '试玩中', failed: '需要重试', review: '等待作者验收', completed: '已验收', canceled: '已取消' }
const stages = ['生成盲测计划', '主持答复 · 问题一', '主持答复 · 问题二', '主持答复 · 问题三', '校验还原', '生成质检报告']
const steps = computed(() => checkpoint.value.events || [])
const failed = computed(() => job.value?.status === 'failed')
const active = computed(() => ['queued','running'].includes(job.value?.status))
const loading = ref(true)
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
  jobs.value = data.jobs || []
}

function show(data) {
  job.value = data
  const previous = jobs.value.filter(item => item.id !== data.id)
  jobs.value = [data, ...previous].sort((a, b) => b.id - a.id)
  schedule()
}

async function read(id, generation = ++selection) {
  clearTimeout(timer)
  const switching = job.value && job.value.id !== id
  if (switching) busy.value = true
  error.value = ''
  try {
    const data = await request(`/api/creator/playtests/${id}`)
    if (!unmounted && generation === selection) show(data)
  } catch (cause) {
    if (!unmounted && generation === selection) {
      error.value = cause.message
      if (switching) schedule()
    }
  } finally {
    if (switching && generation === selection) busy.value = false
  }
}

async function start() {
  if (busy.value || !ready.value || !validDraft.value) return
  clearTimeout(timer)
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
    if (!unmounted && generation === selection) { error.value = cause.message; schedule() }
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
  } finally { loading.value = false }
})
onUnmounted(() => { unmounted = true; clearTimeout(timer) })
</script>

<template>
  <AgentHeader title="AI 试玩" back="创作工作台" @back="$emit('back')">
    <label v-if="jobs.length" class="outline history-select">
      <Icon name="history" /><span>试玩记录</span><Icon name="down" :size="14" />
      <select aria-label="试玩记录" :value="job?.id" :disabled="busy" @change="read(Number($event.target.value))">
        <option v-for="item in jobs" :key="item.id" :value="item.id">#{{ item.id }} · {{ item.title }} · {{ labels[item.status] }}</option>
      </select>
    </label>
    <button v-if="job" type="button" class="primary" :disabled="!ready || busy || !validDraft" @click="start" title="用当前草稿开始试玩">
      <Icon name="play" :size="16" />{{ busy ? '处理中…' : '新建试玩' }}
    </button>
  </AgentHeader>
  <p v-if="error" class="feedback" role="alert">{{ error }}
    <button v-if="job" type="button" @click="read(job.id)">刷新进度</button>
    <button v-else type="button" @click="$emit('back')">返回工作台</button>
  </p>
  <p v-if="loading" class="feedback">正在读取试玩记录…</p>
  <section v-else-if="!job" class="paper padded start-play">
    <div class="byline"><Icon name="play" />AI 试玩</div>
    <h2>{{ draft.title || '准备一次盲测' }}</h2>
    <p>模拟玩家只看标题与汤面，一次生成三个问题和一个猜测。主持逐一判定，最后生成质检报告。<br />离开页面后，可回到这里查看已保存的步骤。</p>
    <p v-if="!ready" class="report-error">试玩服务暂不可用。</p>
    <p v-else-if="!validDraft" class="report-error">先写好标题、汤面与汤底。</p>
    <button type="button" class="primary" :disabled="!ready || busy || !validDraft" @click="start"><Icon name="play" :size="16" />{{ busy ? '正在创建…' : '用当前草稿开始试玩' }}</button>
  </section>
  <article v-else class="grid test" aria-label="试玩报告">
    <section class="paper record">
      <div class="cover">
        <div class="case">PLAYTEST　/　#{{ job.id }}</div>
        <h2>{{ job.title }}</h2>
        <span class="tag" :class="{red:failed, gold:job.status==='review', blue:active, muted:job.status==='canceled'}">{{ labels[job.status] }}</span>
      </div>
      <div class="padded">
        <div class="sub"><Icon name="bubble" :size="21" /><h3>盲试玩问答</h3></div>
        <p class="intro">模拟玩家只看标题和汤面，一次提出三个问题和一个猜测。</p>
        <p v-if="job.status==='canceled'" class="empty">已取消试玩，本次报告已移除。</p>
        <p v-else-if="!checkpoint.plan" class="empty">尚未生成盲测计划。</p>
        <div v-for="(q,n) in checkpoint.plan?.questions" :key="n" class="question">
          <em>0{{ n+1 }}</em><span class="wrap">{{ q }}</span>
          <span class="tag" :class="checkpoint.answers?.[n]?.result === '否' ? 'red' : checkpoint.answers?.[n]?.result === '是' ? '' : 'muted'">{{ checkpoint.answers?.[n]?.result || '待判定' }}</span>
        </div>
        <div v-if="checkpoint.plan?.guess" class="guess">
          <div class="sub"><Icon name="user" :size="21" /><h3>玩家的初始猜测</h3>
            <span class="tag" :class="!checkpoint.restore ? 'muted' : checkpoint.restore === '正确' ? '' : 'gold'">{{ checkpoint.restore ? '还原' + checkpoint.restore : '待校验' }}</span>
          </div>
          <p>{{ checkpoint.plan.guess }}</p>
        </div>
        <div class="spacer"></div>
        <small class="note"><Icon name="eye" :size="16" />提问和猜测均在主持答复前生成。</small>
      </div>
    </section>
    <aside class="paper check">
      <div class="row">
        <div class="sub"><Icon name="layers" :size="21" /><h3>执行进度</h3></div>
        <small role="status"><span class="hidden-label">{{ labels[job.status] }}</span>已保存 <b>{{ steps.length }} / 6</b> 步</small>
      </div>
      <div class="progress"><s v-for="n in 6" :key="n" :class="{filled:n<=steps.length}"></s></div>
      <ol v-if="job.status !== 'canceled'" class="timeline">
        <li v-for="(title,n) in stages" :key="n" :class="{ready:steps[n] && !steps[n].errorCode, err:steps[n]?.errorCode || (failed && steps.length===n)}">
          <u><Icon v-if="steps[n] && !steps[n].errorCode" name="check" :size="14" /><template v-else>{{ steps[n]?.errorCode || (failed && steps.length===n) ? '!' : n+1 }}</template></u>
          {{ title }}
          <span v-if="steps[n]" :title="(steps[n].tokens || 0) + ' Token'">{{ steps[n].errorCode ? '需检查' : (steps[n].elapsedMs/1000).toFixed(2) + ' s' }}</span>
          <span v-else>{{ steps.length===n ? failed ? job.errorCode==='timeout' ? '超时' : '失败' : labels[job.status] : '等待中' }}</span>
        </li>
      </ol>
      <div v-if="failed" class="notice">
        <div class="sub"><Icon name="warn" :size="21" /><h3>{{ stages[steps.length] }}{{ job.errorCode==='timeout' ? '时超时' : '未完成' }}</h3></div>
        <p v-if="job.errorCode !== 'timeout'">{{ failure[job.errorCode] || '执行遇到问题' }}</p>
        <p v-if="job.resumes < 2">已保存 {{ steps.length }} 个步骤。继续时从第 {{ steps.length+1 }} 步重试，无需重新开始。</p>
        <p v-else>本次恢复次数已用完，可以使用当前草稿新建试玩。</p>
        <small>手动恢复次数剩余 {{ Math.max(0,2-job.resumes) }} 次</small>
      </div>
      <div v-if="reportHasGaps" class="report-error">
        <p v-for="(step,n) in steps" :key="n"><template v-if="step.errorCode">{{ stages[n] }} · {{ failure[step.errorCode] || '请人工检查' }}</template></p>
      </div>
      <div v-if="checkpoint.review || checkpoint.reviewError" class="idea">
        <div class="sub"><Icon name="flag" :size="21" /><h3>{{ checkpoint.reviewError ? '未取得可用的质检报告' : checkpoint.review.issues.length ? '质检发现 ' + checkpoint.review.issues.length + ' 处问题' : '质检未报告问题' }}</h3></div>
        <template v-for="(item,n) in checkpoint.review?.issues" :key="n">
          <p>{{ item.detail }}</p><b>建议</b><p>{{ item.suggestion }}</p>
        </template>
      </div>
      <div class="spacer"></div>
      <footer>
        <button v-if="active || failed" type="button" class="secondary" :disabled="busy" @click="cancelOpen=true">取消试玩</button>
        <button v-else type="button" class="secondary" @click="$emit('back')">返回修改</button>
        <button v-if="active" type="button" class="primary" :disabled="busy" @click="read(job.id)"><Icon name="retry" />刷新进度</button>
        <button v-if="failed && job.resumes < 2" type="button" class="primary" :disabled="busy || !ready" @click="action('resume')"><Icon name="retry" />继续未完成步骤</button>
        <button v-if="job.status==='review'" type="button" class="primary" :disabled="busy" @click="action('accept')"><Icon name="check" />确认已查看</button>
      </footer>
    </aside>
  </article>
  <ConfirmDialog v-model:open="cancelOpen" title="取消这次试玩？" message="任务会停止，已生成的报告内容将从此任务移除。草稿编辑器中的内容仍可使用。" confirm-text="取消试玩" danger @confirm="action('cancel')" />
</template>
