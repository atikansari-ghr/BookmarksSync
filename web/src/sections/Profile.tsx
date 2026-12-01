import { useId, useRef, useState, type FormEvent } from 'react'
import { ApiError, isCancelled, serverMessage } from '../api'
import { useApp } from '../context'
import { Busy } from '../components/common'
import { Avatar } from '../components/Avatar'
import { ConfirmDialog, Dialog } from '../components/Dialog'
import { PhotoUploadStep } from '../components/PhotoCropper'
import { useLoad } from './useLoad'
import { InfoTip } from '../help/InfoTip'

/** GET /api/v1/me */
export interface BasicUser {
  id: number
  username: string
  fullName: string
  email: string | null
  isAdmin: boolean
  createdAt: string
  photoUrl?: string | null
}

/** Fired after the signed-in account's photo changes, so the sidebar avatar refreshes. */
export const PROFILE_CHANGED = 'bookmarksync:profile-changed'

function formatDate(iso: string): string {
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? 'unknown' : d.toLocaleDateString(undefined, { year: 'numeric', month: 'long', day: 'numeric' })
}

/**
 * The profile summary at the top of Account security: picture, full name, login name,
 * role, email verification and member-since. Only administrators change profiles, so
 * an administrator gets Edit profile and Change photo for their own account (other
 * accounts are edited under Administration → Users → Manage); everyone else sees a
 * read-only summary, and the server refuses the profile and photo endpoints to them.
 */
export function ProfileSection() {
  const { client, navigate } = useApp()
  const [load, reload] = useLoad(() => client.request<BasicUser>('GET', '/api/v1/me'))
  const [dialog, setDialog] = useState<'' | 'photo' | 'delete' | 'edit'>('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  function changed(message: string) {
    setNotice(message)
    void reload()
    window.dispatchEvent(new Event(PROFILE_CHANGED))
  }

  async function remove(id: number) {
    setBusy(true); setError('')
    try {
      await client.request('DELETE', `/api/v1/admin/users/${id}/photo`)
      setDialog('')
      changed('Photo removed.')
    } catch (e) {
      if (!isCancelled(e)) setError(serverMessage(e, 'The photo could not be removed.'))
    } finally { setBusy(false) }
  }

  const me = load.state === 'ready' ? load.data : null
  const id = useId()
  return (
    <section className="panel glass profile-summary" aria-labelledby={id} data-tour="profile-summary">
      <h2 id={id} className="visually-hidden">Profile</h2>
      {load.state === 'loading' && <Busy label="Loading your profile…" />}
      {(load.state === 'error' || load.state === 'unavailable') && <p className="muted">Your profile details could not be loaded right now.</p>}
      {me && (
        <div className="profile-card">
          <Avatar className="profile-avatar" user={me} />
          <div className="profile-main">
            <p className="profile-name wrap-anywhere">{me.fullName || me.username}</p>
            <p className="profile-login">
              {me.fullName && <span className="wrap-anywhere">{me.username}</span>}
              <span className={me.isAdmin ? 'role-pill admin' : 'role-pill'}>{me.isAdmin ? 'Administrator' : 'User'}</span>
              <InfoTip label="profile changes" article="user/account-security">Only administrators can change login names, full names and profile photos, in the app and on the server.</InfoTip>
            </p>
            <ul className="profile-facts">
              <li className={me.email ? 'fact ok' : 'fact'}>
                <span className="fact-icon" aria-hidden="true">{me.email ? '✓' : '–'}</span>
                {me.email ? <span>Verified email <span className="wrap-anywhere">{me.email}</span></span> : <span>No verified email</span>}
              </li>
              <li className="fact">
                <span className="fact-icon" aria-hidden="true">◷</span>
                <span>Member since {formatDate(me.createdAt)}</span>
              </li>
              {!me.fullName && <li className="fact"><span className="fact-icon" aria-hidden="true">–</span><span>Full name not set</span></li>}
            </ul>
          </div>
          {me.isAdmin && (
            <div className="profile-actions" data-tour="profile-actions">
              <button type="button" className="btn outline small" onClick={() => { setNotice(''); setError(''); setDialog('edit') }}>Edit profile</button>
              <button type="button" className="btn outline small" onClick={() => { setNotice(''); setDialog('photo') }}>Change photo</button>
              {me.photoUrl && <button type="button" className="btn ghost small" onClick={() => { setNotice(''); setError(''); setDialog('delete') }}>Remove photo</button>}
              <p className="muted small">Administrator controls. Other accounts: <a href="/admin/users" onClick={(e) => { e.preventDefault(); navigate('/admin/users') }}>Users → Manage</a>.</p>
            </div>
          )}
        </div>
      )}
      {notice && <p className="notice" role="status">{notice}</p>}
      {me && !me.isAdmin && (
        <p className="note profile-readonly" role="note">Profile details are read-only. Only an administrator can change your login name, full name or photo; ask your administrator if something here is wrong.</p>
      )}
      {me && dialog === 'edit' && <EditProfileDialog me={me} onClose={() => setDialog('')} onSaved={(m) => { setDialog(''); changed(m) }} />}
      {me && dialog === 'photo' && (
        <Dialog title="Change photo" onClose={() => setDialog('')}>
          <PhotoUploadStep userId={me.id} label="Your photo" onCancel={() => setDialog('')} onSaved={() => { setDialog(''); changed('Photo saved.') }} />
        </Dialog>
      )}
      {me && dialog === 'delete' && (
        <ConfirmDialog title="Remove photo" message="Remove your profile photo? Your initials are shown instead." confirm="Remove photo" busy={busy} error={error}
          onConfirm={() => void remove(me.id)} onCancel={() => setDialog('')} />
      )}
    </section>
  )
}

/**
 * An administrator edits their own full name and login name through the same
 * administrator endpoint as Users → Manage (recent sign-in required). Renaming a login
 * that browser connections use needs an explicit acknowledgement, as there.
 */
function EditProfileDialog({ me, onClose, onSaved }: { me: BasicUser; onClose: () => void; onSaved: (message: string) => void }) {
  const { client } = useApp()
  const [fullName, setFullName] = useState(me.fullName)
  const [username, setUsername] = useState(me.username)
  const [confirmRename, setConfirmRename] = useState<number | null>(null)
  const [acknowledged, setAcknowledged] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const first = useRef<HTMLInputElement>(null)

  async function save(e: FormEvent) {
    e.preventDefault()
    const name = username.trim()
    if (!name) { setError('Enter a login name.'); return }
    const body: Record<string, unknown> = { fullName: fullName.trim() }
    if (name !== me.username) body.username = name
    if (confirmRename !== null) {
      if (!acknowledged) { setError('Confirm that your browser connections will need the new login name.'); return }
      body.acknowledgeConnectionImpact = true
    }
    setBusy(true); setError('')
    try {
      const saved = await client.request<{ connectionsNeedUpdate?: number }>('PATCH', `/api/v1/admin/users/${me.id}/profile`, body)
      onSaved(saved.connectionsNeedUpdate ? `Profile saved. Update the login name in ${saved.connectionsNeedUpdate} browser connection${saved.connectionsNeedUpdate === 1 ? '' : 's'}.` : 'Profile saved.')
    } catch (err) {
      if (isCancelled(err)) return
      if (err instanceof ApiError && err.code === 'rename_affects_connections') {
        setConfirmRename(1)
        setError('')
      } else if (err instanceof ApiError && err.code === 'conflict') setError(`The login name “${name}” is already used by another account.`)
      else setError(serverMessage(err, 'The profile could not be saved.'))
    } finally { setBusy(false) }
  }

  return (
    <Dialog title="Edit profile" onClose={onClose} initialFocus={first}>
      <form className="stack compact" onSubmit={save} noValidate>
        {error && <p className="error" role="alert">{error}</p>}
        <label className="field"><span>Full name</span><input ref={first} value={fullName} maxLength={128} autoComplete="name" onChange={(e) => setFullName(e.target.value)} /></label>
        <label className="field"><span>Login name</span><input value={username} maxLength={64} autoComplete="username" onChange={(e) => { setUsername(e.target.value); setConfirmRename(null); setAcknowledged(false) }} /></label>
        {confirmRename !== null && (
          <label className="check warning-box">
            <input type="checkbox" checked={acknowledged} onChange={(e) => setAcknowledged(e.target.checked)} />
            <span>Your browser connections sign in with the current login name. After renaming, each one must be updated in Floccus.</span>
          </label>
        )}
        <p className="muted small">Your photo is changed with Change photo. Passwords, passkeys and two-step verification are in the Security tab.</p>
        <div className="actions">
          <button type="button" className="btn ghost" onClick={onClose}>Cancel</button>
          <button type="submit" className="btn primary" disabled={busy}>Save profile</button>
        </div>
      </form>
    </Dialog>
  )
}
