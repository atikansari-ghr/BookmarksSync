import { useCallback, useEffect, useId, useRef, useState } from 'react'
import { ApiError } from '../api'
import { ALERTS_CHANGED, announceUnread, relativeTime, type AlertItem, type AlertPage } from '../alerts'
import { useApp } from '../context'

const POLL_MS = 60_000

export function BellIcon() {
  return (
    <svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true" focusable="false">
      <g fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round">
        <path d="M6 9a6 6 0 1 1 12 0c0 5 2 6.5 2 6.5H4S6 14 6 9z" />
        <path d="M10 19a2.2 2.2 0 0 0 4 0" />
      </g>
    </svg>
  )
}

/**
 * The workspace alert bell: unread count, refreshed every minute while the tab is
 * visible, and a short list of the newest alerts. Hidden when the server has no alert
 * service (503) or the inbox is not available (404).
 */
export function AlertBell() {
  const { client, navigate } = useApp()
  const [unread, setUnread] = useState<number | null>(null)
  const [hidden, setHidden] = useState(false)
  const [open, setOpen] = useState(false)
  const [items, setItems] = useState<AlertItem[] | null>(null)
  const [failed, setFailed] = useState(false)
  const wrap = useRef<HTMLDivElement>(null)
  const button = useRef<HTMLButtonElement>(null)
  const panelId = useId()

  const refreshCount = useCallback(async () => {
    try {
      const page = await client.request<AlertPage>('GET', '/api/v1/me/alerts?limit=1', undefined, { reauth: false })
      setUnread(page.unreadCount)
    } catch (err) {
      if (err instanceof ApiError && (err.status === 503 || err.status === 404 || err.status === 401)) setHidden(true)
    }
  }, [client])

  useEffect(() => {
    void refreshCount()
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void refreshCount()
    }, POLL_MS)
    const onChange = (e: Event) => setUnread((e as CustomEvent<number>).detail)
    const onVisible = () => { if (document.visibilityState === 'visible') void refreshCount() }
    window.addEventListener(ALERTS_CHANGED, onChange)
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      window.clearInterval(timer)
      window.removeEventListener(ALERTS_CHANGED, onChange)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [refreshCount])

  useEffect(() => {
    if (!open) return
    let live = true
    setFailed(false)
    client.request<AlertPage>('GET', '/api/v1/me/alerts?limit=5', undefined, { reauth: false })
      .then((page) => { if (live) { setItems(page.items ?? []); setUnread(page.unreadCount) } })
      .catch(() => { if (live) setFailed(true) })
    const onDown = (e: MouseEvent) => { if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false) }
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') { setOpen(false); button.current?.focus() } }
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      live = false
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [open, client])

  async function markAllRead() {
    try {
      const r = await client.request<{ unreadCount: number }>('POST', '/api/v1/me/alerts/read', { all: true })
      setItems((list) => list?.map((i) => ({ ...i, read: true })) ?? list)
      announceUnread(r.unreadCount)
    } catch {
      setFailed(true)
    }
  }

  function openAll(e: React.MouseEvent) {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return
    e.preventDefault()
    setOpen(false)
    navigate('/alerts')
  }

  if (hidden) return null
  const count = unread ?? 0
  const label = count ? `Alerts, ${count} unread` : 'Alerts, none unread'

  return (
    <div className="alert-bell" ref={wrap}>
      <button ref={button} type="button" className="bell-button" aria-label={label} aria-expanded={open} aria-controls={open ? panelId : undefined} onClick={() => setOpen((v) => !v)}>
        <BellIcon />
        {count > 0 && <span className="bell-count" aria-hidden="true">{count > 99 ? '99+' : count}</span>}
      </button>
      {open && (
        <div id={panelId} className="bell-panel glass" role="region" aria-label="Recent alerts">
          <div className="bell-panel-head">
            <strong>Alerts</strong>
            {count > 0 && <button type="button" className="link-button small" onClick={() => void markAllRead()}>Mark all read</button>}
          </div>
          {failed ? <p className="error small" role="alert">Alerts could not be loaded.</p>
            : items === null ? <p className="muted small" aria-busy="true">Loading alerts…</p>
            : items.length === 0 ? <p className="muted small">You have no alerts.</p>
            : <ul className="bell-list">
                {items.map((a) => (
                  <li key={a.id} className={a.read ? 'read' : 'unread'}>
                    <span className={`sev-dot sev-${a.severity}`} aria-hidden="true" />
                    <span className="bell-item">
                      <span className="bell-title">{a.title}{!a.read && <span className="visually-hidden"> (unread)</span>}</span>
                      <span className="muted small" title={new Date(a.lastSeenAt).toLocaleString()}>{relativeTime(a.lastSeenAt)}{a.occurrences > 1 ? ` · ${a.occurrences} times` : ''}</span>
                    </span>
                  </li>
                ))}
              </ul>}
          <a className="btn ghost small block" href="/alerts" onClick={openAll}>View all alerts</a>
        </div>
      )}
    </div>
  )
}
