import { createContext, useContext } from 'react'
import type { App, Resource, Snapshot } from './model'

export interface DashboardData {
  snapshot: Snapshot
  apps: App[]
  resources: Resource[]
  canEdit: boolean
  discard: (resource: Resource) => void
  previewPath: (resource: Resource) => string
  stage: (...resources: Resource[]) => void
  remove: (resource: Resource) => void
  dirty: (resource: Resource) => boolean
  review: () => void
  history: (id?: string) => void
  notify: (message: string) => void
  refresh: () => void
  refreshing: boolean
  submitted: boolean
  count: number
}

export const DashboardContext = createContext<DashboardData | null>(null)

export function useData() {
  const data = useContext(DashboardContext)
  if (!data) throw new Error('Dashboard data is missing.')
  return data
}
