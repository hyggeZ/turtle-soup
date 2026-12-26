<script setup>
import { computed, ref, watch } from 'vue'
import Icon from './AgentIcon.vue'
import AgentDialog from './AgentDialog.vue'

const props = defineProps({ skill: String, state: Object, draft: Object, busy: Boolean, canApply: Boolean })
defineEmits(['run', 'compare', 'back'])
const result = computed(() => props.state.result)
const proposal = computed(() => result.value?.proposal)
const reference = ref(null)
const selected = ref(0)
const hintLabels = ['方向', '追问', '线索']
watch(result, () => { selected.value = 0; reference.value = null })
</script>

<template>
  <div v-if="skill === 'compose'" class="grid start">
    <section class="paper brief padded">
      <div class="over">STORY BRIEF</div>
      <h2>从一个反常的动作开始</h2>
      <div class="sub"><Icon name="pen" :size="21" /><h3><label for="compose-task">创作要求</label></h3></div>
      <textarea id="compose-task" v-model="state.task" class="prompt" maxlength="1000" :disabled="busy"
        placeholder="比如，雨已经停了，站台上还有人在反复撑伞。帮我想一个现实中说得通的原因。" />
      <div class="sub"><Icon name="search" :size="21" /><h3><label for="compose-query">公开参考检索词</label></h3><small>选填</small></div>
      <input id="compose-query" v-model="state.query" class="searchbox" maxlength="160" placeholder="车站、约定的信号" :disabled="busy" />
      <small class="note"><Icon name="lock" :size="16" />在公开题面中查找参考，不检索其他作者的汤底。</small>
      <div class="spacer"></div>
      <div class="thread">
        <div class="sub"><Icon name="idea" :size="21" /><h3>构思方向</h3></div>
        <p>{{ result?.advice || '试着描述故事发生的地点、人物和不合常理的细节。助手会结合当前草稿构思新题。' }}</p>
        <details v-if="result?.references?.length"><summary>引用的公开题面</summary>
          <p v-for="item in result.references" :key="item.id">{{ item.title }} · #{{ item.id }}　{{ item.surface }}</p>
        </details>
      </div>
      <div class="spacer"></div>
      <button type="button" class="secondary" :disabled="busy || !state.task.trim()" @click="$emit('run')">
        <Icon :name="result ? 'retry' : 'magic'" />{{ busy ? '正在构思…' : result ? '再构思一版' : '生成题稿' }}
      </button>
    </section>
    <section class="paper draft">
      <div class="cover"><div class="case">STORY PROPOSAL <template v-if="result"> / #{{ state.runId }}</template></div>
        <h2>{{ proposal?.title || '新题草稿' }}</h2>
      </div>
      <div class="padded">
        <div class="sub"><Icon name="eye" :size="21" /><h3>汤面</h3></div>
        <p>{{ proposal?.surface || (result ? '本次未生成完整题稿，请补充要求后重试。' : '生成后在这里预览玩家看到的故事。') }}</p>
        <div class="sub"><Icon name="lock" :size="21" /><h3>汤底</h3></div>
        <p>{{ proposal?.answer || '完整真相仅供作者核对。' }}</p>
        <div class="spacer"></div>
        <footer>
          <small class="note"><Icon name="pen" :size="16" />填入后可以继续修改。</small>
          <button v-if="result?.hints?.length" type="button" class="text" :disabled="!canApply" @click="$emit('compare','hints')">填入提示栏</button>
          <button type="button" class="primary" :disabled="!proposal || !canApply" @click="$emit('compare','draft')">填入编辑器<Icon name="right" /></button>
        </footer>
      </div>
    </section>
  </div>
  <div v-else-if="skill === 'reference'" class="grid">
    <section class="paper padded results">
      <div class="over">PUBLIC ARCHIVE</div>
      <h2>在题库里找灵感</h2>
      <div class="searchbox">
        <Icon name="search" :size="21" />
        <input v-model="state.query" aria-label="公开参考检索词" placeholder="车站、约定的信号、重复动作" maxlength="160" :disabled="busy"
          @keydown.enter.prevent="!$event.isComposing && $emit('run')" />
        <button type="button" class="solid" :disabled="busy || !state.query.trim()" @click="$emit('run')">{{ busy ? '检索中…' : '检索' }}</button>
      </div>
      <small class="note"><Icon name="lock" :size="16" />检索只用上方关键词，不附带草稿。</small>
      <div class="row"><b>引用的公开题面</b><small v-if="result">共 {{ result.references.length }} 条</small></div>
      <p v-if="!result?.references.length" class="empty">{{ busy ? '正在检索公开题面…' : result ? '没有可引用的题面，换个关键词试试。' : '输入可公开的关键词，查找相关题面。' }}</p>
      <button v-for="(item,n) in result?.references" :key="item.id" type="button" class="result"
        :class="{chosen:selected===n}" @click="selected=n; reference=item">
        <div class="thumb" :class="'t'+n%3"></div>
        <div><h3>{{ item.title }} <small>#{{ item.id }}</small></h3><p>{{ item.surface }}</p></div><Icon name="next" />
      </button>
    </section>
    <aside class="paper reading">
      <div class="photo"></div>
      <div class="padded">
        <div class="byline"><Icon name="magic" :size="21" />创作助手 <small v-if="result">任务 #{{ state.runId }}</small></div>
        <h2>{{ result ? '参考题面分析' : '从题面中找灵感' }}</h2>
        <p>{{ result?.advice || '查找相似的故事，看看其他作者如何安排线索和反转。' }}</p>
        <div class="idea">
          <div class="sub"><Icon name="idea" :size="21" /><h3>换个写法</h3></div>
          <p>保留让你感兴趣的叙事手法，换个场景或观察者，写出新的因果关系。</p>
        </div>
        <div class="spacer"></div>
        <button type="button" class="secondary" @click="$emit('back')"><Icon name="left" />回到草稿</button>
      </div>
    </aside>
    <AgentDialog v-if="reference" :title="reference.title" :caption="'PUBLIC ARCHIVE / #' + reference.id" @close="reference=null">
      <p>{{ reference.surface }}</p>
      <footer><button type="button" class="secondary" @click="reference=null">返回列表</button></footer>
    </AgentDialog>
  </div>
  <div v-else class="grid hints">
    <section class="paper padded">
      <div class="row"><div class="sub"><Icon name="magic" :size="21" /><h3>分级提示建议</h3></div><small v-if="result">任务 #{{ state.runId }}</small></div>
      <p class="intro">{{ result?.advice || '从提问方向到关键线索，逐级缩小推理范围。' }}</p>
      <template v-if="result?.hints?.length">
        <button v-for="(hint,n) in result.hints" :key="n" type="button" class="hint" :class="{focus:n===selected}" :aria-pressed="n===selected" @click="selected=n">
          <span class="row"><b><em>0{{ n+1 }}</em>{{ hintLabels[n] }}</b><span v-if="n===selected" class="tag">预览中</span><Icon v-else name="eye" /></span>
          <span class="hint-copy">{{ hint }}</span>
        </button>
        <details><summary>调整提示要求</summary><textarea v-model="state.task" class="prompt" maxlength="1000" aria-label="提示要求" :disabled="busy" /></details>
      </template>
      <template v-else>
        <label for="hint-task">提示要求（选填）</label>
        <textarea id="hint-task" v-model="state.task" class="prompt" rows="4" maxlength="1000" :disabled="busy" placeholder="例如，第一档只引导玩家观察时间，最后一档再给关键线索。" />
        <p v-if="!draft.surface || !draft.answer" class="report-error">请先在工作台填写汤面和汤底。</p>
        <p v-else-if="result" class="report-error">本次没有生成分级提示，请调整要求后重试。</p>
      </template>
      <div class="spacer"></div>
      <footer>
        <button type="button" class="secondary" :disabled="busy || !draft.surface || !draft.answer" @click="$emit('run')">
          <Icon name="retry" />{{ busy ? '正在生成…' : result ? '重新生成' : '生成分级提示' }}
        </button>
        <button type="button" class="primary" :disabled="!result?.hints?.length || !canApply" @click="$emit('compare','hints')">填入提示栏<Icon name="right" /></button>
      </footer>
    </section>
    <aside class="paper trial">
      <div class="cover"><div class="case">PLAYER VIEW</div><h2>{{ draft.title || '未命名题目' }}</h2></div>
      <div class="padded">
        <div class="sub"><Icon name="eye" :size="21" /><h3>玩家视角</h3></div>
        <p>{{ draft.surface || '还没有填写汤面。' }}</p>
        <div v-if="result?.hints?.length" class="idea">
          <div class="sub"><Icon name="idea" :size="21" /><h3>第 {{ selected+1 }} 条提示</h3></div>
          <p>{{ result.hints[selected] }}</p>
        </div>
        <div class="spacer"></div>
        <small class="note"><Icon name="lock" :size="16" />预览只显示汤面和当前提示。</small>
      </div>
    </aside>
  </div>
</template>
