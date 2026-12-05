<script setup>
// 作者自行维护判定事实和可接受的等价表述。
import { nextTick, ref, useId } from 'vue'
import { truthLimits } from './soupDraft'

const truth = defineModel({ type: Object, required: true })
const headingId = useId()
const factList = ref(null)
const alternativeList = ref(null)

function focusNew(list) {
  nextTick(() => [...(list.value?.querySelectorAll('textarea') || [])].at(-1)?.focus())
}

function addFact() {
  truth.value.facts.push({ text: '', required: true })
  focusNew(factList)
}

function addAlternative() {
  truth.value.alternatives.push('')
  focusNew(alternativeList)
}
</script>

<template>
  <section class="game-paper-panel truth-editor" :aria-labelledby="headingId">
    <h2 :id="headingId">主持判定依据 <small>选填</small></h2>
    <p class="game-field-help">写下汤底中的关键事实，勾选玩家完整还原时必须说到的内容。</p>
    <div class="truth-section">
      <div ref="factList" class="truth-list">
        <div v-for="(fact, index) in truth.facts" :key="index" class="truth-row">
          <label class="game-field">事实 {{ index + 1 }}
            <textarea v-model="fact.text" rows="2" :maxlength="truthLimits.factText * 2" placeholder="写下一条可以单独核对的事实" />
          </label>
          <div class="truth-actions">
            <label class="truth-check"><input v-model="fact.required" type="checkbox" :aria-label="`事实 ${index + 1} 必须还原`" />必须还原</label>
            <button type="button" class="game-text-link" :aria-label="`移除事实 ${index + 1}`" @click="truth.facts.splice(index, 1)">移除</button>
          </div>
        </div>
      </div>
      <button type="button" class="game-stamp game-stamp--paper game-stamp--small" :disabled="truth.facts.length >= truthLimits.facts" @click="addFact">
        添加事实
      </button>
    </div>
    <div class="truth-section">
      <div ref="alternativeList" class="truth-list">
        <div v-for="(_, index) in truth.alternatives" :key="index" class="truth-row">
          <label class="game-field">等价表述 {{ index + 1 }}
            <textarea v-model="truth.alternatives[index]" rows="2" :maxlength="truthLimits.alternativeText * 2" placeholder="写下同一真相的另一种说法" />
          </label>
          <div class="truth-actions">
            <button type="button" class="game-text-link" :aria-label="`移除等价表述 ${index + 1}`" @click="truth.alternatives.splice(index, 1)">移除</button>
          </div>
        </div>
      </div>
      <button type="button" class="game-stamp game-stamp--paper game-stamp--small" :disabled="truth.alternatives.length >= truthLimits.alternatives" @click="addAlternative">
        添加等价表述
      </button>
    </div>
  </section>
</template>

<style scoped>
.truth-editor { margin-top: 22px; padding: clamp(18px, 3vw, 28px); }
.truth-editor h2 { margin: 0; font-size: 20px; }
.truth-editor small { color: #80645f; font-size: 12px; font-weight: 500; }
.truth-section { margin-top: 16px; }
.truth-list { display: grid; gap: 12px; }
.truth-list:not(:empty) { margin-bottom: 12px; }
.truth-row { display: grid; gap: 7px; }
.truth-actions { display: flex; align-items: center; justify-content: flex-end; gap: 16px; flex-wrap: wrap; }
.truth-check { display: inline-flex; align-items: center; gap: 6px; margin-right: auto; font-size: 13px; }
</style>
