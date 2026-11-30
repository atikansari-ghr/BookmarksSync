import type { Client } from '../api'

/** Server-side abuse-protection, audit and traffic settings (all six fields are required on save). */
export type SecuritySettings = {
  failureThreshold: number
  failureWindowMinutes: number
  blockMinutes: number
  auditRetentionDays: number
  trafficEnabled: boolean
  trafficRetentionDays: number
}

/**
 * Saves part of the security settings. The latest saved values are read first so the
 * sign-in protection and activity sections never overwrite each other's fields.
 */
export async function saveSecuritySettings(client: Client, changes: Partial<SecuritySettings>): Promise<SecuritySettings> {
  const current = await client.request<{ settings: SecuritySettings }>('GET', '/api/v1/admin/security/settings')
  const saved = await client.request<{ settings: SecuritySettings }>('PUT', '/api/v1/admin/security/settings', { ...current.settings, ...changes })
  return saved.settings
}

export function accountName(names: Record<number, string>, id?: number) {
  if (!id) return ''
  return names[id] ?? `account #${id}`
}

export function formatMinutes(minutes: number) {
  if (minutes % 1440 === 0) return `${minutes / 1440} ${minutes === 1440 ? 'day' : 'days'}`
  if (minutes % 60 === 0) return `${minutes / 60} ${minutes === 60 ? 'hour' : 'hours'}`
  return `${minutes} ${minutes === 1 ? 'minute' : 'minutes'}`
}
