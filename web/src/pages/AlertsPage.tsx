import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ApiError } from '../api'
import {
  announceUnread, relativeTime, severityLabel, typeHint, typeLabel,
  type AlertItem, type AlertPage, type AlertPreference,
} from '../alerts'
import { Busy } from '../components/common'
import { Workspace } from '../components/Workspace'
import { useApp } from '../context'

const PAGE = 25

type Tab = 'inbox' | 'settings'

/** In-app alert inbox and per-type alert channel choices (spec section 9). */
export function AlertsPage() {
  const [tab, setTab] = useState<Tab>(() => (window.location.hash === '#settings' ? 'settings' : 'inbox'))
  const choose = (t: Tab) => {
    setTab(t)
    window.history.replaceState(null, '', t === 'settings' ? '/alerts#settings' : '/alerts')
  }
  return (
    <Workspace current="alerts" title="Alerts" subtitle="Security, sign-in and server alerts for your account.">
      <div className="alert-tabs" role="tablist" aria-label="Alerts">
        <button type="button" role="tab" id="tab-inbox" aria-controls="panel-inbox" aria-selected={tab === 'inbox'} className="tag-chip" onClick={() => choose('inbox')}>Inbox</button>
        <button type="button" role="tab" id="tab-settings" aria-controls="panel-settings" aria-selected={tab === 'settings'} className="tag-chip" onClick={() => choose('settings')}>Alert settings</button>
      </div>
      {tab === 'inbox'
        ? <div role="tabpanel" id="panel-inbox" aria-labelledby="tab-inbox"><Inbox onSettings={() => choose('settings')} /></div>
        : <div role="tabpanel" id="panel-settings" aria-labelledby="tab-settings"><Preferences /></div>}
    </Workspace>
  )
}

function Inbox({ onSettings }: { onSettings: () => void }) {
  const { client, session } = useApp()
  const [items, setItems] = useState<AlertItem[] | null>(null)
  const [next, setNext] = useState<number | null>(null)
  const [unread, setUnread] = useState(0)
  const [unreadOnly, setUnreadOnly] = useState(false)
  const [type, setType] = useState('')
  const [types, setTypes] = useState<string[]>([])
  const [state, setState] = useState<'ready' | 'loading' | 'more' | 'error' | 'off'>('loading')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [accounts, setAccounts] = useState<Record<number, string>>({})
  const accountsLoaded = useRef(false)

  const query = useCallback((before: number | null) => {
    const q = new URLSearchParams({ limit: String(PAGE) })
    if (before) q.set('before', String(before))
    if (unreadOnly) q.set('unread', 'true')
    if (type) q.set('type', type)
    return `/api/v1/me/alerts?${q}`
  }, [unreadOnly, type])

  useEffect(() => {
    let live = true
    setState('loading')
    setError('')
    client.request<AlertPage>('GET', query(null))
      .then((page) => {
        if (!live) return
        setItems(page.items ?? [])
        setNext(page.nextBefore ?? null)
        setUnread(page.unreadCount)
        announceUnread(page.unreadCount)
        setState('ready')
      })
      .catch((err) => {
        if (!live) return
        setState(err instanceof ApiError && (err.status === 503 || err.status === 404) ? 'off' : 'error')
      })
    return () => { live = false }
  }, [client, query])

  // The type filter lists the types this account can receive.
  useEffect(() => {
    let live = true
    client.request<{ preferences: AlertPreference[] }>('GET', '/api/v1/me/alerts/preferences')
      .then((r) => { if (live) setTypes((r.preferences ?? []).map((p) => p.type)) })
      .catch(() => undefined)
    return () => { live = false }
  }, [client])

  // Administrator alerts name an account by number only; resolve it to a username here.
  useEffect(() => {
    if (!session?.user.isAdmin || accountsLoaded.current || !items?.some((i) => i.params?.account)) return
    accountsLoaded.current = true
    client.request<{ users: { id: number; username: string }[] }>('GET', '/api/v1/admin/users?page=0&limit=200')
      .then((r) => setAccounts(Object.fromEntries((r.users ?? []).map((u) => [u.id, u.username]))))
      .catch(() => undefined)
  }, [client, items, session?.user.isAdmin])

  async function more() {
    if (!next) return
    setState('more')
    try {
      const page = await client.request<AlertPage>('GET', query(next))
      setItems((list) => [...(list ?? []), ...(page.items ?? [])])
      setNext(page.nextBefore ?? null)
      setUnread(page.unreadCount)
      setState('ready')
    } catch {
      setError('More alerts could not be loaded. Try again.')
      setState('ready')
    }
  }

  async function markRead(ids: number[] | 'all') {
    setError(''); setNotice('')
    try {
      const r = await client.request<{ updated: number; unreadCount: number }>('POST', '/api/v1/me/alerts/read', ids === 'all' ? { all: true } : { ids })
      setItems((list) => {
        const marked = (list ?? []).map((i) => (ids === 'all' || ids.includes(i.id) ? { ...i, read: true } : i))
        return unreadOnly ? marked.filter((i) => !i.read) : marked
      })
      setUnread(r.unreadCount)
      announceUnread(r.unreadCount)
      if (ids === 'all') setNotice('All alerts marked as read.')
    } catch {
      setError('Alerts could not be marked as read. Try again.')
    }
  }

  async function remove(item: AlertItem) {
    setError(''); setNotice('')
    try {
      await client.request('DELETE', `/api/v1/me/alerts/${item.id}`)
      setItems((list) => (list ?? []).filter((i) => i.id !== item.id))
      if (!item.read) {
        const n = Math.max(0, unread - 1)
        setUnread(n)
        announceUnread(n)
      }
      setNotice('Alert deleted.')
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) setItems((list) => (list ?? []).filter((i) => i.id !== item.id))
      else setError('The alert could not be deleted. Try again.')
    }
  }

  if (state === 'off') {
    return <section className="ws-card glass"><p className="muted">Alerts are not available on this server yet.</p></section>
  }

  return (
    <section className="ws-card glass alert-inbox" aria-labelledby="inbox-title">
      <div className="admin-section-head">
        <div>
          <h2 id="inbox-title">Inbox</h2>
          <p className="muted small" role="status">{unread === 0 ? 'No unread alerts.' : unread === 1 ? '1 unread alert.' : `${unread} unread alerts.`}</p>
        </div>
        <button type="button" className="btn ghost small" disabled={unread === 0} onClick={() => void markRead('all')}>Mark all read</button>
      </div>
      <div className="alert-filters">
        <div className="tag-bar" role="group" aria-label="Show">
          <button type="button" className="tag-chip" aria-pressed={!unreadOnly} onClick={() => setUnreadOnly(false)}>All</button>
          <button type="button" className="tag-chip" aria-pressed={unreadOnly} onClick={() => setUnreadOnly(true)}>Unread</button>
        </div>
        <label className="field alert-type-filter">
          <span className="visually-hidden">Alert type</span>
          <select aria-label="Alert type" value={type} onChange={(e) => setType(e.target.value)}>
            <option value="">All alert types</option>
            {types.map((t) => <option key={t} value={t}>{typeLabel(t)}</option>)}
          </select>
        </label>
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      {notice && <p className="notice" role="status">{notice}</p>}
      {state === 'loading' || items === null ? <Busy label="Loading alerts…" />
        : state === 'error' ? <p className="error" role="alert">Alerts could not be loaded. Reload the page to try again.</p>
        : items.length === 0 ? (
          <div className="alert-empty">
            <p><strong>{unreadOnly || type ? 'No alerts match this filter.' : 'You have no alerts.'}</strong></p>
            <p className="muted small">Choose which alerts you get, and where, in <button type="button" className="link-button" onClick={onSettings}>Alert settings</button>.</p>
          </div>
        ) : (
          <ul className="alert-list">
            {items.map((a) => (
              <li key={a.id} className={`alert-item sev-${a.severity}${a.read ? ' read' : ' unread'}`}>
                <div className="alert-body">
                  <p className="alert-title">
                    <span className={`badge sev-badge sev-${a.severity}`}>{severityLabel(a.severity)}</span>
                    <strong>{a.title}</strong>
                    {!a.read && <span className="badge unread-badge">New</span>}
                  </p>
                  <p className="alert-message">{a.message}</p>
                  <p className="muted small alert-meta">
                    <span title={new Date(a.lastSeenAt).toLocaleString()}>{relativeTime(a.lastSeenAt)}</span>
                    {a.occurrences > 1 && <span> · happened {a.occurrences} times since {new Date(a.createdAt).toLocaleString()}</span>}
                    {a.params?.account ? <span> · Account: {accounts[a.params.account] ? `${accounts[a.params.account]} (#${a.params.account})` : `#${a.params.account}`}</span> : null}
                  </p>
                </div>
                <div className="alert-actions">
                  {!a.read && <button type="button" className="btn ghost small" onClick={() => void markRead([a.id])} aria-label={`Mark "${a.title}" as read`}>Mark read</button>}
                  <button type="button" className="btn ghost small" onClick={() => void remove(a)} aria-label={`Delete "${a.title}"`}>Delete</button>
                </div>
              </li>
            ))}
          </ul>
        )}
      {next && state !== 'loading' && (
        <div className="actions start">
          <button type="button" className="btn ghost" disabled={state === 'more'} onClick={() => void more()}>{state === 'more' ? 'Loading…' : 'Load older alerts'}</button>
        </div>
      )}
    </section>
  )
}

type Channels = { email: string | null; telegram: string | null }
type Row = Pick<AlertPreference, 'inApp' | 'email' | 'telegram'>

function Preferences() {
  const { client, navigate } = useApp()
  const [prefs, setPrefs] = useState<AlertPreference[] | null>(null)
  const [draft, setDraft] = useState<Record<string, Row>>({})
  const [channels, setChannels] = useState<Channels | null>(null)
  const [state, setState] = useState<'loading' | 'ready' | 'error' | 'off'>('loading')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const adopt = (list: AlertPreference[]) => {
    setPrefs(list)
    setDraft(Object.fromEntries(list.map((p) => [p.type, { inApp: p.inApp, email: p.email, telegram: p.telegram }])))
  }

  useEffect(() => {
    let live = true
    client.request<{ preferences: AlertPreference[] }>('GET', '/api/v1/me/alerts/preferences')
      .then((r) => { if (live) { adopt(r.preferences ?? []); setState('ready') } })
      .catch((err) => { if (live) setState(err instanceof ApiError && (err.status === 503 || err.status === 404) ? 'off' : 'error') })
    client.request<{ channels: { kind: 'email' | 'telegram'; destination: string }[] }>('GET', '/api/v1/me/notifications')
      .then((r) => {
        if (!live) return
        const find = (k: 'email' | 'telegram') => r.channels?.find((c) => c.kind === k)?.destination ?? null
        setChannels({ email: find('email'), telegram: find('telegram') })
      })
      .catch(() => { if (live) setChannels({ email: null, telegram: null }) })
    return () => { live = false }
  }, [client])

  const changed = useMemo(() => (prefs ?? []).filter((p) => {
    const d = draft[p.type]
    return d && (d.inApp !== p.inApp || d.email !== p.email || d.telegram !== p.telegram)
  }), [prefs, draft])

  function set(type: string, key: keyof Row, value: boolean) {
    setNotice('')
    setDraft((d) => ({ ...d, [type]: { ...d[type], [key]: value } }))
  }

  async function save() {
    if (!changed.length) return
    setBusy(true); setError(''); setNotice('')
    try {
      const r = await client.request<{ preferences: AlertPreference[] }>('PUT', '/api/v1/me/alerts/preferences', {
        preferences: changed.map((p) => ({ type: p.type, ...draft[p.type] })),
      })
      adopt(r.preferences ?? [])
      setNotice('Alert settings saved.')
    } catch (err) {
      setError(err instanceof ApiError && err.status === 400 ? err.message : 'Alert settings could not be saved. Try again.')
    } finally {
      setBusy(false)
    }
  }

  if (state === 'off') return <section className="ws-card glass"><p className="muted">Alerts are not available on this server yet.</p></section>
  if (state === 'error') return <section className="ws-card glass"><p className="error" role="alert">Alert settings could not be loaded. Reload the page to try again.</p></section>
  if (state === 'loading' || !prefs) return <section className="ws-card glass"><Busy label="Loading alert settings…" /></section>

  const mine = prefs.filter((p) => p.audience === 'user')
  const admin = prefs.filter((p) => p.audience === 'admins')
  const toSecurity = (e: React.MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return
    e.preventDefault()
    navigate('/auth/security')
  }

  return (
    <section className="ws-card glass alert-prefs" aria-labelledby="prefs-title">
      <div>
        <h2 id="prefs-title">Alert settings</h2>
        <p className="muted small">Choose where each alert reaches you. Email and Telegram copies only go to a channel you have verified. Alerts never include bookmark names, links or secrets.</p>
      </div>
      <div className="alert-channels" aria-label="Your alert channels">
        <ChannelStatus name="In-app" value="Always available" ok />
        <ChannelStatus name="Email" value={channels === null ? 'Checking…' : channels.email ?? 'Not set up'} ok={!!channels?.email} />
        <ChannelStatus name="Telegram" value={channels === null ? 'Checking…' : channels.telegram ? 'Verified chat' : 'Not set up'} ok={!!channels?.telegram} />
        <a className="btn ghost small" href="/auth/security" onClick={toSecurity}>Manage email and Telegram</a>
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      {notice && <p className="notice" role="status">{notice}</p>}
      <PrefTable caption="Your account" rows={mine} prefs={draft} set={set} channels={channels} />
      {admin.length > 0 && <PrefTable caption="Administrator alerts" rows={admin} prefs={draft} set={set} channels={channels} />}
      <div className="actions">
        <span className="muted small grow">{changed.length ? `${changed.length} unsaved change${changed.length === 1 ? '' : 's'}` : 'Defaults come from your administrator until you change a row.'}</span>
        <button type="button" className="btn ghost" disabled={busy || !changed.length} onClick={() => adopt(prefs)}>Discard changes</button>
        <button type="button" className="btn primary" disabled={busy || !changed.length} onClick={() => void save()}>Save alert settings</button>
      </div>
    </section>
  )
}

function ChannelStatus({ name, value, ok }: { name: string; value: string; ok: boolean }) {
  return (
    <span className="alert-channel">
      <span className={ok ? 'health-pill ok' : 'health-pill bad'}>{name}</span>
      <span className="small muted">{value}</span>
    </span>
  )
}

function PrefTable({ caption, rows, prefs, set, channels }: {
  caption: string
  rows: AlertPreference[]
  prefs: Record<string, Row>
  set: (type: string, key: keyof Row, value: boolean) => void
  channels: Channels | null
}) {
  const cols: { key: keyof Row; label: string; missing: boolean }[] = [
    { key: 'inApp', label: 'In-app', missing: false },
    { key: 'email', label: 'Email', missing: channels !== null && !channels.email },
    { key: 'telegram', label: 'Telegram', missing: channels !== null && !channels.telegram },
  ]
  return (
    <div className="admin-table-wrap">
      <table className="admin-table pref-table responsive">
        <caption>{caption}</caption>
        <thead>
          <tr><th scope="col">Alert</th>{cols.map((c) => <th key={c.key} scope="col">{c.label}{c.missing && <span className="muted small"> (not set up)</span>}</th>)}</tr>
        </thead>
        <tbody>
          {rows.map((p) => (
            <tr key={p.type} className={p.available ? undefined : 'unavailable'}>
              <th scope="row">
                <span className="pref-name">{typeLabel(p.type)}{p.severity !== 'info' && <span className={`badge sev-badge sev-${p.severity}`}>{severityLabel(p.severity)}</span>}{p.custom && <span className="badge">Customized</span>}</span>
                <span className="muted small pref-hint">{p.available ? typeHint(p.type) : 'Turned off by your administrator.'}</span>
              </th>
              {cols.map((c) => (
                <td key={c.key} data-label={c.missing ? `${c.label} (not set up)` : c.label}>
                  <input
                    type="checkbox"
                    className="pref-check"
                    aria-label={`${typeLabel(p.type)}: ${c.label}`}
                    disabled={!p.available}
                    checked={prefs[p.type]?.[c.key] ?? false}
                    onChange={(e) => set(p.type, c.key, e.target.checked)}
                  />
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
