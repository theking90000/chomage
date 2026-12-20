import { useState } from 'react'
import type { Snapshot } from '@/data'

// Shared by the alert list and shell badge. Ignore alerts that have since resolved.
export function useAcknowledgements(alerts: Snapshot['alerts']) {
  const [seen, setSeen] = useState(new Set<string>())
  const acknowledged = new Set(alerts.filter((a) => seen.has(a.id)).map((a) => a.id))
  function toggle(id: string) {
    setSeen((previous) => {
      const next = new Set(previous)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }
  return { acknowledged, toggle }
}
