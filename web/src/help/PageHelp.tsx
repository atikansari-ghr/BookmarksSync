import type { NavKey } from '../shell/nav'
import { useHelp } from './HelpProvider'
import { SCREEN_HELP } from './tours'

/** The screen's Learn more and Show me how buttons, shown in the page header. */
export function PageHelp({ current, isAdmin }: { current: NavKey; isAdmin: boolean }) {
  const { openArticle, startTour, activeTour } = useHelp()
  const help = SCREEN_HELP[current]
  if (!help || (help.article.startsWith('admin/') && !isAdmin)) return null
  return (
    <span className="page-help" data-tour="page-help">
      <button type="button" className="btn ghost small" onClick={() => openArticle(help.article)}>Learn more</button>
      {help.tour && <button type="button" className="btn ghost small" disabled={activeTour === help.tour} onClick={() => startTour(help.tour!)}>Show me how</button>}
    </span>
  )
}
