<script setup>
defineProps({
  title: { type: String, required: true },
  description: { type: String, default: '' },
  status: { type: String, default: '' },
  backLabel: { type: String, default: '返回首页' },
})

const emit = defineEmits(['back'])
</script>

<template>
  <header class="deduction-page-header">
    <div class="deduction-top">
      <span class="deduction-brand">海龟汤</span>
      <button class="deduction-link" type="button" @click="emit('back')">
        <span aria-hidden="true">←</span> {{ backLabel }}
      </button>
    </div>
    <div class="deduction-hero">
      <h1>{{ title }}</h1>
      <p v-if="description || status">
        <span v-if="description">{{ description }}</span>
        <span v-if="status" class="deduction-status">{{ status }}</span>
      </p>
      <slot />
    </div>
  </header>
</template>
