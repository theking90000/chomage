import { useState } from 'react'
import { GitCompare } from 'lucide-react'
import { type App, useData } from '@/data'
import { Button, Dialog, Empty, Item, Panel, Search, Status } from '@/ui'
import { ReviewStrip } from '@/features/review/ReviewStrip'
import { Preferences } from './AppSettings'
import { Choice } from './SettingsControls'
import { DraftMark } from './Identity'
import { recordIcon } from './recordIcons'
import { NoMatches, useFilters, usePage } from './filters'
import type { AppView } from './model'

type RecordInfo = App['records'][number]
const tones = ['violet', 'blue', 'green', 'orange'] as const

function RecordDialog({ view, row, onClose }: { view: AppView; row: RecordInfo; onClose: () => void }) {
  const { stage, review, canEdit, count, snapshot } = useData()
  const { app, effective, base } = view
  const setting = app.override
  const Icon = recordIcon(app.businessIcon)
  const defaultValue = setting?.options[0]
  const current = effective?.overrides[row.id] ?? defaultValue
  const [original] = useState(current)
  const [input, setInput] = useState(current)
  if (!setting || !effective || !base || input === undefined) return null

  const changed = input !== original
  const stale = current !== original || !app.records.some((item) => item.id === row.id)
  const editable = canEdit && !stale
  function done(openReview: boolean) {
    if (effective && input !== undefined && changed && editable) {
      const overrides = { ...effective.overrides }
      if (input === defaultValue) delete overrides[row.id]
      else overrides[row.id] = input
      stage({ ...effective, overrides })
    }
    onClose()
    if (openReview) review()
  }

  return (
    <Dialog
      title={
        <>
          <Icon size={18} />
          {row.title}
        </>
      }
      onClose={onClose}
      footer={
        <>
          <Button onClick={() => done(false)}>{editable ? 'Done' : 'Close'}</Button>
          <Button
            icon={GitCompare}
            disabled={!editable || (!changed && !count)}
            variant="primary"
            onClick={() => done(true)}
          >
            Review changes
          </Button>
        </>
      }
    >
      <div className="spread wrap">
        <small>{row.subtitle}</small>
        <Status>{row.value}</Status>
      </div>
      <Panel title={setting.label}>
        <Choice
          label={setting.label}
          value={input}
          options={setting.options}
          disabled={!editable}
          modified={input !== (base.overrides[row.id] ?? defaultValue)}
          onChange={setInput}
        />
      </Panel>
      <small>
        {stale
          ? 'This item changed or disappeared. Reopen it from the latest observations before editing.'
          : canEdit
            ? 'Overrides apply to this item only. Changes join the same review as your other settings.'
            : snapshot.account.canEdit
              ? 'Changes are locked while waiting for submission or observation.'
              : 'Your role can inspect these settings but cannot change them.'}
      </small>
    </Dialog>
  )
}

export function RecordRows({ view, rows }: { view: AppView; rows: RecordInfo[] }) {
  const { refresh, refreshing } = useData()
  const [selected, setSelected] = useState<RecordInfo>()
  const { base, effective, app } = view
  const editable = app.override && base && effective
  if (!app.records.length && !selected) {
    return (
      <Empty>
        {!app.actual ? (
          'No deployment observations yet.'
        ) : !app.health ? (
          <>
            Observations unavailable.{' '}
            <button className="link" disabled={refreshing} onClick={refresh}>
              {refreshing ? 'Refreshing…' : 'Retry'}
            </button>
          </>
        ) : (
          'No ' + (app.businessTab?.toLowerCase() ?? 'records') + ' yet.'
        )}
      </Empty>
    )
  }

  return (
    <>
      {rows.map((row, index) => {
        const value = effective?.overrides[row.id]
        const modified = base?.overrides[row.id] !== value
        return (
          <Item
            key={row.id}
            icon={recordIcon(row.icon ?? app.businessIcon)}
            title={row.title}
            subtitle={value ? row.subtitle + ' · ' + value : row.subtitle}
            tone={tones[index % tones.length]}
            onClick={editable ? () => setSelected(row) : undefined}
            end={modified ? <DraftMark /> : <span className="recordValue">{row.value}</span>}
          />
        )
      })}
      {selected && <RecordDialog view={view} row={selected} onClose={() => setSelected(undefined)} />}
    </>
  )
}

export function Records({ view }: { view: AppView }) {
  const { text, search, matches } = useFilters()
  const { app } = view
  const title = app.businessTab ?? 'Records'
  const filtered = app.records.filter((row) => matches([row.title, row.subtitle, row.value].join(' ')))
  const { visible, pagination } = usePage(filtered, 30)
  const total = Number(app.stats[0]?.value)
  return (
    <div className="stack">
      <div className="spread wrap">
        <h2>{total > app.records.length ? 'Recent ' + title.toLowerCase() : title}</h2>
        <Search label={'Filter ' + title.toLowerCase()} value={text} onChange={search} />
      </div>
      <Panel>
        {app.records.length && !visible.length ? (
          <NoMatches onClear={() => search('')} />
        ) : (
          <RecordRows rows={visible} view={view} />
        )}
      </Panel>
      {pagination}
      <Preferences view={view} title={app.name + ' defaults'} />
      <ReviewStrip />
    </div>
  )
}
