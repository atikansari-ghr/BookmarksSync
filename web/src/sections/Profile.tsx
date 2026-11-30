import { useApp } from '../context'
import { Busy, Section } from '../components/common'
import { useLoad } from './useLoad'

/** GET /api/v1/me */
export interface BasicUser {
  id: number
  username: string
  fullName: string
  email: string | null
  isAdmin: boolean
  createdAt: string
}

/** Up to two initials from the full name, else from the login name. */
export function initials(user: Pick<BasicUser, 'username' | 'fullName'>): string {
  const words = (user.fullName || '').trim().split(/\s+/).filter(Boolean)
  const letters = words.length >= 2 ? words[0][0] + words[words.length - 1][0] : (words[0] || user.username || '?').slice(0, 2)
  return letters.toUpperCase()
}

function formatDate(iso: string): string {
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? 'unknown' : d.toLocaleDateString(undefined, { year: 'numeric', month: 'long', day: 'numeric' })
}

/** Read-only account profile. Only administrators change login name, full name and photo. */
export function ProfileSection() {
  const { client } = useApp()
  const [load] = useLoad(() => client.request<BasicUser>('GET', '/api/v1/me'))

  return (
    <Section title="Profile">
      {load.state === 'loading' && <Busy label="Loading your profile…" />}
      {(load.state === 'error' || load.state === 'unavailable') && <p className="muted">Your profile details could not be loaded right now.</p>}
      {load.state === 'ready' && (
        <div className="profile">
          <span className="profile-avatar" aria-hidden="true">{initials(load.data)}</span>
          <dl className="profile-fields">
            <div><dt>Login name</dt><dd>{load.data.username}</dd></div>
            <div><dt>Full name</dt><dd>{load.data.fullName || <span className="muted">Not set</span>}</dd></div>
            <div><dt>Verified email</dt><dd>{load.data.email || <span className="muted">No verified email</span>}</dd></div>
            <div><dt>Role</dt><dd>{load.data.isAdmin ? 'Administrator' : 'User'}</dd></div>
            <div><dt>Member since</dt><dd>{formatDate(load.data.createdAt)}</dd></div>
          </dl>
        </div>
      )}
      <p className="muted small">Only an administrator can change your login name, full name or profile photo. Ask your administrator if something here is wrong.</p>
    </Section>
  )
}
