<script setup>
import { computed } from 'vue'
import AgentDialog from './AgentDialog.vue'
import Icon from './AgentIcon.vue'
import { changes } from './changes'

const props = defineProps({ draft:Object, state:Object, kind:String, disabled:Boolean })
defineEmits(['close', 'confirm'])
const rows = computed(() => changes(props.draft, props.state.result, props.kind))
const title = computed(() => props.kind === 'hints' ? '更新分级提示？'
  : rows.value.length === 1 && rows.value[0].label === '汤底' && !rows.value[0].removed
    ? '把这条线索补进汤底？' : '把建议稿填入编辑器？')
</script>

<template>
  <AgentDialog :title="title" :caption="'REVIEW　/　' + state.runId" @close="$emit('close')">
    <p>{{ rows.length ? '只更新下列内容。确认后仍可编辑，题目不会自动发布。' : '内容与当前草稿一致，无需更改。' }}</p>
    <section v-for="row in rows" :key="row.label" class="diff">
      <div class="sub"><Icon :name="row.icon" /><h3>{{ row.label }}</h3>
        <span class="tag">{{ row.added ? row.removed ? '替换' : '新增' : '移除' }}</span>
      </div>
      <p>{{ row.prefix }}<del v-if="row.removed">{{ row.removed }}</del><ins v-if="row.added">{{ row.added }}</ins>{{ row.suffix }}</p>
    </section>
    <footer>
      <button type="button" class="secondary" @click="$emit('close')">继续修改</button>
      <button type="button" class="primary" :disabled="!rows.length || disabled" @click="$emit('confirm')"><Icon name="check" />填入编辑器</button>
    </footer>
  </AgentDialog>
</template>
