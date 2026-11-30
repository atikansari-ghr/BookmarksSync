import { useState } from 'react'
import { isCancelled, serverMessage } from '../api'
import { useApp } from '../context'
import { Busy, Section } from '../components/common'
import { Avatar } from '../components/Avatar'
import { ConfirmDialog, Dialog } from '../components/Dialog'
import { PhotoUploadStep } from '../components/PhotoCropper'
import { useLoad } from './useLoad'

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
 * The account profile. Only administrators change login name, full name and photo, so
 * an administrator gets Change picture / Delete picture here for their own account and
 * everyone else sees a read-only card.
 */
export function ProfileSection() {
  const { client } = useApp()
  const [load, reload] = useLoad(() => client.request<BasicUser>('GET', '/api/v1/me'))
  const [editing, setEditing] = useState(false)
  const [deleting, setDeleting] = useState(false)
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
      setDeleting(false)
      changed('Picture deleted.')
    } catch (e) {
      if (!isCancelled(e)) setError(serverMessage(e, 'The picture could not be deleted.'))
    } finally { setBusy(false) }
  }

  const me = load.state === 'ready' ? load.data : null
  return (
    <Section title="Profile">
      {load.state === 'loading' && <Busy label="Loading your profile…" />}
      {(load.state === 'error' || load.state === 'unavailable') && <p className="muted">Your profile details could not be loaded right now.</p>}
      {me && (
        <div className="profile">
          <div className="profile-photo">
            <Avatar className="profile-avatar" user={me} />
            {me.isAdmin && (
              <div className="profile-photo-actions">
                <button type="button" className="btn primary small" onClick={() => { setNotice(''); setEditing(true) }}>Change picture</button>
                {me.photoUrl && <button type="button" className="btn outline small" onClick={() => { setNotice(''); setError(''); setDeleting(true) }}>Delete picture</button>}
              </div>
            )}
          </div>
          {notice && <p className="notice" role="status">{notice}</p>}
          <dl className="profile-fields">
            <div><dt>Login name</dt><dd>{me.username}</dd></div>
            <div><dt>Full name</dt><dd>{me.fullName || <span className="muted">Not set</span>}</dd></div>
            <div><dt>Verified email</dt><dd>{me.email || <span className="muted">No verified email</span>}</dd></div>
            <div><dt>Role</dt><dd>{me.isAdmin ? 'Administrator' : 'User'}</dd></div>
            <div><dt>Member since</dt><dd>{formatDate(me.createdAt)}</dd></div>
          </dl>
        </div>
      )}
      <p className="muted small">{me?.isAdmin
        ? 'As an administrator you can change your own picture here. Login names and full names are changed under Administration → Users.'
        : 'Only an administrator can change your login name, full name or profile photo. Ask your administrator if something here is wrong.'}</p>
      {me && editing && (
        <Dialog title="Change picture" onClose={() => setEditing(false)}>
          <PhotoUploadStep userId={me.id} label="Your picture" onCancel={() => setEditing(false)} onSaved={() => { setEditing(false); changed('Picture saved.') }} />
        </Dialog>
      )}
      {me && deleting && (
        <ConfirmDialog title="Delete picture" message="Delete your profile picture? Your initials are shown instead." confirm="Delete picture" busy={busy} error={error}
          onConfirm={() => void remove(me.id)} onCancel={() => setDeleting(false)} />
      )}
    </Section>
  )
}
