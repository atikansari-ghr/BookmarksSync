import type { Client, SessionState } from './api'

// Accounts the user chose to remember on this browser profile (spec §6). This is a
// display hint for the sign-in picker, never authentication: an entry holds only the
// opaque account hint (the WebAuthn user handle), the login name, the full name and
// whether the account had a passkey. No password, session, token or recovery code is
// ever written here. Storage can be missing or throw (private browsing, blocked site
// data); every access is guarded so sign-in keeps working without it.

export const REMEMBERED_KEY = 'bookmarksync.rememberedAccounts.v1'
// Carries the unchecked/checked choice across a provider (OIDC) redirect only. It holds
// "1" and nothing else, in sessionStorage, and is removed when sign-in completes.
export const REMEMBER_INTENT_KEY = 'bookmarksync.rememberIntent'
export const MAX_REMEMBERED = 10

export interface RememberedAccount {
  hint: string
  username: string
  fullName: string
  hasPasskey: boolean
  /** Milliseconds since the epoch of the last sign-in from this browser. */
  lastUsed: number
  /** Optional small local thumbnail (data: URL) of the profile photo. Never fetched for the picker. */
  photo?: string
}

const hintPattern = /^[A-Za-z0-9_-]{43}$/ // 32 bytes, base64url without padding
const photoPattern = /^data:image\/(jpeg|png);base64,[A-Za-z0-9+/]+={0,2}$/
const MAX_PHOTO_CHARS = 40_000
const THUMB = 96

function storage(kind: 'local' | 'session'): Storage | null {
  try {
    return kind === 'local' ? window.localStorage : window.sessionStorage
  } catch {
    return null
  }
}

function clean(value: unknown): RememberedAccount | null {
  if (!value || typeof value !== 'object') return null
  const v = value as Record<string, unknown>
  if (typeof v.hint !== 'string' || !hintPattern.test(v.hint)) return null
  if (typeof v.username !== 'string' || v.username === '' || v.username.length > 128) return null
  const fullName = typeof v.fullName === 'string' ? v.fullName.slice(0, 128) : ''
  const lastUsed = typeof v.lastUsed === 'number' && Number.isFinite(v.lastUsed) ? v.lastUsed : 0
  const photo = typeof v.photo === 'string' && v.photo.length <= MAX_PHOTO_CHARS && photoPattern.test(v.photo) ? v.photo : undefined
  return { hint: v.hint, username: v.username, fullName, hasPasskey: v.hasPasskey === true, lastUsed, ...(photo ? { photo } : {}) }
}

/** The remembered accounts, most recently used first. Never throws. */
export function loadRemembered(): RememberedAccount[] {
  try {
    const raw = storage('local')?.getItem(REMEMBERED_KEY)
    if (!raw) return []
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    const seen = new Set<string>()
    const out: RememberedAccount[] = []
    for (const item of parsed) {
      const a = clean(item)
      if (a && !seen.has(a.hint)) {
        seen.add(a.hint)
        out.push(a)
      }
    }
    return out.sort((x, y) => y.lastUsed - x.lastUsed).slice(0, MAX_REMEMBERED)
  } catch {
    return []
  }
}

function saveRemembered(list: RememberedAccount[]): boolean {
  const s = storage('local')
  if (!s) return false
  try {
    if (list.length === 0) s.removeItem(REMEMBERED_KEY)
    else s.setItem(REMEMBERED_KEY, JSON.stringify(list))
    return true
  } catch {
    return false
  }
}

/**
 * Adds or refreshes an account and makes it the most recent. Beyond the cap the least
 * recently used entries are dropped, so eviction is predictable.
 */
export function rememberAccount(entry: Omit<RememberedAccount, 'lastUsed' | 'photo'> & { photo?: string | null }, now = Date.now()): RememberedAccount[] {
  // photo: a data URL replaces the thumbnail, null removes it, undefined keeps the old one.
  const previous = loadRemembered().find((a) => a.hint === entry.hint)
  const photo = entry.photo === undefined ? previous?.photo : entry.photo ?? undefined
  const fresh = clean({ ...entry, photo, lastUsed: now })
  if (!fresh) return loadRemembered()
  const list = [fresh, ...loadRemembered().filter((a) => a.hint !== fresh.hint)].slice(0, MAX_REMEMBERED)
  saveRemembered(list)
  return list
}

/** Removes the browser's hint for an account. The account and its passkeys are untouched. */
export function forgetAccount(hint: string): RememberedAccount[] {
  const list = loadRemembered().filter((a) => a.hint !== hint)
  saveRemembered(list)
  return list
}

/** Records whether the next completed sign-in should remember the account. */
export function setRememberIntent(on: boolean) {
  const s = storage('session')
  if (!s) return
  try {
    if (on) s.setItem(REMEMBER_INTENT_KEY, '1')
    else s.removeItem(REMEMBER_INTENT_KEY)
  } catch {
    /* A missing intent only means the account is not remembered. */
  }
}

function takeRememberIntent(): boolean {
  const s = storage('session')
  if (!s) return false
  try {
    const on = s.getItem(REMEMBER_INTENT_KEY) === '1'
    if (on) s.removeItem(REMEMBER_INTENT_KEY)
    return on
  } catch {
    return false
  }
}

interface RememberedAccountJSON {
  accountHint: string
  username: string
  fullName: string
  hasPasskey: boolean
}

/**
 * Runs after every successful sign-in. With the user's opt-in it remembers the
 * account; otherwise it only refreshes an entry this browser already remembers (so a
 * rename shows up), and does nothing at all when nothing is remembered. Restricted
 * enrollment sessions are skipped. Failures are ignored: remembering is optional.
 */
export async function afterSignIn(client: Client, state?: SessionState, remember?: boolean): Promise<void> {
  const intent = takeRememberIntent() || remember === true
  // The server also refuses this data to restricted enrollment sessions.
  if ((state as { passwordChangeRequired?: boolean } | undefined)?.passwordChangeRequired) return
  if (!intent && loadRemembered().length === 0) return
  try {
    const a = await client.request<RememberedAccountJSON>('GET', '/api/v1/auth/remembered-account', undefined, { reauth: false })
    const entry = { hint: a.accountHint, username: a.username, fullName: a.fullName ?? '', hasPasskey: a.hasPasskey === true }
    if (intent || loadRemembered().some((r) => r.hint === entry.hint)) rememberAccount({ ...entry, photo: await photoThumbnail(client) })
  } catch {
    /* The sign-in itself already succeeded. */
  }
}

/** Refreshes this browser's entry for the signed-in account, if it has one (e.g. after adding a passkey). */
export function refreshRemembered(client: Client): Promise<void> {
  return afterSignIn(client)
}

/** Up to two initials for the picker's avatar (no photo is fetched for it). */
export function initials(a: Pick<RememberedAccount, 'fullName' | 'username'>): string {
  const words = (a.fullName.trim() || a.username).split(/[\s._-]+/).filter(Boolean)
  const letters = words.length > 1 ? [words[0], words[words.length - 1]] : [words[0] ?? '?']
  return letters.map((w) => Array.from(w)[0] ?? '').join('').toUpperCase().slice(0, 2) || '?'
}

/**
 * A small JPEG data URL of the signed-in account's photo, made while signed in so the
 * picker never needs a photo endpoint. null when the account has no photo; undefined
 * when it could not be made (the previous thumbnail, if any, is kept).
 */
export async function photoThumbnail(client: Client): Promise<string | null | undefined> {
  try {
    const me = await client.request<{ photoUrl?: string | null }>('GET', '/api/v1/me', undefined, { reauth: false })
    if (!me.photoUrl) return null
    const res = await fetch(me.photoUrl, { credentials: 'same-origin', cache: 'no-store' })
    if (!res.ok || typeof createImageBitmap !== 'function') return undefined
    const bitmap = await createImageBitmap(await res.blob())
    const canvas = document.createElement('canvas')
    canvas.width = THUMB
    canvas.height = THUMB
    const ctx = canvas.getContext('2d')
    if (!ctx) return undefined
    const side = Math.min(bitmap.width, bitmap.height)
    ctx.drawImage(bitmap, (bitmap.width - side) / 2, (bitmap.height - side) / 2, side, side, 0, 0, THUMB, THUMB)
    bitmap.close?.()
    const url = canvas.toDataURL('image/jpeg', 0.85)
    return url.length <= MAX_PHOTO_CHARS && photoPattern.test(url) ? url : undefined
  } catch {
    return undefined
  }
}
