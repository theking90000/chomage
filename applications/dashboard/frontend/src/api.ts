export interface Machine {
  name: string
  role: string
  arch: string
  firmware: string
  hostname: string
  address: string
  phase?: string
  ready?: boolean
  healthy?: boolean
  allocatableMiB?: number
  requestedMiB?: number
}

export interface Service {
  name: string
  kind: string
  machine: string
  source?: string
  ready?: boolean
  observedAt?: string
  dependsOn?: string[]
  provides?: string[]
}

interface GitOps {
  repository?: string
  branch?: string
  syncNamespace?: string
  workloadNamespace?: string
  desiredRevision?: string
  appliedRevision?: string
  ready?: boolean
  observedAt?: string
}

export interface ConfigFile {
  path: string
  content: string
}

export interface Finding {
  target: string
  code: string
  reason: string
}

export interface Plan {
  blockers: Finding[]
  changes: Finding[]
}

export interface Instance extends Plan {
  instance: string
  revision: string
  canEdit: boolean
  csrf: string
  push: boolean
  layout: 'files' | 'inline'
  files: ConfigFile[]
  machines: Machine[]
  services: Service[]
  cluster: { talos?: string; kubernetes?: string; flux?: string }
  gitops: GitOps
  observedAt: string
}

interface Edit extends ConfigFile {
  revision: string
  message: string
}

export type Kind = 'machines' | 'services'
export const rootFile = 'chomage.yaml'
export const canEdit = (s: Instance) => s.canEdit && Boolean(s.csrf && s.revision)
export const canCreate = (s: Instance) => canEdit(s) && s.layout === 'files'
export const recorded = (at?: string): at is string => Boolean(at && Date.parse(at) > 0)
export const observed = (s: Instance) => recorded(s.observedAt)
export const resourcePath = (kind: Kind, id: string) => 'resources/' + kind + '/' + id + '.yaml'
export const validName = (id: string) => /^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$/.test(id)

export function sourceFile(s: Instance, kind: Kind, name: string) {
  const native = kind === 'services' && s.services.find(service => service.name === name)?.source
  if (native && allowedPath(native)) return native
  return s.layout === 'files' ? resourcePath(kind, name) : rootFile
}

// Allow only public instance documents, even if a future API exposes extra files.
function allowedPath(path: string) {
  if (path === 'resources/services/kustomization.yaml') return false
  if (/^deploy\/(?:[a-z][a-z0-9-]*\/){0,3}[a-z][a-z0-9-]*\.yaml$/.test(path)) return true
  const match = /^resources\/(?:machines|services)\/([^/]+)\.yaml$/.exec(path)
  return path === rootFile || Boolean(match && validName(match[1]))
}

function malformed(): never {
  throw new Error('The server returned an incomplete response. Refresh the instance.')
}

type ObjectData = Record<string, unknown>
function record(raw: unknown): ObjectData {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) malformed()
  return raw as ObjectData
}

function text(raw: unknown) {
  if (typeof raw !== 'string') malformed()
  return raw
}

const flag = (raw: unknown) => typeof raw === 'boolean' ? raw : undefined
const labels = (raw: unknown) => Array.isArray(raw) ? raw.map(text) : undefined

function fields<T extends string>(raw: unknown, names: T[]) {
  const item = record(raw ?? {})
  return Object.fromEntries(names.map(name => [name, text(item[name] ?? '')])) as Record<T, string>
}

// A nil slice from the Go API serializes as null.
function array(raw: unknown) {
  if (raw == null) return []
  if (!Array.isArray(raw)) malformed()
  return raw.map(record)
}

function plan(data: ObjectData): Plan {
  const finding = (f: ObjectData) => ({ target: text(f.target), code: text(f.code), reason: text(f.reason) })
  return { blockers: array(data.blockers).map(finding), changes: array(data.changes).map(finding) }
}

export function instance(data: ObjectData): Instance {
  const gitops = record(data.gitops ?? {})
  return {
    ...plan(data),
    instance: text(data.instance), revision: text(data.revision),
    layout: data.layout === 'files' ? 'files' : 'inline',
    canEdit: data.canEdit === true, csrf: text(data.csrf ?? ''), push: data.push === true,
    observedAt: text(data.observedAt ?? ''),
    cluster: fields(data.cluster, ['talos', 'kubernetes', 'flux']),
    gitops: {
      ...fields(gitops, ['repository', 'branch', 'syncNamespace', 'workloadNamespace',
        'desiredRevision', 'appliedRevision', 'observedAt']),
      ready: flag(gitops.ready),
    },
    files: array(data.files).filter(f => allowedPath(text(f.path)))
      .map(f => ({ path: text(f.path), content: text(f.content) })),
    services: array(data.services).map(s => ({
      name: text(s.name), ...fields(s, ['kind', 'machine', 'observedAt', 'source']),
      ready: flag(s.ready), dependsOn: labels(s.dependsOn), provides: labels(s.provides),
    })),
    machines: array(data.machines).map(m => ({
      name: text(m.name), ...fields(m, ['role', 'arch', 'firmware', 'hostname', 'address', 'phase']),
      ready: flag(m.ready), healthy: flag(m.healthy),
      allocatableMiB: typeof m.allocatableMiB === 'number' ? m.allocatableMiB : undefined,
      requestedMiB: typeof m.requestedMiB === 'number' ? m.requestedMiB : undefined,
    })),
  }
}

export function errorText(error: unknown) {
  return error instanceof Error ? error.message : 'The request could not be completed.'
}

async function request(endpoint: 'state' | 'validate' | 'commit', edit?: Edit, csrf?: string) {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (edit) {
    if (!csrf || !edit.revision || !allowedPath(edit.path)) throw new Error('This file cannot be edited.')
    headers['Content-Type'] = 'application/json'
    headers['X-Chomage-CSRF'] = csrf
  }
  let response: Response
  try {
    response = await fetch('api/' + endpoint, {
      method: edit ? 'POST' : 'GET', headers, body: edit && JSON.stringify(edit),
      credentials: 'same-origin', mode: 'same-origin', redirect: 'error',
      cache: 'no-store', signal: AbortSignal.timeout(90_000),
    })
  } catch {
    throw new Error(endpoint === 'commit'
      ? 'Commit status is unknown. Check the latest Git revision before retrying.'
      : 'Cannot reach the dashboard server. Check your connection and try again.')
  }
  if (response.status === 401 || response.status === 403) {
    throw new Error('Access denied. Verify your session and edit permissions.')
  }
  const body: unknown = await response.json().catch(() => null)
  if (response.status === 409) {
    throw new Error('The Git revision changed. Copy your draft, refresh the instance, then review the latest file.')
  }
  const data = record(body)
  if (typeof data.error === 'string' && data.error) throw new Error(data.error)
  if (!response.ok) throw new Error('The server could not complete this request.')
  return data
}

export async function fetchInstance() {
  return instance(await request('state'))
}

export async function validate(s: Instance, file: ConfigFile) {
  const data = await request('validate', { ...file, revision: s.revision, message: '' }, s.csrf)
  if (data.valid !== true) throw new Error('Validation failed. Check your configuration.')
  return plan(data)
}

export async function commit(s: Instance, file: ConfigFile, message: string) {
  const data = await request('commit', { ...file, revision: s.revision, message }, s.csrf)
  if (data.valid !== true) throw new Error('The server rejected this change. Return to the editor and validate again.')
  return text(data.revision ?? '')
}
