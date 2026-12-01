import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useApp } from '../context'
import { HelpDialog } from './HelpDialog'
import { TourRunner } from './Tour'
import { tourById } from './tours'

interface HelpContextValue {
  /** Opens a guide ("user/slug") in a help dialog over the current screen. */
  openArticle: (id: string) => void
  /** Starts a walkthrough; it moves to the walkthrough's screen first if needed. */
  startTour: (id: string) => void
  /** The walkthrough running now, if any. */
  activeTour: string | null
}

const HelpContext = createContext<HelpContextValue | null>(null)

export function useHelp(): HelpContextValue {
  return useContext(HelpContext) ?? { openArticle: () => undefined, startTour: () => undefined, activeTour: null }
}

/**
 * Owns the help dialog and the walkthrough so only one help overlay shows at a time.
 * Opening a guide ends a running walkthrough; starting a walkthrough closes the guide.
 */
export function HelpProvider({ path, children }: { path: string; children: ReactNode }) {
  const { navigate, session } = useApp()
  const [article, setArticle] = useState<string | null>(null)
  const [tour, setTour] = useState<string | null>(null)
  const [notice, setNotice] = useState('')
  const owner = useRef(session?.user.id ?? null)

  // A different account (or signing out) ends any help overlay.
  useEffect(() => {
    const id = session?.user.id ?? null
    if (owner.current !== id) {
      owner.current = id
      setArticle(null)
      setTour(null)
    }
  }, [session?.user.id])

  const openArticle = useCallback((id: string) => { setTour(null); setNotice(''); setArticle(id) }, [])
  const startTour = useCallback((id: string) => {
    const t = tourById(id)
    if (!t) return
    setArticle(null)
    setNotice('')
    if (t.admin && !session?.user.isAdmin) {
      setNotice('That walkthrough is for administrators.')
      return
    }
    if (window.location.pathname !== t.route) navigate(t.route)
    setTour(id)
  }, [navigate, session?.user.isAdmin])

  const value = useMemo(() => ({ openArticle, startTour, activeTour: tour }), [openArticle, startTour, tour])
  return (
    <HelpContext.Provider value={value}>
      {children}
      {article && <HelpDialog id={article} onClose={() => setArticle(null)} onOpenGuide={(id) => { setArticle(null); navigate(`/help?article=${id}`) }} onTour={startTour} />}
      {tour && <TourRunner key={tour} tourId={tour} path={path} onEnd={(message) => { setTour(null); setNotice(message ?? '') }} />}
      {notice && (
        <div className="help-toast" role="status">
          {notice}
          <button type="button" className="link-button" onClick={() => setNotice('')}>Dismiss</button>
        </div>
      )}
    </HelpContext.Provider>
  )
}
