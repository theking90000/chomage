import { ArrowDown, ArrowUp, ArrowUpDown } from 'lucide-react'
import { useFilters } from './filters'

type Comparable = string | number

export function ordered<T>(
  items: T[],
  sort: string | null,
  fields: Record<string, (item: T) => Comparable>,
) {
  if (!sort) return items
  const descending = sort.startsWith('-')
  const field = descending ? sort.slice(1) : sort
  const select = fields[field]
  if (!select || !Object.hasOwn(fields, field)) return items
  const by = new Intl.Collator('en', { numeric: true, sensitivity: 'base' })
  return items.toSorted((a, b) => {
    const x = select(a),
      y = select(b)
    const result =
      typeof x === 'number' && typeof y === 'number' ? x - y : by.compare(String(x), String(y))
    return descending ? -result : result
  })
}

export function Sort({ by, children }: { by: string; children: string }) {
  const { query, update } = useFilters()
  const current = query.get('sort')
  const ascending = current === by
  const descending = current === '-' + by
  const action = ascending ? 'descending' : descending ? 'default order' : 'ascending'
  const Icon = ascending ? ArrowUp : descending ? ArrowDown : ArrowUpDown
  return (
    <button
      className="sortColumn"
      aria-label={'Sort by ' + children + ', ' + action}
      title={'Sort by ' + children + ', ' + action}
      aria-pressed={ascending || descending}
      onClick={() => update({ sort: ascending ? '-' + by : descending ? undefined : by })}
    >
      {children}
      <Icon size={12} />
    </button>
  )
}
