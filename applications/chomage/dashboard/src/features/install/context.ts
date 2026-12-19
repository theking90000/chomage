import { createContext, useContext } from 'react'
import type { Setup } from './setup'

type Setups = { drafts: Map<string, Setup>; save: (templateId: string, setup?: Setup) => void }
export const SetupContext = createContext<Setups | null>(null)
export function useSetups() {
  const setups = useContext(SetupContext)
  if (!setups) throw new Error('Missing application setup state.')
  return setups
}
