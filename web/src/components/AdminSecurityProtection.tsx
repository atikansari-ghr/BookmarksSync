import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { isCancelled, serverMessage } from '../api'
import { useApp } from '../context'
import { accountName, formatMinutes, saveSecuritySettings, type SecuritySettings } from './securityShared'

type Block = {
  id: number
  address: string
  reason: 'failed_logins' | 'manual' | string
  failures: number
  note?: string
  createdBy?: number
  createdAt: string
  expiresAt: string | null
  liftedAt: string | null
  liftedBy?: number
  active: boolean
}

const durations: { label: string; minutes: number }[] = [
  { label: '1 hour', minutes: 60 },
  { label: '24 hours', minutes: 1440 },
  { label: '7 days', minutes: 10080 },
  { label: '30 days', minutes: 43200 },
  { label: 'Until unblocked', minutes: 0 },
]

/**
 * Security & Access: failed sign-in blocking thresholds, the active blocked-address
 * list with audited unblock, manual blocks and recent block history.
 */
export function AdminSecurityProtection({ accountNames: names }: { accountNames: Record<number, string> }) {
  const { client } = useApp()
  const [settings, setSettings] = useState<SecuritySettings | null>(null)
  const [form, setForm] = useState({ failureThreshold: '', failureWindowMinutes: '', blockMinutes: '' })
  const [blocks, setBlocks] = useState<Block[]>([])
  const [yourAddress, setYourAddress] = useState('')
  const [history, setHistory] = useState(false)
  const [manual, setManual] = useState({ address: '', minutes: 1440, note: '' })
  const [loaded, setLoaded] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [loadError, setLoadError] = useState('')
  const [notice, setNotice] = useState('')

  const loadBlocks = useCallback(async (withHistory: boolean) => {
    const r = await client.request<{ items: Block[] | null; yourAddress: string }>('GET', `/api/v1/admin/security/blocks?limit=200${withHistory ? '&history=true' : ''}`)
    setBlocks(r.items ?? [])
    setYourAddress(r.yourAddress ?? '')
  }, [client])

  useEffect(() => {
    let live = true
    Promise.all([
      client.request<{ settings: SecuritySettings }>('GET', '/api/v1/admin/security/settings'),
      loadBlocks(false),
    ]).then(([s]) => {
      if (!live) return
      setSettings(s.settings)
      setForm({ failureThreshold: String(s.settings.failureThreshold), failureWindowMinutes: String(s.settings.failureWindowMinutes), blockMinutes: String(s.settings.blockMinutes) })
    }).catch((e: unknown) => {
      if (live) setLoadError(serverMessage(e, 'Sign-in protection could not be loaded.'))
    }).finally(() => { if (live) setLoaded(true) })
    return () => { live = false }
  }, [client, loadBlocks])

  async function run(action: () => Promise<string>, fallback: string) {
    setBusy(true); setError(''); setNotice('')
    try { setNotice(await action()) } catch (e) { if (!isCancelled(e)) setError(serverMessage(e, fallback)) } finally { setBusy(false) }
  }

  function saveThresholds(e: FormEvent) {
    e.preventDefault()
    void run(async () => {
      const saved = await saveSecuritySettings(client, { failureThreshold: Number(form.failureThreshold), failureWindowMinutes: Number(form.failureWindowMinutes), blockMinutes: Number(form.blockMinutes) })
      setSettings(saved)
      setForm({ failureThreshold: String(saved.failureThreshold), failureWindowMinutes: String(saved.failureWindowMinutes), blockMinutes: String(saved.blockMinutes) })
      return 'Sign-in protection saved.'
    }, 'Sign-in protection could not be saved.')
  }

  function unblock(b: Block) {
    void run(async () => {
      await client.request('DELETE', `/api/v1/admin/security/blocks/${b.id}`)
      await loadBlocks(history)
      return `${b.address} unblocked.`
    }, 'The address could not be unblocked.')
  }

  function addBlock(e: FormEvent) {
    e.preventDefault()
    void run(async () => {
      const b = await client.request<Block>('POST', '/api/v1/admin/security/blocks', { address: manual.address.trim(), minutes: manual.minutes, note: manual.note.trim() })
      setManual((m) => ({ ...m, address: '', note: '' }))
      await loadBlocks(history)
      return `${b.address} blocked${b.expiresAt ? ` until ${new Date(b.expiresAt).toLocaleString()}` : ' until you unblock it'}.`
    }, 'The address could not be blocked.')
  }

  function toggleHistory(next: boolean) {
    setHistory(next)
    void run(async () => { await loadBlocks(next); return '' }, 'Block history could not be loaded.')
  }

  const active = blocks.filter((b) => b.active)
  const shown = history ? blocks : active

  return <section className="ws-card glass admin-section" aria-labelledby="signin-protection-title">
    <div className="admin-section-head">
      <div>
        <h2 id="signin-protection-title">Sign-in protection</h2>
        <p className="muted small">Addresses that keep failing to sign in are blocked from the whole server for a while. Wrong passwords, wrong two-step codes and Floccus app passwords that do not match all count. Country rules and trusted networks do not exempt an address from this.</p>
      </div>
      {loaded && !loadError && <span className={active.length ? 'health-pill bad' : 'health-pill ok'}>{active.length ? `${active.length} blocked` : 'No blocks'}</span>}
    </div>
    {loadError && <p className="error" role="alert">{loadError}</p>}
    {error && <p className="error" role="alert">{error}</p>}
    {notice && <p className="success" role="status">{notice}</p>}
    {!loaded && <p className="muted" aria-busy="true">Loading sign-in protection</p>}

    {settings && <form className="stack" onSubmit={saveThresholds} aria-label="Blocking rule">
      <h3>Blocking rule</h3>
      <div className="secprot-rule">
        <label className="field"><span>Failed sign-ins</span><input type="number" inputMode="numeric" min={3} max={1000} required value={form.failureThreshold} onChange={(e) => setForm({ ...form, failureThreshold: e.target.value })} /></label>
        <label className="field"><span>Within (minutes)</span><input type="number" inputMode="numeric" min={1} max={1440} required value={form.failureWindowMinutes} onChange={(e) => setForm({ ...form, failureWindowMinutes: e.target.value })} /></label>
        <label className="field"><span>Block for (minutes)</span><input type="number" inputMode="numeric" min={1} max={43200} required value={form.blockMinutes} onChange={(e) => setForm({ ...form, blockMinutes: e.target.value })} /></label>
      </div>
      <p className="muted small">Now: {settings.failureThreshold} failures within {formatMinutes(settings.failureWindowMinutes)} blocks the address for {formatMinutes(settings.blockMinutes)}. IPv6 visitors are counted per /64 network. The local machine (loopback) is never blocked automatically. Counters restart when the server restarts; blocks do not.</p>
      <div className="actions"><button className="btn primary" type="submit" disabled={busy}>Save blocking rule</button></div>
    </form>}

    {loaded && !loadError && <div className="stack">
      <div className="admin-section-head">
        <h3 id="blocked-title">{history ? 'Blocked addresses and history' : 'Blocked addresses'}</h3>
        <label className="secprot-check"><input type="checkbox" checked={history} disabled={busy} onChange={(e) => toggleHistory(e.target.checked)} /> Show ended blocks</label>
      </div>
      {shown.length ? <ul className="secprot-blocks" aria-labelledby="blocked-title">{shown.map((b) => <li key={b.id} className={b.active ? 'secprot-block' : 'secprot-block ended'}>
        <div className="secprot-block-main">
          <strong className="secprot-address">{b.address}</strong>
          <span className="muted small">{reasonText(b, names)}</span>
          <span className="muted small">Blocked {new Date(b.createdAt).toLocaleString()} · {endText(b, names)}</span>
        </div>
        {b.active && <button type="button" className="btn outline small" disabled={busy} onClick={() => unblock(b)} aria-label={`Unblock ${b.address}`}>Unblock</button>}
      </li>)}</ul> : <p className="muted">{history ? 'No blocks recorded yet.' : 'No addresses are blocked right now.'}</p>}
    </div>}

    {loaded && !loadError && <form className="stack" onSubmit={addBlock} aria-label="Block an address">
      <h3>Block an address</h3>
      <div className="secprot-manual">
        <label className="field"><span>IP address</span><input required value={manual.address} onChange={(e) => setManual({ ...manual, address: e.target.value })} placeholder="203.0.113.7 or 2001:db8:1:2::/64" spellCheck={false} autoCapitalize="off" /></label>
        <label className="field"><span>Duration</span><select value={manual.minutes} onChange={(e) => setManual({ ...manual, minutes: Number(e.target.value) })}>{durations.map((d) => <option key={d.minutes} value={d.minutes}>{d.label}</option>)}</select></label>
        <label className="field secprot-note"><span>Note (optional)</span><input maxLength={200} value={manual.note} onChange={(e) => setManual({ ...manual, note: e.target.value })} placeholder="Why this address is blocked" /></label>
      </div>
      <p className="muted small">One IPv4 address or one IPv6 /64. Use the access policy for ranges. {yourAddress ? <>You are connected from <strong className="secprot-address">{yourAddress}</strong>, which cannot be blocked from here.</> : null} If you lock yourself out, run <code>bookmarksync network unblock --all</code> on the server.</p>
      <div className="actions"><button className="btn primary" type="submit" disabled={busy || !manual.address.trim()}>Block address</button></div>
    </form>}
  </section>
}

function reasonText(b: Block, names: Record<number, string>) {
  if (b.reason === 'failed_logins') return `${b.failures} failed sign-ins`
  const who = accountName(names, b.createdBy)
  return `Blocked by ${who || 'an administrator'}${b.note ? `: ${b.note}` : ''}`
}

function endText(b: Block, names: Record<number, string>) {
  if (b.liftedAt) {
    const who = accountName(names, b.liftedBy)
    return `unblocked ${new Date(b.liftedAt).toLocaleString()}${who ? ` by ${who}` : ''}`
  }
  if (!b.expiresAt) return 'until unblocked'
  const at = new Date(b.expiresAt)
  return `${b.active ? 'ends' : 'ended'} ${at.toLocaleString()}`
}
