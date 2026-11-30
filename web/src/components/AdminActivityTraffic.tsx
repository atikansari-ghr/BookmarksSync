import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { isCancelled, serverMessage, type Client } from '../api'
import { useApp } from '../context'
import { accountName, saveSecuritySettings, type SecuritySettings } from './securityShared'

type AuditEntry = { id: number; createdAt: string; event: string; outcome: 'success' | 'failure' | 'denied' | string; method?: string; actorId?: number; targetType?: string; targetId?: number; clientIp?: string; country?: string }
type Count = { key: string; requests: number }
type HourPoint = { hour: string; requests: number; denied: number; errors: number }
type Summary = { from: string; to: string; total: number; byCategory: Count[]; byStatus: Count[]; byDecision: Count[]; byCountry: Count[]; syncErrors: number; hourly: HourPoint[]; authOutcomes: Record<string, Record<string, number>> | null }
type Recorder = { enabled: boolean; recordedRequests: number; droppedRequests: number; pendingKeys: number; flushes: number; flushErrors: number; lastFlushMillis: number; failureAuditDropped: number; trackedAddresses: number; activeBlocksCached: number }

const PAGE = 25

const eventLabels: Record<string, string> = {
  login_succeeded: 'Signed in',
  login_failed: 'Sign-in failed',
  temporary_login_succeeded: 'Signed in with a temporary password',
  ip_blocked: 'Address blocked after failed sign-ins',
  ip_block_created: 'Address blocked by an administrator',
  ip_unblocked: 'Address unblocked',
  security_settings_updated: 'Security settings changed',
  network_policy_applied: 'Access policy change applied (waiting for confirmation)',
  network_policy_undo_applied: 'Access policy undo applied (waiting for confirmation)',
  network_policy_confirmed: 'Access policy change confirmed',
  network_policy_canceled: 'Access policy change cancelled',
  network_policy_rolled_back: 'Unconfirmed access policy change rolled back',
  network_access_rule_expired: 'Temporary access rule ended',
  geoip_update_requested: 'GeoIP update requested',
  geoip_database_uploaded: 'GeoIP database uploaded',
  geoip_database_upload_rejected: 'GeoIP database upload rejected',
  geoip_settings_updated: 'GeoIP update settings changed',
  geoip_license_key_replaced: 'MaxMind license key replaced',
  geoip_license_key_cleared: 'MaxMind license key cleared',
  geoip_update_succeeded: 'GeoIP database updated',
  geoip_update_failed: 'GeoIP database update failed',
  audit_exported: 'Audit log exported',
  traffic_exported: 'Traffic totals exported',
}
const methodLabels: Record<string, string> = { password: 'password', reauth: 'password confirmation', second_factor: 'two-step code', app_credential: 'Floccus app password', passkey: 'passkey', oidc: 'single sign-on', unknown: 'other' }
const categoryLabels: Record<string, string> = { sync: 'Floccus sync', api: 'Web app API', auth: 'Sign-in', admin: 'Administration', health: 'Health checks', ui: 'Web pages', other: 'Other' }
const decisionLabels: Record<string, string> = { allowed: 'Allowed', denied_network: 'Refused by access policy', denied_block: 'Refused: blocked address' }
const ranges = [{ label: 'Last 24 hours', hours: 24 }, { label: 'Last 7 days', hours: 168 }, { label: 'Last 30 days', hours: 720 }, { label: 'Last 90 days', hours: 2160 }]

/**
 * Activity & Traffic: the security audit log (filterable, paged) and privacy-preserving
 * traffic aggregates with their retention settings. No paths, queries or bookmark data
 * reach this screen; the server only keeps route categories and counts.
 */
export function AdminActivityTraffic({ accountNames: names }: { accountNames: Record<number, string> }) {
  const { client } = useApp()
  const [settings, setSettings] = useState<SecuritySettings | null>(null)
  const [retention, setRetention] = useState({ auditRetentionDays: '', trafficEnabled: true, trafficRetentionDays: '' })
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    let live = true
    client.request<{ settings: SecuritySettings }>('GET', '/api/v1/admin/security/settings').then((s) => {
      if (!live) return
      setSettings(s.settings)
      setRetention({ auditRetentionDays: String(s.settings.auditRetentionDays), trafficEnabled: s.settings.trafficEnabled, trafficRetentionDays: String(s.settings.trafficRetentionDays) })
    }).catch((e: unknown) => { if (live) setError(serverMessage(e, 'Activity settings could not be loaded.')) })
    return () => { live = false }
  }, [client])

  async function saveRetention(e: FormEvent) {
    e.preventDefault()
    setBusy(true); setError(''); setNotice('')
    try {
      const saved = await saveSecuritySettings(client, { auditRetentionDays: Number(retention.auditRetentionDays), trafficEnabled: retention.trafficEnabled, trafficRetentionDays: Number(retention.trafficRetentionDays) })
      setSettings(saved)
      setRetention({ auditRetentionDays: String(saved.auditRetentionDays), trafficEnabled: saved.trafficEnabled, trafficRetentionDays: String(saved.trafficRetentionDays) })
      setNotice('Activity settings saved.')
    } catch (e) { if (!isCancelled(e)) setError(serverMessage(e, 'Activity settings could not be saved.')) } finally { setBusy(false) }
  }

  return <section className="ws-card glass admin-section" aria-labelledby="activity-traffic-title">
    <div>
      <h2 id="activity-traffic-title">Activity &amp; traffic</h2>
      <p className="muted small">Sign-ins, blocks and security changes, plus request totals by kind. Bookmark titles, addresses, tags and search terms are never recorded here.</p>
    </div>
    <AuditLog names={names} retentionDays={settings?.auditRetentionDays} />
    <Traffic enabled={settings?.trafficEnabled} />
    {error && <p className="error" role="alert">{error}</p>}
    {notice && <p className="success" role="status">{notice}</p>}
    {settings && <form className="stack" onSubmit={saveRetention} aria-label="Activity settings">
      <h3>Keep records</h3>
      <div className="secprot-rule">
        <label className="field"><span>Audit log (days)</span><input type="number" inputMode="numeric" min={0} max={3650} required value={retention.auditRetentionDays} onChange={(e) => setRetention({ ...retention, auditRetentionDays: e.target.value })} /></label>
        <label className="field"><span>Traffic totals (days)</span><input type="number" inputMode="numeric" min={1} max={730} required value={retention.trafficRetentionDays} onChange={(e) => setRetention({ ...retention, trafficRetentionDays: e.target.value })} /></label>
        <label className="secprot-check secprot-check-field"><input type="checkbox" checked={retention.trafficEnabled} onChange={(e) => setRetention({ ...retention, trafficEnabled: e.target.checked })} /> Count traffic</label>
      </div>
      {retention.auditRetentionDays.trim() === '0'
        ? <p className="secprot-warning" role="note">0 keeps audit entries forever. They include visitors' IP addresses, so the log will grow without limit.</p>
        : <p className="muted small">Older entries are removed in small batches in the background. Audit entries include the visitor's IP address until they are removed.</p>}
      <div className="actions"><button className="btn primary" type="submit" disabled={busy}>Save activity settings</button></div>
    </form>}
  </section>
}

function AuditLog({ names, retentionDays }: { names: Record<number, string>; retentionDays?: number }) {
  const { client } = useApp()
  const [items, setItems] = useState<AuditEntry[]>([])
  const [next, setNext] = useState<number | null>(null)
  const [event, setEvent] = useState('')
  const [outcome, setOutcome] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  const load = useCallback(async (before: number | null) => {
    const q = new URLSearchParams({ limit: String(PAGE) })
    if (before) q.set('before', String(before))
    if (event) q.set('event', event)
    if (outcome) q.set('outcome', outcome)
    return client.request<{ items: AuditEntry[] | null; nextBefore: number | null }>('GET', `/api/v1/admin/security/audit?${q}`)
  }, [client, event, outcome])

  useEffect(() => {
    let live = true
    setLoading(true); setError('')
    load(null).then((r) => { if (live) { setItems(r.items ?? []); setNext(r.nextBefore ?? null) } })
      .catch((e: unknown) => { if (live) setError(serverMessage(e, 'The audit log could not be loaded.')) })
      .finally(() => { if (live) setLoading(false) })
    return () => { live = false }
  }, [load])

  async function more() {
    if (!next) return
    setLoading(true); setError('')
    try {
      const r = await load(next)
      setItems((old) => [...old, ...(r.items ?? [])]); setNext(r.nextBefore ?? null)
    } catch (e) { setError(serverMessage(e, 'Older entries could not be loaded.')) } finally { setLoading(false) }
  }

  return <div className="stack">
    <div className="admin-section-head">
      <h3 id="audit-title">Security audit log</h3>
      <div className="secprot-filters">
        <label className="field"><span className="visually-hidden">Event</span><select aria-label="Filter by event" value={event} onChange={(e) => setEvent(e.target.value)}><option value="">All events</option>{Object.entries(eventLabels).map(([k, v]) => <option key={k} value={k}>{v}</option>)}</select></label>
        <label className="field"><span className="visually-hidden">Outcome</span><select aria-label="Filter by outcome" value={outcome} onChange={(e) => setOutcome(e.target.value)}><option value="">Any outcome</option><option value="success">Succeeded</option><option value="failure">Failed</option><option value="denied">Refused</option></select></label>
      </div>
    </div>
    {error && <p className="error" role="alert">{error}</p>}
    {items.length ? <ul className="secaudit-list" aria-labelledby="audit-title">{items.map((v) => <li key={v.id}>
      <span className={`secaudit-dot ${v.outcome}`} aria-hidden="true" />
      <div className="secaudit-main">
        <span><strong>{eventLabels[v.event] ?? humanize(v.event)}</strong>{v.method ? <span className="muted"> · {methodLabels[v.method] ?? humanize(v.method)}</span> : null}<span className="visually-hidden"> ({outcomeText(v.outcome)})</span></span>
        <span className="muted small">{auditDetail(v, names)}</span>
      </div>
      <time className="muted small" dateTime={v.createdAt}>{new Date(v.createdAt).toLocaleString()}</time>
    </li>)}</ul> : !loading && !error && <p className="muted">{event || outcome ? 'No entries match these filters.' : 'No security events recorded yet.'}</p>}
    {loading && <p className="muted" aria-busy="true">Loading audit log</p>}
    <div className="actions">
      {next && !loading && <button type="button" className="btn outline" onClick={() => void more()}>Show older entries</button>}
      {retentionDays !== undefined && <span className="muted small">{retentionDays === 0 ? 'Entries are kept forever.' : `Entries are kept for ${retentionDays} days.`}</span>}
    </div>
    <ExportControl
      label="Export audit log"
      what="audit log"
      options={[{ label: 'Last 7 days', value: 7 }, { label: 'Last 30 days', value: 30 }, { label: 'Last 90 days', value: 90 }, { label: 'Last 365 days', value: 365 }]}
      initial={30}
      path={(v) => `/api/v1/admin/security/audit/export?days=${v}`}
      fallbackName="bookmarksync-audit.csv"
      note="CSV with event codes, account numbers, client addresses and countries, up to 50,000 entries. The file contains visitors' IP addresses: store it securely. Exports are recorded in this log."
    />
  </div>
}

/**
 * A protected CSV export: the server asks for the password when the last sign-in is
 * not recent, records the export in the audit log and sends an uncacheable attachment.
 */
function ExportControl({ label, what, options, initial, path, fallbackName, note }: {
  label: string; what: string; options: { label: string; value: number }[]; initial: number
  path: (v: number) => string; fallbackName: string; note: string
}) {
  const { client } = useApp()
  const [value, setValue] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [done, setDone] = useState('')
  async function run() {
    setBusy(true); setError(''); setDone('')
    try {
      await saveDownload(client, path(value), fallbackName)
      setDone(`The ${what} export was downloaded.`)
    } catch (e) {
      if (!isCancelled(e)) setError(serverMessage(e, `The ${what} could not be exported.`))
    } finally { setBusy(false) }
  }
  return <div className="secexport" role="group" aria-label={label}>
    <div className="secexport-row">
      <label className="field"><span className="visually-hidden">{label} period</span>
        <select aria-label={`${label} period`} value={value} onChange={(e) => setValue(Number(e.target.value))}>{options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}</select>
      </label>
      <button type="button" className="btn outline" disabled={busy} onClick={() => void run()}>{busy ? 'Preparing…' : label}</button>
    </div>
    <p className="muted small">{note} You may be asked to confirm your password.</p>
    {error && <p className="error" role="alert">{error}</p>}
    {done && <p className="success" role="status">{done}</p>}
  </div>
}

async function saveDownload(client: Client, path: string, fallbackName: string) {
  const { blob, name } = await client.downloadFile(path, fallbackName)
  const url = URL.createObjectURL(blob)
  try {
    const a = document.createElement('a')
    a.href = url
    a.download = name
    a.rel = 'noopener'
    document.body.appendChild(a)
    a.click()
    a.remove()
  } finally {
    setTimeout(() => URL.revokeObjectURL(url), 0)
  }
}

function Traffic({ enabled }: { enabled?: boolean }) {
  const { client } = useApp()
  const [hours, setHours] = useState(24)
  const [data, setData] = useState<{ summary: Summary; recorder: Recorder } | null>(null)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    let live = true
    setLoading(true); setError('')
    client.request<{ summary: Summary; recorder: Recorder }>('GET', `/api/v1/admin/security/traffic?hours=${hours}`)
      .then((d) => { if (live) setData(d) })
      .catch((e: unknown) => { if (live) setError(serverMessage(e, 'Traffic totals could not be loaded.')) })
      .finally(() => { if (live) setLoading(false) })
    return () => { live = false }
  }, [client, hours])

  const s = data?.summary
  const denied = s ? s.byDecision.filter((c) => c.key !== 'allowed').reduce((n, c) => n + c.requests, 0) : 0
  const serverErrors = s?.byStatus.find((c) => c.key === '5xx')?.requests ?? 0

  return <div className="stack">
    <div className="admin-section-head">
      <h3 id="traffic-title">Traffic</h3>
      <label className="field secprot-filters"><span className="visually-hidden">Period</span><select aria-label="Traffic period" value={hours} onChange={(e) => setHours(Number(e.target.value))}>{ranges.map((r) => <option key={r.hours} value={r.hours}>{r.label}</option>)}</select></label>
    </div>
    {enabled === false && <p className="secprot-warning" role="note">Traffic counting is turned off. Totals below only cover the time it was on.</p>}
    {error && <p className="error" role="alert">{error}</p>}
    {loading && !data && <p className="muted" aria-busy="true">Loading traffic</p>}
    {s && <>
      <div className="admin-health-grid">
        <Metric label="Requests" value={s.total.toLocaleString()} />
        <Metric label="Refused" value={denied.toLocaleString()} />
        <Metric label="Server errors (5xx)" value={serverErrors.toLocaleString()} />
        <Metric label="Sync errors" value={s.syncErrors.toLocaleString()} />
      </div>
      {s.total > 0 ? <>
        <HourlyChart points={s.hourly} from={s.from} to={s.to} />
        <div className="sectraffic-breakdowns">
          <Breakdown title="By kind" counts={s.byCategory} label={(k) => categoryLabels[k] ?? humanize(k)} total={s.total} />
          <Breakdown title="By result" counts={s.byStatus} label={statusLabel} total={s.total} />
          <Breakdown title="Access decision" counts={s.byDecision} label={(k) => decisionLabels[k] ?? humanize(k)} total={s.total} />
          <Breakdown title="By country" counts={s.byCountry} label={countryLabel} total={s.total} />
        </div>
      </> : <p className="muted">No requests were counted in this period.</p>}
      <AuthOutcomes data={s.authOutcomes} />
      {data && <details className="sectraffic-recorder">
        <summary>Recorder overhead</summary>
        <p className="muted small">{data.recorder.recordedRequests.toLocaleString()} requests counted since the server started, {data.recorder.droppedRequests.toLocaleString()} not counted because the buffer was full. {data.recorder.flushes.toLocaleString()} saves to disk, {data.recorder.flushErrors.toLocaleString()} failed; the last took {data.recorder.lastFlushMillis.toFixed(1)} ms. {data.recorder.trackedAddresses.toLocaleString()} addresses with recent failed sign-ins are being tracked. {data.recorder.failureAuditDropped ? `${data.recorder.failureAuditDropped.toLocaleString()} failed sign-in audit entries were skipped during bursts (blocks are still recorded).` : ''}</p>
      </details>}
    </>}
    <ExportControl
      label="Export traffic totals"
      what="traffic totals"
      options={ranges.map((r) => ({ label: r.label, value: r.hours }))}
      initial={168}
      path={(v) => `/api/v1/admin/security/traffic/export?hours=${v}`}
      fallbackName="bookmarksync-traffic.csv"
      note="CSV of hourly request counts by kind, result, country and access decision. It has no paths, search terms or account details. Exports are recorded in the audit log."
    />
  </div>
}

/** Requests per hour (or per day for long periods) as a single-series bar chart. */
function HourlyChart({ points, from, to }: { points: HourPoint[]; from: string; to: string }) {
  const start = new Date(from).getTime()
  const end = new Date(to).getTime()
  const spanHours = Math.max(1, Math.round((end - start) / 3600000))
  const step = spanHours > 72 ? 24 : 1
  const buckets: { at: number; requests: number; denied: number; errors: number }[] = []
  for (let t = start; t < end; t += step * 3600000) buckets.push({ at: t, requests: 0, denied: 0, errors: 0 })
  for (const p of points) {
    const i = Math.floor((new Date(p.hour).getTime() - start) / (step * 3600000))
    const b = buckets[i]
    if (b) { b.requests += p.requests; b.denied += p.denied; b.errors += p.errors }
  }
  const max = Math.max(1, ...buckets.map((b) => b.requests))
  const unit = step === 24 ? 'day' : 'hour'
  const fmt = (t: number) => step === 24 ? new Date(t).toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) : new Date(t).toLocaleTimeString(undefined, { hour: 'numeric' })
  return <figure className="sectraffic-chart">
    <figcaption className="muted small">Requests per {unit}. Peak {max.toLocaleString()}.</figcaption>
    <div className="sectraffic-bars" role="list">
      {buckets.map((b) => {
        const text = `${fmt(b.at)}${step === 24 ? '' : ` ${new Date(b.at).toLocaleDateString(undefined, { month: 'short', day: 'numeric' })}`}: ${b.requests.toLocaleString()} requests, ${b.denied.toLocaleString()} refused, ${b.errors.toLocaleString()} server errors`
        return <div key={b.at} className="sectraffic-bar" role="listitem" tabIndex={0} aria-label={text} data-tip={text}>
          <span style={{ height: `${b.requests ? Math.max(3, (b.requests / max) * 100) : 0}%` }} />
        </div>
      })}
    </div>
    <div className="sectraffic-axis muted small" aria-hidden="true"><span>{fmt(buckets[0]?.at ?? start)}</span><span>{fmt(buckets[buckets.length - 1]?.at ?? end)}</span></div>
  </figure>
}

function Breakdown({ title, counts, label, total }: { title: string; counts: Count[]; label: (k: string) => string; total: number }) {
  return <div className="sectraffic-breakdown">
    <h4>{title}</h4>
    <table><tbody>{counts.map((c) => <tr key={c.key}>
      <th scope="row">{label(c.key)}</th>
      <td><span className="sectraffic-meter" aria-hidden="true"><span style={{ width: `${Math.max(2, (c.requests / total) * 100)}%` }} /></span></td>
      <td className="num">{c.requests.toLocaleString()}</td>
    </tr>)}</tbody></table>
  </div>
}

function AuthOutcomes({ data }: { data: Summary['authOutcomes'] }) {
  const rows = Object.entries(data ?? {}).map(([method, o]) => ({ method, ok: o.success ?? 0, failed: (o.failure ?? 0) + (o.denied ?? 0) })).sort((a, b) => (b.ok + b.failed) - (a.ok + a.failed))
  return <div className="sectraffic-breakdown">
    <h4>Sign-in results</h4>
    {rows.length ? <table className="sectraffic-auth"><thead><tr><th scope="col">Method</th><th scope="col" className="num">Succeeded</th><th scope="col" className="num">Failed</th></tr></thead>
      <tbody>{rows.map((r) => <tr key={r.method}><th scope="row">{methodLabels[r.method] ?? humanize(r.method)}</th><td className="num">{r.ok.toLocaleString()}</td><td className="num">{r.failed.toLocaleString()}</td></tr>)}</tbody></table>
      : <p className="muted small">No sign-ins in this period. Routine Floccus syncs are not counted as sign-ins.</p>}
  </div>
}

function Metric({ label, value }: { label: string; value: string }) { return <div className="admin-metric"><span className="muted small">{label}</span><strong>{value}</strong></div> }

function auditDetail(v: AuditEntry, names: Record<number, string>) {
  const parts: string[] = []
  const actor = accountName(names, v.actorId)
  if (actor && !(v.event.startsWith('login') || v.event === 'temporary_login_succeeded')) parts.push(`by ${actor}`)
  if (v.targetType === 'user' && v.targetId) parts.push(accountName(names, v.targetId))
  else if (v.targetType === 'ip_block' && v.targetId) parts.push(`block #${v.targetId}`)
  if (v.clientIp) parts.push(`from ${v.clientIp}${v.country ? ` (${v.country})` : ''}`)
  else if (v.country) parts.push(`from ${v.country}`)
  return parts.join(' · ') || outcomeText(v.outcome)
}
function outcomeText(o: string) { return o === 'success' ? 'succeeded' : o === 'failure' ? 'failed' : o === 'denied' ? 'refused' : o }
function statusLabel(k: string) { return ({ '2xx': 'Succeeded (2xx)', '3xx': 'Redirected (3xx)', '4xx': 'Rejected (4xx)', '5xx': 'Server error (5xx)', other: 'Other' } as Record<string, string>)[k] ?? k }
function countryLabel(k: string) {
  if (k === '--') return 'Unknown or local'
  if (k === 'other') return 'Other countries'
  try { return `${new Intl.DisplayNames(undefined, { type: 'region' }).of(k) ?? k} (${k})` } catch { return k }
}
function humanize(code: string) { const s = code.replaceAll('_', ' '); return s.charAt(0).toUpperCase() + s.slice(1) }
