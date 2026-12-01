import { useEffect, useMemo, useState } from 'react'
import { useApp } from '../context'
import { Dialog } from '../components/Dialog'
import { Busy } from '../components/common'
import { helpApi, helpImageUrl, type HelpArticle } from './api'
import { Markdown, parseMarkdown } from './markdown'

/**
 * A guide shown over the current screen (Learn more). It is a modal dialog: focus is
 * trapped and returns to the button that opened it. Long guides scroll inside it.
 */
export function HelpDialog({ id, onClose, onOpenGuide, onTour }: { id: string; onClose: () => void; onOpenGuide: (id: string) => void; onTour: (tour: string) => void }) {
  const { client, navigate } = useApp()
  const [data, setData] = useState<HelpArticle | null>(null)
  const [error, setError] = useState(false)
  const [current, setCurrent] = useState(id)

  useEffect(() => {
    let live = true
    setData(null)
    setError(false)
    helpApi(client).article(current).then((d) => { if (live) setData(d) }).catch(() => { if (live) setError(true) })
    return () => { live = false }
  }, [client, current])

  const blocks = useMemo(() => (data ? parseMarkdown(data.body) : []), [data])
  const title = data?.article.title ?? 'Help'

  return (
    <Dialog title={title} onClose={onClose}>
      <div className="help-dialog-body">
        {!data && !error && <Busy label="Loading the guide…" />}
        {error && <p className="error" role="alert">This guide could not be loaded right now.</p>}
        {data && (
          <>
            <p className="muted">{data.article.summary}</p>
            <div className="guide-body">
              <Markdown
                blocks={blocks}
                opts={{
                  onGuide: setCurrent,
                  onNavigate: (p) => { onClose(); navigate(p) },
                  imageUrl: (src) => helpImageUrl(data.article.audience, src),
                  onExpand: (url) => window.open(url, '_blank', 'noopener'),
                }}
              />
            </div>
          </>
        )}
      </div>
      <div className="actions">
        {data?.article.tour && <button type="button" className="btn outline" onClick={() => onTour(data.article.tour!)}>Show me how</button>}
        <button type="button" className="btn outline" onClick={() => onOpenGuide(current)}>Open in Help & Guides</button>
        <button type="button" className="btn primary" onClick={onClose}>Close</button>
      </div>
    </Dialog>
  )
}
