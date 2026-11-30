import { useEffect, useState, type FormEvent } from 'react'
import { ApiError } from '../api'
import { Busy } from '../components/common'
import { Panel, TabPanel, Tabs, Workspace } from '../components/Workspace'
import { AdminBackups } from '../components/AdminBackups'
import { AdminNetworkPolicy } from '../components/AdminNetworkPolicy'
import { AdminNotifications } from '../components/AdminNotifications'
import { AdminSiteIcons } from '../components/AdminSiteIcons'
import { AdminUpdates } from '../components/AdminUpdates'
import { useApp } from '../context'
import type { NavKey } from '../shell/nav'

type AdminUser = { id: number; username: string; active: boolean; isAdmin: boolean; bookmarkCount: number; folderCount: number; storageBytes: number; connectionCount: number; themeDefault?: string | null; styleDefault?: string | null }
type BackupSummary = { schedule?: { weeklyEnabled: boolean; monthlyEnabled: boolean }; destinations?: { enabled: boolean }[]; runs?: { state: string; startedAt: string }[] }
type UpdateSummary = { installedCommit?: string; latest?: { tag: string }; updateAvailable: boolean }
type Health = { cpuPercent: number | null; memory: { totalBytes: number; usedBytes: number; percent: number } | null; disk: { totalBytes: number; usedBytes: number; percent: number } | null; uptimeSeconds: number | null; unavailable: string[]; dbReady: boolean; syncErrors: number }
type Activity = { id: number; action: string; targetType: string; targetId: number | null; createdAt: string }
type Branding = Record<string, string>

const defaults: Branding = {
  'branding.app-title': 'BookmarksSync',
  'branding.signin-title': 'Personal Bookmarks Server',
  'branding.tagline': 'Your bookmarks. Your browsers. Your control.',
  'branding.supporting-line': 'A self-hosted home for your bookmarks.',
  'branding.primary-color': '#0f766e',
  'branding.accent-color': '#14b8a6',
  'branding.background-color': '#e6f4fb',
  'branding.login-layout': 'split',
}

export type AdminSection = 'overview' | 'users' | 'security' | 'activity' | 'notifications' | 'backups' | 'updates' | 'settings'

const SECTIONS: Record<AdminSection, { key: NavKey; title: string; subtitle: string }> = {
  overview: { key: 'admin', title: 'Overview', subtitle: 'Server health, accounts, backups, security and updates at a glance.' },
  users: { key: 'admin-users', title: 'Users', subtitle: 'Accounts, roles, status and per-account style defaults.' },
  security: { key: 'admin-security', title: 'Security & Access', subtitle: 'Who may reach this server, and from where.' },
  activity: { key: 'admin-activity', title: 'Activity & Traffic', subtitle: 'What administrators changed, and when.' },
  notifications: { key: 'admin-notifications', title: 'Notifications', subtitle: 'How the server sends email and other messages.' },
  backups: { key: 'admin-backups', title: 'Backups & Recovery', subtitle: 'Scheduled and manual backups, destinations and recovery keys.' },
  updates: { key: 'admin-updates', title: 'Updates', subtitle: 'The installed build and the releases you can approve.' },
  settings: { key: 'admin-settings', title: 'Appearance & Settings', subtitle: 'The sign-in page, branding and server-wide options.' },
}

/** The Administration workspace: one page per navigation group (spec section 4). */
export function AdminPage({ section = 'overview' }: { section?: string }) {
  const key = (section in SECTIONS ? section : 'overview') as AdminSection
  const meta = SECTIONS[key]
  return <Workspace current={meta.key} title={meta.title} subtitle={meta.subtitle}><Admin section={key} /></Workspace>
}

function Admin({ section }: { section: AdminSection }) {
  switch (section) {
    case 'overview': return <Overview />
    case 'users': return <Accounts />
    case 'security': return <SecurityAccess />
    case 'activity': return <ActivityLog />
    case 'notifications': return <AdminNotifications />
    case 'backups': return <AdminBackups />
    case 'updates': return <AdminUpdates />
    case 'settings': return <Settings />
  }
}

function SecurityAccess() {
  const [tab, setTab] = useState<'policy'>('policy')
  return <>
    <Tabs label="Security and access" value={tab} onChange={setTab} tabs={[{ value: 'policy', label: 'Access policy' }]} />
    <TabPanel value={tab}><AdminNetworkPolicy /></TabPanel>
  </>
}

function Settings() {
  const [tab, setTab] = useState<'signin' | 'icons'>('signin')
  return <>
    <Tabs label="Appearance and settings" value={tab} onChange={setTab} tabs={[{ value: 'signin', label: 'Sign-in page' }, { value: 'icons', label: 'Site icons' }]} />
    <TabPanel value={tab}>{tab === 'signin' ? <Branding /> : <AdminSiteIcons />}</TabPanel>
  </>
}

function useLoad<T>(load: () => Promise<T>, fallback: string) {
  const [state, setState] = useState<{ data?: T; error?: string; busy: boolean }>({ busy: true })
  useEffect(() => {
    let live = true
    load().then((data) => { if (live) setState({ data, busy: false }) }).catch((e: unknown) => {
      if (live) setState({ error: e instanceof ApiError ? e.message : fallback, busy: false })
    })
    return () => { live = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  return state
}

async function loadAllUsers(client: ReturnType<typeof useApp>['client']) {
  const all: AdminUser[] = []
  for (let page = 0; page < 1000; page++) {
    const result = await client.request<{ users: AdminUser[]; hasMore: boolean }>('GET', `/api/v1/admin/users?page=${page}&limit=200`)
    all.push(...(result.users ?? []))
    if (!result.hasMore) return all
  }
  throw new Error('The account list exceeds the supported page count.')
}

function Overview() {
  const { client, navigate } = useApp()
  const health = useLoad(() => client.request<Health>('GET', '/api/v1/admin/health'), 'Server health could not be loaded.')
  const users = useLoad(() => loadAllUsers(client), 'Accounts could not be loaded.')
  const backups = useLoad(() => client.request<BackupSummary>('GET', '/api/v1/admin/backups'), 'Backup status could not be loaded.')
  const blocks = useLoad(() => client.request<{ items: { active: boolean }[] }>('GET', '/api/v1/admin/security/blocks'), 'Sign-in blocks could not be loaded.')
  const updates = useLoad(() => client.request<UpdateSummary>('GET', '/api/v1/admin/updates'), 'Release information could not be loaded.')
  const h = health.data
  const u = users.data ?? []
  const lastRun = backups.data?.runs?.[0]
  const go = (to: string) => (e: React.MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return
    e.preventDefault()
    navigate(to)
  }
  return <>
    <Panel title="Server health" intro="Host diagnostics. Bookmark titles, addresses, tags and searches are never shown in Administration." actions={h && <span className={h.dbReady ? 'health-pill ok' : 'health-pill bad'}>{h.dbReady ? 'Database ready' : 'Database unavailable'}</span>}>
      {health.busy ? <Busy label="Loading server health" /> : health.error ? <p className="error" role="alert">{health.error}</p> : h && <>
        <div className="admin-health-grid">
          <Metric label="CPU" value={h.cpuPercent == null ? 'Unavailable' : `${Math.round(h.cpuPercent)}%`} />
          <Metric label="Memory" value={h.memory ? `${Math.round(h.memory.percent)}% used` : 'Unavailable'} />
          <Metric label="Disk" value={h.disk ? `${Math.round(h.disk.percent)}% used` : 'Unavailable'} />
          <Metric label="Uptime" value={h.uptimeSeconds == null ? 'Unavailable' : formatDuration(h.uptimeSeconds)} />
          <Metric label="Sync errors" value={`${h.syncErrors} server errors`} />
        </div>
        {!!h.unavailable.length && <p className="muted small">Unavailable metrics: {h.unavailable.join(', ')}.</p>}
      </>}
    </Panel>
    <div className="overview-grid">
      <OverviewCard title="Accounts" to="/admin/users" go={go} state={users}>
        <dl className="stat-list">
          <div><dt>Accounts</dt><dd>{u.length}</dd></div>
          <div><dt>Active</dt><dd>{u.filter((x) => x.active).length}</dd></div>
          <div><dt>Administrators</dt><dd>{u.filter((x) => x.isAdmin).length}</dd></div>
          <div><dt>Bookmarks stored</dt><dd>{u.reduce((n, x) => n + x.bookmarkCount, 0).toLocaleString()}</dd></div>
          <div><dt>Storage</dt><dd>{formatBytes(u.reduce((n, x) => n + x.storageBytes, 0))}</dd></div>
          <div><dt>Browser connections</dt><dd>{u.reduce((n, x) => n + x.connectionCount, 0)}</dd></div>
        </dl>
        <p className="muted small">A recent browser contact does not prove that a sync finished.</p>
      </OverviewCard>
      <OverviewCard title="Backups" to="/admin/backups" go={go} state={backups}>
        {backups.data && <dl className="stat-list">
          <div><dt>Last backup</dt><dd>{lastRun ? `${backupState(lastRun.state)} · ${new Date(lastRun.startedAt).toLocaleString()}` : 'None yet'}</dd></div>
          <div><dt>Schedule</dt><dd>{[backups.data.schedule?.weeklyEnabled && 'Weekly', backups.data.schedule?.monthlyEnabled && 'Monthly'].filter(Boolean).join(' and ') || 'Off'}</dd></div>
          <div><dt>Destinations</dt><dd>{(backups.data.destinations ?? []).filter((d) => d.enabled).length} enabled</dd></div>
        </dl>}
      </OverviewCard>
      <OverviewCard title="Security" to="/admin/security" go={go} state={blocks}>
        {blocks.data && <dl className="stat-list">
          <div><dt>Blocked addresses</dt><dd>{(blocks.data.items ?? []).filter((b) => b.active).length}</dd></div>
        </dl>}
      </OverviewCard>
      <OverviewCard title="Updates" to="/admin/updates" go={go} state={updates}>
        {updates.data && <dl className="stat-list">
          <div><dt>Installed</dt><dd><code>{updates.data.installedCommit ? updates.data.installedCommit.slice(0, 12) : 'Unknown'}</code></dd></div>
          <div><dt>Latest release</dt><dd title={updates.data.latest?.tag}>{shortTag(updates.data.latest?.tag)}</dd></div>
          <div><dt>Status</dt><dd>{updates.data.updateAvailable ? 'Update available' : 'Up to date'}</dd></div>
        </dl>}
      </OverviewCard>
    </div>
  </>
}

function OverviewCard<T>({ title, to, go, state, children }: { title: string; to: string; go: (to: string) => (e: React.MouseEvent) => void; state: { busy: boolean; error?: string; data?: T }; children: React.ReactNode }) {
  return <Panel title={title} actions={<a className="btn ghost small" href={to} onClick={go(to)} aria-label={`Open ${title}`}>Open</a>}>
    {state.busy ? <Busy label={`Loading ${title.toLowerCase()}`} /> : state.error ? <p className="error small" role="alert">{state.error}</p> : children}
  </Panel>
}

function shortTag(tag?: string) { if (!tag) return 'None found'; return tag.length > 20 ? `${tag.slice(0, 18)}…` : tag }
function backupState(state: string) { return ({ succeeded: 'Succeeded', failed: 'Failed', running: 'Running' } as Record<string, string>)[state] ?? state }

function ActivityLog() {
  const { client } = useApp()
  const activity = useLoad(() => client.request<{ items: Activity[] }>('GET', '/api/v1/admin/activity'), 'Activity could not be loaded.')
  return <Panel title="Administrative activity" intro="Changes made by administrators, newest first.">
    {activity.busy ? <Busy label="Loading activity" /> : activity.error ? <p className="error" role="alert">{activity.error}</p> :
      (activity.data?.items ?? []).length ? <ul className="admin-activity">{(activity.data?.items ?? []).map((v) => <li key={v.id}><span>{activityLabel(v.action)}</span><span className="muted">{v.targetType}{v.targetId ? ` #${v.targetId}` : ''} · {new Date(v.createdAt).toLocaleString()}</span></li>)}</ul> : <p className="muted">No recorded activity yet.</p>}
  </Panel>
}

function Accounts() {
  const { client } = useApp()
  const [users, setUsers] = useState<AdminUser[]>([])
  const [userDefaults, setUserDefaults] = useState<Record<number, string>>({})
  const [busy, setBusy] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  useEffect(() => {
    let live = true
    void loadAllUsers(client).then((u) => {
      if (!live) return
      setUsers(u)
      setUserDefaults(Object.fromEntries(u.map((user) => [user.id, styleDefaultOf(user)])))
    }).catch((e: unknown) => { if (live) setError(e instanceof ApiError ? e.message : 'Accounts could not be loaded.') })
      .finally(() => { if (live) setBusy(false) })
    return () => { live = false }
  }, [client])
  async function setStyleDefault(user: AdminUser, style: string) {
    const previous = userDefaults[user.id] ?? ''
    setError(''); setNotice('')
    setUserDefaults((prev) => ({ ...prev, [user.id]: style }))
    try {
      await client.request('PATCH', `/api/v1/admin/users/${user.id}/settings`, { 'ui.style': style || null })
      setNotice(style ? `Style default saved for ${user.username}.` : `Style default cleared for ${user.username}.`)
    } catch (e) {
      setUserDefaults((current) => current[user.id] === style ? { ...current, [user.id]: previous } : current)
      setError(e instanceof ApiError ? e.message : 'User default could not be saved.')
    }
  }
  return <>
    {error && <p className="error" role="alert">{error}</p>}
    {notice && <p className="success" role="status">{notice}</p>}
    <Panel title="Accounts" intro="A style default applies until the person picks their own style.">
      {busy ? <Busy label="Loading accounts" /> : <div className="admin-table-wrap"><table className="admin-table responsive"><thead><tr><th>Account</th><th>Status</th><th>Bookmarks</th><th>Folders</th><th>Storage</th><th>Connections</th><th>Style default</th></tr></thead>
        <tbody>{users.map((user) => <tr key={user.id}><th scope="row">{user.username}{user.isAdmin ? ' · Admin' : ''}</th><td data-label="Status">{user.active ? 'Active' : 'Suspended'}</td><td data-label="Bookmarks">{user.bookmarkCount}</td><td data-label="Folders">{user.folderCount}</td><td data-label="Storage">{formatBytes(user.storageBytes)}</td><td data-label="Connections">{user.connectionCount}</td><td data-label="Style default"><select aria-label={`Style default for ${user.username}`} value={userDefaults[user.id] ?? ''} onChange={(e) => void setStyleDefault(user, e.target.value)}><option value="">Hybrid (standard)</option><option value="clean">Clean</option><option value="glass">Glass</option><option value="hybrid">Hybrid</option></select></td></tr>)}</tbody>
      </table></div>}
    </Panel>
  </>
}

function styleDefaultOf(user: AdminUser) {
  if (user.styleDefault) return user.styleDefault
  return ({ classic: 'clean', 'ocean-glass': 'glass', 'midnight-glass': 'glass', 'warm-glass': 'glass' } as Record<string, string>)[user.themeDefault ?? ''] ?? ''
}

function Branding() {
  const { client, presentation, setPresentation } = useApp()
  const [branding, setBranding] = useState<Branding>(defaults)
  const [savedBranding, setSavedBranding] = useState<Branding>({})
  const [busy, setBusy] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  useEffect(() => {
    let live = true
    client.request<{ settings: Branding }>('GET', '/api/v1/admin/settings').then((b) => {
      if (!live) return
      setBranding({ ...defaults, ...(b.settings ?? {}) })
      setSavedBranding(b.settings ?? {})
    }).catch((e: unknown) => {
      if (live) setError(e instanceof ApiError ? e.message : 'Settings could not be loaded.')
    }).finally(() => { if (live) setBusy(false) })
    return () => { live = false }
  }, [client])

  function setBrand(key: string, value: string) { setBranding((prev) => ({ ...prev, [key]: value })); setNotice('') }
  async function saveBranding(e: FormEvent) {
    e.preventDefault()
    setError(''); setNotice('')
    const changes: Record<string, string | null> = {}
    for (const [key, value] of Object.entries(branding)) {
      if (value === defaults[key]) {
        if (savedBranding[key] !== undefined) changes[key] = null
      } else if (savedBranding[key] !== value) {
        changes[key] = value
      }
    }
    if (!Object.keys(changes).length) { setNotice('Branding is already saved.'); return }
    try {
      const result = await client.request<{ settings: Branding }>('PATCH', '/api/v1/admin/settings', changes)
      const saved = result.settings ?? {}
      const shown = { ...defaults, ...saved }
      setSavedBranding(saved)
      setBranding(shown)
      setPresentation({ ...presentation, appTitle: shown['branding.app-title'], signinTitle: shown['branding.signin-title'], tagline: shown['branding.tagline'], supportingLine: shown['branding.supporting-line'], primaryColor: shown['branding.primary-color'], accentColor: shown['branding.accent-color'], backgroundColor: shown['branding.background-color'], loginLayout: shown['branding.login-layout'] as 'split' | 'centered' | 'plain' })
      setNotice('Login appearance saved.')
    } catch (e) { setError(e instanceof ApiError ? e.message : 'Branding could not be saved.') }
  }
  async function uploadAsset(kind: 'logo' | 'background', file?: File) {
    if (!file) return
    setError(''); setNotice('')
    const form = new FormData()
    form.set('kind', kind)
    form.set('asset', file)
    try {
      const result = await client.uploadForm<{ url: string }>(`/api/v1/admin/settings/assets`, form)
      setPresentation({ ...presentation, [kind === 'logo' ? 'logoUrl' : 'backgroundUrl']: result.url })
      setNotice(`${kind === 'logo' ? 'Logo' : 'Background'} uploaded.`)
    } catch (e) { setError(e instanceof ApiError ? e.message : 'Branding image could not be uploaded.') }
  }
  return <>
    {error && <p className="error" role="alert">{error}</p>}
    {notice && <p className="success" role="status">{notice}</p>}
    {busy ? <Busy label="Loading settings" /> : <>
      <section className="ws-card glass admin-section" aria-labelledby="branding-title">
        <form className="stack" onSubmit={saveBranding}>
          <div><h2 id="branding-title">Login appearance</h2><p className="muted small">Text and colors shown on the sign-in page.</p></div>
          <div className="admin-brand-grid">
            <BrandText label="Application title" setting="branding.app-title" maxLength={80} value={branding} set={setBrand} />
            <BrandText label="Sign-in title" setting="branding.signin-title" maxLength={100} value={branding} set={setBrand} />
            <BrandText label="Tagline" setting="branding.tagline" maxLength={160} value={branding} set={setBrand} />
            <BrandText label="Supporting line" setting="branding.supporting-line" maxLength={240} value={branding} set={setBrand} />
            <BrandColor label="Primary color" setting="branding.primary-color" value={branding} set={setBrand} />
            <BrandColor label="Accent color" setting="branding.accent-color" value={branding} set={setBrand} />
            <BrandColor label="Background color" setting="branding.background-color" value={branding} set={setBrand} />
            <label className="field"><span>Login layout</span><select value={branding['branding.login-layout']} onChange={(e) => setBrand('branding.login-layout', e.target.value)}><option value="split">Split screen</option><option value="centered">Centered card</option><option value="plain">Plain</option></select></label>
            <label className="field"><span>Login logo (PNG, JPEG, or WebP; up to 2 MiB)</span><input aria-label="Login logo image" type="file" accept="image/png,image/jpeg,image/webp" onChange={(e) => void uploadAsset('logo', e.target.files?.[0])} /></label>
            <label className="field"><span>Login background image (PNG, JPEG, or WebP; up to 2 MiB)</span><input aria-label="Login background image" type="file" accept="image/png,image/jpeg,image/webp" onChange={(e) => void uploadAsset('background', e.target.files?.[0])} /></label>
          </div>
          {(presentation.logoUrl || presentation.backgroundUrl) && <div className="admin-brand-preview" aria-label="Current login images">{presentation.logoUrl && <img src={presentation.logoUrl} alt="Current login logo" />}{presentation.backgroundUrl && <img src={presentation.backgroundUrl} alt="Current login background" />}</div>}
          <div className="actions"><button className="btn primary" type="submit">Save branding</button></div>
        </form>
      </section>

    </>}
  </>
}

function Metric({ label, value }: { label: string; value: string }) { return <div className="admin-metric"><span className="muted small">{label}</span><strong>{value}</strong></div> }
function BrandText({ label, setting, maxLength, value, set }: { label: string; setting: string; maxLength: number; value: Branding; set: (k: string, v: string) => void }) { return <label className="field"><span>{label}</span><input maxLength={maxLength} value={value[setting] ?? ''} onChange={(e) => set(setting, e.target.value)} /></label> }
function BrandColor({ label, setting, value, set }: { label: string; setting: string; value: Branding; set: (k: string, v: string) => void }) { return <label className="field"><span>{label} (hex)</span><input aria-label={label} pattern="#[0-9a-fA-F]{6}" maxLength={7} value={value[setting] ?? ''} onChange={(e) => set(setting, e.target.value)} /></label> }
function formatBytes(value: number) { if (!value) return '0 B'; const n = Math.floor(Math.log(value) / Math.log(1024)); return `${(value / 1024 ** n).toLocaleString(undefined, { maximumFractionDigits: n ? 1 : 0 })} ${['B','KB','MB','GB','TB'][n]}` }
function formatDuration(seconds: number) { const days = Math.floor(seconds / 86400); const hours = Math.floor((seconds % 86400) / 3600); return days ? `${days}d ${hours}h` : `${hours}h ${Math.floor(seconds % 3600 / 60)}m` }
function activityLabel(action: string) { return ({ user_created: 'User created', user_updated: 'User updated', user_settings_updated: 'User defaults updated', system_settings_updated: 'System settings updated', software_update_approved: 'Software update approved', branding_asset_uploaded: 'Branding image uploaded', connection_revoked: 'Browser connection revoked', password_reset: 'Password reset', factor_reset: 'Sign-in factors reset', geolite_configured: 'GeoLite settings updated', geolite_cleared: 'GeoLite credentials removed', geolite_update_requested: 'GeoLite update requested' } as Record<string, string>)[action] ?? 'Administrative event' }
