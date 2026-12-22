const assert = require('node:assert/strict')
const fs = require('node:fs')
const https = require('node:https')
const { randomUUID } = require('node:crypto')
const { Readable } = require('node:stream')
const { test } = require('node:test')
const { refresh, serve } = require('../chart/controller.cjs')

function get(url) {
  const headers = {}
  let status = 200
  let body
  serve({ url }, {
    setHeader(name, value) { headers[name] = value },
    writeHead(code) { status = code; return this },
    end(data) { body = data },
  })
  assert.equal(headers['Content-Type'], 'text/plain; charset=utf-8')
  return [status, body]
}

test('reconcile HTTPMessage endpoints only from complete observations', async t => {
  let token = randomUUID()
  const ca = Buffer.from('test CA')
  const page = { apiVersion: 'http.example.org/v1alpha1', kind: 'HTTPMessageList', metadata: {}, items: [] }
  let statusCode = 200
  t.mock.method(fs, 'readFile', (path, done) => {
    assert.equal(path, '/www/message.txt')
    done(null, 'static')
  })
  t.mock.method(fs, 'readFileSync', path => path.endsWith('/token') ? token : ca)
  t.mock.method(https, 'get', (url, opts, receive) => {
    assert.equal(url, 'https://kubernetes.default.svc/apis/http.example.org/v1alpha1/namespaces/chomage-apps/httpmessages')
    assert.equal(opts.headers.Authorization, 'Bearer ' + token)
    assert.equal(opts.ca, ca)
    assert.notEqual(opts.rejectUnauthorized, false)
    const result = Readable.from([Buffer.from(JSON.stringify(page))])
    result.statusCode = statusCode
    receive(result)
    return result
  })

  const url = '/messages/hello.txt'
  assert.deepEqual(get('/message.txt'), [200, 'static'])
  assert.equal(get(url)[0], 503)
  const resource = {
    metadata: { namespace: 'chomage-apps', name: 'hello' },
    spec: { message: '<script>text</script>', translations: { fr: 'Bonjour !' } },
  }
  page.items = [resource]
  await refresh()
  assert.deepEqual(get(url), [200, resource.spec.message])
  assert.deepEqual(get('/messages/hello/fr.txt'), [200, 'Bonjour !'])
  assert.equal(get('/controller.cjs')[0], 404)

  token = randomUUID()
  resource.spec = { message: 'updated' }
  await refresh()
  assert.deepEqual(get(url), [200, 'updated'])
  assert.equal(get('/messages/hello/fr.txt')[0], 404)

  statusCode = 500
  await assert.rejects(refresh())
  statusCode = 200
  page.items = []
  page.metadata.continue = 'next'
  await assert.rejects(refresh())
  assert.deepEqual(get(url), [200, 'updated'])
  page.metadata = {}
  await refresh()
  assert.equal(get(url)[0], 404)

  page.items = [resource]
  resource.spec.enabled = false
  await refresh()
  assert.equal(get(url)[0], 404)
  resource.spec.enabled = true
  await refresh()
  assert.deepEqual(get(url), [200, 'updated'])
  statusCode = 403
  await assert.rejects(refresh())
  assert.equal(get(url)[0], 503)
})
