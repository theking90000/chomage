import { useLocation } from 'react-router'
import './loading.css'

function Rows({ properties = false }: { properties?: boolean }) {
  return (
    <div className={'panel placeholders' + (properties ? ' properties' : '')}>
      {Array.from({ length: properties ? 4 : 6 }, (_, i) => (
        <div className="spread" key={i}>
          <span />
          {!properties && <span />}
          <span />
        </div>
      ))}
    </div>
  )
}

function Charts() {
  return (
    <div className="charts">
      {[1, 2, 3].map((key) => (
        <div key={key} className="panel metric">
          <span />
          <span />
          <span className="chart" />
        </div>
      ))}
    </div>
  )
}

function Body() {
  const { pathname, search } = useLocation()
  const [, section, id, tab] = pathname.split('/')
  const view = new URLSearchParams(search).get('view')
  const grid =
    section === 'applications' ? !id && view !== 'list' : section === 'nodes' && !id && view === 'grid'
  if (section === 'network' && (!id || id === 'topology'))
    return (
      <div className="panel mapPlaceholder">
        {Array.from({ length: 20 }, (_, i) => (
          <span key={i} />
        ))}
      </div>
    )
  if (section === 'applications' && id === 'add' && tab)
    return (
      <div className="setupLayout">
        <div className="stack">
          <Rows properties />
          <Rows properties />
        </div>
        <Rows />
      </div>
    )
  if (grid || (section === 'applications' && id === 'add'))
    return (
      <div className="catalog">
        {Array.from({ length: 9 }, (_, i) => (
          <div className="panel inset stack" key={i}>
            <span />
            <span />
            <span />
          </div>
        ))}
      </div>
    )
  if (section === 'settings' || tab === 'settings' || tab === 'integrations')
    return (
      <>
        <Rows properties />
        <Rows properties />
      </>
    )
  if ((section === 'applications' || section === 'nodes') && id && (!tab || tab === 'overview'))
    return (
      <>
        <div className="panel placeholderStats">
          <span />
          <span />
          <span />
          <span />
        </div>
        <Charts />
        <div className="columns">
          <Rows />
          <Rows />
        </div>
      </>
    )
  return <Rows />
}

export function Loading() {
  const { pathname } = useLocation()
  return (
    <div className="loading stack" role="status" aria-label="Loading dashboard">
      {pathname === '/overview' || pathname === '/' ? (
        <>
          <div className="panel heroPlaceholder" />
          <span />
          <Charts />
          <div className="columns">
            <Rows />
            <Rows />
          </div>
        </>
      ) : (
        <>
          <div className="spread">
            <span />
            <span />
          </div>
          <Body />
        </>
      )}
    </div>
  )
}
