import { expect, test } from 'vitest'
import { canEdit, instance, validName } from '../src/api'
import { diff } from '../src/diff'
import { fluxTarget } from '../src/Delivery'

test('normalizes empty Go slices without granting edit access for a missing token', () => {
  const state = instance({ instance: 'fresh', revision: 'feed0323', machines: null, services: null, canEdit: true })
  expect(state.machines).toEqual([])
  expect(state.services).toEqual([])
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

test('a generated branch never implicitly compares its target against main', () => {
  const state = instance({ instance: 'test', revision: 'abc', gitops: { branch: 'generated/flux' } })
  expect(fluxTarget(state)).toBeUndefined()
  state.gitops.desiredRevision = 'def'
  expect(fluxTarget(state)).toBe('def')
  state.gitops = { branch: 'main' }
  expect(fluxTarget(state)).toBe('abc')
})

test('only approved documents are offered to the editor', () => {
  const paths = ['deploy/public.yaml', 'deploy/cat/app.yaml', 'deploy/a/b/c/helm.yaml', 'deploy/a/b/c/d/bad.yaml',
    'deploy/.env', 'deploy/../private.yaml', 'resources/services/kustomization.yaml', 'resources/services/hello.yaml']
  const state = instance({ instance: 'test', revision: 'abc', files: paths.map(path => ({ path, content: '' })) })
  expect(state.files.map(f => f.path)).toEqual([...paths.slice(0, 3), paths.at(-1)])
})
