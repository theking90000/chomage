import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { ChevronRight, Fingerprint, Box } from 'lucide-react'
import { Link } from 'react-router'
export type Tone = 'green' | 'orange' | 'pink' | 'blue' | 'muted' | 'violet'

export function Panel({
  title,
  action,
  children,
  className = '',
}: {
  title?: ReactNode
  action?: ReactNode
  children: ReactNode
  className?: string
}) {
  return (
    <section className={'panel ' + className}>
      {title && (
        <div className="head">
          <div className="row">
            <h2>{title}</h2>
          </div>
          {action}
        </div>
      )}
      {children}
    </section>
  )
}

export function Status({ children, tone = 'green' }: { children: ReactNode; tone?: Tone }) {
  return (
    <span className="status" style={{ color: 'var(--' + tone + ')' }}>
      <i className="dot" />
      {children}
    </span>
  )
}

export function Logo({ app }: { app: { icon: string; color: string } }) {
  return (
    <span className="logo" style={{ color: app.color }} aria-hidden="true">
      {app.icon === 'Fingerprint' ? (
        <Fingerprint size={23} />
      ) : /^[a-z]+$/.test(app.icon) ? (
        <span className="brandIcon" style={{ maskImage: 'url(/marks/' + app.icon + '.svg)' }} />
      ) : (
        <Box size={23} />
      )}
    </span>
  )
}

export function SymbolIcon({ icon: Icon, tone = 'violet' }: { icon: LucideIcon; tone?: Tone }) {
  return (
    <span className="symbol" style={{ color: 'var(--' + tone + ')' }}>
      <Icon size={17} />
    </span>
  )
}

interface ItemProps {
  icon?: LucideIcon
  tone?: Tone
  leading?: ReactNode
  title: ReactNode
  subtitle?: ReactNode
  end?: ReactNode
  onClick?: () => void
  to?: string
}

export function Item({ icon, tone, leading, title, subtitle, end, onClick, to }: ItemProps) {
  const inner = (
    <>
      {leading ?? (icon && <SymbolIcon icon={icon} tone={tone} />)}
      <span className="grow">
        {title}
        {subtitle && <small>{subtitle}</small>}
      </span>
      {end}
      {(onClick || to) && <ChevronRight size={16} className="dim" />}
    </>
  )
  if (to)
    return (
      <Link className="item" to={to} onClick={onClick}>
        {inner}
      </Link>
    )
  return onClick ? (
    <button type="button" className="item" onClick={onClick}>
      {inner}
    </button>
  ) : (
    <div className="item">{inner}</div>
  )
}

export function Meter({
  label,
  value,
  tone = 'violet',
}: {
  label: string
  value: number
  tone?: Tone
}) {
  return (
    <div className="meter">
      <div className="spread small">
        {label}
        <b>{value}%</b>
      </div>
      <div>
        <div
          style={{ width: Math.min(100, Math.max(value, 0)) + '%', background: 'var(--' + tone + ')' }}
        />
      </div>
    </div>
  )
}

export function Empty({ children }: { children: ReactNode }) {
  return (
    <div className="empty" role="status">
      {children}
    </div>
  )
}
