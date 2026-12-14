<script setup>
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import { request } from '../../api'
import ConfirmDialog from '../shared/ConfirmDialog.vue'
import CreatorPlaytests from './CreatorPlaytests.vue'

const props = defineProps({ draft: { type: Object, required: true } })
const emit = defineEmits(['apply', 'use-hints'])
const capabilities = ref(null)
const skill = ref('compose')
const task = ref('')
const publicQuery = ref('')
const error = ref('')
const busy = ref(false)
const result = ref(null)
const submittedDraft = ref('')
const pending = ref('')
const section = ref('assistant')
let controller
let disposed = false
const stale = computed(() => !!result.value && JSON.stringify(props.draft) !== submittedDraft.value)
const canSearchPublic = computed(() =>
  (capabilities.value?.semanticSearch || capabilities.value?.mcpSearch) && ['reference', 'compose', 'review'].includes(skill.value))

onMounted(async () => {
  try {
    capabilities.value = await request('/api/creator/capabilities')
  } catch (cause) {
    error.value = cause.message
  }
})

onUnmounted(() => {
  disposed = true
  controller?.abort()
})

async function run() {
  if (busy.value || !task.value.trim()) return
  busy.value = true
  error.value = ''
  result.value = null
  submittedDraft.value = JSON.stringify(props.draft)
  controller = new AbortController()
  try {
    result.value = await request('/api/creator/runs', {
      method: 'POST', signal: controller.signal, headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ task: task.value, skill: skill.value,
        draft: skill.value === 'reference' ? {} : JSON.parse(submittedDraft.value),
        publicQuery: canSearchPublic.value ? publicQuery.value : '' }),
    })
  } catch (cause) {
    if (!disposed) error.value = cause.name === 'AbortError' ? '已取消任务' : cause.message
  } finally {
    busy.value = false
  }
}

async function apply() {
  if (stale.value) {
    pending.value = ''
    return
  }
  if (pending.value === 'draft') emit('apply', result.value.result.proposal)
  if (pending.value === 'hints') emit('use-hints', result.value.result.hints)
  pending.value = ''
  await nextTick()
  submittedDraft.value = JSON.stringify(props.draft)
}
</script>

<template>
  <section class="creator-workspace" aria-label="创作助手">
    <nav aria-label="创作工作台" class="creator-actions">
      <button type="button" class="game-stamp game-stamp--paper game-stamp--small" :aria-pressed="section === 'assistant'" @click="section = 'assistant'">创作助手</button>
      <button type="button" class="game-stamp game-stamp--paper game-stamp--small" :aria-pressed="section === 'playtest'" @click="section = 'playtest'">AI 试玩</button>
    </nav>
    <CreatorPlaytests v-if="section === 'playtest'" :draft="draft" />
    <div v-show="section === 'assistant'" class="creator-fields">
    <p v-if="capabilities && !capabilities.ready">创作助手尚未启用。你仍可在编辑器里填写草稿和提示。</p>
    <template v-if="capabilities?.ready">
      <label class="game-field">创作任务
        <select v-model="skill" :disabled="busy">
          <option v-for="item in capabilities.skills" :key="item.id" :value="item.id">{{ item.label }}</option>
        </select>
      </label>
      <label class="game-field">想让助手做什么
        <textarea v-model="task" rows="3" maxlength="1000" placeholder="例如：检查这道题是否存在另一种合理解释" :disabled="busy" />
      </label>
      <label v-if="canSearchPublic" class="game-field">公开参考检索词（选填）
        <input v-model="publicQuery" maxlength="160" placeholder="例如：密室、错认身份" :disabled="busy" />
        <small>请填写可公开的内容。</small>
      </label>
      <div class="creator-actions">
        <button type="button" class="game-stamp game-stamp--small" :disabled="busy || !task.trim()" @click="run">{{ busy ? '正在执行…' : '运行创作助手' }}</button>
        <button v-if="busy" type="button" class="game-text-link" @click="controller?.abort()">取消</button>
      </div>
    </template>
    <p v-if="error" class="game-feed-error" role="alert">{{ error }}</p>
    <article v-if="result" class="creator-result" aria-live="polite">
      <h3>执行结果 <small>任务 #{{ result.runId }}</small></h3>
      <p>{{ result.result.advice }}</p>
      <p v-if="stale" role="status">草稿已变更。请用当前版本重新运行后再应用建议。</p>
      <details v-if="result.result.proposal" open>
        <summary>查看建议稿</summary>
        <dl>
          <dt>标题</dt><dd>{{ result.result.proposal.title }}</dd>
          <dt>汤面</dt><dd>{{ result.result.proposal.surface }}</dd>
          <dt>汤底</dt><dd>{{ result.result.proposal.answer }}</dd>
        </dl>
        <button type="button" class="game-text-link" :disabled="stale" @click="pending = 'draft'">填入编辑器</button>
      </details>
      <details v-if="result.result.hints?.length" open>
        <summary>分级提示建议</summary>
        <ol><li v-for="(hint, index) in result.result.hints" :key="index">{{ hint }}</li></ol>
        <button type="button" class="game-text-link" :disabled="stale" @click="pending = 'hints'">填入提示栏</button>
      </details>
      <details v-if="result.result.review" open>
        <summary>草稿质检报告</summary>
        <p v-if="!result.result.review.issues.length">质检未报告问题。</p>
        <ul><li v-for="(issue, index) in result.result.review.issues" :key="index">{{ issue.detail }} 建议：{{ issue.suggestion }}</li></ul>
      </details>
      <details v-if="result.result.references.length" open>
        <summary>引用的公开题面</summary>
        <dl v-for="item in result.result.references" :key="item.id"><dt>{{ item.title }} · #{{ item.id }}</dt><dd>{{ item.surface }}</dd></dl>
      </details>
    </article>
    <ConfirmDialog :open="!!pending" :title="pending === 'draft' ? '用建议稿替换标题、汤面和汤底？' : '用建议替换当前分级提示？'"
      message="改动将填入当前编辑器，保存前可继续修改。" confirm-text="填入编辑器"
      @cancel="pending = ''" @confirm="apply" />
    </div>
  </section>
</template>

<style scoped>
.creator-workspace { display: grid; gap: 12px; margin-top: 16px; }
.creator-fields { display: grid; gap: 12px; }
.creator-actions { display: flex; align-items: center; gap: 16px; }
.creator-result { border-top: 1px solid #baa696; overflow-wrap: anywhere; }
.creator-result h3 small { font-size: .75em; font-weight: normal; }
.creator-result p, .creator-result dd { white-space: pre-wrap; }
.creator-result details { margin-top: 12px; padding: 10px 12px; background: #fff8ec; border: 1px solid #dbc6ad; }
.creator-result dd { margin-inline-start: 0; }
.creator-result dt { font-weight: 700; }
</style>
