import type { LogEntry } from '@/data'

const messages = new Map([
  ['Flux', 'Reconciliation completed for main'],
  ['Scheduler', 'Scheduled workload on arm1'],
  ['Gateway', 'TLS certificate renewed'],
  ['WireGuard', 'Peer handshake succeeded'],
  ['Restic', 'Snapshot verification completed'],
  ['Kubernetes', 'Readiness probe passed'],
  ['Talos', 'Machine configuration validated'],
  ['kubelet', 'Pod status updated'],
  ['containerd', 'Container started'],
])

const workloadMessages = [
  'Configuration loaded',
  'Metrics collected',
  'Readiness check passed',
  'Health check returned 200',
]

export function logSamples(sources: readonly string[], scope: 'app' | 'node' | 'cluster'): LogEntry[] {
  const entries: LogEntry[] = []
  for (let i = 0; i < 60; i++) {
    const source = sources[i % sources.length]
    if (!source) continue
    const timestamp = new Date(Date.UTC(2026, 11, 19, 14, 59 - i, (i * 17) % 60))
    const entry: LogEntry = {
      time: timestamp.toISOString().slice(11, 19),
      source,
      level: 'Info',
      message:
        scope === 'app'
          ? (workloadMessages[Math.floor(i / sources.length) % workloadMessages.length] ?? 'Ready')
          : (messages.get(source) ?? 'Status updated'),
    }
    if (i % 17 === 7) {
      entry.level = 'Error'
      entry.message = 'Upstream timeout · retry scheduled'
    } else if (i % 7 === 4) {
      entry.level = 'Warning'
      entry.message = 'Response time exceeded 500 ms'
    }
    entries.push(entry)
  }
  return entries
}
