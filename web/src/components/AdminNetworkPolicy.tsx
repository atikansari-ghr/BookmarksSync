import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { ApiError } from '../api'
import { useApp } from '../context'
import { InfoTip } from '../help/InfoTip'

type Decision = { allowed: boolean; reason: string; country: string; rule?: string }
type Rule = { action: 'block' | 'trust'; cidr: string; description: string; expiresAt: string | null; expiresLocal: string; active: boolean }
type Allowance = { country: string; start: string; end: string; startLocal: string; endLocal: string; reason: string; status: 'scheduled' | 'active' | 'expired' }
type Policy = { geoEnabled: boolean; mode: 'allow' | 'block'; countries: string[]; unknownCountry: 'deny' | 'allow'; allowances: Allowance[]; rules: Rule[]; timeZone: string }
type Revision = { id: number; state: string; kind: string; actorId?: number; createdAt: string; confirmBy?: string; resolvedAt?: string }
type PolicyState = {
  version: number
  confirmed: Revision
  policy: Policy
  pending: (Revision & { policy: Policy; secondsLeft: number }) | null
  database: { available: boolean; buildTime: string | null; edition: string }
  hostSettings: { source: string; trustedProxyCount: number; managementNetworkCount: number; youAreInManagement: boolean }
  connection: { ip: string; viaTrustedProxy: boolean; decision: Decision }
  confirmWindowSeconds: number
}
type Preview = { you: { ip: string; current: Decision; proposed: Decision }; test?: { ip: string; current: Decision; proposed: Decision }; warnings: string[] }

// Draft rows keep the local wall-clock strings the inputs edit; the server interprets
// them in the policy's time zone and stores UTC.
type RuleDraft = { action: 'block' | 'trust'; cidr: string; description: string; expires: string }
type AllowanceDraft = { country: string; start: string; end: string; reason: string; status?: string }
type Draft = { geoEnabled: boolean; mode: 'allow' | 'block'; countries: string; unknownCountry: 'deny' | 'allow'; timeZone: string; rules: RuleDraft[]; allowances: AllowanceDraft[] }

const reasonLabels: Record<string, string> = {
  client_address_unresolved: 'Address could not be resolved',
  blocked_rule: 'Blocked by an IP rule',
  management_network: 'Allowed: host management network',
  trusted_rule: 'Allowed: trusted network rule',
  geo_disabled: 'Allowed: geographic filtering is off',
  unknown_country_denied: 'Denied: location unknown',
  unknown_country_allowed: 'Allowed: unknown locations are allowed',
  temporary_allowance: 'Allowed: temporary country allowance',
  country_allowed: 'Allowed by the country rule',
  country_denied: 'Denied by the country rule',
}
const kindLabels: Record<string, string> = { migrated: 'Carried over at upgrade', apply: 'Change', undo: 'Undo', reset: 'Local CLI reset' }
const stateLabels: Record<string, string> = { pending: 'Waiting for confirmation', confirmed: 'Confirmed', rolled_back: 'Rolled back (not confirmed)', canceled: 'Canceled' }

function toDraft(p: Policy): Draft {
  return {
    geoEnabled: p.geoEnabled, mode: p.mode, countries: p.countries.join(', '), unknownCountry: p.unknownCountry, timeZone: p.timeZone,
    rules: p.rules.map((r) => ({ action: r.action, cidr: r.cidr, description: r.description, expires: r.expiresLocal })),
    allowances: p.allowances.map((a) => ({ country: a.country, start: a.startLocal, end: a.endLocal, reason: a.reason, status: a.status })),
  }
}

function toBody(d: Draft) {
  return {
    geoEnabled: d.geoEnabled, mode: d.mode, unknownCountry: d.unknownCountry, timeZone: d.timeZone.trim(),
    countries: d.countries.split(',').map((c) => c.trim()).filter(Boolean),
    rules: d.rules.map((r) => ({ action: r.action, cidr: r.cidr.trim(), description: r.description.trim(), expiresAt: r.expires || '' })),
    allowances: d.allowances.map((a) => ({ country: a.country.trim(), start: a.start, end: a.end, reason: a.reason.trim() })),
  }
}

function DecisionText({ d }: { d: Decision }) {
  return <span className={d.allowed ? 'netpol-ok' : 'netpol-bad'}>{reasonLabels[d.reason] ?? d.reason}{d.country ? ` (${d.country})` : ''}{d.rule ? `, rule ${d.rule}` : ''}</span>
}

/** Security & Access: geographic filtering, IP rules and temporary allowances with
 * preview, a confirmation window with automatic rollback, undo and history. */
export function AdminNetworkPolicy() {
  const { client } = useApp()
  const [state, setState] = useState<PolicyState | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [history, setHistory] = useState<Revision[]>([])
  const [preview, setPreview] = useState<Preview | null>(null)
  const [testAddress, setTestAddress] = useState('')
  const [acceptRisk, setAcceptRisk] = useState(false)
  const [needsRisk, setNeedsRisk] = useState(false)
  const [secondsLeft, setSecondsLeft] = useState(0)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const load = useCallback(async (resetDraft: boolean) => {
    const [s, h] = await Promise.all([
      client.request<PolicyState>('GET', '/api/v1/admin/network-policy'),
      client.request<{ items: Revision[] }>('GET', '/api/v1/admin/network-policy/revisions?limit=10'),
    ])
    setState(s); setHistory(h.items ?? [])
    setSecondsLeft(s.pending?.secondsLeft ?? 0)
    if (resetDraft) setDraft(toDraft(s.policy))
  }, [client])

  useEffect(() => {
    load(true).catch((e: unknown) => setError(e instanceof ApiError ? e.message : 'Access policy could not be loaded. Reload the page to try again.'))
  }, [load])

  // Count down a pending change; reload when its window closes so the page shows the rollback.
  useEffect(() => {
    if (!state?.pending) return
    const timer = window.setInterval(() => {
      setSecondsLeft((s) => {
        if (s <= 1) { window.clearInterval(timer); void load(true).catch(() => undefined); return 0 }
        return s - 1
      })
    }, 1000)
    return () => window.clearInterval(timer)
  }, [state?.pending, load])

  function edit(change: Partial<Draft>) { setDraft((d) => d ? { ...d, ...change } : d); setPreview(null); setNeedsRisk(false); setAcceptRisk(false); setNotice('') }
  function editRule(i: number, change: Partial<RuleDraft>) { if (draft) edit({ rules: draft.rules.map((r, j) => j === i ? { ...r, ...change } : r) }) }
  function editAllowance(i: number, change: Partial<AllowanceDraft>) { if (draft) edit({ allowances: draft.allowances.map((a, j) => j === i ? { ...a, ...change } : a) }) }

  async function runPreview() {
    if (!draft) return
    setBusy(true); setError('')
    try {
      setPreview(await client.request<Preview>('POST', '/api/v1/admin/network-policy/preview', { policy: toBody(draft), testAddress: testAddress.trim() }))
    } catch (e) { setError(e instanceof ApiError ? e.message : 'Preview failed.') }
    finally { setBusy(false) }
  }

  async function apply(e: FormEvent) {
    e.preventDefault()
    if (!draft || !state) return
    setBusy(true); setError(''); setNotice('')
    try {
      const s = await client.request<PolicyState>('POST', '/api/v1/admin/network-policy', { baseVersion: state.version, policy: toBody(draft), acceptLockoutRisk: acceptRisk })
      setState(s); setSecondsLeft(s.pending?.secondsLeft ?? 0); setNeedsRisk(false); setAcceptRisk(false)
      setNotice(`Change applied. It is rolled back automatically in ${s.confirmWindowSeconds} seconds unless you keep it.`)
      void load(false).catch(() => undefined)
    } catch (e) {
      if (e instanceof ApiError && e.code === 'lockout_risk') { setNeedsRisk(true); void runPreview() }
      setError(e instanceof ApiError ? e.message : 'The change could not be applied.')
    } finally { setBusy(false) }
  }

  async function resolve(action: 'confirm' | 'cancel') {
    if (!state?.pending) return
    setBusy(true); setError(''); setNotice('')
    try {
      await client.request<PolicyState>('POST', `/api/v1/admin/network-policy/${state.pending.id}/${action}`)
      await load(true)
      setNotice(action === 'confirm' ? 'Change kept.' : 'Change undone. The previous policy applies again.')
    } catch (e) { setError(e instanceof ApiError ? e.message : 'The change could not be updated.'); void load(true).catch(() => undefined) }
    finally { setBusy(false) }
  }

  async function undoLast() {
    if (!state) return
    setBusy(true); setError(''); setNotice('')
    try {
      const s = await client.request<PolicyState>('POST', '/api/v1/admin/network-policy/undo', { baseVersion: state.version })
      setState(s); setSecondsLeft(s.pending?.secondsLeft ?? 0)
      setNotice('The previous policy is applied again and waits for confirmation.')
      void load(false).catch(() => undefined)
    } catch (e) { setError(e instanceof ApiError ? e.message : 'Undo failed.') }
    finally { setBusy(false) }
  }

  const pending = state?.pending
  const tz = draft?.timeZone || 'Asia/Riyadh'
  return <section className="ws-card glass admin-section" aria-labelledby="network-policy-title">
    <div className="admin-section-head">
      <div>
        <h2 id="network-policy-title">Security &amp; Access: countries and networks</h2>
        <p className="muted small">Decides which addresses may reach any part of this server, including Floccus sync and health checks. Sign-in, rate limits and failed-sign-in blocks always still apply. Locations come from the local MaxMind country database and are approximate.</p>
      </div>
      {state && <span className={state.policy.geoEnabled ? 'health-pill ok' : 'health-pill'}>{state.policy.geoEnabled ? 'Country filtering on' : 'Country filtering off'}</span>}
    </div>
    {error && <p className="error" role="alert">{error}</p>}
    {notice && <p className="success" role="status">{notice}</p>}

    {pending && <div className="netpol-pending" role="status" aria-live="polite">
      <strong>A change is active and waiting for confirmation.</strong>
      <span>If you can still use the server, keep it. Otherwise it is rolled back automatically in <b>{secondsLeft}</b> seconds.</span>
      <div className="actions">
        <button type="button" className="btn primary" disabled={busy} onClick={() => void resolve('confirm')}>Keep this change</button>
        <button type="button" className="btn outline" disabled={busy} onClick={() => void resolve('cancel')}>Undo now</button>
      </div>
    </div>}

    {state && <div className="admin-health-grid">
      <div className="admin-metric"><span className="muted small">Your address</span><strong>{state.connection.ip || 'Unknown'}</strong><span className="muted small">{state.connection.viaTrustedProxy ? 'Through a trusted proxy' : 'Direct connection'}</span></div>
      <div className="admin-metric"><span className="muted small">Your access now</span><strong><DecisionText d={state.connection.decision} /></strong></div>
      <div className="admin-metric"><span className="muted small">Country database</span><strong>{state.database.available ? state.database.edition || 'Available' : 'Not available'}</strong><span className="muted small">{state.database.available && state.database.buildTime ? `Built ${new Date(state.database.buildTime).toLocaleDateString()}` : 'Locations are unknown until a database is installed'}</span></div>
      <div className="admin-metric"><span className="muted small">Server environment (read-only)</span><strong>{state.hostSettings.trustedProxyCount} trusted {state.hostSettings.trustedProxyCount === 1 ? 'proxy' : 'proxies'}, {state.hostSettings.managementNetworkCount} management {state.hostSettings.managementNetworkCount === 1 ? 'network' : 'networks'}</strong><span className="muted small">{state.hostSettings.youAreInManagement ? 'You are inside a management network.' : 'Set in the server environment; see the network access guide.'}</span></div>
    </div>}

    {draft && state && <form className="stack" onSubmit={apply} aria-label="Access policy">
      <fieldset className="netpol-fieldset" disabled={busy || !!pending}>
        <legend>Country rules</legend>
        <label className="netpol-check"><input type="checkbox" checked={draft.geoEnabled} onChange={(e) => edit({ geoEnabled: e.target.checked })} /> Filter visitors by country <span className="muted small" title="When off, country rules and allowances are skipped. IP block rules still apply.">(?)</span></label>
        <div className="admin-brand-grid">
          <label className="field"><span>Country rule</span><select aria-label="Country rule" value={draft.mode} onChange={(e) => edit({ mode: e.target.value as Draft['mode'] })}><option value="allow">Allow only listed countries</option><option value="block">Block listed countries</option></select></label>
          <label className="field"><span>Countries</span><input aria-label="Country codes" value={draft.countries} onChange={(e) => edit({ countries: e.target.value })} placeholder="IN, SA" /><span className="muted small">Two-letter ISO codes, comma-separated (for example SA for Saudi Arabia, IN for India).</span></label>
          <div className="field-tip-row"><label className="field"><span>Unknown locations</span><select aria-label="Unknown locations" value={draft.unknownCountry} onChange={(e) => edit({ unknownCountry: e.target.value as Draft['unknownCountry'] })}><option value="deny">Deny (recommended)</option><option value="allow">Allow</option></select><span className="muted small">Used when the database is missing or has no country for an address.</span></label><InfoTip label="unknown locations" article="admin/network-access">Applies when an address has no country, including when the country database is missing. Deny keeps the server closed except for management networks.</InfoTip></div>
          <label className="field"><span>Time zone for dates</span><input aria-label="Time zone" value={draft.timeZone} onChange={(e) => edit({ timeZone: e.target.value })} placeholder="Asia/Riyadh" /><span className="muted small">IANA name. Times are stored in UTC.</span></label>
        </div>
      </fieldset>

      <fieldset className="netpol-fieldset" disabled={busy || !!pending}>
        <legend>Temporary country allowances</legend>
        <p className="muted small">Admit a country for a limited time, for example while travelling. Start is included, end is not. Times are in {tz}.</p>
        {draft.allowances.length === 0 && <p className="muted small">No temporary allowances.</p>}
        {draft.allowances.map((a, i) => <div className="netpol-row" key={i}>
          <label className="field"><span>Country</span><input aria-label={`Allowance ${i + 1} country`} maxLength={2} value={a.country} onChange={(e) => editAllowance(i, { country: e.target.value })} /></label>
          <label className="field"><span>Starts</span><input aria-label={`Allowance ${i + 1} start`} type="datetime-local" value={a.start} onChange={(e) => editAllowance(i, { start: e.target.value })} /></label>
          <label className="field"><span>Ends</span><input aria-label={`Allowance ${i + 1} end`} type="datetime-local" value={a.end} onChange={(e) => editAllowance(i, { end: e.target.value })} /></label>
          <label className="field netpol-wide"><span>Reason</span><input aria-label={`Allowance ${i + 1} reason`} maxLength={200} value={a.reason} onChange={(e) => editAllowance(i, { reason: e.target.value })} /></label>
          <div className="netpol-row-end">{a.status && <span className="muted small">{a.status === 'active' ? 'Active' : a.status === 'scheduled' ? 'Scheduled' : 'Expired'}</span>}<button type="button" className="btn ghost" onClick={() => edit({ allowances: draft.allowances.filter((_, j) => j !== i) })}>Remove</button></div>
        </div>)}
        <div className="actions"><button type="button" className="btn outline" onClick={() => edit({ allowances: [...draft.allowances, { country: '', start: '', end: '', reason: '' }] })}>Add allowance</button></div>
      </fieldset>

      <fieldset className="netpol-fieldset" disabled={busy || !!pending}>
        <legend>IP and network rules</legend>
        <p className="muted small">Block rules refuse an address or range everywhere, even inside trusted or management networks. Trust rules skip the country check for a range you control; they do not skip sign-in. Private addresses are never trusted automatically. Behind a proxy, use the visitor's address, not the proxy's.</p>
        {draft.rules.length === 0 && <p className="muted small">No IP rules.</p>}
        {draft.rules.map((r, i) => <div className="netpol-row" key={i}>
          <label className="field"><span>Action</span><select aria-label={`Rule ${i + 1} action`} value={r.action} onChange={(e) => editRule(i, { action: e.target.value as RuleDraft['action'] })}><option value="block">Block</option><option value="trust">Trust</option></select></label>
          <label className="field"><span>Address or range</span><input aria-label={`Rule ${i + 1} address`} value={r.cidr} onChange={(e) => editRule(i, { cidr: e.target.value })} placeholder="203.0.113.0/24" /></label>
          <label className="field"><span>Expires (optional)</span><input aria-label={`Rule ${i + 1} expiry`} type="datetime-local" value={r.expires} onChange={(e) => editRule(i, { expires: e.target.value })} /></label>
          <label className="field netpol-wide"><span>Description</span><input aria-label={`Rule ${i + 1} description`} maxLength={200} value={r.description} onChange={(e) => editRule(i, { description: e.target.value })} /></label>
          <div className="netpol-row-end"><button type="button" className="btn ghost" onClick={() => edit({ rules: draft.rules.filter((_, j) => j !== i) })}>Remove</button></div>
        </div>)}
        <div className="actions"><button type="button" className="btn outline" onClick={() => edit({ rules: [...draft.rules, { action: 'block', cidr: '', description: '', expires: '' }] })}>Add rule</button></div>
      </fieldset>

      <fieldset className="netpol-fieldset" disabled={busy || !!pending}>
        <legend>Check before applying</legend>
        <div className="admin-brand-grid">
          <label className="field"><span>Also test an address (optional)</span><input aria-label="Test address" value={testAddress} onChange={(e) => setTestAddress(e.target.value)} placeholder="198.51.100.7" /></label>
        </div>
        <div className="actions"><button type="button" className="btn outline" data-tour="policy-preview" onClick={() => void runPreview()}>Preview</button></div>
        {preview && <div className="netpol-preview" aria-label="Preview result">
          <p>You ({preview.you.ip || 'unknown'}): now <DecisionText d={preview.you.current} />; after the change <DecisionText d={preview.you.proposed} />.</p>
          {preview.test && <p>{preview.test.ip}: now <DecisionText d={preview.test.current} />; after the change <DecisionText d={preview.test.proposed} />.</p>}
          {(preview.warnings ?? []).map((w) => <p key={w} className="netpol-warning">{w}</p>)}
        </div>}
        {needsRisk && <label className="netpol-check"><input type="checkbox" checked={acceptRisk} onChange={(e) => setAcceptRisk(e.target.checked)} /> I understand this blocks my current connection. If I cannot confirm it, it rolls back after {state.confirmWindowSeconds} seconds.</label>}
      </fieldset>

      <div className="actions">
        <button className="btn primary" type="submit" data-tour="policy-apply" disabled={busy || !!pending || (needsRisk && !acceptRisk)}>Apply change</button>
        <button className="btn ghost" type="button" disabled={busy || !!pending} onClick={() => { setDraft(toDraft(state.policy)); setPreview(null); setNeedsRisk(false) }}>Discard edits</button>
        <button className="btn ghost" type="button" disabled={busy || !!pending || !history.some((h) => h.id !== state.version && h.state === 'confirmed')} onClick={() => void undoLast()}>Undo last change</button>
      </div>
      <p className="muted small">Applying takes effect at once. You then have {state.confirmWindowSeconds} seconds to keep the change from a connection the new rules allow; otherwise it is rolled back, even if the server restarts.</p>
    </form>}

    {history.length > 0 && <details className="netpol-history">
      <summary>Recent changes</summary>
      <ul className="admin-activity">{history.map((h) => <li key={h.id}><span>#{h.id} {kindLabels[h.kind] ?? h.kind}: {stateLabels[h.state] ?? h.state}</span><span className="muted">{h.actorId ? `account #${h.actorId} · ` : ''}{new Date(h.createdAt).toLocaleString()}</span></li>)}</ul>
    </details>}

    <details className="netpol-history">
      <summary>Locked out? Recovery from the server console</summary>
      <p className="muted small">Run these on the server itself (they do not use the network). The reset restores country filtering with Saudi Arabia and India allowed, unknown locations denied, and no IP rules or allowances, and cancels any change waiting for confirmation.</p>
      <pre className="netpol-code">bookmarksync network policy --data-dir /var/lib/bookmarksync{'\n'}bookmarksync network reset-geo --data-dir /var/lib/bookmarksync</pre>
      <p className="muted small">With Docker, run <code>docker compose exec -T bookmarksync network reset-geo</code> from the deployment folder. Addresses listed in BOOKMARKSYNC_MANAGEMENT_CIDRS always bypass country rules (but not IP block rules) and stay a recovery path.</p>
    </details>
  </section>
}
