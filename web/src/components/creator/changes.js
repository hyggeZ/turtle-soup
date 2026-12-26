// 保留共同首尾，完整展示中间替换的内容。按 Unicode 码点比较，避免拆开代理对。
export function change(before = '', after = '') {
  const a = [...before], b = [...after]
  let start = 0, end = 0
  const limit = Math.min(a.length, b.length)
  while (start < limit && a[start] === b[start]) start++
  while (end < limit - start && a[a.length-1-end] === b[b.length-1-end]) end++
  return {
    prefix: a.slice(0, start).join(''), suffix: a.slice(a.length-end).join(''),
    removed: a.slice(start, a.length-end).join(''), added: b.slice(start, b.length-end).join(''),
  }
}

export function changes(draft, result, kind) {
  if (!result) return []
  const old = draft.truth?.hints || []
  const hints = result.hints || []
  const rows = kind === 'hints'
    ? Array.from({ length: Math.max(old.length, hints.length) }, (_, n) =>
        ['第 ' + (n + 1) + ' 档', 'idea', old[n], hints[n]])
    : [['标题', 'pen', draft.title, result.proposal?.title],
       ['汤面', 'eye', draft.surface, result.proposal?.surface],
       ['汤底', 'lock', draft.answer, result.proposal?.answer]]
  return rows.filter(([, , a, b]) => a !== b).map(([label, icon, a, b]) =>
    ({ label, icon, ...change(a, b) }))
}
