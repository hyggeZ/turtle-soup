<script setup>
import { computed } from 'vue'
import Icon from '../creator/AgentIcon.vue'
import HarnessMetrics from './HarnessMetrics.vue'
import { performanceReport } from './harnessPerformance.js'

const props = defineProps({ runs: Array, skill: String, skills: Object })
defineEmits(['select'])
const report = computed(() => performanceReport(props.runs, props.skill))
const seconds = ms => ms === null ? '—' : (ms / 1000).toFixed(2)
const time = ms => ms < 1000 ? ms + ' ms' : seconds(ms) + ' s'
const metrics = computed(() => [
  ['成功样本', report.value.size, '条', 'layers'],
  ['P50 耗时', seconds(report.value.p50), '秒', 'clock'],
  ['P95 耗时', seconds(report.value.p95), '秒', 'clock'],
  ['失败任务', report.value.failed, '条', 'warn'],
])
</script>

<template>
  <HarnessMetrics :items="metrics" />
  <div class="grid performance">
    <section class="paper">
      <div class="row">
        <div class="sub"><Icon name="bars" :size="22" /><h3>调用耗时</h3></div>
        <small>按 P95 排序</small>
      </div>
      <table v-if="report.calls.length" aria-label="模型与工具调用耗时">
        <thead><tr><th>模型 / 工具</th><th>次数</th><th>失败</th><th>P95</th></tr></thead>
        <tbody>
          <tr v-for="call in report.calls" :key="call.key">
            <th scope="row">
              <div class="call" :class="{ tool: call.kind === 'tool' }">
                <strong><span class="hidden-label">{{ call.kind === 'tool' ? '工具' : '模型' }} · </span>{{ call.name }}</strong>
                <div aria-hidden="true"><i :style="{ width: call.p95 * 100 / (report.calls[0].p95 || 1) + '%' }"></i></div>
              </div>
            </th>
            <td>{{ call.count }}</td><td :class="{ fault: call.failed }">{{ call.failed }}</td><td>{{ time(call.p95) }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">没有可统计的调用。</p>
      <small v-if="report.calls.length" class="note">统计成功任务内的全部调用，含失败后重试的步骤。调用少于 20 次时，P95 为最大值。</small>
    </section>
    <section class="paper">
      <div class="sub"><Icon name="play" :size="22" /><h3>最慢任务</h3></div>
      <button v-for="run in report.slow" :key="run.id" type="button" class="slow" @click="$emit('select', run.id)">
        <span>#{{ run.id }}</span><b>{{ skills[run.skill] || run.skill }}</b>
        <span>{{ time(run.ms) }}</span><Icon name="next" :size="17" />
        <small v-if="run.longest">最长调用　{{ run.longest.name || '未知' }} · {{ time(run.longest.ms) }}</small>
        <small v-else>没有调用记录</small>
      </button>
      <p v-if="!report.size" class="empty">暂无可计时的成功任务。</p>
    </section>
  </div>
  <small class="sample-note" role="status"><Icon name="shield" :size="17" />
    最近 30 天最新 {{ runs.length }} 条任务中，仅统计有完整起止时间的成功任务耗时。
    {{ report.size && report.size < 20 ? '成功样本不足 20 条，P95 为最大值。' : '' }}
  </small>
</template>

<style scoped>
.grid.performance { grid-template-columns:minmax(0,1.7fr) minmax(350px,1fr); gap:22px; min-height:570px }
.performance .paper { padding:30px }
.performance .paper > :first-child { min-height:42px; margin-bottom:16px }
.performance .note { margin-top:auto; padding-top:20px }
.performance table { border-collapse:collapse; font-size:15px; text-align:right }
.performance th, .performance td { padding:10px; white-space:nowrap }
.performance thead { color:#594732; background:#ecddc4 }
.performance thead th { font-weight:500 }
.performance th:first-child { text-align:left; width:100% }
.performance tbody tr { height:88px; border-bottom:1px solid var(--rule) }
.performance td, .slow span { font:17px var(--num) }
.call { display:grid; grid-template-columns:minmax(0, 150px) minmax(55px,1fr); align-items:center; gap:15px; --color:#215e5a }
.call.tool { --color:#a44b37 }
.call strong { padding:5px 8px; text-align:center; color:white; background:var(--color); border-radius:5px; font:14px/1.4 var(--num); white-space:normal; overflow-wrap:anywhere }
.call div, .call i { display:block; height:14px; border-radius:5px; background:#e7d9c2 }
.call i { background:var(--color) }
.fault { color:#ab3326 }
.performance .slow { display:grid; grid-template-columns:auto 1fr auto auto; gap:6px 15px; text-align:left; border-top:1px solid var(--rule); padding:20px 4px; white-space:normal; overflow-wrap:anywhere }
.slow:hover { background:#238f7412 }
.slow small { grid-column:1/-1; display:block }
.sample-note { color:#fff0d7; margin-top:18px }
@media (max-width:1050px) {
  .grid.performance { grid-template-columns:minmax(0,1fr); min-height:0 }
}
@media (max-width:620px) {
  .performance .paper { padding:18px 14px }
  .performance table, .performance td, .slow span { font-size:13px }
  .performance th, .performance td { padding:7px 4px }
  .call { grid-template-columns:minmax(0,1fr); gap:5px }
  .call strong { font-size:12px; padding:3px }
  .call div, .call i { height:6px }
  .performance .slow { font-size:14px; gap:6px }
}
</style>
