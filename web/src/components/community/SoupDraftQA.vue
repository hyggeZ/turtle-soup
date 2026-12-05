<script setup>
// 质检只读取当前草稿的副本，题目正文仍由编辑器保存。
import { computed, onUnmounted, ref, useId } from 'vue'
import { reviewDraft, reviewOperation } from './draftReview.js'

const props = defineProps({ draft: { type: Object, required: true }, problem: { type: String, default: '' } })
const headingId = useId()
const busy = ref(false)
const progress = ref('')
const outcome = ref(null)
const draftKey = computed(() => JSON.stringify(props.draft))
const stale = computed(() => outcome.value && outcome.value.draftKey !== draftKey.value)
const complete = computed(() => props.draft.title && props.draft.surface && props.draft.answer)
const topics = {
  surface_spoiler: '汤面剧透', unclear_surface: '汤面表述', answer_gap: '因果缺口', insufficient_clues: '线索不足',
  ambiguous_fact: '事实歧义', rubric_mismatch: '判定依据', other: '其他',
}
let controller
let attempt

async function check() {
  if (busy.value || !complete.value || props.problem) return
  const key = draftKey.value
  if (attempt?.draftKey !== key) attempt = { draftKey: key, operation: reviewOperation() }
  const pending = new AbortController()
  controller = pending
  busy.value = true
  progress.value = '正在检查草稿…'
  outcome.value = null
  try {
    const report = await reviewDraft(key, attempt.operation, pending.signal, text => { progress.value = text })
    attempt = null
    if (!report || !['pass', 'revise'].includes(report.verdict) || !Array.isArray(report.issues)) {
      throw new Error('检查结果格式异常，请重试。')
    }
    if (!pending.signal.aborted) outcome.value = { draftKey: key, report }
  } catch (cause) {
    if (cause.finished || cause.status === 404 || cause.status === 409) attempt = null
    if (!pending.signal.aborted) outcome.value = { draftKey: key, error: cause.message }
  } finally {
    if (controller === pending) {
      controller = null
      busy.value = false
    }
  }
}

onUnmounted(() => controller?.abort())
</script>

<template>
  <section class="game-paper-panel draft-qa" :aria-labelledby="headingId">
    <div class="draft-qa-head">
      <h2 :id="headingId">发布前检查</h2>
      <button type="button" class="game-stamp game-stamp--paper game-stamp--small" :disabled="busy || !complete || !!problem" @click="check">
        {{ busy ? '正在检查…' : '检查草稿' }}
      </button>
    </div>
    <p v-if="!complete" class="game-field-help">填写标题、汤面和汤底后可检查。</p>
    <p v-else-if="problem" class="game-field-help">{{ problem }}</p>
    <p v-else-if="!outcome && !busy" class="game-field-help">检查时会将草稿发送给 AI，建议由你确认后自行修改。</p>
    <p v-if="busy" class="game-field-help" role="status">{{ progress }}</p>
    <p v-else-if="stale" class="game-field-help" role="status">草稿已修改，请重新检查。</p>
    <p v-else-if="outcome?.error" class="game-feed-error" role="alert">{{ outcome.error }}</p>
    <div v-else-if="outcome?.report" class="draft-qa-result" role="region" aria-label="检查结果">
      <p role="status">{{ outcome.report.verdict === 'pass' ? '检查通过' : '建议复核草稿' }}</p>
      <p v-if="!outcome.report.issues.length">本次没有具体修改建议。</p>
      <ul v-else>
        <li v-for="(issue, index) in outcome.report.issues" :key="index">
          <strong>{{ topics[issue.code] || '其他' }}</strong> <span>{{ issue.severity === 'error' ? '优先修改' : '建议' }}</span>
          <p>{{ issue.detail }}</p>
          <p v-if="issue.suggestion"><strong>修改建议</strong> {{ issue.suggestion }}</p>
        </li>
      </ul>
    </div>
  </section>
</template>

<style scoped>
.draft-qa { margin-top: 22px; padding: clamp(18px, 3vw, 28px); }
.draft-qa-head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px; }
.draft-qa-head h2 { margin: 0; font-size: 20px; }
.draft-qa-result { font-size: 14px; overflow-wrap: anywhere; }
.draft-qa-result ul { margin: 0; padding-left: 20px; }
.draft-qa-result li { margin: 10px 0; }
.draft-qa-result li span { margin-left: 4px; color: #826061; font-size: 12px; }
.draft-qa-result li p { margin: 4px 0; }
.draft-qa .game-feed-error { margin: 12px 0 0; }
</style>
