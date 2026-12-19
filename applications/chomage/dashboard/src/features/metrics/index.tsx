import { recordIcon } from '@/features/resources/recordIcons'
import { ArrowDownUp, Clock, Cpu, MemoryStick, RefreshCw } from 'lucide-react'
import { useId, useState } from 'react'
import { useData, type Metric } from '@/data'
import { IconButton } from '@/ui'

const ranges = new Map([
  [15, 'Last 15 min'],
  [60, 'Last hour'],
  [360, 'Last 6 hours'],
  [1440, 'Last 24 hours'],
  [10080, 'Last 7 days'],
])
function ago(minutes: number) {
  return minutes >= 1440
    ? +(minutes / 1440).toFixed(1) + 'd ago'
    : minutes >= 60
      ? +(minutes / 60).toFixed(1) + 'h ago'
      : minutes
        ? Math.round(minutes) + 'm ago'
        : 'Now'
}

export function RangeSelect({
  label = 'Time range',
  value,
  onChange,
}: {
  label?: string
  value: number
  onChange: (v: number) => void
}) {
  return (
    <select value={value} aria-label={label} onChange={(event) => onChange(Number(event.target.value))}>
      {[...ranges].map(([minutes, text]) => (
        <option value={minutes} key={minutes}>
          {text}
        </option>
      ))}
    </select>
  )
}

export function defaultRange() {
  const minutes = Number(localStorage.getItem('chomage.metrics'))
  return ranges.has(minutes) ? minutes : 60
}

function Chart({ metric, minutes, color }: { metric: Metric; minutes: number; color: string }) {
  const id = useId()
  const [index, setIndex] = useState<number>()
  const samples = metric.series[minutes]
  if (!samples?.length) return <div className="chart">No samples available</div>
  const max = Math.max(1, ...samples, metric.unit === '%' ? 100 : 0)
  const last = samples.length - 1
  const x = (i: number) => (i * 300) / Math.max(1, last)
  const points = samples.map((v, i) => x(i) + ',' + (100 - (100 * v) / max).toFixed(2)).join(' ')
  return (
    <>
      <svg
        className="chart"
        role="img"
        aria-label={metric.label + ', ' + ranges.get(minutes) + '. Use arrow keys to explore.'}
        viewBox="0 0 300 100"
        preserveAspectRatio="none"
        tabIndex={0}
        onPointerMove={(event) => {
          const box = event.currentTarget.getBoundingClientRect()
          setIndex(
            Math.max(0, Math.min(last, Math.round(((event.clientX - box.x) * last) / box.width))),
          )
        }}
        onPointerLeave={() => setIndex(undefined)}
        onFocus={() => setIndex(last)}
        onBlur={() => setIndex(undefined)}
        onKeyDown={(event) => {
          if (event.key === 'ArrowRight') setIndex(Math.min(last, (index ?? last) + 1))
          if (event.key === 'ArrowLeft') setIndex(Math.max(0, (index ?? last) - 1))
        }}
      >
        <defs>
          <linearGradient id={id} x2="0" y2="1">
            <stop stopColor={color} stopOpacity=".36" />
            <stop offset="1" stopColor={color} stopOpacity=".01" />
          </linearGradient>
        </defs>
        <path
          d="M0 16H300M0 54H300M0 92H300"
          stroke="var(--control-edge)"
          strokeDasharray="3 4"
          fill="none"
        />
        <polygon points={'0,100 ' + points + ' 300,100'} fill={'url(#' + id + ')'} />
        <polyline
          points={points}
          fill="none"
          stroke={color}
          strokeWidth={1.9}
          vectorEffect="non-scaling-stroke"
          strokeLinejoin="round"
          strokeLinecap="round"
        />
        {index !== undefined && (
          <path d={'M' + x(index) + ' 0v100'} stroke={color} vectorEffect="non-scaling-stroke" />
        )}
      </svg>
      <div className="spread axis">
        <span>{ago(minutes)}</span>
        <span>{ago(minutes / 2)}</span>
        <span>Now</span>
      </div>
      {index !== undefined && (
        <output className="chartTip">
          {ago(minutes * (1 - index / Math.max(1, last)))} · {samples[index]} {metric.unit}
        </output>
      )}
    </>
  )
}

function MetricCard({ metric, minutes }: { metric: Metric; minutes: number }) {
  const [Icon, color] =
    metric.label === 'CPU usage'
      ? ([Cpu, '#ab85ff'] as const)
      : metric.label === 'Memory'
        ? ([MemoryStick, '#52d9c0'] as const)
        : ([metric.label === 'Network I/O' ? ArrowDownUp : recordIcon(metric.icon), '#ff9d66'] as const)
  return (
    <article className="panel metric">
      <div className="row">
        <Icon color={color} size={18} />
        {metric.label}
      </div>
      <div className="value">
        <strong>
          {metric.value}
          {metric.unit === '%' ? '%' : <span className="unit">{metric.unit}</span>}
        </strong>
        <small>{metric.detail}</small>
      </div>
      <Chart metric={metric} minutes={minutes} color={color} />
    </article>
  )
}

export function Metrics({ scope, title }: { scope: string; title: string }) {
  const { snapshot, refresh, refreshing } = useData()
  const [minutes, setMinutes] = useState(defaultRange)
  const metrics = snapshot.metrics[scope]
  return (
    <>
      <div className="title">
        <h2>{title}</h2>
        <div className="row">
          <div className="clock">
            <Clock size={15} />
            <RangeSelect value={minutes} onChange={setMinutes} />
          </div>
          <IconButton
            icon={RefreshCw}
            label="Refresh metrics"
            className="btn square"
            onClick={refresh}
            disabled={refreshing}
          />
        </div>
      </div>
      {metrics?.length ? (
        <div className="charts" aria-busy={refreshing}>
          {metrics.map((metric) => (
            <MetricCard key={metric.label} metric={metric} minutes={minutes} />
          ))}
        </div>
      ) : (
        <div className="banner">
          Metrics unavailable
          <button className="link" onClick={refresh} disabled={refreshing}>
            Retry
          </button>
        </div>
      )}
    </>
  )
}
