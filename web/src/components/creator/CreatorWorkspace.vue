<script setup>
import { computed, ref } from 'vue'
import Icon from './AgentIcon.vue'
import AgentHeader from './AgentHeader.vue'
import CreatorPlaytests from './CreatorPlaytests.vue'
import ProposalDialog from './ProposalDialog.vue'
import CreatorSkills from './CreatorSkills.vue'
import { useCreator } from './useCreator'
import { changes } from './changes'

const props = defineProps({ draft: { type: Object, required: true }, saving: Boolean })
const emit = defineEmits(['apply', 'use-hints'])
const { states, view, current, capabilities, loadError, busy, pending, stale, load, open, run, cancel, apply } = useCreator(props, emit)
const review = states.review
const queryOpen = ref(false)
const result = computed(() => review.result)
const primaryIssue = computed(() => result.value?.review?.issues?.[0])
const delta = computed(() => result.value?.proposal ? changes(props.draft, result.value, 'draft') : [])
const topics = { answer_gap: '还缺一条因果线索', insufficient_clues: '线索还不够充分',
  unclear_surface: '汤面需要澄清', ambiguous_fact: '存在另一种解释', surface_spoiler: '汤面可能泄底', rubric_mismatch: '判定依据需要调整' }
const examples = ['检查一下，有没有解释不通的地方？', '找出一个同样说得通的猜测', '检查汤面有没有提前揭底']
const canApply = computed(() => !stale.value && !busy.value && !props.saving)
</script>

<template>
  <div v-show="view === 'review'">
    <slot name="header" />
    <div class="grid">
      <slot :annotations="stale ? null : result" />
      <aside v-if="view === 'review'" class="paper assistant" aria-label="创作助手">
        <nav class="tabs" aria-label="创作工作台">
          <button type="button" class="on" aria-pressed="true" @click="$refs.ask?.focus()"><Icon name="magic" :size="21" />创作助手</button>
          <button type="button" :disabled="busy" @click="open('playtest')"><Icon name="play" />AI 试玩</button>
        </nav>
        <div class="sidebody">
          <div v-if="loadError" role="status">创作助手加载失败。<button type="button" class="text" @click="load">重试</button></div>
          <p v-else-if="!capabilities" class="empty">正在连接创作助手…</p>
          <p v-else-if="!capabilities.ready" class="empty">创作助手尚未启用。你仍可手动编辑题目、提示和主持判定依据。</p>
          <template v-else>
            <nav class="skills" aria-label="创作任务">
              <button v-for="skill in capabilities.skills" :key="skill.id" type="button" :class="{on:skill.id === 'review'}"
                :aria-pressed="skill.id === 'review'" :disabled="busy" @click="skill.id === 'review' ? $refs.ask.focus() : open(skill.id)">{{ skill.label }}</button>
            </nav>
            <template v-if="result">
              <div class="inquiry">{{ review.submitted }}</div>
              <div class="byline"><Icon name="magic" :size="20" />审查结果 <small>任务 #{{ review.runId }}</small></div>
              <h2>{{ topics[primaryIssue?.code] || (result.review?.verdict === 'pass' ? '草稿检查通过' : '修改建议') }}</h2>
              <p>{{ primaryIssue?.detail || result.advice }}</p>
              <div v-if="primaryIssue?.suggestion || delta.length" class="proposal">
                <strong><Icon name="pen" :size="16" />{{ delta.length === 1 && !delta[0].removed ? '建议补入' + delta[0].label : '修改建议' }}</strong>
                <p>{{ primaryIssue?.suggestion || delta[0]?.added || '请核对建议稿中移除的内容。' }}</p>
                <button v-if="delta.length" type="button" class="text" :disabled="!canApply" @click="pending = 'draft'">查看修改对比<Icon name="right" :size="16" /></button>
              </div>
              <p v-if="primaryIssue && result.advice !== primaryIssue.detail" class="explain">{{ result.advice }}</p>
              <details v-if="result.review?.issues?.length > 1">
                <summary>其他 {{ result.review.issues.length - 1 }} 条建议</summary>
                <p v-for="(item,n) in result.review.issues.slice(1)" :key="n" class="explain">{{ item.detail }} {{ item.suggestion }}</p>
              </details>
              <details v-if="result.references?.length">
                <summary>引用的公开题面</summary>
                <p v-for="ref in result.references" :key="ref.id">{{ ref.title }} · #{{ ref.id }}　{{ ref.surface }}</p>
              </details>
              <button v-if="result.hints?.length" type="button" class="text" :disabled="!canApply" @click="pending = 'hints'">填入提示栏</button>
              <p v-if="stale" class="report-error" role="status">草稿已变更，请重新审查后再应用建议。</p>
            </template>
            <div v-else class="empty">
              <div class="byline"><Icon name="magic" :size="20" />审查草稿</div>
              <h2>从哪里开始检查？</h2>
              <p>写好汤面和汤底，选一个问题，或在下方写下你担心的地方。</p>
              <div class="suggestions">
                <button v-for="text in examples" :key="text" type="button" class="secondary" :disabled="busy"
                  @click="review.task = text; $refs.ask.focus()">{{ text }}<Icon name="down" :size="16" /></button>
              </div>
              <small class="note"><Icon name="lock" :size="16" />运行时会将当前草稿交给模型，修改由你确认。</small>
            </div>
            <div class="spacer"></div>
            <p v-if="review.error" role="alert">{{ review.error }}</p>
            <div class="ask">
              <textarea ref="ask" v-model="review.task" :disabled="busy" rows="1" maxlength="1000" aria-label="想让助手做什么"
                :placeholder="result ? '继续提问，或换个角度检查草稿…' : '检查草稿中的因果与歧义…'" @keydown.ctrl.enter.prevent="run" />
              <footer>
                <small class="note"><Icon name="note" :size="16" />{{ busy ? '正在审查…' : '当前草稿' }}</small>
                <button v-if="capabilities.semanticSearch || capabilities.mcpSearch" type="button" class="note"
                  :aria-expanded="queryOpen" :disabled="busy" @click="queryOpen=!queryOpen">
                  <Icon name="search" :size="14" />{{ review.query ? '已附检索词' : '参考检索' }}
                </button>
                <button v-if="busy" type="button" class="text" @click="cancel">取消任务</button>
                <button v-else type="button" class="send" aria-label="运行创作助手" title="审查当前草稿 (Ctrl + Enter)"
                  :disabled="!draft.surface || !draft.answer || saving" @click="run"><Icon name="up" :size="21" /></button>
              </footer>
              <label v-if="queryOpen" class="optional-query">公开参考检索词（选填）
                <input v-model="review.query" placeholder="仅填写可公开的关键词" maxlength="160" :disabled="busy" />
              </label>
            </div>
          </template>
        </div>
      </aside>
    </div>
    <slot name="extras" />
  </div>
  <CreatorPlaytests v-if="view === 'playtest'" :draft="draft" @back="open('review')" />
  <template v-else-if="view !== 'review'">
    <AgentHeader :title="capabilities.skills.find(s => s.id === view)?.label" back="创作工作台" @back="open('review')">
      <button v-if="busy" type="button" class="outline" @click="cancel">取消任务</button>
      <button v-else-if="view === 'hints'" type="button" class="outline" @click="open('playtest')"><Icon name="play" :size="15" />AI 试玩</button>
      <small v-else class="note"><Icon :name="view === 'reference' ? 'shield' : 'pen'" :size="16" />{{ view === 'reference' ? '仅检索公开汤面' : '生成的题稿需要作者确认' }}</small>
    </AgentHeader>
    <p v-if="current.error" role="alert" class="feedback">{{ current.error }}</p>
    <p v-if="stale" role="status" class="feedback">草稿已变更。请使用当前版本重新运行后再应用建议。</p>
    <CreatorSkills :key="view" :skill="view" :state="current" :draft="draft" :busy="busy" :can-apply="canApply"
      @run="run" @compare="pending = $event" @back="open('review')" />
  </template>
  <ProposalDialog v-if="pending" :draft="draft" :state="current" :kind="pending" :disabled="!canApply"
    @confirm="apply" @close="pending = ''" />
</template>
