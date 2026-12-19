import type { ReactNode } from 'react'
import { useId, useState } from 'react'
import { Switch } from '@/ui'
import { useData } from '@/data'
import { maxTagLength, maxReplicas, validImageTag } from './deployment'

interface Description {
  label: string
  hint?: string
  modified: boolean
}

function Setting({ label, hint, modified, children }: { children: ReactNode } & Description) {
  return (
    <div className={'controlRow' + (modified ? ' modified' : '')}>
      <div className="grow">
        {label}
        {hint && <small>{hint}</small>}
      </div>
      {children}
    </div>
  )
}

export function Toggle({
  checked,
  disabled,
  onChange,
  ...description
}: Description & {
  checked: boolean
  disabled?: boolean
  onChange: (value: boolean) => void
}) {
  const { canEdit } = useData()
  return (
    <Setting {...description}>
      <Switch
        label={description.label}
        checked={checked}
        disabled={!canEdit || disabled}
        onChange={onChange}
      />
    </Setting>
  )
}

export function Choice({
  disabled,
  value,
  options,
  onChange,
  ...description
}: Description & {
  value: string
  disabled?: boolean
  options: string[]
  onChange: (value: string) => void
}) {
  const { canEdit } = useData()
  return (
    <Setting {...description}>
      <select
        value={value}
        aria-label={description.label}
        onChange={(event) => onChange(event.target.value)}
        disabled={!canEdit || disabled}
      >
        {!options.includes(value) && <option disabled>{value}</option>}
        {options.map((option) => (
          <option key={option}>{option}</option>
        ))}
      </select>
    </Setting>
  )
}

export function Replicas({
  count,
  hint,
  modified,
  onChange,
}: {
  count: number
  hint: string
  modified: boolean
  onChange: (next: number) => void
}) {
  const { canEdit } = useData()
  return (
    <Setting label="Replicas" hint={hint} modified={modified}>
      <div className="stepper">
        <button
          aria-label="Decrease replicas"
          disabled={!canEdit || count <= 1}
          onClick={() => onChange(count - 1)}
        >
          −
        </button>
        <output aria-label="Replicas">{count}</output>
        <button
          aria-label="Increase replicas"
          disabled={!canEdit || count >= maxReplicas}
          onClick={() => onChange(count + 1)}
        >
          +
        </button>
      </div>
    </Setting>
  )
}

export function ImageVersion({
  value,
  hint,
  modified,
  onChange,
}: {
  value: string
  hint: string
  modified: boolean
  onChange: (next: string) => void
}) {
  const { canEdit } = useData()
  const [input, setInput] = useState<{ original: string; text: string }>()
  const current = input?.text ?? value
  const stale = input !== undefined && input.original !== value
  const error = stale || !validImageTag(current)
  const errorId = useId()

  return (
    <>
      <Setting label="Image version" hint={hint} modified={modified}>
        <input
          aria-label="Image version"
          spellCheck={false}
          maxLength={maxTagLength}
          disabled={!canEdit}
          value={current}
          aria-invalid={error}
          aria-describedby={error ? errorId : undefined}
          onChange={(event) =>
            setInput({ original: input?.original ?? value, text: event.target.value })
          }
          onBlur={() => {
            if (error || input === undefined) return
            if (current !== value) onChange(current)
            setInput(undefined)
          }}
          onKeyDown={(event) => {
            if (event.key === 'Enter' && !error) event.currentTarget.blur()
            if (event.key === 'Escape') setInput(undefined)
          }}
        />
      </Setting>
      {error && (
        <div role="alert" className="imageTagError" id={errorId}>
          {stale
            ? 'The image version changed during editing. Restore the current version and reapply your change.'
            : 'Tag not staged. Start with a letter, digit or underscore. Dots and dashes are also allowed after the first character.'}{' '}
          <button className="link" onClick={() => setInput(undefined)}>
            Restore {value}
          </button>
        </div>
      )}
    </>
  )
}
