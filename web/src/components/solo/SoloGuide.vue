<script setup>
import { computed, onUnmounted, ref, watch } from 'vue'
import { request } from '../../api'

const props = defineProps({ gameId: { type: Number, required: true }, eventCount: { type: Number, required: true } })
const open = ref(false)
const data = ref(null)
const hint = ref(null)
const busy = ref(false)
const error = ref('')
const groups = computed(() => [
  { label: '主持回答「是」', result: '是' },
  { label: '主持回答「否」', result: '否' },
  { label: '主持回答「无关」', result: '无关' },
].map(group => ({ ...group, entries: (data.value?.entries || []).filter(item => item.result === group.result) })))
let controller

async function load(level = 0) {
  controller?.abort()
  const current = new AbortController()
  controller = current
  busy.value = true
  error.value = ''
  try {
    const guide = await request(`/api/ai/solo/${props.gameId}/guide?level=${level}`, { signal: current.signal })
    if (current !== controller) return
    data.value = guide
    if (level) hint.value = { level, text: guide.hint }
  } catch (cause) {
    if (current === controller && cause.name !== 'AbortError') error.value = cause.message
  } finally {
    if (current === controller) busy.value = false
  }
}

watch(() => props.eventCount, () => { if (open.value) load() })
onUnmounted(() => controller?.abort())

function toggle() {
  open.value = !open.value
  if (open.value) load()
}
</script>

<template>
  <section class="solo-guide deduction-guide">
    <button type="button" class="deduction-link" :aria-expanded="open" @click="toggle">推理笔记与提示</button>
    <div v-if="open">
      <p v-if="busy" role="status">正在读取…</p>
      <p v-if="error" role="alert">{{ error }}</p>
      <template v-if="data">
        <p>{{ data.nextQuestion }}</p>
        <a v-if="data.focusEventId" :href="`#solo-event-${data.focusEventId}`">查看相关问答</a>
        <ul v-if="data.conflictEventIds?.length">
          <li v-for="(id, index) in data.conflictEventIds" :key="id"><a :href="`#solo-event-${id}`">查看冲突答复 {{ index + 1 }}</a></li>
        </ul>
        <details v-for="group in groups" v-show="group.entries.length" :key="group.result">
          <summary>{{ group.label }}（{{ group.entries.length }}）</summary>
          <ul><li v-for="entry in group.entries" :key="entry.eventId"><a :href="`#solo-event-${entry.eventId}`">{{ entry.question }}</a></li></ul>
        </details>
        <p v-if="data.hintLevels">作者提示 · 档位越高，透露的信息越多</p>
        <div class="guide-levels">
          <button v-for="level in data.hintLevels" :key="level" type="button" class="play-ticket"
            :disabled="busy" @click="load(level)">查看第 {{ level }} 档</button>
        </div>
        <p v-if="hint?.text" aria-live="polite">第 {{ hint.level }} 档：{{ hint.text }}</p>
      </template>
    </div>
  </section>
</template>

<style scoped>
.solo-guide { padding: 16px; overflow-wrap: anywhere; }
.solo-guide details { margin-top: 8px; }
.guide-levels { display: flex; flex-wrap: wrap; gap: 8px; }
</style>
