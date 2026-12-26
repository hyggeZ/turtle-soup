<script setup>
import { computed, ref, watch } from 'vue'
import { request, send } from '../../api'
import AgentDialog from './AgentDialog.vue'
import Icon from './AgentIcon.vue'

const props = defineProps({ state: Object, busy: Boolean })
defineEmits(['run'])
const result = computed(() => props.state.result)
const modes = { hybrid_index: '语义 + 关键词', keyword: '关键词', keyword_fallback: '向量不可用 · 关键词回退', semantic_rerank: '语义重排' }
const stale = computed(() => result.value && props.state.searched !== props.state.query.trim())
const selected = ref(0)
const preview = ref(null)
const pending = ref(null)
const saving = ref(false)
const error = ref('')
const history = ref(null)
const labels = { helpful: '有帮助', irrelevant: '不相关' }
watch(result, () => { selected.value = 0; preview.value = null; error.value = '' })

async function openHistory() {
  if (saving.value) return
  saving.value = true
  error.value = ''
  try {
    history.value = await request('/api/creator/feedback', { cache: 'no-store' })
    props.state.votes = Object.fromEntries(history.value.filter(item => item.runId === props.state.runId).map(item => [item.soupId, item.label]))
  } catch (e) { error.value = e.message }
  finally { saving.value = false }
}

async function update({ runId, soupId, label, query, consent = false }) {
  if (saving.value) return
  saving.value = true
  error.value = ''
  try {
    const path = `/api/creator/feedback/${runId}/${soupId}`
    if (label) await send(path, 'PUT', { label, query, consent })
    else await send(path, 'DELETE')
    if (runId === props.state.runId) props.state.votes[soupId] = label || ''
    if (history.value) history.value = history.value.filter(item => item.runId !== runId || item.soupId !== soupId)
    pending.value = null
  } catch (e) { error.value = e.message }
  finally { saving.value = false }
}

function choose(item, label) {
  const { runId, searched, votes } = props.state
  error.value = ''
  if (votes[item.id] === label) return update({ runId, soupId: item.id })
  pending.value = { runId, soupId: item.id, title: item.title, query: searched, label, consent: false }
}
</script>

<template>
  <section class="paper padded results">
    <div class="over">PUBLIC ARCHIVE</div>
    <h2>在题库里找灵感</h2>
    <div class="searchbox">
      <Icon name="search" :size="21" />
      <input v-model="state.query" aria-label="公开参考检索词" placeholder="车站、约定的信号、重复动作" maxlength="160" :disabled="busy || saving"
        @keydown.enter.prevent="!$event.isComposing && !saving && $emit('run')" />
      <button type="button" class="solid" :disabled="busy || saving || !state.query.trim()" @click="$emit('run')">{{ busy ? '检索中…' : '检索' }}</button>
    </div>
    <div class="source">
      <span v-if="result" class="method"><Icon name="layers" :size="16" />{{ modes[result.searchMode] || '公开题库' }}</span>
      <small><Icon name="lock" :size="15" />仅检索公开题面，不附带草稿</small>
    </div>
    <p v-if="stale" role="status" class="previous">检索词已改变，当前仍展示「{{ state.searched }}」的结果。请重新检索。</p>
    <div class="row"><b>检索结果<span v-if="result">（{{ result.references.length }}）</span></b></div>
    <p v-if="!result?.references.length" class="empty">{{ busy ? '正在检索公开题面…' : result ? '没有可引用的题面。试着描述一个动作和它带来的反常结果。' : '输入可公开的关键词，查找相关题面。' }}</p>
    <article v-for="(item,n) in result?.references" :key="item.id" class="reference-card" :class="{ active: selected === n }">
      <button type="button" class="result" @click="selected = n; preview = item">
        <div class="thumb" :class="'t'+n%3"></div>
        <div><h3>{{ item.title }} <small>#{{ item.id }}</small></h3><p>{{ item.surface }}</p></div><Icon name="next" />
      </button>
      <div v-if="result.feedbackIds?.includes(item.id)" class="votes" role="group" :aria-label="'评价《'+item.title+'》'">
        <span>{{ state.votes[item.id] ? '再次点击可撤回' : '这条参考有帮助吗？' }}</span>
        <button v-for="(text,label) in labels" :key="label" type="button" :disabled="busy || saving || stale"
          :aria-pressed="state.votes[item.id] === label" @click="choose(item, label)">
          <Icon v-if="state.votes[item.id] === label" name="done" :size="16" />{{ text }}
        </button>
      </div>
    </article>
    <div class="spacer"></div>
    <p v-if="error && !pending && !history" class="report-error" role="alert">{{ error }}</p>
    <div class="privacy">
      <small>只在反馈时分享检索词与公开题目。</small>
      <button type="button" class="text" :disabled="busy || saving" @click="openHistory">我的反馈</button>
    </div>
    <AgentDialog v-if="preview" :title="preview.title" :caption="'PUBLIC ARCHIVE / #' + preview.id" @close="preview=null">
      <p>{{ preview.surface }}</p>
      <footer><button type="button" class="secondary" @click="preview=null">返回列表</button></footer>
    </AgentDialog>
    <AgentDialog v-if="pending" title="提交参考反馈？" caption="REFERENCE FEEDBACK" @close="!saving && (pending=null)">
      <p>你将提交检索词「{{ pending.query }}」和对《{{ pending.title }}》的评价「{{ labels[pending.label] }}」。</p>
      <p>反馈与任务和公开题目编号关联。可在「我的反馈」撤回。请勿提交个人信息。</p>
      <label class="consent"><input type="checkbox" v-model="pending.consent" />另行同意管理员审核，并在 30 天内用这条反馈训练站内参考筛选模型。选填，可随反馈撤回。</label>
      <p v-if="error" role="alert" class="report-error">{{ error }}</p>
      <footer>
        <button class="secondary" type="button" :disabled="saving" @click="pending=null">取消</button>
        <button class="primary" type="button" :disabled="saving" @click="update(pending)">{{ saving ? '提交中…' : '确认反馈' }}</button>
      </footer>
    </AgentDialog>
    <AgentDialog v-if="history" title="我的反馈" caption="REFERENCE FEEDBACK" @close="!saving && (history=null)">
      <p v-if="!history.length" class="empty">还没有反馈记录。</p>
      <p v-if="error" role="alert" class="report-error">{{ error }}</p>
      <div v-for="item in history" :key="item.runId+'-'+item.soupId" class="entry">
        <span>「{{ item.query }}」 · {{ item.title || '题面已变更' }} · {{ labels[item.label] }}{{ item.consent ? ' · 已授权学习' : '' }}</span>
        <button class="secondary" type="button" :disabled="saving" @click="update({ runId:item.runId, soupId:item.soupId })">撤回</button>
      </div>
    </AgentDialog>
  </section>
</template>

<style scoped>
.consent{display:flex;align-items:flex-start;gap:10px;font-size:14px;line-height:1.65;margin:16px 0}.consent input{flex:none;width:18px;height:18px;margin-top:3px;accent-color:#206f64}
.source,.votes,.privacy,.method,.entry { display:flex; align-items:center; gap:12px; flex-wrap:wrap }
.source { margin:14px 0 26px }
.method { gap:7px; padding:4px 12px; border-radius:20px; border:1px solid #52847b; color:#185f59; background:#ecf5e9; font-size:14px; font-weight:700 }
.previous { overflow-wrap:anywhere; color:#934724; padding-bottom:12px }
.reference-card { border:1px solid var(--rule); background:#fff9ed; border-radius:5px; margin-bottom:14px }
.reference-card.active { border-color:#588f82; background:#e0eee4 }
.reference-card .result { background:transparent; border:none; margin:0; padding:18px }
.votes { border-top:1px solid #79695247; padding:12px 0; margin:0 20px 0 152px; font-size:14px }
.votes button { min-height:35px; min-width:86px; border:1px solid #9a7d60; border-radius:5px; background:#fff7e9; font-weight:bold }
.votes button[aria-pressed=true] { background:#166962; color:white; border-color:#166962 }
.privacy,.entry { justify-content:space-between; padding:14px 0 3px }
.entry { border-top:1px solid var(--rule); margin-top:14px; flex-wrap:nowrap; padding-bottom:12px }
.entry span { overflow-wrap:anywhere }
@media(max-width:1130px) { .votes { margin:0 16px } }
@media(max-width:620px) { .votes { gap:8px } .votes span { width:100% } .reference-card .result { padding:14px } }
</style>
