import { ChevronLeft, ChevronRight } from 'lucide-react'
import { useSearchParams } from 'react-router'
import { Empty, IconButton } from '@/ui'

type FilterChanges = Record<string, string | undefined>

export function useFilters() {
  const [query, setQuery] = useSearchParams()
  const text = query.get('q') ?? ''
  const term = text.trim().toLocaleLowerCase()

  function update(changes: FilterChanges, replace = false) {
    const next = new URLSearchParams(query)
    if (!('page' in changes)) next.delete('page')
    for (const [key, value] of Object.entries(changes)) {
      if (value) next.set(key, value)
      else next.delete(key)
    }
    setQuery(next, { replace, preventScrollReset: true })
  }

  return {
    text,
    query,
    update,
    search: (value: string) => update({ q: value }, true),
    matches: (value: string) => value.toLocaleLowerCase().includes(term),
  }
}

export function NoMatches({ onClear }: { onClear: () => void }) {
  return (
    <Empty>
      No matches. Try another name or filter.{' '}
      <button className="link" onClick={onClear}>
        Clear filters
      </button>
    </Empty>
  )
}

export function usePage<T>(items: T[], size: number) {
  const { query, update } = useFilters()
  const requested = Number(query.get('page'))
  const pages = Math.ceil(items.length / size)
  const page =
    pages && Number.isSafeInteger(requested) && requested > 0 ? Math.min(requested, pages) : 1
  const start = (page - 1) * size
  const go = (n: number) => {
    update({ page: n > 1 ? String(n) : undefined })
    window.scrollTo({ top: 0 })
  }
  return {
    visible: items.slice(start, start + size),
    pagination:
      pages > 1 ? (
        <nav className="row resourcePages" aria-label="Pagination">
          <IconButton
            icon={ChevronLeft}
            label="Previous page"
            disabled={page <= 1}
            onClick={() => go(page - 1)}
          />
          <small aria-live="polite">
            {page} of {pages}
          </small>
          <IconButton
            icon={ChevronRight}
            label="Next page"
            disabled={page >= pages}
            onClick={() => go(page + 1)}
          />
        </nav>
      ) : null,
  }
}
