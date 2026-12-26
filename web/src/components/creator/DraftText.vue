<script setup>
import { computed, ref } from 'vue'

defineOptions({ inheritAttrs: false })
const text = defineModel({ type: String, required: true })
const props = defineProps({ annotations: Object })
const scrolled = ref(false)

// 审查结果明确引用原文时才标记。原生输入框负责选中、输入法和滚动。
const quote = computed(() => {
  const result = props.annotations
  if (!result || !text.value) return null
  const notes = [result.advice, ...(result.review?.issues || []).map(item => item.detail)]
  for (const note of notes) {
    for (const match of (note || '').matchAll(/[“「"]([^”」"\n]{2,100})[”」"]/gu)) {
      const index = text.value.indexOf(match[1])
      if (index !== -1) return { before: text.value.slice(0,index), marked: match[1] }
    }
  }
  return null
})
</script>

<template>
  <div class="manuscript-field">
    <textarea v-model.trim="text" v-bind="$attrs" class="lines" rows="3" required @scroll="scrolled = $event.target.scrollTop !== 0" />
    <div v-if="quote && !scrolled" class="lines annotation" aria-hidden="true">{{ quote.before }}<mark>{{ quote.marked }}</mark></div>
  </div>
</template>

<style scoped>
.manuscript-field {position:relative;display:flow-root}
.manuscript-field .lines.annotation {
  position:absolute;inset:0;height:auto;min-height:0;pointer-events:none;resize:none;
  color:transparent;background:none;white-space:pre-wrap;overflow:hidden;overflow-wrap:break-word;mix-blend-mode:multiply;
}
.manuscript-field:focus-within .annotation {display:none}
</style>
