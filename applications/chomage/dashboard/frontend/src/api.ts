export interface Machine {
  name: string
  source?: string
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

export interface Application {
  name: string
  package: string
  version: string
  machine: string
  source?: string
  templateSpec?: string
  state?: string
  reason?: string
  message?: string
  observedAt?: string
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
  documents?: { kind: string; name: string }[]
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
  files: ConfigFile[]
  machines: Machine[]
  applications: Application[]
  cluster: { source?: string; talos?: string; kubernetes?: string; flux?: string }
  gitops: GitOps
  observedAt: string
}

interface Edit extends ConfigFile {
  revision: string
  message: string
}

export type Kind = 'machines' | 'applications'
export const canEdit = (s: Instance) => s.canEdit && Boolean(s.csrf && s.revision)
export const canCreate = (s: Instance) => canEdit(s) && s.applications.some(app => app.templateSpec)
export const recorded = (at?: string): at is string => Boolean(at && Date.parse(at) > 0)
export const observed = (s: Instance) => recorded(s.observedAt)
export const validName = (id: string) => /^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$/.test(id)
export const fileLink = (path: string) => '#config/' + path.split('/').map(encodeURIComponent).join('/')

export function sourceFile(s: Instance, kind: Kind, name: string) {
  const path = s[kind].find(resource => resource.name === name)?.source
  return path && s.files.some(file => file.path === path) ? path : ''
}

// Keep path admission aligned with configuration/intent.ResourcePath.
// A filename carries no information about the resources in the stream.
export function allowedPath(path: string) {
  const size = (text: string) => new TextEncoder().encode(text).length
  const parts = path.split('/')
  return path.endsWith('.yaml') && size(path) <= 1024 && !/[\\:\p{Cc}]/u.test(path) &&
    parts.at(-1)?.toLowerCase() !== 'kustomization.yaml' &&
    parts.every(p => p !== '' && !p.startsWith('.') && p.trim() === p && size(p) <= 255)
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
    canEdit: data.canEdit === true, csrf: text(data.csrf ?? ''), push: data.push === true,
    observedAt: text(data.observedAt ?? ''),
    cluster: fields(data.cluster, ['talos', 'kubernetes', 'flux', 'source']),
    gitops: {
      ...fields(gitops, ['repository', 'branch', 'syncNamespace', 'workloadNamespace',
        'desiredRevision', 'appliedRevision', 'observedAt']),
      ready: flag(gitops.ready),
    },
    files: array(data.files).flatMap(f => {
      const documents = array(f.documents).map(d => ({ name: text(d.name), kind: text(d.kind) }))
      if (!allowedPath(text(f.path)) || !documents.length || documents.some(d =>
        !validName(d.name) || !['Cluster', 'Machine', 'Application', 'Registry', 'RetiredMachine'].includes(d.kind))) return []
      return [{ path: text(f.path), content: text(f.content), documents }]
    }),
    applications: array(data.applications).map(a => ({
      name: text(a.name), ...fields(a, ['package', 'version', 'machine', 'observedAt', 'source', 'templateSpec',
        'state', 'reason', 'message']),
    })),
    machines: array(data.machines).map(m => ({
      name: text(m.name), ...fields(m, ['role', 'arch', 'firmware', 'hostname', 'address', 'phase', 'source']),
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
  const data = await request('validate', { path: file.path, content: file.content, revision: s.revision, message: '' }, s.csrf)
  if (data.valid !== true) throw new Error('Validation failed. Check your configuration.')
  return plan(data)
}

export async function commit(s: Instance, file: ConfigFile, message: string) {
  const data = await request('commit', { path: file.path, content: file.content, revision: s.revision, message }, s.csrf)
  if (data.valid !== true) throw new Error('The server rejected this change. Return to the editor and validate again.')
  return text(data.revision ?? '')
}
