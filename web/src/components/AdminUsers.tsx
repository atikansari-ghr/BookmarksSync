import { useCallback, useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { ApiError, isCancelled, serverMessage, type AdminUser, type Invitation } from '../api'
import { useApp } from '../context'
import { Busy, CopyButton, Reveal, formatTime } from './common'
import { Dialog } from './Dialog'
import { Avatar } from './Avatar'
import { PhotoCropper, PHOTO_TYPES, photoFileProblem, renderCrop, type Crop } from './PhotoCropper'

const PAGE_SIZE = 25
type Page = { users: AdminUser[]; page: number; limit: number; hasMore: boolean }
type Filters = { q: string; role: '' | 'admin' | 'user'; state: '' | 'active' | 'pending' | 'suspended' }
type Secret = { password: string; expiresAt: string | null }
type Created = AdminUser & { temporaryPassword?: string }

const styles: [string, string][] = [['', 'Style: Hybrid (standard)'], ['clean', 'Style: Clean'], ['glass', 'Style: Glass'], ['hybrid', 'Style: Hybrid']]
const legacyStyle: Record<string, string> = { classic: 'clean', 'ocean-glass': 'glass', 'midnight-glass': 'glass', 'warm-glass': 'glass' }
/** The administrator-set style default; an older theme default reads as its style. */
const styleDefaultOf = (u: AdminUser) => u.styleDefault ?? legacyStyle[u.themeDefault ?? ''] ?? ''

/** The administrator's account list: server-side search and paging, enrollment and per-account actions. */
export function AdminUsers() {
  const { client, session } = useApp()
  const [filters, setFilters] = useState<Filters>({ q: '', role: '', state: '' })
  const [query, setQuery] = useState('')
  const [page, setPage] = useState(0)
  const [data, setData] = useState<Page | null>(null)
  const [loading, setLoading] = useState(true)
  const [reload, setReload] = useState(0)
  const [themeDefaults, setThemeDefaults] = useState<Record<number, string>>({})
  const [adding, setAdding] = useState(false)
  const [managed, setManaged] = useState<AdminUser | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  useEffect(() => {
    let live = true
    const params = new URLSearchParams({ page: String(page), limit: String(PAGE_SIZE) })
    if (filters.q) params.set('q', filters.q)
    if (filters.role) params.set('role', filters.role)
    if (filters.state) params.set('state', filters.state)
    setLoading(true)
    client.request<Page>('GET', `/api/v1/admin/users?${params}`).then((result) => {
      if (!live) return
      const users = result.users ?? []
      setData({ ...result, users })
      setThemeDefaults((prev) => ({ ...prev, ...Object.fromEntries(users.map((u) => [u.id, styleDefaultOf(u)])) }))
      setManaged((m) => (m && users.find((u) => u.id === m.id)) || m)
    }).catch((e: unknown) => {
      if (live && !isCancelled(e)) setError(serverMessage(e, 'The account list could not be loaded.'))
    }).finally(() => { if (live) setLoading(false) })
    return () => { live = false }
  }, [client, page, filters, reload])

  const refresh = useCallback(() => setReload((n) => n + 1), [])
  function filter(next: Partial<Filters>) { setFilters((f) => ({ ...f, ...next })); setPage(0) }
  function search(e: FormEvent) { e.preventDefault(); filter({ q: query.trim() }) }

  async function setThemeDefault(user: AdminUser, theme: string) {
    const previous = themeDefaults[user.id] ?? ''
    setError(''); setNotice('')
    setThemeDefaults((prev) => ({ ...prev, [user.id]: theme }))
    try {
      await client.request('PATCH', `/api/v1/admin/users/${user.id}/settings`, { 'ui.style': theme || null })
      setNotice(theme ? `Style default saved for ${user.username}.` : `Style default cleared for ${user.username}.`)
    } catch (e) {
      setThemeDefaults((current) => current[user.id] === theme ? { ...current, [user.id]: previous } : current)
      if (!isCancelled(e)) setError(serverMessage(e, 'User default could not be saved.'))
    }
  }

  const users = data?.users ?? []
  return (
    <section className="ws-card glass admin-section" aria-labelledby="users-title">
      <div className="admin-section-head">
        <div><h2 id="users-title">Accounts</h2><p className="muted small">Invite people, issue temporary passwords, and manage roles. Passwords and invitation links are never shown in this list.</p></div>
        <button type="button" className="btn primary" onClick={() => { setNotice(''); setAdding(true) }}>Add user</button>
      </div>
      <form className="admin-user-filters" onSubmit={search} role="search">
        <label className="field grow"><span>Search accounts</span><input type="search" value={query} maxLength={128} placeholder="Login name, full name or email" onChange={(e) => setQuery(e.target.value)} /></label>
        <label className="field"><span>Role</span><select value={filters.role} onChange={(e) => filter({ role: e.target.value as Filters['role'] })}><option value="">All roles</option><option value="admin">Administrators</option><option value="user">Users</option></select></label>
        <label className="field"><span>State</span><select value={filters.state} onChange={(e) => filter({ state: e.target.value as Filters['state'] })}><option value="">All states</option><option value="active">Active</option><option value="pending">Pending</option><option value="suspended">Suspended</option></select></label>
        <button type="submit" className="btn outline">Search</button>
      </form>
      {error && <p className="error" role="alert">{error}</p>}
      {notice && <p className="notice" role="status">{notice}</p>}
      {!data ? (loading ? <Busy label="Loading accounts" /> : null) : users.length === 0 ? <p className="muted">{filters.q || filters.role || filters.state ? 'No accounts match these filters.' : 'No accounts yet.'}</p> : (
        <ul className="admin-users" aria-busy={loading}>
          {users.map((user) => (
            <li key={user.id} className="admin-user">
              <div className="admin-user-account">
                <Avatar className="admin-avatar" user={user} />
                <div className="admin-user-name">
                  <strong className="wrap-anywhere">{user.username}</strong>
                  {user.fullName && <span className="muted small wrap-anywhere">{user.fullName}</span>}
                  {session?.user.id === user.id && <span className="muted small">(you)</span>}
                </div>
              </div>
              <div className="admin-user-cell"><span className="admin-user-label">Role</span>{user.isAdmin ? 'Administrator' : 'User'}</div>
              <div className="admin-user-cell"><span className="admin-user-label">State</span><span className="row wrap"><StateBadge user={user} />{user.passwordChangeRequired && <span className="badge warn">Must change password</span>}</span></div>
              <div className="admin-user-cell small">
                <span>Created {formatDate(user.createdAt)}</span>
                <span>Last sign-in: {user.lastSignInAt ? formatTime(user.lastSignInAt) : 'Never'}</span>
                {user.passwordChangeRequired && user.temporaryPasswordExpiresAt && <span>{expired(user.temporaryPasswordExpiresAt) ? 'Temporary password expired' : `Temporary password expires ${formatTime(user.temporaryPasswordExpiresAt)}`}</span>}
              </div>
              <div className="admin-user-cell small"><span className="admin-user-label">Usage</span><span>{plural(user.bookmarkCount, 'bookmark')}</span><span>{formatBytes(user.storageBytes)}</span><span>{plural(user.connectionCount, 'connection')}</span></div>
              <div className="admin-user-actions">
                <select aria-label={`Style default for ${user.username}`} value={themeDefaults[user.id] ?? ''} onChange={(e) => void setThemeDefault(user, e.target.value)}>{styles.map(([v, l]) => <option key={v} value={v}>{l}</option>)}</select>
                <button type="button" className="btn outline small" aria-label={`Manage ${user.username}`} onClick={() => { setNotice(''); setManaged(user) }}>Manage</button>
              </div>
              {user.state === 'pending' && <InvitationLine invitation={user.invitation} />}
            </li>
          ))}
        </ul>
      )}
      {data && (page > 0 || data.hasMore) && (
        <nav className="row wrap admin-user-paging" aria-label="Account pages">
          <button type="button" className="btn ghost small" disabled={page === 0 || loading} onClick={() => setPage((p) => Math.max(0, p - 1))}>Previous</button>
          <span className="muted small">Page {page + 1}</span>
          <button type="button" className="btn ghost small" disabled={!data.hasMore || loading} onClick={() => setPage((p) => p + 1)}>Next</button>
        </nav>
      )}
      {adding && <AddUserDialog onChanged={refresh} onClose={() => setAdding(false)} />}
      {managed && <ManageUserDialog user={managed} self={session?.user.id === managed.id} onChanged={refresh} onClose={() => setManaged(null)} />}
    </section>
  )
}

function StateBadge({ user }: { user: AdminUser }) {
  if (user.state === 'pending') return <span className="badge warn">Pending</span>
  if (user.state === 'suspended') return <span className="badge danger">Suspended</span>
  return <span className="badge">Active</span>
}

function InvitationLine({ invitation }: { invitation?: Invitation }) {
  if (!invitation) return <p className="admin-user-invite muted small">No invitation has been sent. Use Manage to send one or issue a temporary password.</p>
  const lapsed = invitation.state === 'expired' || (invitation.state === 'open' && expired(invitation.expiresAt))
  let status: ReactNode
  if (invitation.state === 'canceled') status = <span className="badge warn">Invitation canceled</span>
  else if (invitation.state === 'superseded') status = <span className="badge warn">Invitation replaced</span>
  else if (lapsed) status = <span className="badge danger">Invitation expired</span>
  else if (invitation.delivery === 'failed') status = <span className="badge danger">Delivery failed</span>
  else if (invitation.delivery === 'pending') status = <span className="badge warn">Delivery pending</span>
  else status = <span className="badge">Invitation sent</span>
  return (
    <p className="admin-user-invite small">
      {status} <span className="wrap-anywhere">To {invitation.email}</span> · <span>{lapsed ? 'Expired' : 'Expires'} {formatTime(invitation.expiresAt)}</span>
      {(lapsed || invitation.delivery === 'failed') && invitation.state !== 'canceled' && <span className="muted"> · Resend the invitation from Manage.</span>}
    </p>
  )
}

function TemporaryReveal({ username, secret, onDone }: { username: string; secret: Secret; onDone: () => void }) {
  return (
    <Reveal title={`Temporary password for ${username}`} onDone={onDone} doneLabel="I have saved it">
      <p className="secret"><code>{secret.password}</code></p>
      <CopyButton text={secret.password} label="Copy temporary password" />
      {secret.expiresAt && <p className="small">Expires {formatTime(secret.expiresAt)}.</p>}
      <p className="small" role="status">This password will not be shown again. Give it to {username} through a trusted channel; they must choose a new password when they first sign in.</p>
    </Reveal>
  )
}

function AddUserDialog({ onChanged, onClose }: { onChanged: () => void; onClose: () => void }) {
  const { client } = useApp()
  const id = useId()
  const first = useRef<HTMLInputElement>(null)
  const [method, setMethod] = useState<'invitation' | 'temporary' | 'password'>('invitation')
  const [username, setUsername] = useState('')
  const [fullName, setFullName] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [isAdmin, setIsAdmin] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [noEmail, setNoEmail] = useState(false)
  const [created, setCreated] = useState<Created | null>(null)

  async function submit(e: FormEvent) {
    e.preventDefault()
    setError(''); setNoEmail(false)
    if (!username.trim()) { setError('Enter a login name.'); return }
    if (method === 'invitation' && !email.trim()) { setError('Enter the email address to send the invitation to.'); return }
    if (method === 'password' && password.length < 12) { setError('The password must be at least 12 characters.'); return }
    const body: Record<string, unknown> = { method, username: username.trim(), fullName: fullName.trim(), isAdmin }
    if (method === 'invitation') body.email = email.trim()
    if (method === 'password') body.password = password
    setBusy(true)
    try {
      const result = await client.request<Created>('POST', '/api/v1/admin/users', body)
      setPassword('')
      setCreated(result)
      onChanged()
    } catch (err) {
      if (isCancelled(err)) return
      if (err instanceof ApiError && err.code === 'email_not_configured') setNoEmail(true)
      else if (err instanceof ApiError && err.code === 'conflict') setError(`The login name “${username.trim()}” is already in use. Choose a different one.`)
      else setError(serverMessage(err, 'The account could not be created.'))
    } finally { setBusy(false) }
  }

  if (created) {
    const inv = created.invitation
    return (
      <Dialog title="Add user" onClose={onClose}>
        {created.temporaryPassword ? <TemporaryReveal username={created.username} secret={{ password: created.temporaryPassword, expiresAt: created.temporaryPasswordExpiresAt }} onDone={onClose} /> : <>
          {inv?.delivery === 'failed'
            ? <p className="error" role="alert">The account {created.username} was created, but the invitation email to {inv.email} could not be delivered. Check the email settings under Notifications, then use Resend invitation from Manage {created.username}.</p>
            : inv ? <p className="notice" role="status">Invitation sent to {inv.email}. The link expires {formatTime(inv.expiresAt)}. The account stays pending until {created.username} accepts it.</p>
              : <p className="notice" role="status">Account {created.username} created.</p>}
          <div className="actions"><button type="button" className="btn primary" onClick={onClose}>Done</button></div>
        </>}
      </Dialog>
    )
  }

  return (
    <Dialog title="Add user" onClose={onClose} initialFocus={first}>
      <form className="stack compact" onSubmit={submit} noValidate>
        <fieldset className="field">
          <legend>How will they sign in first?</legend>
          {([['invitation', 'Email invitation', 'Sends a single-use link valid for 48 hours. They choose their own password.'], ['temporary', 'Temporary password', 'Generates a password you pass on. They must change it at first sign-in.'], ['password', 'Set password', 'You choose the password now.']] as const).map(([value, label, hint]) => (
            <div key={value} className="check"><input id={`${id}-${value}`} type="radio" name={`${id}-method`} value={value} aria-describedby={`${id}-${value}-hint`} checked={method === value} onChange={() => { setMethod(value); setNoEmail(false); setError('') }} /><label htmlFor={`${id}-${value}`}>{label}</label><small id={`${id}-${value}-hint`} className="muted">{hint}</small></div>
          ))}
        </fieldset>
        <label className="field"><span>Login name</span><input ref={first} value={username} maxLength={64} autoComplete="off" autoCapitalize="none" spellCheck={false} onChange={(e) => setUsername(e.target.value)} /></label>
        <label className="field"><span>Full name</span><input value={fullName} maxLength={100} autoComplete="off" onChange={(e) => setFullName(e.target.value)} /></label>
        {method === 'invitation' && <label className="field"><span>Email address</span><input type="email" value={email} autoComplete="off" onChange={(e) => setEmail(e.target.value)} /></label>}
        {method === 'password' && <label className="field"><span>Password</span><input type="password" value={password} minLength={12} autoComplete="new-password" onChange={(e) => setPassword(e.target.value)} /><small className="muted">At least 12 characters.</small></label>}
        <label className="check"><input type="checkbox" checked={isAdmin} onChange={(e) => setIsAdmin(e.target.checked)} /><span>Administrator</span></label>
        {error && <p className="error" role="alert">{error}</p>}
        {noEmail && (
          <div className="error stack compact" role="alert">
            <span>Email delivery is not configured, so no invitation was sent and no account was created. Set up email under Notifications, or create the account with a temporary password instead.</span>
            <button type="button" className="btn outline small" onClick={() => { setMethod('temporary'); setNoEmail(false) }}>Use a temporary password instead</button>
          </div>
        )}
        <div className="actions">
          <button type="button" className="btn ghost" onClick={onClose}>Cancel</button>
          <button type="submit" className="btn primary" disabled={busy}>{busy ? 'Working…' : method === 'invitation' ? 'Send invitation' : method === 'temporary' ? 'Create with temporary password' : 'Create account'}</button>
        </div>
      </form>
    </Dialog>
  )
}

type Step = 'menu' | 'photo' | 'photo-remove-confirm' | 'profile' | 'rename-confirm' | 'renamed' | 'temp-confirm' | 'temp-reveal' | 'resend' | 'cancel-confirm' | 'suspend-confirm' | 'demote-confirm'

function ManageUserDialog({ user, self, onChanged, onClose }: { user: AdminUser; self: boolean; onChanged: () => void; onClose: () => void }) {
  const { client } = useApp()
  const [step, setStep] = useState<Step>('menu')
  const [username, setUsername] = useState(user.username)
  const [fullName, setFullName] = useState(user.fullName)
  const [email, setEmail] = useState(user.invitation?.email ?? '')
  const [secret, setSecret] = useState<Secret | null>(null)
  const [renamed, setRenamed] = useState<{ name: string; count: number } | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const pending = user.state === 'pending'
  const nameChanged = username.trim() !== user.username

  function go(next: Step) { setError(''); setNotice(''); setStep(next) }

  async function removePhoto() {
    if (await run(() => client.request('DELETE', `/api/v1/admin/users/${user.id}/photo`), 'The photo could not be removed.')) { go('menu'); setNotice('Photo removed.') }
  }

  /** Runs one mutation and refreshes the list; returns null after showing the error. */
  async function run<T>(fn: () => Promise<T>, fallback: string, explain?: (e: ApiError) => string | null): Promise<{ value: T } | null> {
    setBusy(true); setError(''); setNotice('')
    try {
      const value = await fn()
      onChanged()
      return { value }
    } catch (e) {
      if (!isCancelled(e)) setError((e instanceof ApiError && explain?.(e)) || serverMessage(e, fallback))
      return null
    } finally { setBusy(false) }
  }

  async function saveProfile(acknowledge: boolean) {
    const name = username.trim()
    if (!name) { setError('Enter a login name.'); return }
    if (nameChanged && user.connectionCount > 0 && !acknowledge) { go('rename-confirm'); return }
    const body: Record<string, unknown> = { fullName: fullName.trim() }
    if (nameChanged) body.username = name
    if (acknowledge) body.acknowledgeConnectionImpact = true
    let needsConfirm = false
    const result = await run(() => client.request<AdminUser & { connectionsNeedUpdate?: number }>('PATCH', `/api/v1/admin/users/${user.id}/profile`, body), 'The profile could not be saved.', (e) => {
      if (e.code === 'rename_affects_connections') { needsConfirm = true; return null }
      if (e.code === 'conflict') return `The login name “${name}” is already used by another account. Choose a different one.`
      return null
    })
    if (needsConfirm) { go('rename-confirm'); return }
    if (!result) return
    const saved = result.value
    if (saved.connectionsNeedUpdate) { setRenamed({ name: saved.username, count: saved.connectionsNeedUpdate }); go('renamed') }
    else { go('menu'); setNotice('Profile saved.') }
  }

  async function issueTemporary() {
    const result = await run(() => client.request<{ temporaryPassword: string; expiresAt: string }>('POST', `/api/v1/admin/users/${user.id}/temporary-password`), 'A temporary password could not be issued.')
    if (result) { setSecret({ password: result.value.temporaryPassword, expiresAt: result.value.expiresAt }); go('temp-reveal') }
  }

  async function resend(e: FormEvent) {
    e.preventDefault()
    const address = email.trim()
    if (!address && !user.invitation) { setError('Enter the email address to send the invitation to.'); return }
    const body = address && address !== user.invitation?.email ? { email: address } : {}
    const result = await run(() => client.request<{ invitation: Invitation }>('POST', `/api/v1/admin/users/${user.id}/invitation`, body), 'The invitation could not be sent.', (err) => err.code === 'email_not_configured' ? 'Email delivery is not configured, so no invitation was sent. Set up email under Notifications, or issue a temporary password instead.' : null)
    if (!result) return
    const inv = result.value.invitation
    go('menu')
    if (inv.delivery === 'failed') setError(`A new invitation was created, but the email to ${inv.email} could not be delivered. Check the email settings, then resend.`)
    else setNotice(`Invitation sent to ${inv.email}. The link expires ${formatTime(inv.expiresAt)}.`)
  }

  async function cancelInvitation() {
    if (await run(() => client.request('DELETE', `/api/v1/admin/users/${user.id}/invitation`), 'The invitation could not be canceled.')) { go('menu'); setNotice(`Invitation canceled. ${user.username} stays pending.`) }
  }

  async function update(change: { active?: boolean; isAdmin?: boolean }, done: string) {
    if (await run(() => client.request('PATCH', `/api/v1/admin/users/${user.id}`, change), 'The account could not be updated.')) { go('menu'); setNotice(done) }
  }

  const back = <button type="button" className="btn ghost" onClick={() => go('menu')}>Back</button>
  let body: ReactNode
  switch (step) {
    case 'photo':
      body = <PhotoStep user={user} onCancel={() => go('menu')} onSaved={() => { onChanged(); go('menu'); setNotice('Photo saved.') }} />
      break
    case 'photo-remove-confirm':
      body = <>
        <p>Remove the profile photo for {user.username}? Their initials are shown instead.</p>
        <div className="actions">{back}<button type="button" className="btn danger" disabled={busy} onClick={() => void removePhoto()}>Remove photo</button></div>
      </>
      break
    case 'profile':
      body = (
        <form className="stack compact" onSubmit={(e) => { e.preventDefault(); void saveProfile(false) }} noValidate>
          <label className="field"><span>Login name</span><input value={username} maxLength={64} autoComplete="off" autoCapitalize="none" spellCheck={false} onChange={(e) => setUsername(e.target.value)} /></label>
          {nameChanged && user.connectionCount > 0 && <p className="small muted">{user.username} has {plural(user.connectionCount, 'Floccus connection')} that sign in with the current login name. You will be asked to confirm before renaming.</p>}
          <label className="field"><span>Full name</span><input value={fullName} maxLength={100} autoComplete="off" onChange={(e) => setFullName(e.target.value)} /></label>
          <div className="actions">{back}<button type="submit" className="btn primary" disabled={busy}>{busy ? 'Saving…' : 'Save profile'}</button></div>
        </form>
      )
      break
    case 'rename-confirm':
      body = <>
        <p className="warning-box">Floccus signs in with the login name. After renaming {user.username} to “{username.trim()}”, {user.connectionCount > 0 ? `each of the ${plural(user.connectionCount, 'Floccus profile')}` : 'each Floccus profile'} using this account must be edited to the new login name, or syncing stops. App passwords and access stay the same, and the old name will not keep working.</p>
        <div className="actions"><button type="button" className="btn ghost" onClick={() => go('profile')}>Back</button><button type="button" className="btn primary" disabled={busy} onClick={() => void saveProfile(true)}>Rename and update Floccus</button></div>
      </>
      break
    case 'renamed':
      body = <>
        <p className="notice" role="status">Login name changed to {renamed?.name}.</p>
        <p>Update the username in {plural(renamed?.count ?? 0, 'Floccus profile')} to <strong>{renamed?.name}</strong>. Until then, those browsers cannot sync.</p>
        <div className="actions"><button type="button" className="btn primary" onClick={() => go('menu')}>Done</button></div>
      </>
      break
    case 'temp-confirm':
      body = <>
        <p>Issue a temporary password for {user.username}? It signs them out everywhere and revokes their personal API tokens. Floccus connections keep working. The password expires in 48 hours, and they must choose a new one at sign-in.{pending ? ' This also activates the pending account.' : ''}{user.state === 'suspended' ? ' The account stays suspended until you reactivate it.' : ''}</p>
        <div className="actions">{back}<button type="button" className="btn danger" disabled={busy} onClick={() => void issueTemporary()}>Issue temporary password</button></div>
      </>
      break
    case 'temp-reveal':
      body = secret && <TemporaryReveal username={user.username} secret={secret} onDone={() => { setSecret(null); go('menu') }} />
      break
    case 'resend':
      body = (
        <form className="stack compact" onSubmit={resend} noValidate>
          <p className="small">A new single-use link is emailed and earlier links stop working.</p>
          <label className="field"><span>Invitation email</span><input type="email" value={email} autoComplete="off" onChange={(e) => setEmail(e.target.value)} /></label>
          <div className="actions">{back}<button type="submit" className="btn primary" disabled={busy}>Send new invitation</button></div>
        </form>
      )
      break
    case 'cancel-confirm':
      body = <>
        <p>Cancel the invitation for {user.username}? The link stops working. The account stays pending, so you can send a new invitation or issue a temporary password later.</p>
        <div className="actions">{back}<button type="button" className="btn danger" disabled={busy} onClick={() => void cancelInvitation()}>Cancel invitation</button></div>
      </>
      break
    case 'suspend-confirm':
      body = <>
        <p>Suspend {user.username}? They are signed out and cannot sign in or sync until reactivated. Their bookmarks are kept.</p>
        {self && <p className="warning-box">This is your own account. Suspending it signs you out of administration.</p>}
        <div className="actions">{back}<button type="button" className="btn danger" disabled={busy} onClick={() => void update({ active: false }, `${user.username} suspended.`)}>Suspend {user.username}</button></div>
      </>
      break
    case 'demote-confirm':
      body = <>
        <p>Remove administrator access from {user.username}? They keep their account and bookmarks.</p>
        {self && <p className="warning-box">This is your own account. You will lose access to this page immediately.</p>}
        <div className="actions">{back}<button type="button" className="btn danger" disabled={busy} onClick={() => void update({ isAdmin: false }, `${user.username} is no longer an administrator.`)}>Remove admin</button></div>
      </>
      break
    default:
      body = <>
        <div className="admin-manage-photo">
          <Avatar className="admin-avatar large" user={user} />
          <div className="row wrap">
            <button type="button" className="btn outline small" onClick={() => go('photo')}>{user.photoUrl ? 'Change photo' : 'Add photo'}</button>
            {user.photoUrl && <button type="button" className="btn ghost small" onClick={() => go('photo-remove-confirm')}>Remove photo</button>}
          </div>
        </div>
        <dl className="details small">
          <dt>Full name</dt><dd>{user.fullName || '—'}</dd>
          <dt>Role</dt><dd>{user.isAdmin ? 'Administrator' : 'User'}</dd>
          <dt>State</dt><dd><StateBadge user={user} /></dd>
          {user.email && <><dt>Email</dt><dd className="wrap-anywhere">{user.email}</dd></>}
        </dl>
        {pending && <InvitationLine invitation={user.invitation} />}
        <div className="admin-manage-actions">
          <button type="button" className="btn outline" onClick={() => go('profile')}>Edit profile</button>
          <button type="button" className="btn outline" onClick={() => go('temp-confirm')}>Issue temporary password</button>
          {pending && <button type="button" className="btn outline" onClick={() => go('resend')}>Resend invitation</button>}
          {pending && user.invitation?.state === 'open' && <button type="button" className="btn outline" onClick={() => go('cancel-confirm')}>Cancel invitation</button>}
          {!pending && (user.active
            ? <button type="button" className="btn outline" onClick={() => go('suspend-confirm')}>Suspend</button>
            : <button type="button" className="btn outline" disabled={busy} onClick={() => void update({ active: true }, `${user.username} reactivated.`)}>Reactivate</button>)}
          {user.isAdmin
            ? <button type="button" className="btn outline" onClick={() => go('demote-confirm')}>Remove admin</button>
            : <button type="button" className="btn outline" disabled={busy} onClick={() => void update({ isAdmin: true }, `${user.username} is now an administrator.`)}>Make admin</button>}
        </div>
        <div className="actions"><button type="button" className="btn ghost" onClick={onClose}>Close</button></div>
      </>
  }

  return (
    <Dialog title={`Manage ${user.username}`} onClose={onClose}>
      {error && <p className="error" role="alert">{error}</p>}
      {notice && <p className="notice" role="status">{notice}</p>}
      {body}
    </Dialog>
  )
}

/** Choose an image, position it in the round crop, and upload only the cropped square. */
function PhotoStep({ user, onCancel, onSaved }: { user: AdminUser; onCancel: () => void; onSaved: () => void }) {
  const { client } = useApp()
  const input = useRef<HTMLInputElement>(null)
  const hint = useId()
  const [src, setSrc] = useState<string | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const current = useRef<{ image: HTMLImageElement | null; crop: Crop | null }>({ image: null, crop: null })
  const [ready, setReady] = useState(false)

  useEffect(() => () => { if (src) URL.revokeObjectURL(src) }, [src])
  useEffect(() => { input.current?.focus() }, [])

  const changed = useCallback((image: HTMLImageElement | null, crop: Crop | null) => {
    current.current = { image, crop }
    setReady(Boolean(image && crop))
  }, [])

  function choose(file: File | undefined) {
    setError('')
    if (!file) return
    const problem = photoFileProblem(file)
    if (problem) { setError(problem); return }
    setReady(false)
    setSrc(URL.createObjectURL(file))
  }

  async function save() {
    const { image, crop } = current.current
    if (!image || !crop) return
    setBusy(true); setError('')
    try {
      const blob = await renderCrop(image, crop)
      const form = new FormData()
      form.append('photo', blob, 'photo.png')
      await client.uploadForm<AdminUser>(`/api/v1/admin/users/${user.id}/photo`, form, 'PUT')
      onSaved()
    } catch (e) {
      if (!isCancelled(e)) setError(e instanceof ApiError ? serverMessage(e, 'The photo could not be saved.') : 'The photo could not be prepared in this browser. Try another image.')
    } finally { setBusy(false) }
  }

  return (
    <div className="stack compact">
      <div className="field">
        <label htmlFor={`${hint}-file`}>{src ? 'Choose a different image' : 'Choose an image'}</label>
        <input ref={input} id={`${hint}-file`} type="file" accept={PHOTO_TYPES.join(',')} aria-describedby={hint} onChange={(e) => { choose(e.target.files?.[0]); e.target.value = '' }} />
        <small id={hint} className="muted">PNG, JPEG or WebP. Only the part inside the circle is saved, at up to 512 × 512 pixels, with location and camera data removed.</small>
      </div>
      {src && <PhotoCropper key={src} src={src} label={`Photo for ${user.username}`} onChange={changed} onError={(m) => { setError(m); setSrc(null) }} />}
      {error && <p className="error" role="alert">{error}</p>}
      <div className="actions">
        <button type="button" className="btn ghost" onClick={onCancel}>Back</button>
        <button type="button" className="btn primary" disabled={!ready || busy} onClick={() => void save()}>{busy ? 'Saving…' : 'Save photo'}</button>
      </div>
    </div>
  )
}

function expired(iso: string) { return new Date(iso).getTime() < Date.now() }
function formatDate(iso: string) { const d = new Date(iso); return Number.isNaN(d.getTime()) ? 'unknown' : d.toLocaleDateString() }
function plural(n: number, word: string) { return `${n} ${word}${n === 1 ? '' : 's'}` }
function formatBytes(value: number) { if (!value) return '0 B'; const n = Math.floor(Math.log(value) / Math.log(1024)); return `${(value / 1024 ** n).toLocaleString(undefined, { maximumFractionDigits: n ? 1 : 0 })} ${['B', 'KB', 'MB', 'GB', 'TB'][n]}` }
