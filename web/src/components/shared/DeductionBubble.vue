<script setup>
// 判定与问题共用同一行。左右方向仅表示发言者。
const props = defineProps({
  speaker: { type: String, required: true },
  text: { type: String, required: true },
  detail: { type: String, default: '' },
  result: { type: String, default: '' },
  own: { type: Boolean, default: false },
  notice: { type: Boolean, default: false },
})

function verdictTone() {
  if (['是', '正确', '同意'].includes(props.result)) return 'positive'
  if (['否', '错误', '拒绝'].includes(props.result)) return 'negative'
  return 'neutral'
}
</script>

<template>
  <article class="deduction-message" :class="{ 'is-own': own, 'is-notice': notice }">
    <div class="deduction-speaker">{{ speaker }}<span v-if="detail"> · {{ detail }}</span></div>
    <div class="deduction-line">
      <p class="deduction-bubble">{{ text }}</p>
      <span v-if="result" class="deduction-verdict" :class="verdictTone()"><span class="deduction-sr-only">判定：</span>{{ result }}</span>
    </div>
    <div v-if="$slots.default" class="deduction-actions"><slot /></div>
  </article>
</template>
