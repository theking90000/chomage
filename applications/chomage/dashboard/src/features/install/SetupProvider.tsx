import { useState, type ReactNode } from 'react'
import { useBeforeUnload } from 'react-router'
import { useData } from '@/data'
import { SetupContext } from './context'
import type { Setup } from './setup'

export function SetupProvider({ children }: { children: ReactNode }) {
  const [drafts, setDrafts] = useState(new Map<string, Setup>())
  const { count, submitted } = useData()
  useBeforeUnload((event) => {
    if (!drafts.size && (!count || submitted)) return
    event.preventDefault()
    event.returnValue = true
  })
  function save(id: string, setup?: Setup) {
    setDrafts((previous) => {
      const next = new Map(previous)
      if (setup) next.set(id, setup)
      else next.delete(id)
      return next
    })
  }
  return <SetupContext.Provider value={{ drafts, save }}>{children}</SetupContext.Provider>
}
