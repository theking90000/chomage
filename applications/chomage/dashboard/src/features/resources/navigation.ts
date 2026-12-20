import {
  Boxes,
  LayoutDashboard,
  Network,
  Plug,
  ScrollText,
  Settings,
  type LucideIcon,
} from 'lucide-react'
import type { App } from '@/data'
import { recordIcon } from './recordIcons'

export const appPath = (id: string, tab = 'overview') =>
  '/applications/' + encodeURIComponent(id) + '/' + encodeURIComponent(tab)
export const nodePath = (id: string, tab = 'overview') =>
  '/nodes/' + encodeURIComponent(id) + '/' + encodeURIComponent(tab)
export const recordTab = (name: string) => name.toLowerCase().replaceAll(' ', '-')

interface Tab {
  id: string
  label: string
  icon: LucideIcon
}

const overview = { id: 'overview', label: 'Overview', icon: LayoutDashboard }
const workloads = { id: 'workloads', label: 'Workloads', icon: Boxes }
const integrations = { id: 'integrations', label: 'Integrations', icon: Plug }
const network = { id: 'network', label: 'Network', icon: Network }
const logs = { id: 'logs', label: 'Logs', icon: ScrollText }
const settings = { id: 'settings', label: 'Settings', icon: Settings }
export const nodeTabs = [overview, workloads, network, logs, settings]

export function appTabs(app: App): Tab[] {
  const tabs = [overview]
  if (app.businessTab)
    tabs.push({
      id: recordTab(app.businessTab),
      label: app.businessTab,
      icon: recordIcon(app.businessIcon),
    })
  return [...tabs, workloads, integrations, logs, settings]
}
