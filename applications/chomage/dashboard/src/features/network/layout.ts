import type { HTTPRoute } from './model'
import type { Stop, TrafficPath } from './traffic'

// Horizontal coordinates are in SVG viewBox units. HTML controls use percentages
// of the same canvas. Vertical spacing stays at a readable fixed row height.
export const canvasWidth = 1100
const step = 76
export const columns = [
  { id: 'domain', heading: 'Domains', label: 'Domain', x: 0, width: 162 },
  { id: 'record', heading: 'DNS records', label: 'DNS record', x: 208, width: 181 },
  { id: 'distribution', heading: 'Distribution', label: 'Distribution', x: 440, width: 173 },
  { id: 'ingress', heading: 'Ingress nodes', label: 'Ingress', x: 681, width: 161 },
  { id: 'application', heading: 'Applications', label: 'Application', x: 933, width: 167 },
] as const

type Column = (typeof columns)[number]

interface Card {
  column: Column
  stop: Stop
  routes: HTTPRoute[]
  rowSum: number
  y: number
}

interface Connection {
  from: Card
  to: Card
  privateDNS: boolean
  routes: HTTPRoute[]
}

function position(cards: Card[], height: number, pathCount: number) {
  // Put shared stops near the center of the paths they serve, spreading parallel
  // branches symmetrically. Reserve a full row for each remaining card below.
  for (const card of cards) {
    const average = card.rowSum / card.routes.length
    card.y = height / 2 + (average - (pathCount - 1) / 2) * step
  }
  cards.sort((a, b) => a.y - b.y)
  const overlaps = new Map<number, Card[]>()
  for (const card of cards) {
    const group = overlaps.get(card.y) ?? []
    group.push(card)
    overlaps.set(card.y, group)
  }
  for (const [center, group] of overlaps) {
    const coverage = Math.max(...group.map((card) => card.routes.length))
    const gap = Math.min(1.75, Math.max(1, coverage / group.length)) * step
    group.forEach((card, index) => {
      card.y = center + (index - (group.length - 1) / 2) * gap
    })
  }
  let minimum = step / 2 + 2
  cards.forEach((card, index) => {
    const maximum = height - step * (cards.length - index - 0.5) - 2
    card.y = Math.min(maximum, Math.max(minimum, card.y))
    minimum = card.y + step
  })
}

export function linkShape({ from, to }: Connection) {
  const x = from.column.x + from.column.width
  const end = to.column.x
  const inset = (end - x) * 0.47
  return (
    'M' +
    x +
    ' ' +
    from.y +
    ' C' +
    (x + inset) +
    ' ' +
    from.y +
    ' ' +
    (end - inset) +
    ' ' +
    to.y +
    ' ' +
    end +
    ' ' +
    to.y
  )
}

export function layout(paths: TrafficPath[]) {
  const wires = new Map<string, Connection>()
  const groups = columns.map((column) => ({ column, byKey: new Map<string, Card>() }))
  paths.forEach(({ route, steps, privateDNS }, row) => {
    let previous: Card[] = []
    for (const { column, byKey } of groups) {
      const current: Card[] = []
      for (const stop of steps[column.id]) {
        let card = byKey.get(stop.key)
        if (!card) {
          card = { column, stop, routes: [], rowSum: 0, y: 0 }
          byKey.set(stop.key, card)
        }
        card.routes.push(route)
        card.rowSum += row
        current.push(card)
        for (const from of previous) {
          const key = JSON.stringify([column.id, from.stop.key, stop.key, privateDNS])
          const wire = wires.get(key)
          if (wire) wire.routes.push(route)
          else wires.set(key, { from, to: card, privateDNS, routes: [route] })
        }
      }
      previous = current
    }
  })
  const height = Math.max(3, paths.length, ...groups.map((group) => group.byKey.size)) * step + 4
  const lanes = groups.map(({ column, byKey }) => {
    const cards = [...byKey.values()]
    position(cards, height, paths.length)
    return { column, cards }
  })
  return { height, lanes, wires: [...wires.entries()] }
}
