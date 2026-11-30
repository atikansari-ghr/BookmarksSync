import { useState } from 'react'

export interface AvatarUser { username: string; fullName: string; photoUrl?: string | null }

/** Up to two initials from the full name, else from the login name. */
export function avatarInitials(user: Pick<AvatarUser, 'username' | 'fullName'>): string {
  const words = (user.fullName || '').trim().split(/\s+/).filter(Boolean)
  const letters = words.length >= 2 ? words[0][0] + words[words.length - 1][0] : (words[0] || user.username || '?').slice(0, 2)
  return letters.toUpperCase()
}

/** A round profile photo, falling back to initials when there is none or it fails to load. */
export function Avatar({ user, className }: { user: AvatarUser; className: string }) {
  const [failed, setFailed] = useState<string | null>(null)
  const url = user.photoUrl && failed !== user.photoUrl ? user.photoUrl : null
  return (
    <span className={`${className}${url ? ' has-photo' : ''}`} aria-hidden="true">
      {url ? <img src={url} alt="" loading="lazy" decoding="async" onError={() => setFailed(url)} /> : avatarInitials(user)}
    </span>
  )
}
