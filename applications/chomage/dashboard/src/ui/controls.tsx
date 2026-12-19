import type { ComponentProps, ReactNode } from 'react'
import { Search as SearchIcon, type LucideIcon } from 'lucide-react'

type ButtonProps = ComponentProps<'button'>
export function Button({
  icon: Icon,
  variant = 'secondary',
  className = '',
  children,
  ...props
}: ButtonProps & { icon?: LucideIcon; variant?: 'primary' | 'danger' | 'secondary' }) {
  return (
    <button type="button" className={['btn', variant, className].join(' ')} {...props}>
      {Icon && <Icon size={16} />}
      {children}
    </button>
  )
}

export function IconButton({
  icon: Icon,
  label,
  className = 'icon',
  ...props
}: ButtonProps & { icon: LucideIcon; label: string }) {
  return (
    <button type="button" className={className} title={label} aria-label={label} {...props}>
      <Icon size={className.includes('icon') ? 19 : 16} />
    </button>
  )
}

export function Search({
  label,
  value,
  onChange,
}: {
  label: string
  value: string
  onChange: (value: string) => void
}) {
  return (
    <label className="find">
      <SearchIcon size={16} />
      <input
        type="search"
        value={value}
        placeholder={label}
        aria-label={label}
        onChange={(event) => onChange(event.target.value)}
      />
    </label>
  )
}

export function Field({
  label,
  hint,
  children,
}: {
  label: string
  hint?: string
  children: ReactNode
}) {
  return (
    <label className="setupInput">
      {label}
      {children}
      {hint && <small>{hint}</small>}
    </label>
  )
}

export function Switch({
  label,
  checked,
  onChange,
  disabled,
}: {
  label: string
  checked: boolean
  onChange: (v: boolean) => void
  disabled?: boolean
}) {
  return (
    <input
      type="checkbox"
      className="switch"
      role="switch"
      aria-label={label}
      checked={checked}
      disabled={disabled}
      onChange={(e) => onChange(e.target.checked)}
    />
  )
}
