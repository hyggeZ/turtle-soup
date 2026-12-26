import { computed, nextTick, onMounted, onUnmounted, reactive, ref } from 'vue'
import { request } from '../../api'

export function useCreator(props, emit) {
  const states = reactive(Object.fromEntries(['review','compose','reference','hints'].map(key => [
    key, { task: '', query: '', submitted: '', searched: '', votes: {}, snapshot: '', result: null, runId: null, error: '' },
  ])))
  const view = ref('review')
  const current = computed(() => states[view.value])
  const capabilities = ref(null)
  const loadError = ref('')
  const busy = ref(false)
  const pending = ref('')
  const stale = computed(() => !!current.value?.result && view.value !== 'reference' &&
    JSON.stringify(props.draft) !== current.value.snapshot)
  const lifetime = new AbortController()
  let controller

  async function load() {
    loadError.value = ''
    try {
      capabilities.value = await request('/api/creator/capabilities', { signal: lifetime.signal })
    } catch (err) {
      if (!lifetime.signal.aborted) loadError.value = err.message
    }
  }
  onMounted(load)
  onUnmounted(() => {
    lifetime.abort()
    controller?.abort()
  })

  function open(key) {
    if (busy.value) controller?.abort()
    pending.value = ''
    view.value = key
    window.scrollTo({ top: 0, behavior: 'instant' })
  }

  async function run() {
    const state = current.value
    const skill = view.value
    if (!state || !capabilities.value?.ready || busy.value) return
    if ((skill === 'hints' || skill === 'review') && (!props.draft.surface || !props.draft.answer)) return
    const defaults = {
      reference: '请检索并引用相关公开题面，分析它们的叙事手法和区别，给出原创建议。',
      hints: '请根据草稿设计三档提示，从方向、追问到线索，逐级增加信息，避免泄底。',
      review: '检查草稿中的因果与歧义，指出需要修改的原句，并给出完整建议稿。',
    }
    const task = state.task.trim() || defaults[skill]
    if (!task || (skill === 'reference' && !state.query.trim())) return
    const snapshot = JSON.stringify(props.draft)
    const searched = state.query.trim()
    busy.value = true
    state.error = ''
    controller = new AbortController()
    try {
      const response = await request('/api/creator/runs', {
        method: 'POST', signal: controller.signal, headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ skill, task, draft: skill === 'reference' ? {} : JSON.parse(snapshot),
          publicQuery: skill === 'hints' ? '' : state.query.trim() }),
      })
      if (lifetime.signal.aborted) return
      Object.assign(state, { result: response.result, runId: response.runId, snapshot, submitted: task, searched, votes: {} })
      if (skill === 'review') state.task = ''
    } catch (err) {
      state.error = err.name === 'AbortError' ? '已取消任务' : err.message
    } finally {
      busy.value = false
    }
  }

  async function apply() {
    if (!pending.value || stale.value || busy.value || props.saving) return
    const state = current.value
    if (pending.value === 'draft') emit('apply', state.result.proposal)
    else emit('use-hints', state.result.hints)
    pending.value = ''
    await nextTick()
    state.snapshot = JSON.stringify(props.draft)
    open('review')
  }

  return { states, view, current, capabilities, loadError, busy, pending, stale, load, open, run,
    cancel: () => controller?.abort(), apply }
}
