import { useCallback, useEffect, useMemo, useState } from 'react'
import { isCancelled, serverMessage } from '../api'
import { useApp } from '../context'
import { CopyButton } from './common'

export type Connection = {
  client: string
  peer: string
  peerTrustedProxy: boolean
  forwardedFor: string
  realIp: string
  country: string
  decision: 'allowed' | 'denied_network' | 'denied_block' | string
  reason: string
  rule: string
  user: string
  userAgent: string
  category: string
  lastStatus: number
  requests: number
  firstSeen: string
  lastSeen: string
}
type Report = { items: Connection[] | null; since: string; capacity: number; trustedProxies: string[] | null; yourAddress: string }
type Filter = 'all' | 'allowed' | 'denied'

const reasonLabels: Record<string, string> = {
  client_address_unresolved: 'Address could not be resolved',
  blocked_rule: 'Blocked by an IP rule',
  management_network: 'Host management network',
  trusted_rule: 'Trusted network rule',
  geo_disabled: 'Geographic filtering is off',
  unknown_country_denied: 'Location unknown',
  unknown_country_allowed: 'Unknown locations are allowed',
  temporary_allowance: 'Temporary country allowance',
  country_allowed: 'Country rule',
  country_denied: 'Country rule',
  address_blocked: 'Blocked address (failed sign-ins or manual block)',
}
const categoryLabels: Record<string, string> = { sync: 'Floccus sync', api: 'Web app', auth: 'Sign-in', admin: 'Administration', health: 'Health check', ui: 'Web page', other: 'Other' }

/** Suggested trust rules for a client: the host itself and, for IPv4, its /24. */
export function suggestedRules(address: string): string[] {
  if (!address) return []
  if (/^\d+\.\d+\.\d+\.\d+$/.test(address)) {
    const parts = address.split('.')
    return [`${address}/32`, `${parts.slice(0, 3).join('.')}.0/24`]
  }
  if (address.includes(':')) return [`${address}/128`]
  return []
}

/** Plain-language explanation of why a connection got its decision, with a fix hint. */
export function diagnose(c: Connection, trustedProxies: string[]): string[] {
  const notes: string[] = []
  const proxied = !!c.forwardedFor
  if (proxied && !c.peerTrustedProxy) {
    notes.push(`This request came through a proxy or tunnel at ${c.peer} that sent X-Forwarded-For “${c.forwardedFor}”. ${c.peer} is not a trusted proxy, so the server judged the proxy address, not the visitor. To judge the visitor instead, add ${c.peer} (or its network) to BOOKMARKSYNC_TRUSTED_PROXIES on the host and restart; or trust ${c.peer} with an IP rule if everything arriving through it is acceptable.`)
  }
  if (c.reason === 'client_address_unresolved') {
    notes.push(c.peerTrustedProxy
      ? `${c.peer} is a trusted proxy but sent no usable X-Forwarded-For header${c.forwardedFor ? ` (got “${c.forwardedFor}”)` : ''}, or every address in it is also a trusted proxy. Make the proxy append the visitor's address, or remove it from BOOKMARKSYNC_TRUSTED_PROXIES.`
      : 'The connecting address could not be read.')
  }
  if (c.reason === 'unknown_country_denied' && c.client) {
    const priv = isPrivateOrShared(c.client)
    notes.push(priv
      ? `${c.client} is a private or tunnel (CGNAT 100.64.0.0/10) address, so it has no country. Add a trust rule that contains ${c.client}, or set unknown locations to allowed.`
      : `${c.client} has no country in the GeoIP database. Add a trust rule for it, or load a newer country database.`)
  }
  if (c.reason === 'country_denied') notes.push(`${c.client} is in ${c.country || 'a country'} that the access policy does not allow.`)
  if (c.reason === 'blocked_rule') notes.push(`${c.client} matches the block rule ${c.rule}. Block rules win over trust rules.`)
  if (c.reason === 'address_blocked') notes.push(`${c.client} is on the blocked-address list (Sign-in protection tab). Unblock it there.`)
  if (!proxied && trustedProxies.length === 0 && c.decision !== 'allowed' && isPrivateOrShared(c.peer) && c.peer === c.client) {
    notes.push('No trusted proxies are configured, so a reverse proxy or tunnel on this network is always judged by its own address.')
  }
  return notes
}

function isPrivateOrShared(ip: string) {
  const m = /^(\d+)\.(\d+)\.\d+\.\d+$/.exec(ip)
  if (!m) return /^f[cd]/i.test(ip) || /^fe80/i.test(ip)
  const a = Number(m[1]), b = Number(m[2])
  return a === 10 || a === 127 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168) || (a === 100 && b >= 64 && b <= 127) || (a === 169 && b === 254)
}

/**
 * Security & Access > Connections: recent distinct clients as the server saw them,
 * with the forwarded chain, the access decision and the rule or reason behind it.
 * The list lives in server memory only and resets when the server restarts.
 */
export function AdminConnections() {
  const { client, navigate } = useApp()
  const [report, setReport] = useState<Report | null>(null)
  const [filter, setFilter] = useState<Filter>('all')
  const [search, setSearch] = useState('')
  const [auto, setAuto] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [open, setOpen] = useState<string | null>(null)

  const load = useCallback(async () => {
    try {
      const r = await client.request<Report>('GET', '/api/v1/admin/security/connections?limit=500')
      setReport(r); setError('')
    } catch (e) { if (!isCancelled(e)) setError(serverMessage(e, 'Connections could not be loaded.')) }
  }, [client])

  useEffect(() => { void load() }, [load])
  useEffect(() => {
    if (!auto) return
    const id = window.setInterval(() => { if (!document.hidden) void load() }, 5000)
    return () => window.clearInterval(id)
  }, [auto, load])

  async function clear() {
    setNotice(''); setError('')
    try {
      await client.request('DELETE', '/api/v1/admin/security/connections')
      setNotice('Connection list cleared.')
      await load()
    } catch (e) { if (!isCancelled(e)) setError(serverMessage(e, 'The list could not be cleared.')) }
  }

  const all = useMemo(() => report?.items ?? [], [report])
  const allowedCount = all.filter((c) => c.decision === 'allowed').length
  const deniedCount = all.length - allowedCount
  const shown = useMemo(() => {
    const q = search.trim().toLowerCase()
    return all.filter((c) => (filter === 'all' || (filter === 'allowed' ? c.decision === 'allowed' : c.decision !== 'allowed')) &&
      (!q || [c.client, c.peer, c.forwardedFor, c.user, c.userAgent, c.country].some((v) => v.toLowerCase().includes(q))))
  }, [all, filter, search])
  const proxies = report?.trustedProxies ?? []

  return <section className="ws-card glass admin-section" aria-labelledby="connections-title">
    <div className="admin-section-head">
      <div>
        <h2 id="connections-title">Connections</h2>
        <p className="muted small">Who reached this server recently, the address it judged, and why each one was allowed or refused. Kept in memory only (up to {report?.capacity ?? 500} distinct connections); cleared when the server restarts{report ? `, listing since ${new Date(report.since).toLocaleString()}` : ''}.</p>
      </div>
      <div className="conn-head-actions">
        <label className="secprot-check"><input type="checkbox" checked={auto} onChange={(e) => setAuto(e.target.checked)} /> Live</label>
        <button type="button" className="btn outline small" onClick={() => void load()}>Refresh</button>
        <button type="button" className="btn ghost small" onClick={() => void clear()}>Clear</button>
      </div>
    </div>

    <dl className="conn-summary">
      <div><dt>Allowed</dt><dd className="netpol-ok">{allowedCount}</dd></div>
      <div><dt>Refused</dt><dd className="netpol-bad">{deniedCount}</dd></div>
      <div><dt>Your address</dt><dd className="secprot-address">{report?.yourAddress || '—'}</dd></div>
      <div><dt>Trusted proxies (host)</dt><dd className="secprot-address">{proxies.length ? proxies.join(', ') : 'None configured'}</dd></div>
    </dl>

    <div className="secprot-filters" role="group" aria-label="Filter connections">
      <div className="conn-segments" role="radiogroup" aria-label="Decision">
        {([['all', `All (${all.length})`], ['allowed', `Allowed (${allowedCount})`], ['denied', `Refused (${deniedCount})`]] as [Filter, string][]).map(([v, label]) =>
          <button key={v} type="button" role="radio" aria-checked={filter === v} className={`btn small ${filter === v ? 'primary' : 'outline'}`} onClick={() => setFilter(v)}>{label}</button>)}
      </div>
      <label className="field"><span className="visually-hidden">Search</span><input type="search" aria-label="Search connections" placeholder="Search address, account or browser" value={search} onChange={(e) => setSearch(e.target.value)} /></label>
    </div>

    {error && <p className="error" role="alert">{error}</p>}
    {notice && <p className="success" role="status">{notice}</p>}
    {!report && !error && <p className="muted" aria-busy="true">Loading connections</p>}
    {report && (shown.length ? <ul className="conn-list" aria-labelledby="connections-title">{shown.map((c) => {
      const key = [c.client, c.peer, c.forwardedFor, c.decision, c.reason, c.rule, c.user, c.userAgent, c.firstSeen].join('|')
      const ok = c.decision === 'allowed'
      const notes = diagnose(c, proxies)
      const expanded = open === key
      return <li key={key} className={ok ? 'conn-item ok' : 'conn-item bad'}>
        <span className={`secaudit-dot ${ok ? 'success' : 'denied'}`} aria-hidden="true" />
        <div className="conn-main">
          <div className="conn-line">
            <strong className="secprot-address">{c.client || 'unresolved'}</strong>
            <span className={`conn-badge ${ok ? 'ok' : 'bad'}`}>{ok ? 'Allowed' : c.decision === 'denied_block' ? 'Blocked address' : 'Refused'}</span>
            <span className="muted small">{reasonLabels[c.reason] ?? c.reason}{c.rule ? ` · ${c.rule}` : ''}{c.country ? ` · ${c.country}` : ''}</span>
          </div>
          <div className="muted small conn-line">
            {c.peer !== c.client && <span>via <span className="secprot-address">{c.peer}</span> {c.peerTrustedProxy ? '(trusted proxy)' : c.forwardedFor ? '(not a trusted proxy)' : ''}</span>}
            {c.user && <span>account <strong>{c.user}</strong></span>}
            <span>{categoryLabels[c.category] ?? c.category} · HTTP {c.lastStatus}</span>
            <span>{c.requests.toLocaleString()} {c.requests === 1 ? 'request' : 'requests'}</span>
          </div>
          {notes.length > 0 && !ok && <p className="conn-hint small">{notes[0]}</p>}
          {expanded && <dl className="conn-details">
            <div><dt>Judged address</dt><dd className="secprot-address">{c.client || '—'}</dd></div>
            <div><dt>TCP peer</dt><dd className="secprot-address">{c.peer}{c.peerTrustedProxy ? ' (trusted proxy)' : ''}</dd></div>
            <div><dt>X-Forwarded-For</dt><dd className="secprot-address">{c.forwardedFor || '—'}</dd></div>
            <div><dt>X-Real-IP</dt><dd className="secprot-address">{c.realIp || '—'}</dd></div>
            <div><dt>Browser or app</dt><dd>{c.userAgent || '—'}</dd></div>
            <div><dt>First seen</dt><dd>{new Date(c.firstSeen).toLocaleString()}</dd></div>
            {notes.slice(ok ? 0 : 1).map((n, i) => <div key={i} className="conn-details-wide"><dt>Note</dt><dd>{n}</dd></div>)}
          </dl>}
          <div className="actions conn-actions">
            <button type="button" className="btn ghost small" aria-expanded={expanded} onClick={() => setOpen(expanded ? null : key)}>{expanded ? 'Hide details' : 'Details'}</button>
            {!ok && c.decision !== 'denied_block' && suggestedRules(c.client).map((r) => <CopyButton key={r} text={r} label={`Copy trust rule ${r}`} />)}
            {!ok && c.forwardedFor && !c.peerTrustedProxy && <CopyButton text={`BOOKMARKSYNC_TRUSTED_PROXIES=${c.peer}/${c.peer.includes(':') ? 128 : 32}`} label="Copy trusted-proxy setting" />}
            {!ok && c.decision !== 'denied_block' && <a className="btn ghost small" href="/admin/security" onClick={(e) => { e.preventDefault(); navigate('/admin/security') }}>Open access policy</a>}
          </div>
        </div>
        <time className="muted small" dateTime={c.lastSeen} title={`First seen ${new Date(c.firstSeen).toLocaleString()}`}>{new Date(c.lastSeen).toLocaleTimeString()}</time>
      </li>
    })}</ul> : <p className="muted">{all.length ? 'No connections match these filters.' : 'No connections recorded since the list started.'}</p>)}
  </section>
}
