<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import AgentHeader from '../creator/AgentHeader.vue'
import Icon from '../creator/AgentIcon.vue'
import LearningLab from './LearningLab.vue'
import HarnessMetrics from './HarnessMetrics.vue'
import HarnessPerformance from './HarnessPerformance.vue'
import HarnessTrace from './HarnessTrace.vue'
import { count, duration, statusClass, usage } from './harnessView'
import { request } from '../../api'

const data = ref(null)
const busy = ref(false)
const error = ref('')
const filter = ref('')
const selected = ref(0)
const learning = ref(false)
const analyzing = ref(false)
const skill = ref('')
const last = ref(0)
const page = ref(0)
const allJobs = ref(false)
const visibleJobs = computed(() => allJobs.value ? playtests.value : playtests.value.slice(0, 4))
const summary = computed(() => {
  if (!data.value) return []
  const runs = data.value.runs || []
  const size = status => runs.filter(item => item.status === status).length
  return [['最近任务',runs.length,'条','layers'], ['已完成',size('completed'),'条','done'],
    ['运行中',size('running'),'条','clock'], ['失败',size('failed'),'条','warn']]
})

function select(id) {
  selected.value = id
  if (id) last.value = id
  window.scrollTo({ top: 0, behavior: 'instant' })
}
const playtests = ref([])
const playtestError = ref('')
const rows = computed(() => (data.value?.runs || []).filter(run => !filter.value || run.status === filter.value))
const detail = computed(() => data.value?.runs?.find(run => run.id === selected.value))
const title = computed(() => detail.value ? '任务详情' : analyzing.value ? '性能分析' : 'Harness 控制台')
const back = computed(() => detail.value && analyzing.value ? '性能分析' : 'Harness 控制台')
function goBack() {
  if (detail.value) select(0)
  else analyzing.value = false
}
const labels = { running: '运行中', completed: '已完成', failed: '失败', canceled: '已取消' }
const playtestLabels = { ...labels, queued: '排队中', review: '待验收', failed:'需要重试' }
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
    if (jobs.status === 'fulfilled') playtests.value = jobs.value || []
    else if (jobs.reason.name !== 'AbortError') playtestError.value = jobs.reason.message
    if (runs.status === 'rejected') throw runs.reason
    data.value = runs.value
    if (!detail.value) selected.value = 0
    if (page.value * 8 >= rows.value.length) page.value = 0
  } catch (cause) {
    if (cause.name !== 'AbortError') error.value = cause.message
  } finally {
    busy.value = false
  }
}

onMounted(load)
onUnmounted(() => controller?.abort())
</script>

<template>
  <LearningLab v-if="learning" @back="learning = false" />
  <main v-else class="agent-ui" :class="detail ? 'trace' : 'dashboard'">
    <div class="agent-view">
      <AgentHeader :title="title" :href="detail || analyzing ? undefined : '/admin'"
        :back="detail || analyzing ? back : '管理后台'" @back="goBack">
        <div v-if="data && !detail && !analyzing" class="lights">
          <u :class="{off:!data.ready}"></u>创作助手{{ data.ready ? '已启用' : '未启用' }}
          <u :class="{off:!data.semanticSearch}"></u>向量检索{{ data.semanticSearch ? '已配置' : '未配置' }}
        </div>
        <button v-if="!analyzing && !detail && data" type="button" class="outline" @click="learning = true"><Icon name="layers" :size="16" />学习实验室</button>
        <label v-if="analyzing && !detail" class="outline skill-filter">
          {{ skills[skill] || '全部技能' }}<Icon name="down" :size="16" />
          <select v-model="skill" aria-label="筛选技能">
            <option value="">全部技能</option>
            <option v-for="(label,id) in skills" :key="id" :value="id">{{ label }}</option>
          </select>
        </label>
        <button v-else-if="!detail && data" type="button" class="outline analyze" @click="analyzing=true"><Icon name="bars" :size="16" />性能分析</button>
        <button type="button" class="outline" :disabled="busy" @click="load"><Icon name="retry" :size="16" />{{ busy ? '刷新中…' : '刷新' }}</button>
      </AgentHeader>
      <p v-if="error" class="feedback" role="alert">{{ error }}</p>
      <HarnessTrace v-if="detail" :run="detail" :skill="skills[detail.skill] || detail.skill" :status="labels[detail.status]" />
      <HarnessPerformance v-else-if="analyzing" :runs="data.runs || []" :skill="skill" :skills="skills" @select="select" />
      <template v-else>
        <HarnessMetrics v-if="data" :items="summary" />
        <div class="grid admin">
          <section class="paper runs">
            <div class="row">
              <div class="sub"><Icon name="note" :size="21" /><h3>创作任务</h3></div>
              <label class="select secondary">
                <select v-model="filter" aria-label="运行状态" @change="page = 0">
                  <option value="">全部状态</option>
                  <option v-for="(label,status) in labels" :key="status" :value="status">{{ label }}</option>
                </select>
                <Icon name="down" :size="15" />
              </label>
            </div>
            <div class="rows">
              <div class="r labels"><span>编号</span><span>技能</span><span>状态</span><span>开始时间</span><span>用时</span><span>Token</span></div>
              <button v-for="run in rows.slice(page*8,page*8+8)" :key="run.id" type="button" class="r" :class="{chosen:run.id===last}"
                :aria-label="'#' + run.id + ' ' + skills[run.skill] + ' ' + labels[run.status]" @click="select(run.id)">
                <span>#{{ run.id }}</span><b>{{ skills[run.skill] || run.skill }}</b>
                <span><span class="tag" :class="statusClass(run.status)"><u></u>{{ labels[run.status] }}</span></span>
                <span :title="date.format(new Date(run.createdAt))">{{ new Date(run.createdAt).toLocaleTimeString('zh-CN',{hour12:false}) }}</span>
                <span>{{ duration(run) === null ? '—' : duration(run) + ' s' }}</span>
                <span>{{ run.events?.length ? count(usage(run.events)) : '—' }}</span><Icon name="next" :size="17" />
              </button>
              <p v-if="!rows.length" class="empty">{{ busy ? '正在读取创作任务…' : '暂无符合条件的任务。' }}</p>
            </div>
            <nav v-if="rows.length>8" class="row pager" aria-label="创作任务分页">
              <button type="button" :disabled="!page" class="text" @click="page--">上一页</button>
              <small>{{ page+1 }} / {{ Math.ceil(rows.length/8) }}</small>
              <button type="button" :disabled="(page+1)*8 >= rows.length" class="text" @click="page++">下一页</button>
            </nav>
            <footer><small class="note"><Icon name="shield" :size="16" />仅显示执行元数据，隐藏草稿、提示词和工具内容。</small></footer>
          </section>
          <aside class="paper jobs">
            <div class="row">
              <div class="sub"><Icon name="play" :size="21" /><h3>试玩任务</h3></div>
              <small>最近 {{ visibleJobs.length }} 条</small>
            </div>
            <p v-if="playtestError" role="alert">{{ playtestError }}</p>
            <p v-else-if="!playtests.length" class="empty">{{ busy ? '正在读取…' : '暂无试玩任务。' }}</p>
            <div v-for="job in visibleJobs" :key="job.id" class="job">
              <div class="row"><b>#{{ job.id }}</b><span class="tag" :class="statusClass(job.status)"><u></u>{{ playtestLabels[job.status] }}</span></div>
              <div class="progress"><s v-for="n in 6" :key="n" :class="{filled:n<=job.steps}"></s></div>
              <div class="row"><small>已保存 {{ job.steps }} / 6 步</small><small>恢复 {{ job.resumes }} 次</small></div>
              <small v-if="job.errorCode" class="job-failure">{{ job.errorCode }}</small>
            </div>
            <button v-if="playtests.length>4" type="button" class="text more-jobs" @click="allJobs=!allJobs">{{ allJobs ? '收起' : '查看全部试玩任务' }}</button>
            <div class="spacer"></div>
            <small class="note"><Icon name="user" :size="16" />恢复和验收由作者操作。</small>
          </aside>
        </div>
      </template>
    </div>
  </main>
</template>

<style scoped>
.skill-filter { display:flex; align-items:center; gap:9px; position:relative }
.skill-filter select { position:absolute; inset:0; opacity:0 }
.skill-filter:focus-within { outline:3px solid #79c9ce; outline-offset:4px }
@media (max-width:1200px) {
  .agent-ui .lights { display:none }
}
@media (max-width:520px) {
  .agent-ui.dashboard :deep(header) { height:auto; padding:18px 0; flex-wrap:wrap; row-gap:18px }
  .agent-ui.dashboard :deep(.actions) { flex-basis:100%; justify-content:flex-end }
}
</style>
