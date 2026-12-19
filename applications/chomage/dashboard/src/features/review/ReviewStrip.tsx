import { CircleCheck, GitCompare, History } from 'lucide-react'
import { useData } from '@/data'
import { Button } from '@/ui'

export function ReviewStrip() {
  const { count, history, review, submitted } = useData()
  return (
    <div className="reviewStrip spread" aria-live="polite">
      {submitted ? (
        <>
          <span>Awaiting observation</span>
          <Button icon={GitCompare} onClick={review}>
            View submission
          </Button>
        </>
      ) : count ? (
        <>
          <span>
            {count} pending change{count !== 1 ? 's' : ''}
          </span>
          <Button variant="primary" icon={GitCompare} onClick={review}>
            Review changes
          </Button>
        </>
      ) : (
        <>
          <span className="row">
            <CircleCheck size={17} className="good" />
            No local changes
          </span>
          <button className="link" onClick={() => history()}>
            <History size={16} />
            History
          </button>
        </>
      )}
    </div>
  )
}
