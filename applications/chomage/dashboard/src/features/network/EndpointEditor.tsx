import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { Network, Server, Info } from 'lucide-react'
import { Field } from '@/ui'
import { EditorFrame } from './EditorFrame'
import { gatewayName, type LoadBalancer, type IngressEndpoint } from './model'
import type { NetworkView } from './routing'
import { addressError } from './validation'

function AddressField({
  label,
  value,
  onChange,
}: {
  label: string
  value: string
  onChange: (value: string) => void
}) {
  return (
    <Field label={label}>
      <input
        autoComplete="off"
        spellCheck={false}
        maxLength={15}
        value={value}
        onChange={(event) => onChange(event.currentTarget.value)}
      />
    </Field>
  )
}

type Endpoint = IngressEndpoint | LoadBalancer

export function EndpointEditor({
  original,
  view,
  onSave,
  onClose,
  related,
}: {
  original: Endpoint
  view: NetworkView
  onSave: (value: Endpoint) => void
  onClose: () => void
  related: ReactNode
}) {
  const [endpoint, setEndpoint] = useState(original)
  const isGateway = endpoint.kind === 'LoadBalancer'
  const error = addressError(endpoint, [...view.endpoints, ...view.gateways])

  return (
    <EditorFrame
      title={
        <>
          {isGateway ? <Network size={18} /> : <Server size={18} />}Edit{' '}
          {isGateway ? gatewayName(endpoint) : endpoint.id}
        </>
      }
      error={error}
      onClose={onClose}
      onSave={() => onSave(endpoint)}
      leading={
        !isGateway && (
          <Link
            className="link leftTool"
            to={'/nodes/' + encodeURIComponent(endpoint.nodeId) + '/network'}
          >
            View node
          </Link>
        )
      }
      related={related}
    >
      {isGateway ? (
        <>
          <AddressField
            label="Virtual IPv4 address"
            value={endpoint.address}
            onChange={(address) => setEndpoint({ ...endpoint, address })}
          />
          <div className="inputPair">
            <Field label="Health check interval (s)">
              <select
                value={endpoint.interval}
                onChange={(event) =>
                  setEndpoint({ ...endpoint, interval: Number(event.currentTarget.value) })
                }
              >
                {[5, 10, 15, 30, 60].map((option) => (
                  <option key={option}>{option}</option>
                ))}
              </select>
            </Field>
            <Field label="Failures before removal">
              <select
                value={endpoint.threshold}
                onChange={(event) =>
                  setEndpoint({ ...endpoint, threshold: Number(event.currentTarget.value) })
                }
              >
                {[2, 3, 4, 5].map((option) => (
                  <option key={option}>{option}</option>
                ))}
              </select>
            </Field>
          </div>
        </>
      ) : (
        <div className="inputPair">
          {endpoint.publicAddress !== undefined && (
            <AddressField
              label="Public IPv4 address"
              value={endpoint.publicAddress}
              onChange={(publicAddress) => setEndpoint({ ...endpoint, publicAddress })}
            />
          )}
          <AddressField
            label="Private IPv4 address"
            value={endpoint.privateAddress}
            onChange={(privateAddress) => setEndpoint({ ...endpoint, privateAddress })}
          />
        </div>
      )}
      <div className="locked">
        <Info size={17} />
        <span>
          {isGateway
            ? 'The virtual address is shared. Each route controls its own balancing algorithm and targets.'
            : 'These addresses are advertised for ingress. WireGuard peer addresses stay unchanged.'}
        </span>
      </div>
    </EditorFrame>
  )
}
