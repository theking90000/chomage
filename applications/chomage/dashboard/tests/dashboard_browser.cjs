// Exercise the built UI against a synthetic dashboard API. No Git or cluster.
const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')
const { test } = require('node:test')
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright')

const origin = 'http://127.0.0.1:8080'
const dist = join(__dirname, '../frontend/dist')
const draft = 'package:\n  registry: packages\n  name: charts/http\nversion: 1.0.0\nvalues:\n  message: Hello\n'
const content = 'apiVersion: chomage.dev/v1\nkind: Application\nmetadata: {name: welcome}\nspec:\n' +
  draft.trimEnd().split('\n').map(line => '  ' + line + '\n').join('')

test('a dashboard edit is reviewed as one resource without asking for Git paths', async t => {
  const browser = await chromium.launch({ headless: true })
  t.after(() => browser.close())
  for (const canEdit of [false, true]) {
    const page = await browser.newPage({ viewport: { width: canEdit ? 1200 : 390, height: 800 } })
    page.setDefaultTimeout(5000)
    const snapshot = {
      revision: 'a'.repeat(40), instance: 'workshop', canEdit, csrf: canEdit ? 'test' : '',
      files: [{ path: 'Application/welcome.yaml', documents: [{ kind: 'Application', name: 'welcome' }], content }],
      applications: [{ name: 'welcome', package: 'charts/http', version: '1.0.0', templateSpec: canEdit ? draft : '' }],
    }
    const writes = []
    const errors = []
    page.on('pageerror', err => errors.push(err))
    await page.route('**/*', route => {
      const request = route.request()
      const url = new URL(request.url())
      if (url.origin !== origin) return route.abort()
      if (url.pathname === '/api/state') return route.fulfill({ json: snapshot })
      if (['/api/validate', '/api/commit'].includes(url.pathname)) {
        writes.push([url.pathname, request.headers()['x-chomage-csrf'], request.postDataJSON()])
        if (url.pathname === '/api/commit') snapshot.revision = 'b'.repeat(40)
        return route.fulfill({ json: { valid: true, revision: snapshot.revision } })
      }
      const asset = url.pathname === '/' ? 'index.html' : url.pathname.slice(1)
      if (!/^(index\.html|assets\/[a-zA-Z0-9._-]+)$/.test(asset)) return route.abort()
      return route.fulfill({ body: readFileSync(join(dist, asset)),
        contentType: asset.endsWith('.html') ? 'text/html' : asset.endsWith('.js') ? 'text/javascript' : 'text/css' })
    })
    await page.goto(origin + '/#config')
    const yaml = page.getByLabel('YAML configuration')
    assert.equal(await yaml.inputValue(), content)
    assert.equal(await yaml.isEditable(), canEdit)
    const button = name => page.getByRole('button', { name, exact: true })
    if (canEdit) {
      await button('New application').click()
      await page.getByLabel('Application name').fill('copy')
      await page.getByLabel('Namespace (optional)').fill('monitoring')
      await button('Create draft').click()
      const value = await yaml.inputValue()
      assert.match(value, /namespace: "monitoring"/)
      await button('Validate').click()
      await button('Review changes').click()
      await button('Commit and push').click()
      await page.getByText('Committed and pushed bbbbbbbbb').waitFor()
      assert.deepEqual(writes, ['/api/validate', '/api/commit'].map(path =>
        [path, 'test', { path: 'Application/copy.yaml', revision: 'a'.repeat(40), content: value }]))
    } else {
      assert.equal(await button('New application').count(), 0)
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true)
    }
    assert.deepEqual(errors, [])
    await page.close()
  }
})
