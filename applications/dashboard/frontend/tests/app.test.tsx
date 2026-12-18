// @vitest-environment jsdom
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { App } from '../src/App'
import type { Instance } from '../src/api'

function fixture(): Instance {
  return {
    instance: 'test-instance', revision: '0123456789abcdef', csrf: 'test-only', canEdit: true, push: true,
    layout: 'files', files: [
      { path: 'chomage.yaml', content: 'schema: chomage/v1\nlayout: files\n' },
      { path: 'resources/machines/alpha.yaml', content: 'kind: Machine\nname: alpha\n' },
    ],
    cluster: { talos: 'v1.13.1', kubernetes: 'v1.37.5', flux: 'v2.10.0' },
    gitops: { repository: 'ssh://git@git.example.org/platform/test.git', branch: 'generated/flux' },
    machines: [{
      name: 'alpha', hostname: 'alpha', role: 'controlplane', arch: 'amd64', firmware: 'uefi', address: '192.0.2.1',
      phase: 'talos', ready: true, healthy: true, allocatableMiB: 4096, requestedMiB: 1024,
    }],
    services: [], observedAt: '2026-02-01T04:05:06Z', blockers: [], changes: [],
  }
}

const ok = (body: object, status = 200) => Response.json(body, { status })
const input = () => screen.getByRole<HTMLTextAreaElement>('textbox', { name: 'YAML configuration' })
const button = (name: string) => screen.getByRole<HTMLButtonElement>('button', { name })
const link = (name: string | RegExp) => screen.getByRole('link', { name })
const edit = (value: string) => fireEvent.change(input(), { target: { value } })

let state: Instance
let user: ReturnType<typeof userEvent.setup>
let post: (path: string, init: RequestInit) => Response | Promise<Response>
const fetcher = vi.fn(async (path: string, init: RequestInit) => {
  if (path === 'api/state') return ok(state)
  return post(path, init)
})

beforeEach(() => {
  state = fixture()
  user = userEvent.setup()
  fetcher.mockClear()
  vi.stubGlobal('fetch', fetcher)
  vi.stubGlobal('scrollTo', vi.fn())
  // Native dialog focus and keyboard behavior are exercised in Chromium.
  HTMLDialogElement.prototype.showModal = function () { this.open = true }
  HTMLDialogElement.prototype.close = function () { this.open = false }
  history.replaceState(null, '', '#overview')
  post = () => ok({ valid: true })
})

afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

async function config() {
  history.replaceState(null, '', '#config')
  render(<App />)
  await screen.findByRole('textbox', { name: 'YAML configuration' })
}

test('absent observations never produce synthetic health or memory readings', async () => {
  state.observedAt = ''
  render(<App />)
  await screen.findByText('Awaiting observation')
  expect(screen.queryByText('Ready')).toBeNull()
  expect(screen.queryByRole('progressbar')).toBeNull()
  expect(screen.getByText('No services declared')).toBeTruthy()
  await user.click(link(/alpha/))
  await screen.findByText('This machine has no recorded observation.')
  expect(screen.queryByText('Healthy')).toBeNull()
})

test('machine inventory, filters and details link to the correct declaration', async () => {
  state.services = [{ name: 'sample', kind: 'http', machine: 'alpha' }]
  render(<App />)
  await screen.findByText('No planned changes')
  expect(screen.getByRole('progressbar').getAttribute('value')).toBe('1024')
  await user.click(link('Machines'))
  await user.type(await screen.findByRole('searchbox'), 'unmatched')
  expect(screen.getByText('No matching machines')).toBeTruthy()
  await user.click(button('Clear search'))
  await user.click(link(/alpha/))
  await screen.findByText('Observed state')
  expect(link('Edit configuration').getAttribute('href')).toBe('#config/resources/machines/alpha.yaml')
  await user.click(link(/sample/))
  await screen.findByText('Service declaration')
  expect(link('alpha').getAttribute('href')).toBe('#machines/alpha')
})

test('unreachable machines keep unknown condition and expose blockers as plain text', async () => {
  state.machines[0].phase = 'unreachable'
  state.blockers = [{ target: 'alpha', code: 'unreachable', reason: '<img src=x onerror=alert()>' }]
  render(<App />)
  await screen.findByText('Reconciliation blocked')
  expect(screen.getByText('Unreachable')).toBeTruthy()
  expect(screen.queryByRole('progressbar')).toBeNull()
  await user.click(link('View plan'))
  await screen.findByText('Blockers')
  expect(screen.getAllByText('<img src=x onerror=alert()>')).toHaveLength(2)
  expect(document.querySelector('img')).toBeNull()
})

test('read-only access hides all write controls and excludes out-of-scope files', async () => {
  state.canEdit = false
  state.files.push({ path: 'private/token.yaml', content: 'not a document' })
  state.files.push({ path: 'resources/services/kustomization.yaml', content: 'generated' })
  await config()
  expect(input().readOnly).toBe(true)
  expect(screen.queryByText('New resource')).toBeNull()
  expect(screen.queryByText('Validate')).toBeNull()
  expect(screen.queryByText('token.yaml')).toBeNull()
  expect(screen.queryByText('kustomization.yaml')).toBeNull()
  expect(fetcher).toHaveBeenCalledTimes(1)
})

test.each([true, false])('validation and a reviewed commit use the current revision, push=%s', async push => {
  state.push = push
  await config()
  const content = input().value + '# verified edit\n'
  const original = state.revision
  const path = 'chomage.yaml'
  edit(content)
  expect(button('Review changes').disabled).toBe(true)
  post = endpoint => {
    if (endpoint === 'api/validate') return ok({ valid: true, blockers: [{ target: 'cluster', reason: 'Observe again', code: 'unknown' }] })
    state.revision = 'abcdefabcdefabcdef'
    state.files[0].content = content
    return ok({ valid: true, revision: state.revision })
  }
  await user.click(button('Validate'))
  expect(button('Review changes').disabled).toBe(false)
  await user.click(button('Review changes'))
  expect(screen.getByText('Observe again')).toBeTruthy()
  expect(screen.getByText('+ # verified edit')).toBeTruthy()
  const submit = button(push ? 'Commit and push' : 'Commit changes')
  expect(submit.disabled).toBe(true)
  const message = 'Describe the edit'
  await user.type(screen.getByLabelText('Commit message'), message)
  expect(fetcher).toHaveBeenCalledTimes(2)
  await user.click(submit)
  await screen.findByText(push ? 'Committed and pushed abcdefabc' : 'Committed locally abcdefabc')
  expect(input().value).toBe(content)
  for (const [index, endpoint] of [[1, 'validate'], [2, 'commit']] as const) {
    const [url, options] = fetcher.mock.calls[index]
    expect(url).toBe('api/' + endpoint)
    expect(options).toMatchObject({
      method: 'POST', credentials: 'same-origin', mode: 'same-origin', redirect: 'error',
      headers: { 'X-Chomage-CSRF': state.csrf, 'Content-Type': 'application/json' },
    })
    expect(JSON.parse(String(options.body))).toEqual({ revision: original, path, content, message: index === 1 ? '' : message })
  }
  expect(fetcher).toHaveBeenCalledTimes(4)
})

test('an outdated validation response cannot authorize a different draft', async () => {
  await config()
  let complete!: (result: Response) => void
  post = () => new Promise(resolve => { complete = resolve })
  edit('first')
  await user.click(button('Validate'))
  edit('second')
  await act(async () => { complete(ok({ valid: true })) })
  expect(button('Review changes').disabled).toBe(true)
  post = () => ok({ valid: false, error: 'line 2, invalid YAML' }, 422)
  await user.click(button('Validate'))
  expect(screen.getByText('line 2, invalid YAML')).toBeTruthy()
  expect(button('Review changes').disabled).toBe(true)
})

test('stale revision errors keep the draft, with navigation guarded until explicit discard', async () => {
  await config()
  post = () => ok({ error: 'conflict' }, 409)
  edit('draft text')
  await user.click(button('Validate'))
  expect(screen.getByText(/Git revision changed/)).toBeTruthy()
  await user.click(link('alpha.yaml'))
  await screen.findByText('Discard your changes?')
  await user.click(button('Keep editing'))
  expect(input().value).toBe('draft text')
  await user.click(link('alpha.yaml'))
  await screen.findByText('Discard your changes?')
  await user.click(button('Discard changes'))
  expect(input().value).toBe(state.files[1].content)
})

test('new resources are typed drafts and cannot overwrite existing files', async () => {
  await config()
  await user.click(button('New resource'))
  const name = screen.getByLabelText('Resource name')
  await user.type(name, 'alpha')
  expect(button('Create draft').disabled).toBe(true)
  await user.clear(name)
  await user.type(name, 'beta')
  await user.selectOptions(screen.getByLabelText('Platform'), 'arm64/uefi')
  await user.click(button('Create draft'))
  expect(input().value).toContain('kind: Machine\nname: beta\nspec:\n  role: worker')
  expect(input().value).toContain('arch: arm64')
  expect(location.hash).toBe('#config/resources/machines/beta.yaml')
  await user.click(button('Discard'))
  await user.click(button('Discard changes'))
  await user.click(button('New resource'))
  await user.selectOptions(screen.getByLabelText('Resource type'), 'services')
  await user.type(screen.getByLabelText('Resource name'), 'kustomization')
  expect(button('Create draft').disabled).toBe(true)
  await user.clear(screen.getByLabelText('Resource name'))
  await user.type(screen.getByLabelText('Resource name'), 'welcome')
  await user.click(button('Create draft'))
  expect(input().value).toContain('apiVersion: chomage.dev/v1\nkind: Service\nmetadata:\n  name: welcome\nspec:\n  kind: http\n  machine: alpha')
  expect(location.hash).toBe('#config/resources/services/welcome.yaml')
  expect(fetcher).toHaveBeenCalledTimes(1)
})

test('initial load failures can be retried without reloading the browser', async () => {
  fetcher.mockRejectedValueOnce(new Error('offline'))
  render(<App />)
  await screen.findByText('Unable to load the instance')
  await user.click(button('Try again'))
  await waitFor(() => expect(screen.getByText('Infrastructure overview')).toBeTruthy())
})

test('workload readiness is independent of Flux and the service links to its native source', async () => {
  state.gitops = { ...state.gitops, branch: 'main', appliedRevision: 'fedcba9876543210', ready: true, observedAt: state.observedAt }
  const source = 'deploy/platform/tenant/edge/release.yaml'
  state.files.push({ path: source, content: 'kind: HelmRelease\n' })
  state.services = [
    { name: 'edge', kind: 'HelmRelease', machine: 'alpha', ready: false, observedAt: state.observedAt,
      source, dependsOn: ['network'], provides: ['gateway'] },
    { name: 'stale', kind: 'Service', machine: 'alpha', ready: true },
  ]
  render(<App />)
  await screen.findByText('0 of 2 ready')
  expect(screen.getByText('1 not ready · 1 unknown')).toBeTruthy()
  expect(screen.getByText('fedcba987')).toBeTruthy()
  expect(link(/Flux applied.*Target 012345678/)).toBeTruthy()
  await user.click(link(/edge/))
  await screen.findByText('Service declaration')
  expect(screen.getByText('gateway')).toBeTruthy()
  expect(screen.getByText('network')).toBeTruthy()
  expect(link('Edit configuration').getAttribute('href')).toBe('#config/' + source)
  await user.click(link('Edit configuration'))
  await screen.findByRole('textbox', { name: 'YAML configuration' })
  expect(input().value).toBe('kind: HelmRelease\n')
  await user.click(button('New resource'))
  await user.selectOptions(screen.getByLabelText('Resource type'), 'services')
  expect(screen.getByText(/local Kustomize input/)).toBeTruthy()
})

test('a failed refresh preserves the last response and retries without losing edits', async () => {
  await config()
  edit('keep this edit')
  fetcher.mockRejectedValueOnce(new Error('offline'))
  await user.click(button('Refresh instance'))
  expect(screen.getByText('Refresh unavailable')).toBeTruthy()
  expect(input().value).toBe('keep this edit')
  await user.click(button('Retry now'))
  expect(screen.queryByText('Refresh unavailable')).toBeNull()
  expect(input().value).toBe('keep this edit')
})

test('a newer revision with an untouched source can retain the draft but invalidates prior validation', async () => {
  await config()
  edit('version one')
  await user.click(button('Validate'))
  expect(button('Review changes').disabled).toBe(false)
  state.revision = 'abcdefabcdefabcdef'
  await user.click(button('Refresh instance'))
  expect(screen.getByText('New Git revision abcdefabc')).toBeTruthy()
  expect(input().value).toBe('version one')
  expect(button('Review changes').disabled).toBe(true)
  await user.click(button('Update and keep draft'))
  expect(input().value).toBe('version one')
  expect(button('Review changes').disabled).toBe(true)
  await user.click(button('Validate'))
  expect(JSON.parse(String(fetcher.mock.calls.at(-1)?.[1].body)).revision).toBe(state.revision)
})

test('when the source changed upstream the operator must confirm discard before switching', async () => {
  await config()
  edit('my draft')
  state.revision = 'abcdefabcdefabcdef'
  state.files[0].content = 'upstream edit'
  await user.click(button('Refresh instance'))
  expect(screen.queryByText('Update and keep draft')).toBeNull()
  await user.click(button('Load latest'))
  await user.click(button('Keep editing'))
  expect(input().value).toBe('my draft')
  await user.click(button('Load latest'))
  await user.click(button('Discard changes'))
  expect(input().value).toBe('upstream edit')
})

test('automatic polling detects new heads and protects in-progress drafts', async () => {
  vi.useFakeTimers()
  history.replaceState(null, '', '#config')
  await act(async () => { render(<App />) })
  edit('typing')
  state.revision = 'fedcba9876543210'
  state.files[0].content = 'changed'
  await act(async () => { await vi.advanceTimersByTimeAsync(30_000) })
  expect(fetcher).toHaveBeenCalledTimes(2)
  expect(screen.getByText('New Git revision fedcba987')).toBeTruthy()
  expect(input().value).toBe('typing')
  expect(button('Validate').disabled).toBe(true)
})

test('a head update inside review disables submission and keeps the editor contents', async () => {
  vi.useFakeTimers()
  history.replaceState(null, '', '#config')
  await act(async () => { render(<App />) })
  edit('draft under review')
  await act(async () => { fireEvent.click(button('Validate')) })
  fireEvent.click(button('Review changes'))
  fireEvent.change(screen.getByLabelText('Commit message'), { target: { value: 'Adjust resources' } })
  expect(button('Commit and push').disabled).toBe(false)
  state.revision = 'abcdefabcdefabcdef'
  await act(async () => { await vi.advanceTimersByTimeAsync(30_000) })
  expect(button('Commit and push').disabled).toBe(true)
  fireEvent.click(button('Back to editor'))
  expect(input().value).toBe('draft under review')
  expect(fetcher.mock.calls.some(([url]) => url === 'api/commit')).toBe(false)
})
