import { useEffect, useState } from 'react'
import { ApiError } from '../api'
import { useApp } from '../context'

type Status = {
  enabled: boolean
  origins: number
  cached: number
  missing: number
  blocked: number
  pending: number
  due: number
  cacheBytes: number
  fetchAttempts: number
  lastScanAt: string | null
  lastFullScanAt: string | null
  lastRefreshAt: string | null
}

/** Site icon queue: on/off switch, aggregate counters and a rate-limited refresh. */
export function AdminSiteIcons() {
  const { client } = useApp()
  const [status, setStatus] = useState<Status | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  useEffect(() => {
    let live = true
    client.request<Status>('GET', '/api/v1/admin/site-icons')
      .then((s) => { if (live) setStatus(s) })
      .catch((e: unknown) => { if (live) setError(e instanceof ApiError ? e.message : 'Site icon status could not be loaded.') })
    return () => { live = false }
  }, [client])

  async function toggle(enabled: boolean) {
    setBusy(true); setError(''); setNotice('')
    try {
      setStatus(await client.request<Status>('PATCH', '/api/v1/admin/site-icons', { enabled }))
      setNotice(enabled ? 'Site icons turned on. Icons appear gradually as the background queue works through your bookmarks.' : 'Site icon fetching turned off. Icons already cached are still shown.')
    } catch (e) { setError(e instanceof ApiError ? e.message : 'Site icon setting could not be saved.') }
    finally { setBusy(false) }
  }

  async function refresh(scope: 'failed' | 'all') {
    setBusy(true); setError(''); setNotice('')
    try {
      const r = await client.request<{ queued: number }>('POST', '/api/v1/admin/site-icons/refresh', { scope })
      setNotice(`${r.queued} ${r.queued === 1 ? 'site' : 'sites'} queued for another try.`)
      setStatus(await client.request<Status>('GET', '/api/v1/admin/site-icons'))
    } catch (e) { setError(e instanceof ApiError ? e.message : 'Refresh could not be started.') }
    finally { setBusy(false) }
  }

  return <section className="ws-card glass admin-section" aria-labelledby="site-icons-title">
    <div className="admin-section-head">
      <div>
        <h2 id="site-icons-title">Site icons</h2>
        <p className="muted small">When on, the server fetches each bookmarked public site's icon in the background, at most two at a time. No third-party icon service is used, internal addresses are never contacted, and syncing never waits for icons. Only totals are shown here.</p>
      </div>
      {status && <span className={status.enabled ? 'health-pill ok' : 'health-pill'}>{status.enabled ? 'On' : 'Off'}</span>}
    </div>
    {error && <p className="error" role="alert">{error}</p>}{notice && <p className="success" role="status">{notice}</p>}
    {status && <>
      <div className="admin-health-grid">
        <Metric label="Sites" value={String(status.origins)} />
        <Metric label="Icons cached" value={String(status.cached)} />
        <Metric label="No icon yet" value={String(status.missing + status.pending)} />
        <Metric label="Internal (fallback)" value={String(status.blocked)} />
        <Metric label="Waiting" value={String(status.due)} />
        <Metric label="Cache size" value={formatKB(status.cacheBytes)} />
      </div>
      <p className="muted small">The icon cache is not included in backups; it is rebuilt automatically. {status.lastFullScanAt ? `Last full scan ${new Date(status.lastFullScanAt).toLocaleString()}.` : ''}</p>
      <div className="actions">
        <button type="button" className={status.enabled ? 'btn outline' : 'btn primary'} disabled={busy} onClick={() => void toggle(!status.enabled)}>{status.enabled ? 'Turn off site icons' : 'Turn on site icons'}</button>
        <button type="button" className="btn outline" disabled={busy || !status.enabled} onClick={() => void refresh('failed')}>Retry sites without icons</button>
        <button type="button" className="btn ghost" disabled={busy || !status.enabled} onClick={() => void refresh('all')}>Refresh all icons</button>
      </div>
    </>}
  </section>
}

function Metric({ label, value }: { label: string; value: string }) { return <div className="admin-metric"><span className="muted small">{label}</span><strong>{value}</strong></div> }
function formatKB(n: number) { return n < 1024 ? `${n} B` : n < 1024 * 1024 ? `${(n / 1024).toFixed(1)} KB` : `${(n / 1024 / 1024).toFixed(1)} MB` }
