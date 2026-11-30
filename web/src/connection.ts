import { landingPath, safeNext } from './appearance'

const valid = /^[A-Za-z0-9_-]{43}$/

export function connectionHandle() {
  const value = new URLSearchParams(window.location.search).get('flow') || ''
  return valid.test(value) ? value : ''
}

// The independent browser handle remains in the URL or an HttpOnly cookie during
// provider sign-in. No authentication data enters browser storage.
export async function signInDestination(user?: { isAdmin: boolean }) {
  const flow = window.location.pathname === '/auth/connect' ? connectionHandle() : ''
  if (flow) return '/auth/connect?flow=' + flow
  try {
    const response = await fetch('/api/v1/auth/connect/continuation', { credentials: 'same-origin', cache: 'no-store' })
    if (response.ok) {
      const data = await response.json()
      if (typeof data.destination === 'string' && /^\/auth\/connect\?flow=[A-Za-z0-9_-]{43}$/.test(data.destination)) return data.destination
    }
  } catch { /* An unavailable continuation opens the workspace. */ }
  return workspaceDestination(user)
}

/**
 * The workspace a sign-in opens: a valid ?next= deep link, else an administrator's
 * last-used workspace (Administration the first time), else My Bookmarks.
 */
async function workspaceDestination(user?: { isAdmin: boolean }) {
  const next = safeNext(new URLSearchParams(window.location.search).get('next'))
  let isAdmin = user?.isAdmin
  if (isAdmin === undefined) {
    try {
      const r = await fetch('/api/v1/auth/session', { credentials: 'same-origin', cache: 'no-store' })
      isAdmin = r.ok ? Boolean((await r.json())?.user?.isAdmin) : false
    } catch {
      isAdmin = false
    }
  }
  let last: string | undefined
  if (isAdmin && !next) {
    try {
      const r = await fetch('/api/v1/me/settings', { credentials: 'same-origin', cache: 'no-store' })
      if (r.ok) last = (await r.json())?.settings?.['ui.last-workspace']
    } catch { /* The first-time default applies. */ }
  }
  return landingPath(Boolean(isAdmin), last, next)
}
