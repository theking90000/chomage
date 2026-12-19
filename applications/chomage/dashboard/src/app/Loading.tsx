import { useLocation } from 'react-router'
import './loading.css'

function Rows() {
  return (
    <div className="panel placeholders">
      {Array.from({ length: 6 }, (_, i) => (
        <div className="spread" key={i}>
          <span />
          <span />
          <span />
        </div>
      ))}
    </div>
  )
}

export function Loading() {
  const { pathname, search } = useLocation()
  const [, section, id] = pathname.split('/')
  const metrics = (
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
  const grid = section === 'applications' ? !search.includes('view=list') : search.includes('view=grid')
  return (
    <div className="loading stack" role="status" aria-label="Loading dashboard">
      {section === 'overview' || !section ? (
        <>
          <div className="panel heroPlaceholder" />
          <span />
          {metrics}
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
          {section === 'network' ? (
            <div className="panel mapPlaceholder">
              {Array.from({ length: 20 }, (_, i) => (
                <span key={i} />
              ))}
            </div>
          ) : id ? (
            <>
              <div className="spread">
                <span />
                <span />
                <span />
              </div>
              {metrics}
              <div className="columns">
                <Rows />
                <Rows />
              </div>
            </>
          ) : grid ? (
            <div className="catalog">
              {Array.from({ length: 9 }, (_, i) => (
                <div className="panel inset stack" key={i}>
                  <span />
                  <span />
                  <span />
                </div>
              ))}
            </div>
          ) : (
            <Rows />
          )}
        </>
      )}
    </div>
  )
}
