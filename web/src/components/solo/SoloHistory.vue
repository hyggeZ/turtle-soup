<script setup>
// 保留事件锚点，推理提示可以直接跳到对应问答。
import DeductionBubble from '../shared/DeductionBubble.vue'

defineProps({ events: { type: Array, required: true } })

function title(kind) {
  if (kind === 'question') return '提问'
  if (kind === 'restore') return '还原真相'
  return '查看汤底'
}
</script>

<template>
  <section class="deduction-history" aria-label="单人推理记录">
    <div class="deduction-heading"><h3>推理记录</h3><div class="deduction-heading-actions"><span>{{ events.length }} 条</span><slot /></div></div>
    <p v-if="!events.length" class="deduction-empty">还没有提问。</p>
    <div v-else class="deduction-list">
      <DeductionBubble v-for="event in events" :id="`solo-event-${event.id}`" :key="event.id" own
        speaker="你" :detail="new Date(event.createdAt).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })"
        :text="event.body || title(event.kind)" :result="event.result || (event.kind === 'reveal' ? '本局结束' : '')" />
    </div>
  </section>
</template>
