import { Link } from 'react-router'
import { ChevronRight } from 'lucide-react'
import { useData } from '@/data'
import { Logo } from '@/ui'
import { useSetups } from './context'

export function DraftInstalls() {
  const { drafts } = useSetups()
  const { snapshot } = useData()
  return snapshot.templates
    .filter((t) => drafts.has(t.id))
    .map((t) => (
      <Link key={t.id} to={'/applications/add/' + t.id} className="panel draftEntry spread">
        <span className="row">
          <Logo app={t} />
          <span>
            Set up {t.name}
            <small>Resume unfinished draft</small>
          </span>
        </span>
        <ChevronRight size={17} />
      </Link>
    ))
}
