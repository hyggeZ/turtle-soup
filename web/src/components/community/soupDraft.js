// 事实表随草稿保存，去掉空白的编辑行后再提交给发布或质检接口。
export const truthLimits = { facts: 8, factText: 240, alternatives: 4, alternativeText: 500 }

export function copyTruth(truth) {
  return {
    facts: (truth?.facts || []).map(({ text, required }) => ({ text, required })),
    alternatives: [...(truth?.alternatives || [])],
  }
}

export function prepareTruth(truth) {
  return {
    facts: truth.facts.map(({ text, required }) => ({ text: text.trim(), required })).filter(fact => fact.text),
    alternatives: truth.alternatives.map(text => text.trim()).filter(Boolean),
  }
}

export function truthProblem(truth) {
  const { facts, alternatives } = truth
  if (facts.some(fact => [...fact.text].length > truthLimits.factText)) return '每条事实最多 240 字。'
  if (new Set(facts.map(fact => fact.text)).size < facts.length) return '事实不能重复。'
  if (alternatives.some(text => [...text].length > truthLimits.alternativeText)) return '每条等价表述最多 500 字。'
  if ((facts.length || alternatives.length) && !facts.some(fact => fact.required)) return '请至少选中一条必须还原的事实。'
  return ''
}
