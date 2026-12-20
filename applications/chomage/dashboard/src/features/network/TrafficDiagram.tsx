import { useState, type CSSProperties } from 'react'
import { ChevronLeft, ChevronRight, Pencil } from 'lucide-react'
import { useData } from '@/data'
import { IconButton, Logo } from '@/ui'
import { type layout, canvasWidth, columns, linkShape } from './layout'
import type { EditorTarget } from './Editor'
import type { HTTPRoute } from './model'
import type { Stop, TrafficPath } from './traffic'

type Open = (target: EditorTarget) => void
type Highlight = { column: number; key: string }

function lighting(routes: HTTPRoute[], highlight: Set<string>) {
  if (!highlight.size) return {}
  return routes.some((route) => highlight.has(route.id)) ? { 'data-lit': true } : { 'data-muted': true }
}

interface StopProps {
  stop: Stop
  routes: HTTPRoute[]
  column: number
  open: Open
  position?: CSSProperties
  highlight?: Set<string>
  hover?: (highlight?: Highlight) => void
  focus?: (highlight?: Highlight) => void
}

function StopCard({ stop, routes, column, open, position, highlight, hover, focus }: StopProps) {
  const { brand, icon: Icon, draft, error } = stop
  const changeLabel = useData().submitted ? 'Submitted' : 'Draft'
  const label = [stop.detail, error, draft ? changeLabel : ''].filter(Boolean).join(' · ')
  const ports = position
    ? (column ? ' inPort' : '') + (column < columns.length - 1 ? ' outPort' : '')
    : ''
  const state = error ? ' failed' : draft ? ' staged' : ''
  const style: CSSProperties & { '--tone'?: string } = { ...position, '--tone': brand?.color }
  const record = !position && column === 1
  const [first] = routes
  function select() {
    if (stop.target) open(stop.target)
    else if (first && routes.length === 1) open(first)
    else open({ kind: 'Group', routes })
  }
  return (
    <button
      type="button"
      className={'mapNode mc' + column + ports + state}
      style={style}
      title={label}
      aria-label={'Inspect ' + label}
      onClick={select}
      onPointerEnter={(event) => {
        if (event.pointerType !== 'touch') hover?.({ column, key: stop.key })
      }}
      onPointerLeave={() => hover?.()}
      onFocus={() => focus?.({ column, key: stop.key })}
      onBlur={() => focus?.()}
      {...(highlight && lighting(routes, highlight))}
    >
      <span className="mapIcon">{brand ? <Logo app={brand} /> : Icon ? <Icon size={17} /> : 'A'}</span>
      <span className="mapText">
        <b>{record ? first?.hostname : stop.title}</b>
        <small>{record ? stop.recordAnswers : stop.subtitle}</small>
      </span>
      {(error || draft) && <i className="mapMark" title={error ? 'Conflict' : changeLabel} />}
      {!position && <Pencil size={15} className="dim" />}
    </button>
  )
}

function dimensions(column: (typeof columns)[number]) {
  const percent = (n: number) => (100 * n) / canvasWidth + '%'
  return { left: percent(column.x), width: percent(column.width) }
}

export function TrafficDiagram({
  diagram,
  trace,
  open,
}: {
  diagram: ReturnType<typeof layout>
  trace?: string
  open: Open
}) {
  const { height, lanes, wires } = diagram
  const [hover, setHover] = useState<Highlight>()
  const [focus, setFocus] = useState<Highlight>()
  const active = hover ?? focus
  const card =
    active && lanes[active.column]?.cards.find((candidate) => candidate.stop.key === active.key)
  const highlight = new Set(card ? card.routes.map((route) => route.id) : trace ? [trace] : [])
  return (
    <div className="graphScroll" tabIndex={0} role="region" aria-label="Traffic topology">
      <div className="graphSpace">
        <div className="graphLabels">
          {columns.map((column) => (
            <div key={column.id} className="mapHeading" style={dimensions(column)}>
              {column.heading}
            </div>
          ))}
        </div>
        <div className="graphBody" style={{ height }}>
          <svg
            className="mapWires"
            aria-hidden="true"
            viewBox={'0 0 ' + canvasWidth + ' ' + height}
            preserveAspectRatio="none"
          >
            {wires.map(([key, wire]) => (
              <path
                key={key}
                className={wire.privateDNS ? 'mapEdge local' : 'mapEdge'}
                d={linkShape(wire)}
                {...lighting(wire.routes, highlight)}
              />
            ))}
          </svg>
          {lanes.map(({ column, cards }, index) =>
            cards.map((card) => (
              <StopCard
                key={column.id + '/' + card.stop.key}
                column={index}
                stop={card.stop}
                routes={card.routes}
                open={open}
                position={{ ...dimensions(column), top: card.y }}
                hover={setHover}
                focus={setFocus}
                highlight={highlight}
              />
            )),
          )}
        </div>
      </div>
    </div>
  )
}

export function CompactPath({
  path,
  index,
  total,
  step,
  open,
}: {
  path: TrafficPath
  index: number
  total: number
  step: (delta: number) => void
  open: Open
}) {
  const { route, steps } = path
  return (
    <div id="mobilePath">
      <div className="spread phoneHead">
        <IconButton
          label="Previous hostname"
          icon={ChevronLeft}
          className="btn square"
          disabled={total < 2}
          onClick={() => step(-1)}
        />
        <span aria-live="polite">
          {index + 1} / {total} · {route.issuer}
        </span>
        <IconButton
          label="Next hostname"
          icon={ChevronRight}
          className="btn square"
          disabled={total < 2}
          onClick={() => step(1)}
        />
      </div>
      {columns.map(({ id, label }, column) => {
        const stops = steps[id]
        return (
          <div key={id} className={'phoneStep' + (stops.length > 1 ? ' multiHop' : '')}>
            <span>
              {id === 'distribution' && route.distribution === 'balancer' ? 'Load balancer' : label}
            </span>
            <div>
              {stops.length ? (
                stops.map((stop) => (
                  <StopCard key={stop.key} stop={stop} routes={[route]} column={column} open={open} />
                ))
              ) : (
                <small className="warn">No eligible node</small>
              )}
            </div>
          </div>
        )
      })}
    </div>
  )
}
