import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { ApiError } from '../api'
import { useApp } from '../context'

type Run = {
  id: number; trigger: 'manual' | 'scheduled' | 'upload'; state: 'queued' | 'running' | 'succeeded' | 'unchanged' | 'failed'
  errorCode?: string; edition?: string; buildTime?: string; queuedAt: string; startedAt?: string; finishedAt?: string
}
type Settings = { accountId: string; licenseKeySaved: boolean; edition: string; scheduleEnabled: boolean; weekday: number; time: string; timeZone: string }
type GeoState = {
  mode: 'app' | 'host'; writable: boolean; canStoreKey: boolean; settings: Settings; editions: string[]
  database: { available: boolean; buildTime: string | null; edition: string }
  active: Run | null; lastSuccess: Run | null; lastSuccessLocal: string; runs: Run[]
  nextScheduled: string | null; nextScheduledLocal: string; errorMessages: Record<string, string>; maxUploadBytes: number
}
type Draft = { accountId: string; licenseKey: string; edition: string; scheduleEnabled: boolean; weekday: number; time: string; timeZone: string }

const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']
const triggerLabels: Record<Run['trigger'], string> = { manual: 'Update now', scheduled: 'Scheduled', upload: 'Upload' }
const stateLabels: Record<Run['state'], string> = { queued: 'Queued', running: 'Running', succeeded: 'Installed', unchanged: 'Already current', failed: 'Failed' }

function toDraft(s: Settings): Draft {
  return { accountId: s.accountId, licenseKey: '', edition: s.edition, scheduleEnabled: s.scheduleEnabled, weekday: s.weekday, time: s.time, timeZone: s.timeZone }
}
function when(t?: string | null) { return t ? new Date(t).toLocaleString() : '' }

/** Security & Access: MaxMind country database status, credentials, upload and weekly updates. */
export function AdminGeoDatabase() {
  const { client } = useApp()
  const [state, setState] = useState<GeoState | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const load = useCallback(async (resetDraft: boolean) => {
    const s = await client.request<GeoState>('GET', '/api/v1/admin/geoip')
    setState(s)
    if (resetDraft) setDraft(toDraft(s.settings))
    return s
  }, [client])

  useEffect(() => {
    load(true).catch((e: unknown) => setError(e instanceof ApiError ? e.message : 'Country database status could not be loaded.'))
  }, [load])

  // While a download is queued or running, refresh until it finishes.
  useEffect(() => {
    if (!state?.active) return
    const timer = window.setTimeout(() => { void load(false).catch(() => undefined) }, 2000)
    return () => window.clearTimeout(timer)
  }, [state, load])

  function edit(change: Partial<Draft>) { setDraft((d) => d ? { ...d, ...change } : d); setNotice('') }

  async function save(e: FormEvent) {
    e.preventDefault()
    if (!draft) return
    setBusy(true); setError(''); setNotice('')
    try {
      const body: Record<string, unknown> = { accountId: draft.accountId.trim(), edition: draft.edition, scheduleEnabled: draft.scheduleEnabled, weekday: draft.weekday, time: draft.time, timeZone: draft.timeZone.trim() }
      if (draft.licenseKey.trim()) body.licenseKey = draft.licenseKey.trim()
      const s = await client.request<GeoState>('PUT', '/api/v1/admin/geoip/settings', body)
      setState(s); setDraft(toDraft(s.settings))
      setNotice(body.licenseKey ? 'Settings saved. The license key is stored encrypted and will not be shown again.' : 'Settings saved.')
    } catch (e) { setError(e instanceof ApiError ? e.message : 'Settings could not be saved.') }
    finally { setBusy(false) }
  }

  async function clearKey() {
    setBusy(true); setError(''); setNotice('')
    try {
      const s = await client.request<GeoState>('PUT', '/api/v1/admin/geoip/settings', { clearLicenseKey: true })
      setState(s); setDraft(toDraft(s.settings)); setNotice('Saved license key removed. Scheduled updates stop until a new key is entered.')
    } catch (e) { setError(e instanceof ApiError ? e.message : 'The key could not be removed.') }
    finally { setBusy(false) }
  }

  async function updateNow() {
    setBusy(true); setError(''); setNotice('')
    try {
      setState(await client.request<GeoState>('POST', '/api/v1/admin/geoip/update'))
      setNotice('Update queued. This page refreshes when it finishes.')
    } catch (e) { setError(e instanceof ApiError ? e.message : 'The update could not be started.') }
    finally { setBusy(false) }
  }

  async function upload(file?: File) {
    if (!file || !state) return
    setError(''); setNotice('')
    if (file.size > state.maxUploadBytes) { setError(`The file is larger than ${Math.round(state.maxUploadBytes / 1048576)} MiB.`); return }
    setBusy(true)
    try {
      const s = await client.uploadBinary<GeoState>('/api/v1/admin/geoip/upload', file)
      setState(s); setDraft(toDraft(s.settings))
      setNotice(s.runs[0]?.state === 'unchanged' ? 'That database is already installed.' : 'Database validated and installed. It is in use now.')
    } catch (e) { setError(e instanceof ApiError ? e.message : 'The file could not be uploaded.') }
    finally { setBusy(false) }
  }

  const s = state
  const app = s?.mode === 'app'
  const latestFailed = s?.runs[0]?.state === 'failed' ? s.runs[0] : null
  return <section className="ws-card glass admin-section" aria-labelledby="geo-db-title">
    <div className="admin-section-head">
      <div>
        <h2 id="geo-db-title">Country database</h2>
        <p className="muted small">The local MaxMind country database used by the rules above. Lookups never leave this server; only updates contact MaxMind. <a href="https://www.maxmind.com/en/geolite2/signup" target="_blank" rel="noreferrer noopener">Get a free GeoLite account</a>.</p>
      </div>
      {s && <span className={s.database.available ? 'health-pill ok' : 'health-pill bad'}>{s.database.available ? 'Database loaded' : 'No database'}</span>}
    </div>
    {error && <p className="error" role="alert">{error}</p>}
    {notice && <p className="success" role="status">{notice}</p>}

    {s && <div className="admin-health-grid">
      <div className="admin-metric"><span className="muted small">Loaded edition</span><strong>{s.database.available ? s.database.edition : 'None'}</strong><span className="muted small">{s.database.buildTime ? `Built ${new Date(s.database.buildTime).toLocaleDateString()}` : 'Locations are unknown'}</span></div>
      <div className="admin-metric"><span className="muted small">Managed by</span><strong>{app ? 'BookmarksSync' : 'The server host'}</strong><span className="muted small">{app ? (s.writable ? 'Updates and uploads available' : 'Database folder is not writable') : 'Credentials and schedule are outside this app'}</span></div>
      <div className="admin-metric"><span className="muted small">Last successful update</span><strong>{s.lastSuccess ? s.lastSuccessLocal || when(s.lastSuccess.finishedAt) : 'None recorded'}</strong>{s.lastSuccess && <span className="muted small">{triggerLabels[s.lastSuccess.trigger]}{s.lastSuccess.state === 'unchanged' ? ', already current' : ''}</span>}</div>
      <div className="admin-metric"><span className="muted small">Next scheduled update</span><strong>{s.active ? stateLabels[s.active.state] + '…' : s.nextScheduledLocal || 'Not scheduled'}</strong><span className="muted small">{s.nextScheduledLocal ? s.settings.timeZone : app ? 'Needs credentials and an enabled schedule' : 'See the host timer'}</span></div>
    </div>}

    {latestFailed && <p className="error" role="status">Last attempt failed ({triggerLabels[latestFailed.trigger]}, {when(latestFailed.finishedAt)}): {s?.errorMessages[latestFailed.errorCode ?? ''] ?? 'unknown error'}. The previous database is still in use.</p>}

    {s && !app && <div className="stack">
      <p className="muted small">This server reads a database that the host updates (the Debian <code>bookmarksync-geoip-update</code> timer or the Docker <code>geoip</code> profile). Its MaxMind credentials are stored on the host and are not visible here. To manage the account, uploads and schedule from this page instead, follow <b>Switching an existing installation</b> in the network access guide and set <code>BOOKMARKSYNC_GEOIP_UPDATES=app</code>.</p>
    </div>}

    {s && app && draft && <form className="stack" onSubmit={save} aria-label="MaxMind settings">
      <fieldset className="netpol-fieldset" disabled={busy}>
        <legend>MaxMind account</legend>
        {!s.canStoreKey && <p className="error">The instance key is unavailable, so a license key cannot be stored. Set BOOKMARKSYNC_PUBLIC_URL and restart.</p>}
        <div className="admin-brand-grid">
          <label className="field"><span>Account ID</span><input aria-label="MaxMind account ID" inputMode="numeric" autoComplete="off" maxLength={12} value={draft.accountId} onChange={(e) => edit({ accountId: e.target.value })} /><span className="muted small">The number shown under Account in your MaxMind portal.</span></label>
          <label className="field"><span>License key</span><input aria-label="MaxMind license key" type="password" autoComplete="new-password" spellCheck={false} value={draft.licenseKey} onChange={(e) => edit({ licenseKey: e.target.value })} placeholder={s.settings.licenseKeySaved ? 'Saved (leave blank to keep)' : 'Not set'} /><span className="muted small">Stored encrypted and never shown again. Create one under Manage License Keys.</span></label>
          <label className="field"><span>Edition</span><select aria-label="Database edition" value={draft.edition} onChange={(e) => edit({ edition: e.target.value })}>{s.editions.map((ed) => <option key={ed} value={ed}>{ed === 'GeoLite2-Country' ? 'GeoLite2 Country (free)' : 'GeoIP2 Country (paid)'}</option>)}</select></label>
        </div>
        {s.settings.licenseKeySaved && <div className="actions"><button type="button" className="btn ghost" onClick={() => void clearKey()}>Remove saved key</button></div>}
      </fieldset>
      <fieldset className="netpol-fieldset" disabled={busy}>
        <legend>Weekly update</legend>
        <label className="netpol-check"><input type="checkbox" checked={draft.scheduleEnabled} onChange={(e) => edit({ scheduleEnabled: e.target.checked })} /> Check for a new database every week</label>
        <div className="admin-brand-grid">
          <label className="field"><span>Day</span><select aria-label="Update day" value={draft.weekday} onChange={(e) => edit({ weekday: Number(e.target.value) })}>{weekdays.map((d, i) => <option key={d} value={i}>{d}</option>)}</select></label>
          <label className="field"><span>Time</span><input aria-label="Update time" type="time" value={draft.time} onChange={(e) => edit({ time: e.target.value })} /></label>
          <label className="field"><span>Time zone</span><input aria-label="Update time zone" value={draft.timeZone} onChange={(e) => edit({ timeZone: e.target.value })} placeholder="Asia/Riyadh" /><span className="muted small">IANA name, for example Asia/Riyadh.</span></label>
        </div>
        <p className="muted small">An update downloads only when MaxMind has published a newer build. Every file is checked before it replaces the current one; a failed update keeps the database you have.</p>
      </fieldset>
      <div className="actions">
        <button type="submit" className="btn primary" disabled={busy}>Save settings</button>
        <button type="button" className="btn outline" disabled={busy || !!s.active || !s.settings.licenseKeySaved || !s.settings.accountId} onClick={() => void updateNow()}>Update now</button>
        <label className={`btn outline${busy || s.active ? ' disabled' : ''}`}>Upload .mmdb file<input type="file" accept=".mmdb" hidden disabled={busy || !!s.active} aria-label="Upload country database file" onChange={(e) => { void upload(e.target.files?.[0]); e.target.value = '' }} /></label>
      </div>
    </form>}

    {s && s.runs.length > 0 && <details className="netpol-history">
      <summary>Update history</summary>
      <ul className="stack">{s.runs.map((r) => <li key={r.id} className="small">
        <b>{stateLabels[r.state]}</b> · {triggerLabels[r.trigger]} · {when(r.finishedAt ?? r.startedAt ?? r.queuedAt)}
        {r.edition && r.buildTime ? ` · ${r.edition} built ${new Date(r.buildTime).toLocaleDateString()}` : ''}
        {r.state === 'failed' ? ` · ${s.errorMessages[r.errorCode ?? ''] ?? r.errorCode}` : ''}
      </li>)}</ul>
    </details>}
  </section>
}
