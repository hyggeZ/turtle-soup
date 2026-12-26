<script setup>
import { computed, ref } from 'vue'
import Icon from '../creator/AgentIcon.vue'
import HarnessMetrics from './HarnessMetrics.vue'
import { count, duration, statusClass, timeline, usage } from './harnessView'

const props = defineProps({ run:Object, skill:String, status:String })
const copyState = ref('请求 ID')
const trace = computed(() => timeline(props.run.events || []))
const metrics = computed(() => [
  ['总用时',duration(props.run) ?? '—','秒','clock'],
  ['模型调用',trace.value.models,'次','model'],
  ['工具调用',trace.value.rows.length-trace.value.models,'次','tool'],
  ['模型用量',count(trace.value.input+trace.value.output),'Token','layers'],
])
async function copyID() {
  try {
    await navigator.clipboard.writeText(props.run.traceId)
    copyState.value = '已复制'
  } catch {
    copyState.value = '请手动复制'
  }
}
</script>

<template>
  <section class="paper details">
    <div class="row">
      <div>
        <div class="over">CREATOR RUN　/　#{{ run.id }}</div>
        <div class="headline"><h2>{{ skill }}</h2><span class="tag" :class="statusClass(run.status)"><u></u>{{ status }}</span></div>
      </div>
      <button v-if="run.traceId" type="button" class="req" title="复制请求 ID" @click="copyID">
        <small aria-live="polite">{{ copyState }}</small><code>{{ run.traceId }}</code><Icon name="copy" :size="15" />
      </button>
    </div>
    <p v-if="run.errorCode" class="report-error">错误代码　{{ run.errorCode }}</p>
    <HarnessMetrics :items="metrics" />
    <div class="row">
      <div class="sub"><Icon name="bars" :size="21" /><h3>执行时间线</h3></div>
      <div class="legend"><u></u>模型 <u></u>工具</div>
    </div>
    <div v-if="trace.rows.length" class="waterfall">
      <div class="ev labels">
        <span>执行步骤</span><div class="scale"><span v-for="n in 6" :key="n">{{ (n-1)*trace.step/1000 }} s</span></div><span>用时</span><span>Token</span>
      </div>
      <div v-for="(e,n) in trace.rows" :key="n" class="ev" :class="[e.kind,{failed:e.status!=='ok'}]">
        <div>
          <em>{{ String(n+1).padStart(2,'0') }}</em><Icon :name="e.kind" :size="17" />
          <code><span class="hidden-label">{{ e.kind==='model' ? '模型' : '工具' }} · </span>{{ e.name || '未知' }}<strong v-if="e.status!=='ok'"> · 失败</strong></code>
        </div>
        <div class="track" :title="'起点 ' + e.start + ' ms'">
          <span class="hidden-label">起点 {{ e.start }} ms</span>
          <span :style="{left:'min(calc(100% - 3px), '+e.start*20/trace.step+'%)',width:e.ms*20/trace.step+'%'}"></span>
        </div>
        <span>{{ count(e.ms) }} ms</span><span>{{ e.kind==='model' ? count(usage([e])) : '—' }}</span>
      </div>
    </div>
    <p v-else class="empty">暂无执行步骤。</p>
    <footer>
      <small class="note"><Icon name="shield" :size="16" />
        {{ trace.measured ? '实测起点相对 Harness 启动，空隙为调用外耗时。' : trace.rows.length ? '历史记录缺少起点，按调用顺序累计估算。' : '' }}
        仅统计已记录的模型用量。
      </small>
      <div>输入 <b>{{ count(trace.input) }}</b>　 输出 <b>{{ count(trace.output) }}</b></div>
    </footer>
  </section>
</template>
