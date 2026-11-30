import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { ApiError } from '../api'
import { severityLabel, typeHint, typeLabel, type AdminAlerts as AdminAlertsData, type AdminTypeSettings, type TypeDefaults } from '../alerts'
import { useApp } from '../context'

type Limits = { inboxRetentionDays: number; cooldownMinutes: number; maxAttempts: number }
const channelNames: Record<string, string> = { email: 'Email', telegram: 'Telegram', ops_email: 'Operational email', ops_telegram: 'Operational Telegram' }
const statusOrder = ['pending', 'sent', 'failed', 'skipped']

/**
 * Administrator alert settings: which alert types run, their default channels, the
 * operational (server-wide) recipients, inbox retention, cooldown and retry limits, and
 * outbox delivery counts. Provider credentials stay in the Notifications section.
 */
export function AdminAlerts() {
  const { client } = useApp()
  const [data, setData] = useState<AdminAlertsData | null>(null)
  const [limits, setLimits] = useState<Limits>({ inboxRetentionDays: 90, cooldownMinutes: 30, maxAttempts: 5 })
  const [types, setTypes] = useState<AdminTypeSettings[]>([])
  const [state, setState] = useState<'loading' | 'ready' | 'off' | 'error'>('loading')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  function adopt(d: AdminAlertsData) {
    setData(d)
    setLimits({ inboxRetentionDays: d.settings.inboxRetentionDays, cooldownMinutes: d.settings.cooldownMinutes, maxAttempts: d.settings.maxAttempts })
    setTypes(d.settings.types ?? [])
  }

  async function load() {
    try {
      adopt(await client.request<AdminAlertsData>('GET', '/api/v1/admin/alerts'))
      setState('ready')
    } catch (err) {
      setState(err instanceof ApiError && (err.status === 503 || err.status === 404) ? 'off' : 'error')
    }
  }
  useEffect(() => { void load() }, [client])

  const changedTypes = useMemo(() => {
    const before = new Map((data?.settings.types ?? []).map((t) => [t.type, t]))
    return types.filter((t) => {
      const b = before.get(t.type)
      return !b || b.enabled !== t.enabled || b.inApp !== t.inApp || b.email !== t.email || b.telegram !== t.telegram || b.ops !== t.ops
    })
  }, [data, types])
  const limitsChanged = !!data && (data.settings.inboxRetentionDays !== limits.inboxRetentionDays || data.settings.cooldownMinutes !== limits.cooldownMinutes || data.settings.maxAttempts !== limits.maxAttempts)
  const dirty = limitsChanged || changedTypes.length > 0
  const limitsValid = limits.inboxRetentionDays >= 1 && limits.inboxRetentionDays <= 3650 && limits.cooldownMinutes >= 0 && limits.cooldownMinutes <= 1440 && limits.maxAttempts >= 1 && limits.maxAttempts <= 10

  function setType(type: string, key: keyof TypeDefaults, value: boolean) {
    setNotice('')
    setTypes((list) => list.map((t) => (t.type === type ? { ...t, [key]: value } : t)))
  }

  async function save(e: FormEvent) {
    e.preventDefault()
    if (!dirty || !limitsValid) return
    setBusy(true); setError(''); setNotice('')
    try {
      const result = await client.request<AdminAlertsData>('PUT', '/api/v1/admin/alerts', {
        ...limits,
        types: changedTypes.map(({ type, enabled, inApp, email, telegram, ops }) => ({ type, enabled, inApp, email, telegram, ops: ops && types.find((t) => t.type === type)!.opsAvailable })),
      })
      adopt(result)
      setNotice('Alert settings saved.')
    } catch (err) {
      setError(err instanceof ApiError ? (err.status === 400 ? err.message : err.status === 403 ? 'Confirm your password to change alert settings.' : 'Alert settings could not be saved.') : 'Alert settings could not be saved.')
    } finally {
      setBusy(false)
    }
  }

  const heading = (
    <div>
      <h2 id="admin-alerts-title">Alerts</h2>
      <p className="muted small">Choose which alerts run and how they are delivered by default. Users can change channels for their own alerts in Alert settings. Email and Telegram use the providers configured under Notifications above.</p>
    </div>
  )

  if (state !== 'ready' || !data) {
    return (
      <section className="ws-card glass admin-section" aria-labelledby="admin-alerts-title">
        {heading}
        {state === 'loading' ? <p className="muted" aria-busy="true">Loading alert settings…</p>
          : state === 'off' ? <p className="muted">The alert service is not running on this server.</p>
          : <p className="error" role="alert">Alert settings could not be loaded. Reload the page to try again.</p>}
      </section>
    )
  }

  const d = data.delivery
  const byChannel = Object.entries(d.byChannel ?? {})

  return (
    <section className="ws-card glass admin-section" aria-labelledby="admin-alerts-title">
      {heading}
      {error && <p className="error" role="alert">{error}</p>}
      {notice && <p className="notice" role="status">{notice}</p>}
      <form className="stack" onSubmit={(e) => void save(e)}>
        <div className="admin-table-wrap">
          <table className="admin-table pref-table admin-alert-types responsive">
            <caption>Alert types and default channels</caption>
            <thead>
              <tr>
                <th scope="col">Alert</th>
                <th scope="col">Sent to</th>
                <th scope="col">On</th>
                <th scope="col">In-app</th>
                <th scope="col">Personal email</th>
                <th scope="col">Personal Telegram</th>
                <th scope="col">Operational recipients</th>
              </tr>
            </thead>
            <tbody>
              {types.map((t) => (
                <tr key={t.type} className={t.enabled ? undefined : 'unavailable'}>
                  <th scope="row">
                    <span className="pref-name">{typeLabel(t.type)}{t.severity !== 'info' && <span className={`badge sev-badge sev-${t.severity}`}>{severityLabel(t.severity)}</span>}</span>
                    <span className="muted small pref-hint">{typeHint(t.type)}</span>
                  </th>
                  <td className="small" data-label="Sent to">{t.audience === 'user' ? 'Account owner' : 'Administrators'}</td>
                  <td data-label="On"><input type="checkbox" className="pref-check" aria-label={`${typeLabel(t.type)}: enabled`} checked={t.enabled} onChange={(e) => setType(t.type, 'enabled', e.target.checked)} /></td>
                  {(['inApp', 'email', 'telegram'] as const).map((k) => (
                    <td key={k} data-label={k === 'inApp' ? 'In-app' : k === 'email' ? 'Personal email' : 'Personal Telegram'}><input type="checkbox" className="pref-check" aria-label={`${typeLabel(t.type)}: ${k === 'inApp' ? 'in-app' : k === 'email' ? 'personal email' : 'personal Telegram'} by default`} disabled={!t.enabled} checked={t[k]} onChange={(e) => setType(t.type, k, e.target.checked)} /></td>
                  ))}
                  <td data-label="Operational recipients">
                    {t.opsAvailable
                      ? <input type="checkbox" className="pref-check" aria-label={`${typeLabel(t.type)}: operational recipients`} disabled={!t.enabled} checked={t.ops} onChange={(e) => setType(t.type, 'ops', e.target.checked)} />
                      : t.audience === 'admins'
                        ? <span className="muted small" title="Sent to operational recipients through the administrator alert switches under Notifications.">Admin switches</span>
                        : <span className="muted small">Not offered</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <p className="muted small">Personal email and Telegram are defaults: each person still needs a verified channel and can change their own choice. Operational recipients are the administrator email and Telegram chat set under Notifications. Backup and account administration emails keep using the administrator alert switches there.</p>
        <div className="admin-brand-grid admin-alert-limits">
          <label className="field"><span>Keep in-app alerts for (days)</span><input type="number" min={1} max={3650} value={limits.inboxRetentionDays} onChange={(e) => setLimits({ ...limits, inboxRetentionDays: Number(e.target.value) })} /><span className="muted small">1 to 3650.</span></label>
          <label className="field"><span>Repeat cooldown (minutes)</span><input type="number" min={0} max={1440} value={limits.cooldownMinutes} onChange={(e) => setLimits({ ...limits, cooldownMinutes: Number(e.target.value) })} /><span className="muted small">The same alert within this window is folded into one entry. 0 turns folding off.</span></label>
          <label className="field"><span>Delivery attempts</span><input type="number" min={1} max={10} value={limits.maxAttempts} onChange={(e) => setLimits({ ...limits, maxAttempts: Number(e.target.value) })} /><span className="muted small">Email and Telegram retries after 1, 4, 16 and 64 minutes.</span></label>
        </div>
        {!limitsValid && <p className="error" role="alert">Check the limits: retention 1 to 3650 days, cooldown 0 to 1440 minutes, attempts 1 to 10.</p>}
        <div className="actions">
          <button type="button" className="btn ghost" disabled={busy || !dirty} onClick={() => { adopt(data); setNotice('') }}>Discard changes</button>
          <button type="submit" className="btn primary" disabled={busy || !dirty || !limitsValid}>Save alert settings</button>
        </div>
      </form>
      <div className="stack compact">
        <h3>Email and Telegram delivery (last 30 days)</h3>
        <div className="admin-health-grid">
          <Count label="Waiting" value={d.pending} />
          <Count label="Sent" value={d.sent} />
          <Count label="Failed" value={d.failed} />
          <Count label="Skipped (no provider or channel)" value={d.skipped} />
          <Count label="Dropped since restart" value={d.droppedSinceStart} />
        </div>
        {byChannel.length > 0 && (
          <div className="admin-table-wrap">
            <table className="admin-table delivery-table responsive">
              <caption className="visually-hidden">Deliveries by channel</caption>
              <thead><tr><th scope="col">Channel</th>{statusOrder.map((s) => <th key={s} scope="col">{s[0].toUpperCase() + s.slice(1)}</th>)}</tr></thead>
              <tbody>{byChannel.map(([ch, counts]) => <tr key={ch}><th scope="row">{channelNames[ch] ?? ch}</th>{statusOrder.map((s) => <td key={s} data-label={s[0].toUpperCase() + s.slice(1)}>{counts?.[s] ?? 0}</td>)}</tr>)}</tbody>
            </table>
          </div>
        )}
        {d.failed > 0 && <p className="muted small">Failed deliveries used every attempt. Check the provider settings above and send a test message.</p>}
      </div>
    </section>
  )
}

function Count({ label, value }: { label: string; value: number }) {
  return <div className="admin-metric"><span className="muted small">{label}</span><strong>{value}</strong></div>
}
