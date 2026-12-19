import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter } from 'react-router'
import './styles/index.css'
import { Dashboard } from './app/Dashboard'
import { createSession } from './dev/session'

const root = document.getElementById('root')
if (!root) throw new Error('Dashboard root is missing.')
const scenario = import.meta.env.DEV
  ? (new URLSearchParams(location.search).get('scenario') ?? 'default')
  : 'default'
const session = createSession(scenario)
createRoot(root).render(
  <StrictMode>
    <BrowserRouter>
      <Dashboard session={session} />
    </BrowserRouter>
  </StrictMode>,
)
