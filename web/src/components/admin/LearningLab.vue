<script setup>
import { computed, onMounted, ref } from 'vue'
import { request, send } from '../../api'
import AgentHeader from '../creator/AgentHeader.vue'
import AgentDialog from '../creator/AgentDialog.vue'
import Icon from '../creator/AgentIcon.vue'
import HarnessMetrics from './HarnessMetrics.vue'

defineEmits(['back'])
const url = '/api/admin/harness/learning'
const lab = ref(null)
const busy = ref(false)
const message = ref('')
const error = ref('')
const confirm = ref('')
const cursor = ref(0)
const current = computed(() => lab.value?.queue[cursor.value])
const report = computed(() => lab.value?.report)
const metrics = computed(() => [
  ['待审核', lab.value.pending, '条', 'layers'],
  ['已通过', lab.value.approved, '条', 'done'],
  ['冲突隔离', report.value.conflicts, '组', 'warn'],
  ['当前策略', lab.value.active ? '#' + lab.value.active : '基线', '', 'bars'],
])
const series = computed(() => [
  ['正例保留', report.value.positive, report.value.kept],
  ['负例误收', report.value.negative, report.value.falsePositive],
])
const actions = { approve: '通过审核', exclude: '排除', publish: '发布候选', rollback: '恢复基线', rebuild: '重新评测' }
async function refresh(action = '') {
  if (busy.value) return
  busy.value = true
  error.value = message.value = ''
  const row = current.value
  try {
    if (action) {
      const payload = action === 'exclude' || action === 'approve'
        ? { action, runId:row.runId, soupId:row.soupId, revision:row.revision }
        : { action, epoch:lab.value.epoch, candidate:lab.value.candidate }
      await send(url, 'POST', payload)
      message.value = '操作成功 · ' + actions[action]
    }
    lab.value = await request(url, { cache:'no-store' })
    cursor.value = Math.min(cursor.value, Math.max(0,lab.value.queue.length-1))
  } catch (e) {
    error.value = e.message + '，请刷新后再操作。'
    lab.value = null
  } finally { confirm.value = ''; busy.value = false }
}
onMounted(() => refresh())
</script>

<template>
  <main class="agent-ui lab">
    <div class="agent-view">
      <AgentHeader title="学习实验室" back="Harness 控制台" @back="$emit('back')">
        <div class="lights"><u></u>人工确认发布</div>
        <button type="button" class="outline" :disabled="busy" @click="refresh()"><Icon name="retry" :size="16" />{{ busy ? '处理中…' : '刷新' }}</button>
      </AgentHeader>
      <p v-if="error" role="alert" class="feedback">{{ error }}</p>
      <p v-if="!lab && busy" role="status" class="feedback">加载审核记录…</p>
      <template v-if="lab">
        <HarnessMetrics :items="metrics" />
        <div class="grid learning">
          <section class="paper review">
            <div class="row">
              <div class="sub"><Icon name="layers" /><h3>反馈审核</h3></div>
              <div v-if="current" class="pager">
                {{ cursor+1 }} / {{ lab.queue.length }}
                <button type="button" aria-label="上一条" :disabled="busy || !cursor" @click="cursor--"><Icon name="left" :size="16" /></button>
                <button type="button" aria-label="下一条" :disabled="busy || cursor+1>=lab.queue.length" @click="cursor++"><Icon name="next" :size="16" /></button>
              </div>
            </div>
            <template v-if="current">
              <div class="query"><span>检索词</span><h3>{{ current.query }}</h3></div>
              <div class="story"><b>公开题面</b><h3>{{ current.title }}</h3><p>{{ current.surface }}</p></div>
              <div class="row label">作者标注 <strong>{{ current.helpful ? '有帮助' : '不相关' }}</strong></div>
              <div class="controls">
                <small>仅审核已授权的公开内容</small>
                <button class="secondary" type="button" :disabled="busy" @click="refresh('exclude')">排除</button>
                <button class="solid" type="button" :disabled="busy" @click="refresh('approve')">通过审核</button>
              </div>
            </template>
            <div v-else class="blank"><Icon name="done" :size="36" /><h3>暂无待审核反馈</h3>
              <p>这里仅显示其他作者主动授权且题面版本仍有效的反馈。无需处理自己的标注。</p>
            </div>
          </section>
          <section class="paper candidate">
            <div class="row"><div class="sub"><Icon name="bars" /><h3>候选评测</h3></div>
              <strong>{{ report.ready ? lab.active===lab.candidate ? '使用中' : '待确认' : '未达标' }}</strong>
            </div>
            <template v-if="report.trained">
              <div v-for="[title,total,kept] in series" :key="title" class="chart">
                <b>{{ title }}</b>
                <div v-for="[name,value] in [['基线',total],['候选',kept]]" :key="name" class="bar">
                  {{ name }}<div><i :style="{ width: (value/total*100)+'%' }"></i></div>
                  <span>{{ Math.round(value/total*100) }}%（{{ value }}/{{ total }}）</span>
                </div>
              </div>
            </template>
            <div v-else class="blank">
              <Icon name="layers" :size="36" /><h3>等待独立样本</h3>
              <p>每次审核通过后，系统会去重并按检索词和题目分组。训练集正负例各需 8 条，验证集各需 4 条，来自至少 3 位作者。</p>
            </div>
            <button v-if="!lab.candidate && lab.approved" type="button" class="secondary" :disabled="busy" @click="refresh('rebuild')">重新评测</button>
            <p v-if="report.reason" class="reason">{{ report.reason }}</p>
            <p class="counts">训练 {{ report.train }} 条 · 验证 {{ report.validation }} 条 · {{ report.authors }} 位作者</p>
            <small>只筛选首条之后的参考，指标按独立验证集的单条标注计算。</small>
            <div class="controls">
              <button class="solid" type="button" :disabled="busy || !report.ready || lab.active===lab.candidate" @click="confirm='publish'">发布候选</button>
              <button class="secondary" type="button" :disabled="busy || !lab.published" @click="confirm='rollback'">恢复基线</button>
            </div>
          </section>
        </div>
        <section class="paper history">
          <h3>实验记录</h3>
          <div class="shadow" v-if="lab.shadow">
            <b>LoRA 影子评测</b>
            <span>正例保留 {{ lab.shadow.kept }}/{{ lab.shadow.positive }}</span>
            <span>负例误收 {{ lab.shadow.falsePositive }}/{{ lab.shadow.negative }}</span>
            <small>已授权的单条反馈 · 不改变检索结果</small>
          </div>
          <p role="status" v-if="message">{{ message }}</p>
          <p v-if="lab.published && !lab.active">发布版本因样本或算法变更已失效，已自动使用基线。</p>
          <p v-if="!lab.history.length">暂无实验。积累已审核样本后将自动生成候选。</p>
          <p v-for="item in lab.history" :key="item.id">{{ new Date(item.at).toLocaleString('zh-CN') }} · {{ actions[item.action] }}{{ item.candidate ? ' · 版本 #'+item.candidate : '' }}</p>
        </section>
        <AgentDialog v-if="confirm" :title="actions[confirm]+'？'" caption="学习实验室" @close="!busy && (confirm='')">
          <p>{{ confirm==='publish' ? '版本 #'+lab.candidate+' 将对所有实例的新参考检索生效。正例保留率仅来自当前验证集，可随时恢复基线。' : '停止使用已发布分类器，新检索将保留原始候选。' }}</p>
          <footer><button class="secondary" type="button" :disabled="busy" @click="confirm=''">取消</button><button class="solid" type="button" :disabled="busy" @click="refresh(confirm)">确认{{ actions[confirm] }}</button></footer>
        </AgentDialog>
      </template>
    </div>
  </main>
</template>

<style scoped>
.agent-ui .learning {min-height:0;grid-template-columns:minmax(0,1.15fr) minmax(0,1fr);align-items:stretch}
.learning .paper{padding:29px 32px;display:flex;flex-direction:column;min-width:0;overflow-wrap:anywhere}
.pager,.controls{display:flex;gap:10px;align-items:center;flex-wrap:wrap}
.pager button{display:grid;place-items:center;border:1px solid #b9946a;border-radius:4px;padding:8px}
.controls{margin-top:auto;padding-top:20px;justify-content:flex-end}
.controls small{flex:1;min-width:128px}
.candidate button{flex:1}
.query,.story,.label,.chart{padding:20px 0;border-bottom:1px solid #bd996f75}
.query{margin-top:22px;background:#268b7919;border:0;padding:16px;color:#17685d;border-radius:5px}
.query h3,.story h3{margin-top:10px;color:#262435}
.story p,.blank p{white-space:pre-wrap;line-height:1.85;margin-top:12px}
.blank{text-align:center;margin:auto;padding:32px 6%;color:#705f50}
.blank h3{margin-top:12px}
strong,.reason{background:#3285741e;padding:5px 10px;color:#186958;border-radius:4px;font-size:14px}
.reason{margin-top:14px;background:#b47e2919;color:#815323}
.counts{margin:16px 0 8px}
.bar{display:grid;grid-template-columns:auto minmax(40px,1fr) auto;gap:12px;align-items:center;margin-top:14px;font-size:14px;font-variant-numeric:tabular-nums}
.bar div,.bar i{height:11px;background:#dfd4c3;display:block;border-radius:4px}
.bar i{background:#278577}
.shadow{display:flex;align-items:center;flex-wrap:wrap;gap:8px 18px;padding:12px;background:#268b7919;border-radius:5px}.shadow b{color:#186958}
.agent-ui .history{margin-top:20px;display:flex;gap:10px 20px;align-items:center;flex-wrap:wrap;padding:20px 30px;font-size:14px}
@media(max-width:950px){.agent-ui .learning{grid-template-columns:minmax(0,1fr)}}
@media(max-width:620px){.learning .paper,.agent-ui .history{padding:20px 15px}.pager{gap:6px;font-size:13px}.pager button{padding:4px}.controls small{flex-basis:100%}.controls button{padding-inline:10px}.bar{gap:6px;font-size:13px}.learning .row{flex-wrap:wrap;gap:8px}}
</style>
