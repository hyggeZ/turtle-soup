<script setup>
// 发布与编辑共用表单，编辑时保存打开草稿所用的版本。
import { computed, nextTick, onUnmounted, reactive, ref, watch } from 'vue'
import { request, send } from '../../api'
import ConfirmDialog from '../shared/ConfirmDialog.vue'
import Icon from '../creator/AgentIcon.vue'
import AgentHeader from '../creator/AgentHeader.vue'
import AgentDialog from '../creator/AgentDialog.vue'
import CreatorWorkspace from '../creator/CreatorWorkspace.vue'
import DraftText from '../creator/DraftText.vue'
import SoupDraftQA from './SoupDraftQA.vue'
import SoupTruthEditor from './SoupTruthEditor.vue'
import { copyTruth, prepareTruth, truthProblem } from './soupDraft'
import { usePublishCooldown } from './usePublishCooldown'

const props = defineProps({ editId: { type: Number, default: 0 }, userId: { type: Number, required: true } })
const emit = defineEmits(['created', 'saved', 'cancel'])
const { seconds, blocked, remember } = usePublishCooldown('soup', () => props.userId)
function emptyForm() {
  return { title: '', surface: '', answer: '', genre: '本格', difficulty: 3, horror: 0, truth: copyTruth() }
}

const form = reactive(emptyForm())
const draft = computed(() => ({ ...form, truth: prepareTruth(form.truth) }))
const problem = computed(() => truthProblem(draft.value.truth))
const titleInput = ref(null)
const error = ref('')
const busy = ref(false)
const loading = ref(false)
const ready = ref(true)
const version = ref(0)
const conflict = ref(false)
const latest = ref(null)
const latestError = ref('')
const loadingLatest = ref(false)
const confirmReplace = ref(false)
const preview = ref(false)
const hintsOpen = ref(false)
const appliedNotice = ref('')
let loadKey = 0

async function readSoup(id) {
  const soup = await request(`/api/soups/${id}`, { cache: 'no-store' })
  if (typeof soup.answer !== 'string') throw new Error('无法读取汤底，请确认登录的是题目作者账号')
  if (!Number.isSafeInteger(soup.version) || soup.version < 1) throw new Error('无法读取题目版本，请重新读取')
  return soup
}

function applySoup(soup) {
  Object.assign(form, {
    title: soup.title, surface: soup.surface, answer: soup.answer,
    genre: soup.genre, difficulty: soup.difficulty, horror: soup.horror,
    truth: copyTruth(soup.truth),
  })
  version.value = soup.version
}

async function load() {
  const key = ++loadKey
  const id = props.editId
  Object.assign(form, emptyForm())
  version.value = 0
  busy.value = false
  conflict.value = false
  latest.value = null
  latestError.value = ''
  loadingLatest.value = false
  confirmReplace.value = false
  preview.value = false
  hintsOpen.value = false
  appliedNotice.value = ''
  error.value = ''
  ready.value = !id
  loading.value = !!id
  if (!id) return

  try {
    const soup = await readSoup(id)
    if (key !== loadKey) return
    applySoup(soup)
    ready.value = true
  } catch (cause) {
    if (key === loadKey) error.value = cause.message
  } finally {
    if (key === loadKey) loading.value = false
  }
}

async function submit() {
  const id = props.editId
  const userId = props.userId
  if (busy.value || loading.value || !ready.value || conflict.value || (!id && blocked(userId))) return
  if (problem.value) {
    error.value = problem.value
    return
  }
  const key = loadKey
  busy.value = true
  error.value = ''
  try {
    const path = id ? `/api/soups/${id}` : '/api/soups'
    const body = id ? { ...draft.value, version: version.value } : draft.value
    const result = await send(path, id ? 'PATCH' : 'POST', body)
    if (key === loadKey) emit(id ? 'saved' : 'created', result.id)
  } catch (cause) {
    if (!id && remember(userId, cause)) return
    if (key !== loadKey) return
    if (id && cause.status === 409 && cause.code === 'SOUP_VERSION_CONFLICT') {
      conflict.value = true
      return
    }
    error.value = cause.message
  } finally {
    if (key === loadKey) busy.value = false
  }
}

// 读取新版只更新预览，作者确认替换时才更新草稿和编辑版本。
async function viewLatest() {
  if (!conflict.value || loadingLatest.value) return
  const key = loadKey
  loadingLatest.value = true
  latestError.value = ''
  latest.value = null
  try {
    const soup = await readSoup(props.editId)
    if (key === loadKey) latest.value = soup
  } catch (cause) {
    if (key === loadKey) latestError.value = cause.message
  } finally {
    if (key === loadKey) loadingLatest.value = false
  }
}

function replaceDraft() {
  if (!conflict.value || !latest.value) return
  applySoup(latest.value)
  latest.value = null
  conflict.value = false
  nextTick(() => titleInput.value?.focus())
}

function useHints(hints) {
  form.truth.hints = [...hints]
  hintsOpen.value = true
  appliedNotice.value = '已填入提示，请检查剧透程度。'
}
function applyProposal({ title, surface, answer }) {
  Object.assign(form, { title, surface, answer })
  appliedNotice.value = '已填入建议稿。请核对原有判定依据和玩家提示。'
}
const settings = [
  { key: 'genre', label: '类型', options: ['本格', '变格'] },
  { key: 'difficulty', label: '难度', options: ['入门', '简单', '中等', '困难', '极难'] },
  { key: 'horror', label: '恐怖程度', options: ['无', '微弱', '轻度', '中度', '强烈', '极强'] },
]

watch(() => props.editId, load, { immediate: true })
onUnmounted(() => { loadKey++ })
</script>

<template>
  <main class="agent-ui studio">
    <div class="agent-view">
      <template v-if="!ready">
        <AgentHeader title="创作工作台" back="返回题目" @back="emit('cancel')" />
        <p v-if="loading" class="feedback" role="status">正在读取题目…</p>
        <div v-if="error" class="feedback" role="alert">{{ error }} <button type="button" @click="load">重新读取</button></div>
      </template>
      <CreatorWorkspace v-else :key="editId" :draft="draft" :saving="busy" @apply="applyProposal" @use-hints="useHints">
        <template #header>
          <AgentHeader title="创作工作台" :back="editId ? '返回题目' : '返回首页'" @back="emit('cancel')">
            <small class="unpub"><Icon name="pen" :size="15" /> {{ editId ? '编辑题目' : '草稿' }}</small>
            <button type="button" class="outline preview" aria-label="预览" @click="preview = true"><Icon name="eye" /><span>预览</span></button>
            <button type="submit" form="publish-soup" class="primary" :disabled="busy || conflict || (!editId && seconds > 0)">
              {{ busy ? '正在保存…' : editId ? '保存修改' : '发布题目' }} <Icon name="external" :size="17" />
            </button>
          </AgentHeader>
          <p v-if="!editId && seconds" class="feedback" role="status">请在 {{ seconds }} 秒后重试</p>
          <p v-if="error" class="feedback" role="alert">{{ error }}</p>
          <div v-if="appliedNotice" class="feedback row" role="status">{{ appliedNotice }}<button type="button" aria-label="关闭提示" @click="appliedNotice = ''"><Icon name="close" /></button></div>
        <div v-if="conflict" class="game-ui editor-conflict">
          <p class="game-feed-error" role="alert">题目已被更新，当前草稿已保留。</p>
          <button type="button" class="game-stamp game-stamp--paper game-stamp--small" :disabled="loadingLatest" @click="viewLatest">
            {{ loadingLatest ? '正在读取最新版本…' : '查看最新版本' }}
          </button>
          <p v-if="latestError" class="game-feed-error" role="alert">{{ latestError }}</p>
          <section v-if="latest" class="game-paper-panel editor-latest" aria-labelledby="latest-soup-heading">
            <h2 id="latest-soup-heading">最新版本</h2>
            <dl>
              <dt>标题</dt><dd>{{ latest.title }}</dd>
              <dt>汤面</dt><dd>{{ latest.surface }}</dd>
              <dt>汤底</dt><dd>{{ latest.answer }}</dd>
              <dt>题目设置</dt><dd>{{ latest.genre }} · 难度 {{ latest.difficulty }} · 恐怖程度 {{ latest.horror }}</dd>
              <dt>主持判定依据</dt>
              <dd v-if="latest.truth?.facts?.length">
                <ul><li v-for="(fact, index) in latest.truth.facts" :key="index">{{ fact.required ? '必须还原' : '补充事实' }} · {{ fact.text }}</li></ul>
              </dd>
              <dd v-else>未填写</dd>
              <template v-if="latest.truth?.alternatives?.length">
                <dt>等价表述</dt>
                <dd><ul><li v-for="(text, index) in latest.truth.alternatives" :key="index">{{ text }}</li></ul></dd>
              </template>
            </dl>
            <button type="button" class="game-stamp game-stamp--paper game-stamp--small" @click="confirmReplace = true">用最新版本替换草稿</button>
          </section>
        </div>

        </template>
        <template #default="{ annotations }">
          <form id="publish-soup" class="paper manuscript" @submit.prevent="submit">
            <div class="cover">
              <div class="case">MYSTERY &nbsp;/&nbsp; {{ editId ? '#' + editId : 'DRAFT' }}</div>
              <h2><label class="title-label"><span aria-hidden="true">{{ form.title || '给故事起个名字' }}</span>
                <input ref="titleInput" v-model.trim="form.title" aria-label="标题" maxlength="80" placeholder="给故事起个名字" autocomplete="off" required />
                <Icon name="pen" :size="21" />
              </label></h2>
            </div>
            <div class="settings">
              <label v-for="s in settings" :key="s.key">{{ s.label }}
                <span class="select">
                  <select v-model="form[s.key]" :aria-label="s.label">
                    <option v-for="(label, n) in s.options" :key="label" :value="s.key === 'genre' ? label : s.key === 'difficulty' ? n+1 : n">{{ label }}</option>
                  </select>
                  <Icon name="down" :size="14" />
                </span>
              </label>
            </div>
            <div class="writing">
              <div class="sub"><Icon name="eye" :size="21" /><h3><label for="soup-surface">汤面</label></h3><small>玩家可见</small></div>
              <DraftText id="soup-surface" v-model="form.surface" :annotations="annotations" maxlength="2000" placeholder="写下故事的反常之处，给玩家留下线索。" />
              <div class="sub"><Icon name="lock" :size="21" /><h3><label for="soup-answer">汤底</label></h3><small>含谜底</small></div>
              <DraftText id="soup-answer" v-model="form.answer" :annotations="annotations" maxlength="5000" placeholder="写下完整真相，解释每个关键细节。" />
              <div class="spacer"></div>
              <div>
                <button type="button" class="sub disclosure" :aria-expanded="hintsOpen" @click="hintsOpen = !hintsOpen">
                  <Icon name="idea" :size="21" /><strong>分级提示</strong>
                  <small>{{ draft.truth.hints?.length ? '已填写 ' + draft.truth.hints.length + ' 条' : '选填，最多 3 条' }}</small>
                  <span class="spacer"></span><Icon :name="hintsOpen ? 'up' : 'down'" />
                </button>
                <div v-if="hintsOpen" class="hint-fields">
                  <p class="note">按方向、追问、线索的顺序填写，玩家主动选择后才可查看。</p>
                  <div v-for="(_, index) in form.truth.hints || []" :key="index">
                    <div class="row"><label :for="'hint-'+index">第 {{ index+1 }} 档</label>
                      <button type="button" class="text" @click="form.truth.hints.splice(index, 1)">移除此档</button>
                    </div>
                    <textarea :id="'hint-'+index" v-model="form.truth.hints[index]" rows="2" maxlength="180" />
                  </div>
                  <button type="button" class="secondary" :disabled="form.truth.hints?.length >= 3" @click="(form.truth.hints ||= []).push('')"><Icon name="plus" />添加一档</button>
                </div>
              </div>
            </div>
          </form>
        </template>
        <template #extras>
          <div class="game-ui form-tools">
            <SoupTruthEditor v-model="form.truth" />
            <SoupDraftQA :draft="draft" :problem="problem" />
          </div>
        </template>
      </CreatorWorkspace>
      <AgentDialog v-if="preview" caption="PLAYER VIEW" :title="form.title || '未命名题目'" @close="preview = false">
        <div class="diff">
          <div class="sub"><Icon name="eye" /><h3>汤面</h3></div>
          <p>{{ form.surface || '还没有填写汤面。' }}</p>
        </div>
        <small class="note"><Icon name="lock" :size="16" />玩家预览不显示汤底和主持判定依据。</small>
        <footer><button type="button" class="secondary" @click="preview = false">返回修改</button></footer>
      </AgentDialog>
    </div>
    <ConfirmDialog v-model:open="confirmReplace" title="用最新版本替换草稿？" message="当前未保存的修改会被丢弃。" confirm-text="确认替换" cancel-text="保留草稿" danger @confirm="replaceDraft" />
  </main>
</template>

<style scoped>
.editor-conflict { margin: 0 0 22px; }
.editor-conflict .game-feed-error { margin: 0 0 10px; }
.editor-conflict button + .game-feed-error { margin: 10px 0 0; }
.editor-latest { margin-top: 15px; padding: 20px; }
.editor-latest h2 { margin: 0; font-size: 20px; }
.editor-latest dl { margin: 10px 0 15px; }
.editor-latest dt { margin-top: 9px; font-weight: 750; }
.editor-latest dd { margin: 3px 0 0; white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
