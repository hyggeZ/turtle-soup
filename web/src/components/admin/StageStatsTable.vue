<script setup>
// 阶段样本来自服务端最近的请求日志，按接口筛选时仍使用同一个窗口。
import { computed, ref, watch } from 'vue'

const props = defineProps({ stages: Array, routes: Array, stageName: Function })
const filter = ref('')

function routeKey(item) { return `${item.method} ${item.route}` }
const filtered = computed(() => props.routes.find(item => routeKey(item) === filter.value))
const rows = computed(() => filtered.value?.stages || props.stages)
watch(filtered, value => {
  if (!value) filter.value = ''
})

function millis(value) { return `${value.toFixed(value > 0 && value < 0.01 ? 4 : 2)} ms` }
</script>

<template>
  <section class="paper recent-card" aria-labelledby="stage-stats-heading">
    <div class="paper-heading">
      <div><span class="section-number cyan-bg">03</span><h2 id="stage-stats-heading">阶段分布</h2><small>最近 300 次请求</small></div>
      <label class="stage-select">
        <span>接口</span>
        <select v-model="filter">
          <option value="">全部接口</option>
          <option v-for="item in routes" :key="routeKey(item)" :value="routeKey(item)">{{ routeKey(item) }}</option>
        </select>
      </label>
    </div>
    <div v-if="rows.length" class="table-wrap">
      <table class="dossier-table stage-table" aria-label="阶段分布">
        <thead><tr><th scope="col">阶段</th><th scope="col">样本</th><th scope="col">失败</th><th scope="col">平均</th><th scope="col">P50</th><th scope="col">P95</th><th scope="col">P99</th></tr></thead>
        <tbody>
          <tr v-for="item in rows" :key="item.name">
            <td><strong :title="item.name">{{ stageName(item.name) }}</strong></td>
            <td>{{ item.count }}</td><td>{{ item.errors }}</td>
            <td>{{ millis(item.avgMs) }}</td><td>{{ millis(item.p50Ms) }}</td>
            <td>{{ millis(item.p95Ms) }}</td><td>{{ millis(item.p99Ms) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else class="admin-state">还没有阶段记录。</p>
    <p class="subtle-note">每次执行算一个样本。同一请求多次查库会记录多个样本，分位数包含失败样本。</p>
  </section>
</template>

<style scoped>
.stage-select { display: flex; align-items: center; gap: 8px; min-width: 0; font-size: 12px; }
.stage-select select { max-width: min(42vw, 320px); min-height: 36px; padding: 5px 8px; border: 1px solid #c79985; background: #fff8ec; color: #5d4148; }
.stage-table { font-variant-numeric: tabular-nums; }
</style>
