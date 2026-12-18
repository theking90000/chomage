export interface Change {
  type: 'removed' | 'added' | 'context'
  text: string
}

const lines = (text: string) => text.match(/[^\n]*\n|[^\n]+$/g) ?? []

// Bound memory for large replacements. Small regions use a longest common
// subsequence to distinguish separate edits from unchanged lines.
export function diff(before: string, after: string) {
  const a = lines(before)
  const b = lines(after)
  let prefix = 0
  let suffix = 0
  while (prefix < a.length && a[prefix] === b[prefix]) prefix++
  while (suffix < Math.min(a.length, b.length) - prefix &&
    a[a.length - suffix - 1] === b[b.length - suffix - 1]) suffix++
  const from = a.slice(prefix, a.length - suffix)
  const to = b.slice(prefix, b.length - suffix)
  const changes: Change[] = []
  function line(type: Change['type'], text: string) {
    if (!text) return
    const marker = { removed: '− ', added: '+ ', context: '  ' }[type]
    const formatted = marker + text.replace(/\n(?!$)/g, '\n' + marker)
    changes.push({ type, text: formatted.endsWith('\n') ? formatted : formatted + '  [no final newline]\n' })
  }
  line('context', a.slice(Math.max(prefix - 2, 0), prefix).join(''))
  if (!to.length || !from.length || from.length * to.length > 200_000 || from.length + to.length > 2000) {
    line('removed', from.join(''))
    line('added', to.join(''))
  } else {
    const common = Array.from({ length: from.length + 1 }, () => new Uint16Array(to.length + 1))
    for (let i = from.length - 1; i >= 0; i--) {
      for (let j = to.length - 1; j >= 0; j--) {
        common[i][j] = from[i] === to[j] ? 1 + common[i + 1][j + 1] : Math.max(common[i][j + 1], common[i + 1][j])
      }
    }
    let i = 0
    let j = 0
    while (i < from.length || j < to.length) {
      if (from[i] === to[j]) { line('context', from[i]); i++; j++ }
      else if (j === to.length || i < from.length && common[i + 1][j] >= common[i][j + 1]) line('removed', from[i++])
      else line('added', to[j++])
    }
  }
  line('context', a.slice(a.length - suffix, a.length - suffix + 2).join(''))
  return changes
}
