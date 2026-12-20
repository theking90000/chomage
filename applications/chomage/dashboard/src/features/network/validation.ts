import type { DNSZone, IngressEndpoint, LoadBalancer } from './model'

export function isDomain(value: string) {
  return (
    value.length <= 253 &&
    value.includes('.') &&
    value.split('.').every((label) => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(label))
  )
}

export function zoneError(zone: DNSZone, zones: DNSZone[]) {
  if (!isDomain(zone.domain)) return 'Enter a valid DNS zone, such as apps.example.org.'
  if (zones.some((other) => (other.domain === zone.domain || other.id === zone.id) && other !== zone))
    return 'This zone is already connected.'
  if (!zone.provider) return 'Select a DNS provider.'
  if (!/^[a-z][a-z0-9-]{0,62}$/.test(zone.credentialRef))
    return 'Use a credential reference name. Never enter a credential here.'
  if (!Number.isInteger(zone.ttl) || zone.ttl < 1) return 'Use a positive TTL in seconds.'
}

export function isPort(value: string) {
  return (
    /^[a-z][a-z0-9-]{0,14}$/.test(value) || (/^[1-9][0-9]{0,4}$/.test(value) && Number(value) <= 65535)
  )
}

type AddressOwner = LoadBalancer | IngressEndpoint

function addresses(owner: AddressOwner) {
  if (owner.kind === 'LoadBalancer') return [owner.address]
  return owner.publicAddress === undefined
    ? [owner.privateAddress]
    : [owner.publicAddress, owner.privateAddress]
}

function unicast(address: string) {
  const octets = address.split('.')
  const first = Number(octets[0])
  return (
    octets.length === 4 &&
    first > 0 &&
    first !== 127 &&
    first < 224 &&
    octets.every((value) => /^(0|[1-9][0-9]{0,2})$/.test(value) && Number(value) <= 255)
  )
}

export function addressError(owner: AddressOwner, all: AddressOwner[]) {
  const values = addresses(owner)
  if (!values.every(unicast)) return 'Enter a valid unicast IPv4 address for each endpoint.'
  if (new Set(values).size !== values.length) return 'Use different public and private addresses.'
  const conflict = all.find(
    (other) =>
      (owner.kind !== other.kind || owner.id !== other.id) &&
      addresses(other).some((ip) => values.includes(ip)),
  )
  if (conflict) return 'This address is already assigned to ' + conflict.id + '.'
  if (owner.kind === 'LoadBalancer' && !(owner.interval > 0 && owner.threshold > 0))
    return 'Select a health check interval and a failure threshold.'
}
