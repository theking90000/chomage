import {
  Bell,
  Boxes,
  HardDrive,
  History,
  LayoutDashboard,
  LayoutGrid,
  Network,
  Plug,
  ScrollText,
  Server,
  Settings,
  ShieldCheck,
} from 'lucide-react'

export const pages = [
  { group: 'Cluster', label: 'Overview', path: '/overview', icon: LayoutDashboard },
  { group: 'Cluster', label: 'Applications', path: '/applications', icon: LayoutGrid },
  { group: 'Cluster', label: 'Nodes', path: '/nodes', icon: Server },
  { group: 'Cluster', label: 'Network', path: '/network', icon: Network },
  { group: 'Cluster', label: 'Storage', path: '/storage', icon: HardDrive },
  { group: 'Operations', label: 'Alerts', path: '/alerts', icon: Bell },
  { group: 'Operations', label: 'Cluster logs', path: '/cluster-logs', icon: ScrollText },
  { group: 'Operations', label: 'Activity', path: '/activity', icon: History },
  { group: 'System', label: 'Integrations', path: '/integrations', icon: Plug },
  { group: 'System', label: 'Access', path: '/access', icon: ShieldCheck },
  { group: 'System', label: 'Settings', path: '/settings', icon: Settings },
  { group: 'Cluster', label: 'Pods', path: '/pods', icon: Boxes },
]
export const sidebarPages = pages.filter((page) => !['/pods', '/settings'].includes(page.path))
export const bottomPages = pages.filter((page) =>
  ['/overview', '/applications', '/nodes', '/alerts'].includes(page.path),
)
