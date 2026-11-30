import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { App } from '../App'
import { err, go, mockServer, sessionState, type Route } from './server'

function adminSession() {
  const s = sessionState()
  s.user.isAdmin = true
  return s
}

const settings = { failureThreshold: 20, failureWindowMinutes: 60, blockMinutes: 60, auditRetentionDays: 365, trafficEnabled: true, trafficRetentionDays: 90 }
const autoBlock = { id: 4, address: '198.51.100.9', reason: 'failed_logins', failures: 20, createdAt: '2026-11-30T08:00:00Z', expiresAt: '2026-11-30T09:00:00Z', liftedAt: null, active: true }
const manualBlock = { id: 5, address: '2001:db8:1:2::/64', reason: 'manual', failures: 0, note: 'scanner', createdBy: 1, createdAt: '2026-11-30T07:00:00Z', expiresAt: null, liftedAt: null, active: true }
const ended = { id: 2, address: '192.0.2.1', reason: 'failed_logins', failures: 20, createdAt: '2026-11-28T07:00:00Z', expiresAt: '2026-11-28T08:00:00Z', liftedAt: '2026-11-28T07:30:00Z', liftedBy: 1, active: false }

function routes(): Record<string, Route> {
  return {
    'GET /api/v1/auth/session': { status: 200, body: adminSession() },
    'GET /api/v1/me/settings': { status: 200, body: { settings: {} } },
    'GET /api/v1/admin/users': { status: 200, body: { users: [{ id: 1, username: 'alice', active: true, isAdmin: true, bookmarkCount: 0, folderCount: 0, storageBytes: 0, connectionCount: 0, fullName: '', email: null, role: 'admin', state: 'active', passwordChangeRequired: false, temporaryPasswordExpiresAt: null, createdAt: '2026-11-01T12:00:00Z', lastSignInAt: null, lastContactAt: null, themeDefault: null }, { id: 2, username: 'sam', active: true, isAdmin: false, bookmarkCount: 0, folderCount: 0, storageBytes: 0, connectionCount: 0, fullName: '', email: null, role: 'user', state: 'active', passwordChangeRequired: false, temporaryPasswordExpiresAt: null, createdAt: '2026-11-01T12:00:00Z', lastSignInAt: null, lastContactAt: null, themeDefault: null }], hasMore: false } },
    'GET /api/v1/admin/health': { status: 200, body: { cpuPercent: 1, memory: null, disk: null, uptimeSeconds: 10, unavailable: [], dbReady: true, syncErrors: 0 } },
    'GET /api/v1/admin/activity': { status: 200, body: { items: [] } },
    'GET /api/v1/admin/settings': { status: 200, body: { settings: {} } },
    'GET /api/v1/admin/security/settings': { status: 200, body: { settings, auditKeptForever: false } },
    'GET /api/v1/admin/security/blocks': (c) => ({ status: 200, body: { items: c.query.get('history') === 'true' ? [autoBlock, manualBlock, ended] : [autoBlock, manualBlock], yourAddress: '203.0.113.50' } }),
    'GET /api/v1/admin/security/audit': (c) => {
      if (c.query.get('before') === '9') return { status: 200, body: { items: [{ id: 3, createdAt: '2026-11-29T10:00:00Z', event: 'security_settings_updated', outcome: 'success', actorId: 1, targetType: 'system' }], nextBefore: null, retentionDays: 365 } }
      if (c.query.get('outcome') === 'failure') return { status: 200, body: { items: [], nextBefore: null, retentionDays: 365 } }
      return { status: 200, body: { items: [
        { id: 10, createdAt: '2026-11-30T08:00:00Z', event: 'login_failed', outcome: 'failure', method: 'app_credential', clientIp: '198.51.100.9', country: 'DE' },
        { id: 9, createdAt: '2026-11-30T07:59:00Z', event: 'login_succeeded', outcome: 'success', method: 'password', actorId: 2, targetType: 'user', targetId: 2, clientIp: '203.0.113.50' },
      ], nextBefore: 9, retentionDays: 365 } }
    },
    'GET /api/v1/admin/security/traffic': { status: 200, body: {
      summary: {
        from: '2026-11-29T09:00:00Z', to: '2026-11-30T09:00:00Z', total: 120,
        byCategory: [{ key: 'sync', requests: 90 }, { key: 'auth', requests: 30 }],
        byStatus: [{ key: '2xx', requests: 100 }, { key: '4xx', requests: 15 }, { key: '5xx', requests: 5 }],
        byDecision: [{ key: 'allowed', requests: 110 }, { key: 'denied_block', requests: 10 }],
        byCountry: [{ key: 'SA', requests: 100 }, { key: '--', requests: 20 }],
        syncErrors: 3,
        hourly: [{ hour: '2026-11-30T07:00:00Z', requests: 70, denied: 10, errors: 5 }, { hour: '2026-11-30T08:00:00Z', requests: 50, denied: 0, errors: 0 }],
        authOutcomes: { password: { success: 4, failure: 2 }, app_credential: { failure: 20 } },
      },
      recorder: { enabled: true, recordedRequests: 500, droppedRequests: 0, pendingKeys: 2, flushes: 12, flushErrors: 0, lastFlushMillis: 0.8, failureAuditDropped: 0, trackedAddresses: 1, activeBlocksCached: 2 },
    } },
  }
}

describe('admin sign-in protection, audit and traffic', () => {
  beforeEach(() => go('/admin'))

  it('lists active blocks with their reason and unblocks one', async () => {
    go('/admin/security#protection')
    const api = mockServer(routes())
    let lifted = false
    api.set('DELETE /api/v1/admin/security/blocks/4', () => { lifted = true; return { status: 200, body: { ...autoBlock, active: false, liftedAt: '2026-11-30T08:30:00Z' } } })
    api.set('GET /api/v1/admin/security/blocks', () => ({ status: 200, body: { items: lifted ? [manualBlock] : [autoBlock, manualBlock], yourAddress: '203.0.113.50' } }))
    render(<App />)
    const section = (await screen.findByRole('heading', { name: 'Sign-in protection' })).closest('section')!
    const list = await within(section).findByRole('list', { name: 'Blocked addresses' })
    expect(within(list).getByText('198.51.100.9')).toBeInTheDocument()
    expect(within(list).getByText('20 failed sign-ins')).toBeInTheDocument()
    expect(await within(list).findByText('Blocked by alice: scanner')).toBeInTheDocument()
    expect(within(section).getByText('2 blocked')).toBeInTheDocument()
    expect(within(section).getByText(/Now: 20 failures within 1 hour blocks the address for 1 hour/)).toBeInTheDocument()

    await userEvent.setup().click(within(list).getByRole('button', { name: 'Unblock 198.51.100.9' }))
    expect(await within(section).findByText('198.51.100.9 unblocked.')).toBeInTheDocument()
    expect(api.find('DELETE', '/api/v1/admin/security/blocks/4')).toHaveLength(1)
    await waitFor(() => expect(within(section).queryByRole('button', { name: 'Unblock 198.51.100.9' })).not.toBeInTheDocument())
    expect(within(section).getByText('1 blocked')).toBeInTheDocument()
  })

  it('shows ended blocks on request', async () => {
    go('/admin/security#protection')
    const api = mockServer(routes())
    render(<App />)
    const user = userEvent.setup()
    const toggle = await screen.findByRole('checkbox', { name: 'Show ended blocks' })
    await user.click(toggle)
    expect(await screen.findByText('192.0.2.1')).toBeInTheDocument()
    expect(api.find('GET', '/api/v1/admin/security/blocks').some((c) => c.query.get('history') === 'true')).toBe(true)
    expect(screen.queryByRole('button', { name: 'Unblock 192.0.2.1' })).not.toBeInTheDocument()
  })

  it('blocks an address manually and explains server-side refusals', async () => {
    go('/admin/security#protection')
    const api = mockServer(routes())
    api.set('POST /api/v1/admin/security/blocks', (c) => {
      const body = c.body as { address: string; minutes: number; note: string }
      if (body.address === '10.0.0.0/8') return err(400, 'validation_failed', 'validation failed: only a single IPv4 address or an IPv6 /64 can be blocked')
      return { status: 201, body: { id: 6, address: body.address, reason: 'manual', failures: 0, note: body.note, createdAt: '2026-11-30T09:00:00Z', expiresAt: null, liftedAt: null, active: true } }
    })
    render(<App />)
    const user = userEvent.setup()
    const form = await screen.findByRole('form', { name: 'Block an address' })
    expect(within(form).getByText('203.0.113.50')).toBeInTheDocument()
    await user.type(within(form).getByLabelText('IP address'), '10.0.0.0/8')
    await user.click(within(form).getByRole('button', { name: 'Block address' }))
    expect(await screen.findByText(/only a single IPv4 address or an IPv6 \/64/)).toBeInTheDocument()

    await user.clear(within(form).getByLabelText('IP address'))
    await user.type(within(form).getByLabelText('IP address'), '198.51.100.20')
    await user.selectOptions(within(form).getByLabelText('Duration'), 'Until unblocked')
    await user.type(within(form).getByLabelText('Note (optional)'), 'abuse report')
    await user.click(within(form).getByRole('button', { name: 'Block address' }))
    expect(await screen.findByText('198.51.100.20 blocked until you unblock it.')).toBeInTheDocument()
    expect(api.find('POST', '/api/v1/admin/security/blocks').at(-1)?.body).toEqual({ address: '198.51.100.20', minutes: 0, note: 'abuse report' })
  })

  it('saves the blocking rule without overwriting retention settings', async () => {
    go('/admin/security#protection')
    const api = mockServer(routes())
    api.set('PUT /api/v1/admin/security/settings', (c) => ({ status: 200, body: { settings: c.body, auditKeptForever: false } }))
    render(<App />)
    const user = userEvent.setup()
    const form = await screen.findByRole('form', { name: 'Blocking rule' })
    const threshold = within(form).getByLabelText('Failed sign-ins')
    await user.clear(threshold)
    await user.type(threshold, '10')
    await user.click(within(form).getByRole('button', { name: 'Save blocking rule' }))
    expect(await screen.findByText('Sign-in protection saved.')).toBeInTheDocument()
    expect(api.find('PUT', '/api/v1/admin/security/settings')[0].body).toEqual({ ...settings, failureThreshold: 10 })
  })

  it('shows the audit log with names, filters and paging', async () => {
    go('/admin/activity')
    const api = mockServer(routes())
    render(<App />)
    const user = userEvent.setup()
    const list = await screen.findByRole('list', { name: 'Security audit log' })
    expect(within(list).getByText('Sign-in failed')).toBeInTheDocument()
    expect(within(list).getByText(/Floccus app password/)).toBeInTheDocument()
    expect(within(list).getByText(/from 198\.51\.100\.9 \(DE\)/)).toBeInTheDocument()
    expect(await within(list).findByText(/^sam · from 203\.0\.113\.50$/)).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Show older entries' }))
    expect(await within(list).findByText('Security settings changed')).toBeInTheDocument()
    expect(within(list).getByText(/by alice/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Show older entries' })).not.toBeInTheDocument()

    await user.selectOptions(screen.getByLabelText('Filter by outcome'), 'failure')
    expect(await screen.findByText('No entries match these filters.')).toBeInTheDocument()
    expect(api.find('GET', '/api/v1/admin/security/audit').at(-1)?.query.get('outcome')).toBe('failure')
  })

  it('summarizes traffic without exposing paths', async () => {
    go('/admin/activity')
    const api = mockServer(routes())
    render(<App />)
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: 'Traffic' })
    expect(await screen.findByText('Floccus sync')).toBeInTheDocument()
    expect(screen.getByText('Refused: blocked address')).toBeInTheDocument()
    expect(screen.getByText('Unknown or local')).toBeInTheDocument()
    expect(screen.getByText('Server error (5xx)')).toBeInTheDocument()
    const traffic = screen.getByRole('heading', { name: 'Traffic' }).closest('.stack') as HTMLElement
    expect(within(traffic).getByText('Sync errors').nextSibling).toHaveTextContent('3')
    expect(within(traffic).getByText('Refused').nextSibling).toHaveTextContent('10')
    expect(screen.getByRole('listitem', { name: /70 requests, 10 refused, 5 server errors/ })).toBeInTheDocument()
    const auth = screen.getByRole('heading', { name: 'Sign-in results' }).parentElement!
    expect(within(auth).getByRole('row', { name: /Floccus app password 0 20/ })).toBeInTheDocument()

    await user.selectOptions(screen.getByLabelText('Traffic period'), 'Last 7 days')
    await waitFor(() => expect(api.find('GET', '/api/v1/admin/security/traffic').at(-1)?.query.get('hours')).toBe('168'))
  })

  it('exports the audit log after confirming the password', async () => {
    go('/admin/activity')
    const api = mockServer(routes())
    let confirmed = false
    api.set('GET /api/v1/admin/security/audit/export', () => confirmed
      ? { status: 200, body: 'id,time_utc,event', headers: { 'Content-Type': 'text/csv', 'Content-Disposition': 'attachment; filename="bookmarksync-audit-20261130-0900.csv"' } }
      : err(403, 'reauthentication_required', 'recent sign-in required'))
    api.set('POST /api/v1/auth/reauthenticate', () => { confirmed = true; return { status: 200, body: adminSession() } })
    const created = vi.fn(() => 'blob:export')
    const revoked = vi.fn()
    vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: created, revokeObjectURL: revoked }))
    const clicked: string[] = []
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) { clicked.push(this.download) })
    render(<App />)
    const user = userEvent.setup()
    const group = await screen.findByRole('group', { name: 'Export audit log' })
    await user.selectOptions(within(group).getByLabelText('Export audit log period'), 'Last 90 days')
    await user.click(within(group).getByRole('button', { name: 'Export audit log' }))
    const dialog = await screen.findByRole('dialog', { name: 'Confirm your password' })
    await user.type(within(dialog).getByLabelText('Password'), 'pw')
    await user.click(within(dialog).getByRole('button', { name: 'Confirm' }))
    expect(await within(group).findByText('The audit log export was downloaded.')).toBeInTheDocument()
    const exports = api.find('GET', '/api/v1/admin/security/audit/export')
    expect(exports).toHaveLength(2)
    expect(exports[1].query.get('days')).toBe('90')
    expect(clicked).toEqual(['bookmarksync-audit-20261130-0900.csv'])
    expect(created).toHaveBeenCalledOnce()
    expect(within(group).getByText(/contains visitors' IP addresses/)).toBeInTheDocument()
    click.mockRestore()
  })

  it('offers a traffic export for the chosen period', async () => {
    go('/admin/activity')
    const api = mockServer(routes())
    api.set('GET /api/v1/admin/security/traffic/export', err(503, 'audit_unavailable', 'the export could not be audited, so it was not started'))
    render(<App />)
    const user = userEvent.setup()
    const group = await screen.findByRole('group', { name: 'Export traffic totals' })
    await user.click(within(group).getByRole('button', { name: 'Export traffic totals' }))
    expect(await within(group).findByRole('alert')).toHaveTextContent('could not be audited')
    expect(api.find('GET', '/api/v1/admin/security/traffic/export')[0].query.get('hours')).toBe('168')
  })

  it('warns that zero audit retention keeps entries forever and saves retention', async () => {
    go('/admin/activity')
    const api = mockServer(routes())
    api.set('PUT /api/v1/admin/security/settings', (c) => ({ status: 200, body: { settings: c.body, auditKeptForever: true } }))
    render(<App />)
    const user = userEvent.setup()
    const form = await screen.findByRole('form', { name: 'Activity settings' })
    const days = within(form).getByLabelText('Audit log (days)')
    await user.clear(days)
    await user.type(days, '0')
    expect(within(form).getByRole('note')).toHaveTextContent('0 keeps audit entries forever')
    await user.click(within(form).getByRole('checkbox', { name: 'Count traffic' }))
    await user.click(within(form).getByRole('button', { name: 'Save activity settings' }))
    expect(await screen.findByText('Activity settings saved.')).toBeInTheDocument()
    expect(api.find('PUT', '/api/v1/admin/security/settings')[0].body).toEqual({ ...settings, auditRetentionDays: 0, trafficEnabled: false })
  })

  it('reports a server without security protection plainly', async () => {
    go('/admin/security#protection')
    const r = routes()
    r['GET /api/v1/admin/security/settings'] = err(503, 'not_configured', 'security protection is not configured')
    r['GET /api/v1/admin/security/blocks'] = err(503, 'not_configured', 'security protection is not configured')
    mockServer(r)
    render(<App />)
    const section = (await screen.findByRole('heading', { name: 'Sign-in protection' })).closest('section')!
    expect(await within(section).findByRole('alert')).toHaveTextContent('security protection is not configured')
    expect(within(section).queryByRole('form')).not.toBeInTheDocument()
  })
})
