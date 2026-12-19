import { iconForProvider } from './integrations'
import type { Snapshot } from '@/data'

export function IntegrationIcons({ items }: { items: Snapshot['providers'] }) {
  return (
    <span className="row itgs">
      {items.length
        ? items.map(({ type, name, description }) => {
            const Icon = iconForProvider(type)
            const label = name + ' · ' + description
            return (
              <span key={type} title={label} role="img" aria-label={label}>
                <Icon size={16} />
              </span>
            )
          })
        : '—'}
    </span>
  )
}
