<script setup>
import Icon from '../creator/AgentIcon.vue'
defineProps({ items: Array })
</script>

<template>
  <section class="metrics" aria-label="任务汇总">
    <div v-for="[label,value,unit,icon] in items" :key="label">
      <span><Icon :name="icon" :size="17" />{{ label }}</span>
      <b>{{ value }}</b> <small>{{ unit }}</small>
    </div>
  </section>
</template>
