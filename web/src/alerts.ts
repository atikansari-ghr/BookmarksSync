// Shared types and labels for the in-app alert inbox, user alert preferences and the
// administrator alert settings (API: /api/v1/me/alerts and /api/v1/admin/alerts).

export type Severity = 'info' | 'warning' | 'critical'
export type Audience = 'user' | 'admins'

export type AlertItem = {
  id: number
  type: string
  severity: Severity
  title: string
  message: string
  params: { ip?: string; country?: string; count?: number; action?: string; trigger?: string; account?: number }
  occurrences: number
  createdAt: string
  lastSeenAt: string
  read: boolean
}

export type AlertPage = { items: AlertItem[]; nextBefore: number | null; unreadCount: number }

export type AlertPreference = {
  type: string
  audience: Audience
  severity: Severity
  available: boolean
  custom: boolean
  inApp: boolean
  email: boolean
  telegram: boolean
}

export type TypeDefaults = { enabled: boolean; inApp: boolean; email: boolean; telegram: boolean; ops: boolean }
export type AdminTypeSettings = TypeDefaults & { type: string; audience: Audience; severity: Severity; opsAvailable: boolean }
export type AdminAlertSettings = { inboxRetentionDays: number; cooldownMinutes: number; maxAttempts: number; types: AdminTypeSettings[] }
export type DeliveryStats = {
  pending: number
  sent: number
  failed: number
  skipped: number
  droppedSinceStart: number
  byChannel?: Record<string, Record<string, number>> | null
}
export type AdminAlerts = { settings: AdminAlertSettings; delivery: DeliveryStats }

/** Fixed display names for each alert type. Unknown types fall back to their code. */
const typeLabels: Record<string, { label: string; hint: string }> = {
  new_login_country: { label: 'Sign-in from a new country', hint: 'Your account signed in from a country it has not used before.' },
  new_login_ip: { label: 'Sign-in from a new address', hint: 'Your account signed in from a new network address. Mobile networks change often, so this starts off.' },
  account_security: { label: 'Account security changes', hint: 'A password, passkey, authenticator or recovery setting changed.' },
  sharing: { label: 'Sharing changes', hint: 'A sharing setting for your account changed.' },
  failed_login_block: { label: 'Address blocked after failed sign-ins', hint: 'A client address was blocked after too many failed sign-ins.' },
  ip_block_changed: { label: 'Address block changed', hint: 'Another administrator blocked or unblocked an address.' },
  security_settings_changed: { label: 'Security settings changed', hint: 'Another administrator changed sign-in protection or audit settings.' },
  temporary_access_login: { label: 'Temporary password used', hint: 'An account signed in with an administrator-issued temporary password.' },
  admin_account_change: { label: 'Account administration', hint: 'Another administrator changed an account or its sign-in settings.' },
  backup_failure: { label: 'Backup failed', hint: 'A scheduled or manual backup run failed.' },
  backup_success: { label: 'Backup completed', hint: 'A scheduled or manual backup run completed.' },
  access_policy_changed: { label: 'Access policy changed', hint: 'Another administrator confirmed a geographic or network access policy change, or an unconfirmed change was rolled back automatically.' },
  access_rule_expired: { label: 'Temporary access rule ended', hint: 'A temporary country allowance or an expiring trusted or blocked network rule reached its end time.' },
  geoip_update_failed: { label: 'GeoIP database update failed', hint: 'A scheduled or manual MaxMind database update or upload failed. The previous database stays in use.' },
  analytics_failure: { label: 'Traffic analytics could not be saved', hint: 'Traffic counts could not be written to the database, so recent analytics may be missing.' },
}

export function typeLabel(type: string) {
  return typeLabels[type]?.label ?? type.replace(/_/g, ' ')
}

export function typeHint(type: string) {
  return typeLabels[type]?.hint ?? ''
}

export function severityLabel(s: Severity) {
  return s === 'critical' ? 'Critical' : s === 'warning' ? 'Warning' : 'Info'
}

/** Short relative time ("5 min ago"), with the full local time for titles. */
export function relativeTime(iso: string, now = Date.now()) {
  const t = new Date(iso).getTime()
  if (Number.isNaN(t)) return ''
  const s = Math.max(0, Math.round((now - t) / 1000))
  if (s < 60) return 'just now'
  const m = Math.round(s / 60)
  if (m < 60) return `${m} min ago`
  const h = Math.round(m / 60)
  if (h < 24) return `${h} h ago`
  const d = Math.round(h / 24)
  if (d < 7) return `${d} d ago`
  return new Date(t).toLocaleDateString()
}

/** The page and the bell share the unread count through this window event. */
export const ALERTS_CHANGED = 'bookmarksync:alerts-changed'

export function announceUnread(unreadCount: number) {
  window.dispatchEvent(new CustomEvent<number>(ALERTS_CHANGED, { detail: unreadCount }))
}
