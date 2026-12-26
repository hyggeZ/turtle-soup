<script setup>
import { onMounted, onBeforeUnmount, ref, useId } from 'vue'
import Icon from './AgentIcon.vue'
defineProps({ title:String, caption:String })
defineEmits(['close'])
const dialog = ref(null)
const id = useId()
onMounted(() => dialog.value.showModal())
onBeforeUnmount(() => dialog.value.close())
</script>

<template>
  <dialog ref="dialog" class="paper modal" :aria-labelledby="id" @cancel.prevent="$emit('close')">
    <div class="row">
      <div class="over">{{ caption }}</div>
      <button type="button" aria-label="关闭" @click="$emit('close')"><Icon name="close" :size="23" /></button>
    </div>
    <h2 :id="id">{{ title }}</h2>
    <slot />
  </dialog>
</template>
