import { expect, test } from 'vitest'
import { allowedPath, canEdit, instance, validName } from '../src/api'
import { diff } from '../src/diff'
import { fluxTarget } from '../src/Delivery'

test('normalizes empty Go slices without granting edit access for a missing token', () => {
  const state = instance({ instance: 'fresh', revision: 'feed0323', machines: null, applications: null, canEdit: true })
  expect(state.machines).toEqual([])
  expect(state.applications).toEqual([])
  expect(canEdit(state)).toBe(false)
})

test('names mirror the resource DNS label contract', () => {
  for (const value of ['w', 'worker-1', 'a'.repeat(63)]) expect(validName(value)).toBe(true)
  for (const value of ['A', '1node', 'a-', '../config', 'a'.repeat(64)]) expect(validName(value)).toBe(false)
})

test('review keeps unchanged lines between edits and highlights a missing newline', () => {
  const entries = diff('a\nb\nc\n', 'A\nb\nC')
  expect(entries.map(line => line.type)).toEqual(['removed', 'added', 'context', 'removed', 'added'])
  expect(entries[4].text).toContain('[no final newline]')
})

test('large replacements do not allocate a quadratic diff matrix', () => {
  const entries = diff('a\n'.repeat(20_000), 'b\n'.repeat(20_000))
  expect(entries.map(line => line.type)).toEqual(['removed', 'added'])
})

test('a lagging source cannot hide the current main revision', () => {
  const state = instance({ instance: 'test', revision: 'abc', gitops: { branch: 'main' } })
  expect(fluxTarget(state)).toBe('abc')
  state.gitops.desiredRevision = 'def'
  expect(fluxTarget(state)).toBe('abc')
  state.gitops.branch = 'other'
  expect(fluxTarget(state)).toBe('def')
})

test('location does not define document identity or authorize protected streams', () => {
  const paths = ['one.yaml', 'site/production.yaml', 'a/b/c/d/space #2.yaml', 'région/ö.yaml']
  const documents = [{ kind: 'Machine', name: 'alpha' }]
  const files = paths.map(path => ({ path, content: '', documents }))
  files.push({ path: 'protected.yaml', content: '', documents: [...documents, { kind: 'Key', name: 'keys' }] })
  const state = instance({ instance: 'test', revision: 'abc', files })
  expect(state.files.map(f => f.path)).toEqual(paths)
  for (const path of ['unapproved.yml', '/path.yaml', '.git/config.yaml', 'foo/../secret.yaml', 'a//file.yaml',
    'dir/kustomization.yaml', 'a:b.yaml', 'a\\b.yaml', 'a\nb.yaml', 'a'.repeat(251) + '.yaml']) {
    expect(allowedPath(path)).toBe(false)
  }
})
