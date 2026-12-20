interface Example {
  businessIcon: string
  override: { label: string; options: string[] }
  metric: { label: string; value: number; unit: string }
}

const quality = { label: 'Quality profile', options: ['Inherit', 'HD 1080p', 'Ultra HD', 'HD 720p'] }

const examples: Record<string, Example> = {
  grafana: {
    businessIcon: 'PanelsTopLeft',
    override: { label: 'Default range', options: ['1 hour', '6 hours', '24 hours'] },
    metric: { label: 'Panel queries', value: 142, unit: '/s' },
  },
  jellyfin: {
    businessIcon: 'MonitorPlay',
    override: { label: 'Playback limit', options: ['Unlimited', '30 Mbps', '15 Mbps', '8 Mbps'] },
    metric: { label: 'Outbound traffic', value: 38.6, unit: 'Mbps' },
  },
  gitea: {
    businessIcon: 'BookMarked',
    override: { label: 'Merge method', options: ['Merge commit', 'Squash', 'Rebase'] },
    metric: { label: 'Git requests', value: 26, unit: '/s' },
  },
  prometheus: {
    businessIcon: 'Radio',
    override: {
      label: 'Scrape interval',
      options: ['Inherit', '10 seconds', '30 seconds', '1 minute'],
    },
    metric: { label: 'Query latency', value: 28, unit: 'ms' },
  },
  'matrix-synapse': {
    businessIcon: 'MessageSquare',
    override: { label: 'Join policy', options: ['Invite only', 'Knock', 'Public'] },
    metric: { label: 'Messages', value: 32, unit: '/min' },
  },
  sonarr: {
    businessIcon: 'Tv',
    override: quality,
    metric: { label: 'Queue speed', value: 24.1, unit: 'MB/s' },
  },
  radarr: {
    businessIcon: 'Film',
    override: quality,
    metric: { label: 'Queue speed', value: 7.9, unit: 'MB/s' },
  },
  qbittorrent: {
    businessIcon: 'ArrowDownToLine',
    override: { label: 'Priority', options: ['Normal', 'High', 'Low'] },
    metric: { label: 'Upload', value: 8.6, unit: 'MB/s' },
  },
  postgresql: {
    businessIcon: 'Database',
    override: {
      label: 'Statement timeout',
      options: ['Inherit', '5 seconds', '30 seconds', '1 minute'],
    },
    metric: { label: 'Transactions', value: 582, unit: '/s' },
  },
  nginx: {
    businessIcon: 'Route',
    override: { label: 'Cache policy', options: ['Bypass', '5 minutes', '1 hour', '1 day'] },
    metric: { label: 'P95 latency', value: 46, unit: 'ms' },
  },
  kanidm: {
    businessIcon: 'Fingerprint',
    override: { label: 'Allowed group', options: ['All users', 'Operators', 'Admins'] },
    metric: { label: 'Sign-ins', value: 18, unit: '/h' },
  },
  registry: {
    businessIcon: 'Package',
    override: { label: 'Tag protection', options: ['Release tags', 'All tags', 'None'] },
    metric: { label: 'Pull traffic', value: 68.3, unit: 'Mbps' },
  },
}

export function workspaceExample(id: string): Example | undefined {
  return Object.hasOwn(examples, id) ? examples[id] : undefined
}
