import { createContext, useContext } from 'react'
import type { Client, PublicPresentation, SessionState } from './api'
import type { Appearance } from './appearance'

export interface AppContextValue {
  client: Client
  navigate: (path: string, opts?: { replace?: boolean; notice?: string }) => void
  session: SessionState | null
  setSession: (s: SessionState | null) => void
  /** Leave the app for an external URL (identity provider). */
  leave: (url: string) => void
  /** The signed-in person's saved interface style; Hybrid until loaded. */
  appearance: Appearance
  /** Shows a new appearance at once (saving is the caller's job). */
  setAppearance: (v: Appearance) => void
  /** An administrator's saved last workspace ("admin" or "bookmarks"), once loaded. */
  lastWorkspace: string | undefined
  setLastWorkspace: (v: string) => void
  /** A one-time message passed with the last navigation (shown by the workspace frame). */
  notice: string
  presentation: PublicPresentation
  /** True once settings show the person hasn't dismissed the Help & Guides introduction. */
  helpIntro: boolean
  dismissHelpIntro: () => void
  setPresentation: (v: PublicPresentation) => void
}

export const AppContext = createContext<AppContextValue | null>(null)

export function useApp(): AppContextValue {
  const v = useContext(AppContext)
  if (!v) throw new Error('useApp outside AppContext')
  return v
}
