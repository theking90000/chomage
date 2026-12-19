import { useState, type ReactNode } from 'react'
import { Globe, KeyRound } from 'lucide-react'
import { useData } from '@/data'
import { Field } from '@/ui'
import { EditorFrame } from './EditorFrame'
import type { DNSZone } from './model'
import type { NetworkView } from './routing'
import { zoneError } from './validation'

interface ZoneEditorProps {
  original?: DNSZone
  view: NetworkView
  onClose: () => void
  onSave: (zone: DNSZone) => void
  onRemove?: () => void
  related?: ReactNode
}

export function ZoneEditor({ view, original, onClose, onSave, onRemove, related }: ZoneEditorProps) {
  const { snapshot } = useData()
  const providers = snapshot.dnsProviders.filter(
    (provider) => !original || original.scope === provider.scope,
  )
  const first = providers[0]
  const [zone, setZone] = useState<DNSZone>(
    original ?? {
      kind: 'DNSZone',
      id: '',
      domain: '',
      provider: first?.name ?? '',
      credentialRef: first?.credentialRef ?? '',
      scope: first?.scope ?? 'public',
      ttl: 300,
    },
  )
  const error = !providers.length
    ? 'No compatible DNS providers are available.'
    : zoneError(
        zone,
        view.zones.filter((item) => item.id !== original?.id),
      )
  const used = view.routes.some((route) => route.zoneId === zone.id)
  return (
    <EditorFrame
      title={
        <>
          <Globe size={18} />
          {original ? 'Edit' : 'Add'} DNS zone
        </>
      }
      onSave={() => onSave(zone)}
      error={error}
      onClose={onClose}
      remove={onRemove && !used ? { name: zone.domain, onConfirm: onRemove } : undefined}
      related={related}
    >
      <div className="inputPair">
        <Field label="Domain">
          <input
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            maxLength={253}
            value={zone.domain}
            disabled={!!original}
            onChange={(event) => {
              const domain = event.currentTarget.value.toLowerCase()
              setZone({ ...zone, id: domain, domain })
            }}
          />
        </Field>
        <Field label="DNS provider">
          <select
            value={zone.provider}
            onChange={(event) => {
              const provider = providers.find((item) => item.name === event.currentTarget.value)
              if (provider)
                setZone({
                  ...zone,
                  provider: provider.name,
                  scope: provider.scope,
                  credentialRef: provider.credentialRef,
                })
            }}
          >
            {providers.map((item) => (
              <option key={item.name}>{item.name}</option>
            ))}
          </select>
        </Field>
      </div>
      <div className="inputPair">
        <Field label="Credential reference">
          <input
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            maxLength={63}
            value={zone.credentialRef}
            onChange={(event) => setZone({ ...zone, credentialRef: event.currentTarget.value })}
          />
        </Field>
        <Field label="Record TTL (seconds)">
          <select
            value={zone.ttl}
            onChange={(event) => setZone({ ...zone, ttl: Number(event.currentTarget.value) })}
          >
            {[60, 120, 300, 600, 3600].map((value) => (
              <option key={value}>{value}</option>
            ))}
          </select>
        </Field>
      </div>
      <div className="locked">
        <KeyRound size={17} />
        <span>
          {zone.scope === 'public' ? 'Public' : 'Private'} zone · Use the name of an existing credential
          to manage DNS records. Only the reference goes into Git.
        </span>
      </div>
      {original && used && (
        <small>Reassign or remove dependent routes before removing this zone.</small>
      )}
    </EditorFrame>
  )
}
