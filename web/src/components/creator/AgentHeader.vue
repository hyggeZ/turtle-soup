<script setup>
import Icon from './AgentIcon.vue'
defineProps({ title:String, back:String, href:String })
defineEmits(['back'])
</script>

<template>
  <header>
    <a v-if="href" class="back" :href="href" :aria-label="back"><Icon name="left" :size="17" /><span>{{ back }}</span></a>
    <button v-else type="button" class="back" :aria-label="back" @click="$emit('back')"><Icon name="left" :size="17" /><span>{{ back }}</span></button>
    <h1>{{ title }}</h1>
    <div class="actions"><slot /></div>
  </header>
</template>
