import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { History } from 'lucide-react'
import { useData, type App } from '@/data'
import { Button, Empty, IconButton } from '@/ui'
import { DraftMark } from './Identity'
import { appPath, appTabs, nodePath, nodeTabs } from './navigation'

interface WorkspaceProps {
  app?: App
  id: string
  tab: string
  title: string
  logo: ReactNode
  status: ReactNode
  modified: boolean
  meta: string[]
  children: ReactNode
}

export function Workspace({
  app,
  id,
  tab,
  title,
  logo,
  status,
  modified,
  meta,
  children,
}: WorkspaceProps) {
  const { history } = useData()
  const showHistory = () => history((app ? 'Application/' : 'ClusterMember/') + id)
  const tabs = app ? appTabs(app) : nodeTabs
  const path = app ? appPath : nodePath

  return (
    <>
      <div className="workspaceTop spread">
        <div className="row">
          {logo}
          <div className="grow">
            <div className="row wrap">
              <h1>{title}</h1>
              {status}
              {modified && <DraftMark />}
            </div>
            <div className="meta">
              {meta.filter(Boolean).map((text, index) => (
                <span key={index}>{text}</span>
              ))}
            </div>
          </div>
        </div>
        <Button className="history desktop" icon={History} onClick={showHistory}>
          History
        </Button>
        <IconButton
          className="icon history mobile"
          icon={History}
          label="Change history"
          onClick={showHistory}
        />
      </div>
      <nav className={'subnav ' + (app ? 'appTabs' : 'nodeTabs')} aria-label={title}>
        {tabs.map(({ label, id: key, icon: Icon }) => (
          <Link
            key={key}
            to={path(id, key)}
            className={tab === key ? 'chosen' : undefined}
            aria-current={tab === key ? 'page' : undefined}
          >
            <Icon className="tabIcon" size={16} />
            <span>{label}</span>
          </Link>
        ))}
      </nav>
      {tabs.some((item) => item.id === tab) ? (
        children
      ) : (
        <Empty>
          Unknown tab.{' '}
          <Link className="link" to={path(id)}>
            View overview
          </Link>
        </Empty>
      )}
    </>
  )
}

export function MissingResource({ collection }: { collection: 'applications' | 'nodes' }) {
  const { refresh, refreshing } = useData()
  return (
    <Empty>
      This {collection === 'applications' ? 'application' : 'node'} is missing from the current
      snapshot.
      <Link className="link" to={'/' + collection}>
        All {collection}
      </Link>
      <button className="link" disabled={refreshing} onClick={refresh}>
        {refreshing ? 'Refreshing…' : 'Refresh'}
      </button>
    </Empty>
  )
}
