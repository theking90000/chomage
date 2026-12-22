const fs = require('node:fs')
const http = require('node:http')
const https = require('node:https')

const account = '/var/run/secrets/kubernetes.io/serviceaccount'
const version = 'http.example.org/v1alpha1'
const endpoint = `https://kubernetes.default.svc/apis/${version}/namespaces/chomage-apps/httpmessages`

// Read the projected credentials again on each pass so rotation needs no restart.
async function list() {
  const response = await new Promise((resolve, reject) => {
    https.get(endpoint, {
      ca: fs.readFileSync(`${account}/ca.crt`),
      headers: { Authorization: 'Bearer ' + fs.readFileSync(`${account}/token`, 'utf8').trim() },
      signal: AbortSignal.timeout(10000),
      agent: false,
    }, resolve).on('error', reject)
  })
  if (response.statusCode !== 200) {
    response.destroy()
    if (response.statusCode === 401 || response.statusCode === 403) messages = undefined
    throw new Error('Cannot list HTTPMessages')
  }
  const chunks = []
  let bytes = 0
  for await (const chunk of response) {
    bytes += chunk.length
    if (bytes > 8 * 1024 * 1024) throw new Error('Response too large')
    chunks.push(chunk)
  }
  return JSON.parse(Buffer.concat(chunks).toString())
}

let messages

// A failed or partial list cannot establish that an endpoint was removed.
async function refresh() {
  const page = await list()
  if (page.apiVersion !== version || page.kind !== 'HTTPMessageList' || !page.metadata ||
      page.metadata.continue || page.metadata.remainingItemCount > 0 || !Array.isArray(page.items)) {
    throw new Error('Incomplete HTTPMessage list')
  }
  const next = new Map()
  for (const { metadata, spec } of page.items) {
    if (metadata.namespace !== 'chomage-apps' || typeof metadata.name !== 'string' || !metadata.name ||
        typeof spec.message !== 'string' || typeof (spec.enabled ?? true) !== 'boolean' ||
        typeof (spec.translations ?? {}) !== 'object' || Array.isArray(spec.translations)) {
      throw new Error('Invalid HTTPMessage')
    }
    if (spec.enabled === false || metadata.deletionTimestamp) continue
    const base = '/messages/' + encodeURIComponent(metadata.name)
    next.set(base + '.txt', spec.message)
    for (const [language, text] of Object.entries(spec.translations ?? {})) {
      if (typeof text !== 'string') throw new Error('Invalid translation')
      next.set(base + '/' + encodeURIComponent(language) + '.txt', text)
    }
  }
  messages = next
}

function serve(req, res) {
  res.setHeader('Content-Type', 'text/plain; charset=utf-8')
  res.setHeader('X-Content-Type-Options', 'nosniff')
  res.setHeader('Cache-Control', 'no-store')
  // Serve the chart's own message while bootstrap establishes API access.
  if (req.url === '/message.txt') {
    return fs.readFile('/www/message.txt', (err, body) => err ? res.writeHead(503).end() : res.end(body))
  }
  if (!messages) return res.writeHead(503).end()
  if (!messages.has(req.url)) return res.writeHead(404).end()
  res.end(messages.get(req.url))
}

if (require.main === module) {
  http.createServer(serve).listen(8080)
  async function reconcile() {
    try {
      await refresh()
    } catch {
      console.warn('HTTPMessage list unavailable. Retrying in 15 seconds.')
    }
    setTimeout(reconcile, 15000)
  }
  reconcile()
}

module.exports = { refresh, serve }
