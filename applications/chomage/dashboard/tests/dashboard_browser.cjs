// Offline end-to-end acceptance. Only the disposable repository is writable.
const assert = require('node:assert/strict')
const { execFileSync, spawn, spawnSync } = require('node:child_process')
const { once } = require('node:events')
const { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } = require('node:fs')
const { createServer } = require('node:net')
const { dirname, join, resolve } = require('node:path')
const { test } = require('node:test')
const { setTimeout: delay } = require('node:timers/promises')
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || 'playwright')

const app = resolve(__dirname, '..')
const root = resolve(app, '../../..')
const origin = 'http://127.0.0.1:8080'
const application = 'public #1.yaml'
const site = 'any/site/declarations.yaml'
const consoleFile = 'apps east/cluster control.yaml'
const hidden = 'EXCLUDED_FIXTURE_MARKER'
const base = { PATH: '/usr/bin:/bin', LC_ALL: 'C' }

function build(dir) {
  const env = { ...base, HOME: dir, PATH: process.env.PATH }
  const go = {
    ...env, GOPROXY: 'off', GOSUMDB: 'off', GOTOOLCHAIN: 'local', CGO_ENABLED: '0',
    GOCACHE: process.env.GOCACHE || join(root, '.cache/go-build'),
    GOMODCACHE: process.env.GOMODCACHE || join(root, '.cache/go-mod'),
  }
  execFileSync('go', ['build', '-trimpath', '-buildvcs=false', '-mod=readonly',
    '-o', join(dir, 'dashboard'), './applications/chomage/dashboard/backend'], { cwd: root, env: go })
  execFileSync('go', ['build', '-trimpath', '-buildvcs=false', '-mod=readonly',
    '-o', join(dir, 'bootstrap'), './infrastructure/bootstrap'], { cwd: root, env: go })
  execFileSync('npm', ['run', 'build', '--', '--outDir', join(dir, 'web'), '--emptyOutDir'], {
    cwd: join(app, 'frontend'),
    env: { ...env, npm_config_cache: join(root, '.cache/npm'), npm_config_offline: 'true' },
  })
}

function seed(dir) {
  const bare = join(dir, 'instance.git')
  const work = join(dir, 'source')
  const env = { ...base, HOME: dir, GIT_CONFIG_NOSYSTEM: '1', GIT_CONFIG_GLOBAL: '/dev/null', GIT_ALLOW_PROTOCOL: 'file' }
  const git = (cwd, ...args) => execFileSync('/usr/bin/git', ['-c', 'core.hooksPath=/dev/null',
    '-c', 'user.name=Acceptance', '-c', 'user.email=test@example.invalid', ...args], { cwd, env, encoding: 'utf8' })
  const read = (...args) => git(bare, ...args).trimEnd()
  const put = (path, body) => {
    mkdirSync(dirname(join(work, path)), { recursive: true })
    writeFileSync(join(work, path), body)
  }
  function publish(message) {
    git(work, 'add', '--all')
    git(work, 'commit', '-m', message)
    git(work, 'push', '--quiet', bare, 'main')
    return read('rev-parse', 'main')
  }
  git(dir, 'init', '--template=', '--bare', '-b', 'main', bare)
  git(dir, 'init', '--template=', '-b', 'main', work)
  put(site, `apiVersion: chomage.dev/v1
kind: Cluster
metadata: {name: acceptance}
spec:
  talos: v1.14.8
  kubernetes: v1.37.1
  flux: v2.10.2
  repository: ssh://git@github.com/synthetic/test.git
  charts: oci://registry.example.invalid/chomage
---
apiVersion: chomage.dev/v1
kind: Machine
metadata: {name: beacon}
spec:
  hostname: beacon
  address: 192.0.2.10
  arch: amd64
  firmware: bios
  identity:
    uuid: 59e927e5-2450-46c9-8682-07af5d6e0fd8
    mac: "02:00:00:00:00:10"
    disk: /dev/vda
    bytes: 42949672960
`)
  put(application, `apiVersion: chomage.dev/v1
kind: Application
metadata: {name: welcome}
spec:
  package: http
  version: 1.0.0
  values:
    machine: beacon
    message: Initial example
---
apiVersion: chomage.dev/v1
kind: RetiredMachine
metadata: {name: previous}
spec: {uuid: 9d1c26df-b04f-4e16-adf5-5bcfaf045d1f}
`)
  put(consoleFile, readFileSync(join(app, 'examples', 'console.yaml')))
  // Use an actual encrypted resource from the initializer at a renamed
  // location. The key must survive every edit without reaching the browser.
  execFileSync(join(dir, 'bootstrap'), ['init', 'acceptance',
    '--repository', 'ssh://git@github.com/synthetic/test.git', '--no-push'], {
    cwd: dir, input: 'y\n', env: { ...env, PATH: process.env.PATH,
      CHOMAGE_PASSPHRASE: require('node:crypto').randomBytes(32).toString('hex'),
      GIT_AUTHOR_NAME: 'Acceptance', GIT_AUTHOR_EMAIL: 'test@example.invalid',
      GIT_COMMITTER_NAME: 'Acceptance', GIT_COMMITTER_EMAIL: 'test@example.invalid' },
  })
  const keys = readFileSync(join(dir, 'acceptance', 'keys.yaml'), 'utf8').trimEnd()
  assert.match(keys, /kind: Key/)
  const sealed = keys + `
---
apiVersion: chomage.dev/v1
kind: ClusterMember
metadata: {name: beacon-acceptance}
spec: {machine: beacon, cluster: acceptance, role: controlplane}`
  put('restricted/independent.yaml', sealed + '\n')
  put('private settings.yaml', `apiVersion: chomage.dev/v1
kind: Application
metadata: {name: masked}
spec: {package: custom, version: 1.0.0, values: {token: ` + hidden + `}}
`)
  const initial = publish('Seed the isolated dashboard fixture')
  return { bare, read, initial, sealed, concurrent() {
    put('README.md', 'A change outside the reviewed file.\n')
    return publish('Update the fixture concurrently')
  } }
}

async function serve(dir, repo, editable, fn) {
  // Refuse to contact an unrelated dashboard already using the fixed port.
  const probe = createServer().listen(8080, '127.0.0.1')
  await once(probe, 'listening')
  await new Promise(resolve => probe.close(resolve))
  const executable = join(dir, 'dashboard')
  const env = { ...base, HOME: dir, CHOMAGE_LOCAL_REPOSITORY: repo.bare,
    CHOMAGE_WEB_DIR: join(dir, 'web'), CHOMAGE_ALLOW_EDITS: String(editable) }
  const child = spawn(executable, [], { cwd: dir, env, stdio: ['ignore', 'ignore', 'inherit'] })
  const stopped = once(child, 'exit')
  try {
    for (let attempt = 0; attempt < 100; attempt++) {
      if (child.exitCode !== null) throw new Error('The isolated dashboard exited during startup')
      if (spawnSync(executable, ['health'], { env, timeout: 3000 }).status === 0) return await fn()
      await delay(50)
    }
    throw new Error('Dashboard health check timed out')
  } finally {
    child.kill('SIGTERM')
    await stopped
  }
}

async function open(browser, editable, visit) {
  const context = await browser.newContext({ serviceWorkers: 'block', viewport: { width: 1360, height: 900 } })
  try {
    const unexpected = []
    await context.route('**/*', route => {
      if (new URL(route.request().url()).origin === origin) return route.continue()
      unexpected.push(route.request().url())
      return route.abort()
    })
    const page = await context.newPage()
    page.setDefaultTimeout(7500)
    page.on('pageerror', e => unexpected.push(e.message))
    const [response] = await Promise.all([page.waitForResponse(origin + '/api/state'), page.goto(origin)])
    assert.equal(response.status(), 200)
    const snapshot = await response.json()
    assert.equal(snapshot.instance, 'acceptance')
    assert.equal(snapshot.canEdit, editable)
    assert.equal(snapshot.push, false)
    assert.ok(!JSON.stringify(snapshot).includes(hidden))
    assert.doesNotMatch(JSON.stringify(snapshot), /encrypted:|publicKey|ssh-ed25519/)
    assert.deepEqual(snapshot.files.map(f => f.path), [
      site, consoleFile, application,
    ])
    await page.getByText('Awaiting observation', { exact: true }).waitFor()
    const editor = page.getByRole('textbox', { name: 'YAML configuration' })
    const click = name => page.getByRole('button', { name, exact: true }).click()
    await visit(page, editor, click)
    assert.deepEqual(unexpected, [])
  } finally {
    await context.close()
  }
}

async function fit(page, width) {
  await page.setViewportSize({ width, height: 800 })
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth),
    'Unexpected horizontal overflow at ' + width + 'px')
}

test('offline dashboard reads, validates and commits one reviewed file per update', async () => {
  const dir = mkdtempSync('/tmp/chomage-dashboard-test-')
  let browser
  try {
    build(dir)
    const repo = seed(dir)
    browser = await chromium.launch({
      headless: true, chromiumSandbox: true, executablePath: process.env.CHROMIUM || undefined,
      env: { ...base, HOME: dir },
      args: ['--disable-background-networking', '--no-proxy-server', '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1'],
    })
    await serve(dir, repo, false, () => open(browser, false, async (page, editor) => {
      await fit(page, 320)
      await page.locator('a[href="#machines/beacon"]').click()
      await page.getByText('This machine has no recorded observation.').waitFor()
      await page.locator('a[href="#applications/welcome"]').click()
      await page.getByRole('link', { name: 'View configuration', exact: true }).click()
      assert.equal(await editor.getAttribute('readonly'), '')
      assert.match(await page.getByLabel('Resources in this file').textContent(), /RetiredMachine previous/)
      assert.equal(await page.getByRole('button', { name: 'Validate' }).count(), 0)
      await fit(page, 390)
      assert.equal(repo.read('rev-parse', 'main'), repo.initial)
    }))
    await serve(dir, repo, true, () => open(browser, true, async (page, editor, click) => {
      const submit = async (endpoint, action, status) => {
        const [response] = await Promise.all([page.waitForResponse(origin + '/api/' + endpoint), click(action)])
        assert.equal(response.status(), status)
      }
      await page.locator('a[href="#applications/console"]').click()
      await page.getByRole('link', { name: 'Edit configuration', exact: true }).click()
      const values = await editor.inputValue()
      assert.doesNotMatch(values, /readerSecret|writerSecret|binding:/)
      await editor.fill(values.replace('  values:\n', '  values:\n    git:\n      writerSecret: unauthorized\n'))
      await submit('validate', 'Validate', 422)
      await page.getByText(/protected identity/).waitFor()
      assert.equal(await page.getByRole('button', { name: 'Review changes' }).isDisabled(), true)
      await click('Discard')
      await click('Discard changes')
      await page.getByRole('link', { name: 'public #1.yaml' }).click()
      await page.getByRole('region', { name: 'Configuration editor' }).getByText(application, { exact: true }).waitFor()
      const revised = (await editor.inputValue()).replace('Initial example', 'Reviewed example')
      assert.match(revised, /message: Reviewed example/)
      await editor.fill(revised)
      await submit('validate', 'Validate', 200)
      await click('Review changes')
      const dialog = page.getByRole('dialog')
      await dialog.getByText(/Reviewed example/).waitFor()
      const message = 'Update the public welcome message'
      await dialog.getByLabel('Commit message').fill(message)
      assert.equal(repo.read('rev-parse', 'main'), repo.initial)
      const next = repo.concurrent()
      await submit('commit', 'Commit changes', 409)
      await dialog.getByText(/Git revision changed/).waitFor()
      await click('Back to editor')
      await click('Refresh instance')
      await click('Update and keep draft')
      assert.equal(await editor.inputValue(), revised)
      assert.equal(await page.getByRole('button', { name: 'Review changes' }).isDisabled(), true)
      await submit('validate', 'Validate', 200)
      await click('Review changes')
      await dialog.getByLabel('Commit message').fill(message)
      await submit('commit', 'Commit changes', 200)
      await page.getByText(/Committed locally/).waitFor()
      assert.equal(await editor.inputValue(), revised)
      assert.equal(repo.read('rev-parse', 'main^'), next)
      assert.equal(repo.read('diff', '--name-only', next, 'main'), application)
      assert.equal(repo.read('show', 'main:' + application), revised.trimEnd())
      assert.equal(repo.read('log', '-1', '--format=%s'), message)
      assert.equal(repo.read('show', 'main:restricted/independent.yaml'), repo.sealed)

      // Sizing is editable. The running process cannot replace its own code or grant.
      const previous = repo.read('rev-parse', 'main')
      const valuesPath = consoleFile
      await page.getByRole('link', { name: 'cluster control.yaml' }).click()
      await page.getByRole('region', { name: 'Configuration editor' }).getByText(valuesPath, { exact: true }).waitFor()
      for (const blocked of [
        values.replace('a'.repeat(64), 'c'.repeat(64)),
        values.replace('b'.repeat(64), 'c'.repeat(64)),
        values.replace('access: read', 'access: write'),
      ]) {
        assert.notEqual(blocked, values)
        await editor.fill(blocked)
        await submit('validate', 'Validate', 422)
        assert.equal(await page.getByRole('button', { name: 'Review changes' }).isDisabled(), true)
        assert.equal(repo.read('rev-parse', 'main'), previous)
      }
      const updated = values.replace('memory: 32Mi', 'memory: 48Mi')
      assert.notEqual(updated, values)
      await editor.fill(updated)
      await submit('validate', 'Validate', 200)
      await click('Review changes')
      await dialog.getByLabel('Commit message').fill('Increase the dashboard memory request')
      await fit(page, 390)
      await submit('commit', 'Commit changes', 200)
      const head = repo.read('rev-parse', 'main')
      await page.getByText('Committed locally ' + head.slice(0, 9)).waitFor()
      assert.equal(repo.read('rev-parse', 'main^'), previous)
      assert.equal(repo.read('diff', '--name-only', previous, 'main'), valuesPath)
      assert.equal(repo.read('show', 'main:' + valuesPath), updated.trimEnd())

      // Start from an approved application without inheriting Git access.
      await click('New application')
      assert.equal(await dialog.getByLabel('Copy settings from').locator('option[value="console"]').count(), 0)
      await dialog.getByLabel('Copy settings from').selectOption('welcome')
      await dialog.getByLabel('Application name').fill('second')
      const destination = 'a different group/special #2.yaml'
      await dialog.getByLabel('New YAML path').fill(destination)
      await click('Create draft')
      await page.getByRole('region', { name: 'Configuration editor' }).getByText(destination, { exact: true }).waitFor()
      const newApplication = await editor.inputValue()
      assert.match(newApplication, /kind: Application/)
      assert.match(newApplication, /package: http/)
      assert.doesNotMatch(newApplication, /writerSecret|RetiredMachine|Key/)
      await submit('validate', 'Validate', 200)
      await click('Review changes')
      await dialog.getByLabel('Commit message').fill('Create a separate application')
      await submit('commit', 'Commit changes', 200)
      assert.equal(repo.read('rev-parse', 'main^'), head)
      assert.equal(repo.read('diff', '--name-only', head, 'main'), destination)
      assert.equal(repo.read('show', 'main:' + destination), newApplication.trimEnd())
    }))
  } finally {
    await browser?.close()
    rmSync(dir, { recursive: true, force: true })
  }
})
