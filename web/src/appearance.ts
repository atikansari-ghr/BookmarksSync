/**
 * Interface styles (spec section 4). A person's appearance is a style (Clean, Glass
 * or Hybrid), an accent palette, light or dark colors, and two comfort switches.
 * Older combined themes ("ocean-glass", "classic", ...) are read as a style plus an
 * accent so a saved choice is never discarded; migration 0022 stores the same
 * mapping on the server.
 */
export type UIStyle = 'clean' | 'glass' | 'hybrid'
export type Accent = 'ocean' | 'midnight' | 'warm' | 'slate'
export type WorkspaceKind = 'admin' | 'bookmarks'

export interface Appearance {
  style: UIStyle
  accent: Accent
  scheme: 'light' | 'dark'
  reducedTransparency: boolean
  reducedMotion: boolean
}

export const DEFAULT_APPEARANCE: Appearance = { style: 'hybrid', accent: 'ocean', scheme: 'light', reducedTransparency: false, reducedMotion: false }

export const STYLES: { value: UIStyle; label: string; help: string }[] = [
  { value: 'hybrid', label: 'Hybrid', help: 'Compact, solid Administration and a visual, translucent My Bookmarks. The default.' },
  { value: 'clean', label: 'Clean', help: 'Solid surfaces and restrained color everywhere.' },
  { value: 'glass', label: 'Glass', help: 'Translucent panels over soft gradients everywhere.' },
]

export const ACCENTS: { value: Accent; label: string }[] = [
  { value: 'ocean', label: 'Ocean' },
  { value: 'midnight', label: 'Midnight' },
  { value: 'warm', label: 'Warm' },
  { value: 'slate', label: 'Slate' },
]

const LEGACY: Record<string, { style: UIStyle; accent: Accent }> = {
  classic: { style: 'clean', accent: 'slate' },
  'ocean-glass': { style: 'glass', accent: 'ocean' },
  'midnight-glass': { style: 'glass', accent: 'midnight' },
  'warm-glass': { style: 'glass', accent: 'warm' },
}

const isStyle = (v?: string): v is UIStyle => v === 'clean' || v === 'glass' || v === 'hybrid'
const isAccent = (v?: string): v is Accent => v === 'ocean' || v === 'midnight' || v === 'warm' || v === 'slate'

/** Reads the effective settings (personal over administrator defaults). */
export function appearanceFromSettings(s: Record<string, string>): Appearance {
  const legacy = LEGACY[s['ui.theme'] ?? '']
  return {
    style: isStyle(s['ui.style']) ? s['ui.style'] : legacy?.style ?? DEFAULT_APPEARANCE.style,
    accent: isAccent(s['ui.accent']) ? s['ui.accent'] : legacy?.accent ?? DEFAULT_APPEARANCE.accent,
    scheme: s['ui.color-scheme'] === 'dark' ? 'dark' : 'light',
    reducedTransparency: s['ui.reduced-transparency'] === 'true',
    reducedMotion: s['ui.reduced-motion'] === 'true',
  }
}

/** The setting each appearance field is saved under. */
export function appearanceSetting<K extends keyof Appearance>(key: K, value: Appearance[K]): [string, string] {
  switch (key) {
    case 'style': return ['ui.style', String(value)]
    case 'accent': return ['ui.accent', String(value)]
    case 'scheme': return ['ui.color-scheme', String(value)]
    case 'reducedTransparency': return ['ui.reduced-transparency', String(value)]
    default: return ['ui.reduced-motion', String(value)]
  }
}

export function applyAppearance(a: Appearance, root: HTMLElement = document.documentElement) {
  root.dataset.style = a.style
  root.dataset.accent = a.accent
  root.dataset.scheme = a.scheme
  root.dataset.reducedTransparency = String(a.reducedTransparency)
  root.dataset.reducedMotion = String(a.reducedMotion)
}

/** Workspace pages a sign-in may continue to (exact paths; see internal/webui). */
export const WORKSPACE_PATHS = new Set([
  '/dashboard', '/bookmarks', '/favorites', '/shared', '/tags', '/shortcuts', '/duplicates', '/link-checks', '/trash',
  '/connections', '/alerts', '/account', '/auth/security',
  '/admin', '/admin/users', '/admin/security', '/admin/activity', '/admin/notifications', '/admin/backups', '/admin/updates', '/admin/settings',
])

export const isAdminPath = (p: string) => p === '/admin' || p.startsWith('/admin/')

/** A deep link worth returning to after sign-in, or '' when the value is not one. */
export function safeNext(raw: string | null | undefined): string {
  if (!raw || !raw.startsWith('/') || raw.startsWith('//')) return ''
  try {
    const u = new URL(raw, 'https://bookmarks.invalid')
    if (u.origin !== 'https://bookmarks.invalid' || !WORKSPACE_PATHS.has(u.pathname)) return ''
    return u.pathname + u.search
  } catch {
    return ''
  }
}

/**
 * Where a signed-in person lands: a valid deep link first (an administration link
 * only for administrators), then an administrator's last workspace (Administration
 * the first time), and My Bookmarks for everyone else.
 */
export function landingPath(isAdmin: boolean, lastWorkspace: string | undefined, next = ''): string {
  if (next && (isAdmin || !isAdminPath(new URL(next, 'https://x.invalid').pathname))) return next
  if (!isAdmin) return '/dashboard'
  return lastWorkspace === 'bookmarks' ? '/dashboard' : '/admin'
}
