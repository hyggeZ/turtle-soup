<script setup>
defineProps({
  title: { type: String, required: true },
  description: { type: String, default: '' },
  backLabel: { type: String, default: '返回首页' },
})

const emit = defineEmits(['back'])
</script>

<template>
  <header class="interior-hero">
    <div class="interior-hero-top">
      <button class="interior-back" type="button" @click="emit('back')">
        <span aria-hidden="true">←</span> {{ backLabel }}
      </button>
      <slot name="actions" />
    </div>
    <div class="interior-hero-copy">
      <h1>{{ title }}</h1>
      <p v-if="description">{{ description }}</p>
    </div>
  </header>
</template>
