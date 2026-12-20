import type { App, Metric, NodeInfo } from '@/data'
import { workspaceExample } from './workspaces/examples'

// Store actual samples for each range. A tooltip, summary and sparkline share units.
function sample(label: string, value: string, unit: string, index: number, detail?: string): Metric {
  const series: Metric['series'] = {}
  for (const range of [15, 60, 360, 1440, 10080]) {
    let seed = 2983 + index * 345 + range * 19
    function noise() {
      seed = (seed * 16807) % 2147483647
      return seed / 2147483647
    }
    let walk = 38
    series[range] = Array.from({ length: 101 }, (_, i) => {
      const x = i / 100
      const peak = (p: number, w: number) => Math.exp(-(((x - p) / w) ** 2))
      walk = walk * 0.7 + noise() * 30
      const y =
        index % 3 === 0
          ? 12 +
            walk * 0.45 +
            peak(0.23, 0.05) * 23 +
            peak(0.58, 0.018) * 32 +
            peak(0.85, 0.024) * 26 +
            noise() * 13
          : index % 3 === 1
            ? 22 + x * 28 + walk * 0.24 + Math.sin(14 * x) * 7 + peak(0.58, 0.04) * 9 + noise() * 4
            : 4 +
              walk * 0.4 +
              noise() * 18 +
              peak(0.19, 0.012) * 45 +
              peak(0.47, 0.021) * 39 +
              peak(0.76, 0.017) * 26 +
              peak(0.87, 0.026) * 35
      return i === 100 ? Number(value) : +((Number(value) * y) / 45).toFixed(1)
    })
  }
  return { label, value, unit, detail, series }
}

export function usage(nodes: NodeInfo[], apps: App[]) {
  const result: Record<string, Metric[]> = {}
  if (nodes.length)
    result.cluster = [
      sample('CPU usage', '34.2', '%', 0, '2.74 / 8 cores'),
      sample('Memory', '45.0', '%', 1, '5.4 / 12 GiB'),
      sample('Network I/O', '124.8', 'Mbps', 2),
    ]
  nodes.forEach((node, i) => {
    result['node:' + node.id] = [
      sample('CPU usage', String(node.cpuPercent), '%', i * 3, node.cpuCores + ' cores'),
      sample(
        'Memory',
        String(Math.round((node.usedGiB * 100) / node.memoryGiB)),
        '%',
        i * 3 + 1,
        node.usedGiB + ' / ' + node.memoryGiB + ' GiB',
      ),
      sample('Network I/O', String([13.2, 45.4, 66.2][i]), 'Mbps', i * 3 + 2),
    ]
  })
  apps.forEach((app, i) => {
    if (!app.actual || !app.health) return
    const metric = workspaceExample(app.id)?.metric
    result['app:' + app.id] = [
      ...(metric
        ? [
            {
              ...sample(metric.label, String(metric.value), metric.unit, i * 3 + 2),
              icon: app.businessIcon,
            },
          ]
        : []),
      sample('CPU usage', String(80 + i * 13), 'mCPU', i * 3),
      sample('Memory', String(204 + i * 32), 'MiB', i * 3 + 1),
    ]
  })
  return result
}
