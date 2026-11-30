import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'
import { App } from '../App'
import { go, mockServer, sessionState } from './server'

const alert = (id: number, over: Record<string, unknown> = {}) => ({
  id, type: 'new_login_country', severity: 'warning', title: 'Sign-in from a new country',
  message: 'Your account signed in from 203.0.113.9 (DE) for the first time.', params: { ip: '203.0.113.9', country: 'DE' },
  occurrences: 1, createdAt: '2026-11-30T08:00:00Z', lastSeenAt: '2026-11-30T08:00:00Z', read: false, ...over,
})

const prefs = [
  { type: 'new_login_country', audience: 'user', severity: 'warning', available: true, custom: false, inApp: true, email: true, telegram: true },
  { type: 'new_login_ip', audience: 'user', severity: 'info', available: false, custom: false, inApp: true, email: false, telegram: false },
  { type: 'account_security', audience: 'user', severity: 'info', available: true, custom: false, inApp: true, email: false, telegram: false },
]

const adminSession = () => ({ ...sessionState(), user: { id: 1, username: 'alice', isAdmin: true } })

describe('alerts', () => {
  beforeEach(() => go('/alerts'))

  it('lists alerts, marks one read, deletes one and pages older alerts', async () => {
    const srv = mockServer({
      'GET /api/v1/auth/session': { status: 200, body: sessionState() },
      'GET /api/v1/me/alerts': (call) => {
        if (call.query.get('limit') === '1') return { status: 200, body: { items: [], nextBefore: null, unreadCount: 2 } }
        if (call.query.get('before') === '5') return { status: 200, body: { items: [alert(3, { read: true, title: 'Older alert' })], nextBefore: null, unreadCount: 1 } }
        return { status: 200, body: { items: [alert(6), alert(5, { title: 'Sharing changed', type: 'sharing', severity: 'info', occurrences: 3 })], nextBefore: 5, unreadCount: 2 } }
      },
      'GET /api/v1/me/alerts/preferences': { status: 200, body: { preferences: prefs } },
      'POST /api/v1/me/alerts/read': { status: 200, body: { updated: 1, unreadCount: 1 } },
      'DELETE /api/v1/me/alerts/5': { status: 204 },
    })
    render(<App />)
    const user = userEvent.setup()
    expect(await screen.findByText('Sharing changed')).toBeInTheDocument()
    expect(screen.getByText('2 unread alerts.')).toBeInTheDocument()
    expect(screen.getByText(/happened 3 times/)).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Mark "Sign-in from a new country" as read' }))
    expect(srv.find('POST', '/api/v1/me/alerts/read')[0].body).toEqual({ ids: [6] })
    expect(await screen.findByText('1 unread alert.')).toBeInTheDocument()
    // The bell follows the page's unread count.
    expect(screen.getByRole('button', { name: 'Alerts, 1 unread' })).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Delete "Sharing changed"' }))
    await waitFor(() => expect(screen.queryByText('Sharing changed')).not.toBeInTheDocument())
    expect(screen.getByText('No unread alerts.')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Load older alerts' }))
    expect(await screen.findByText('Older alert')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Load older alerts' })).not.toBeInTheDocument()
  })

  it('filters unread alerts and by type', async () => {
    const srv = mockServer({
      'GET /api/v1/auth/session': { status: 200, body: sessionState() },
      'GET /api/v1/me/alerts': { status: 200, body: { items: [], nextBefore: null, unreadCount: 0 } },
      'GET /api/v1/me/alerts/preferences': { status: 200, body: { preferences: prefs } },
    })
    render(<App />)
    const user = userEvent.setup()
    expect(await screen.findByText('You have no alerts.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Unread' }))
    await user.selectOptions(await screen.findByRole('combobox', { name: 'Alert type' }), 'account_security')
    await waitFor(() => expect(srv.find('GET', '/api/v1/me/alerts').some((c) => c.query.get('unread') === 'true' && c.query.get('type') === 'account_security')).toBe(true))
    expect(await screen.findByText('No alerts match this filter.')).toBeInTheDocument()
  })

  it('saves only changed alert channels and shows administrator-disabled types', async () => {
    go('/alerts#settings')
    const srv = mockServer({
      'GET /api/v1/auth/session': { status: 200, body: sessionState() },
      'GET /api/v1/me/alerts': { status: 200, body: { items: [], nextBefore: null, unreadCount: 0 } },
      'GET /api/v1/me/alerts/preferences': { status: 200, body: { preferences: prefs } },
      'GET /api/v1/me/notifications': { status: 200, body: { channels: [{ kind: 'email', destination: 'alice@example.test', verifiedAt: '2026-11-23T12:00:00Z' }], securityAlerts: false, sharingAlerts: false } },
      'PUT /api/v1/me/alerts/preferences': { status: 200, body: { preferences: prefs.map((p) => p.type === 'account_security' ? { ...p, email: true, custom: true } : p) } },
    })
    render(<App />)
    const user = userEvent.setup()
    expect(await screen.findByRole('heading', { name: 'Alert settings' })).toBeInTheDocument()
    expect(await screen.findByText('alice@example.test')).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'Sign-in from a new address: In-app' })).toBeDisabled()
    expect(screen.getByText('Turned off by your administrator.')).toBeInTheDocument()
    const save = screen.getByRole('button', { name: 'Save alert settings' })
    expect(save).toBeDisabled()
    await user.click(screen.getByRole('checkbox', { name: 'Account security changes: Email' }))
    await user.click(save)
    await waitFor(() => expect(srv.find('PUT', '/api/v1/me/alerts/preferences')).toHaveLength(1))
    expect(srv.find('PUT', '/api/v1/me/alerts/preferences')[0].body).toEqual({ preferences: [{ type: 'account_security', inApp: true, email: true, telegram: false }] })
    expect(await screen.findByText('Alert settings saved.')).toBeInTheDocument()
    expect(screen.getByText('Customized')).toBeInTheDocument()
  })

  it('opens the bell with recent alerts and marks all read', async () => {
    go('/tags')
    const srv = mockServer({
      'GET /api/v1/auth/session': { status: 200, body: sessionState() },
      'GET /api/v1/me/alerts': (call) => call.query.get('limit') === '5'
        ? { status: 200, body: { items: [alert(9)], nextBefore: null, unreadCount: 1 } }
        : { status: 200, body: { items: [], nextBefore: null, unreadCount: 1 } },
      'POST /api/v1/me/alerts/read': { status: 200, body: { updated: 1, unreadCount: 0 } },
    })
    render(<App />)
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Alerts, 1 unread' }))
    const panel = await screen.findByRole('region', { name: 'Recent alerts' })
    expect(await within(panel).findByText('Sign-in from a new country')).toBeInTheDocument()
    await user.click(within(panel).getByRole('button', { name: 'Mark all read' }))
    expect(srv.find('POST', '/api/v1/me/alerts/read')[0].body).toEqual({ all: true })
    expect(await screen.findByRole('button', { name: 'Alerts, none unread' })).toBeInTheDocument()
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('region', { name: 'Recent alerts' })).not.toBeInTheDocument()
  })

  it('hides the bell when the server has no alert service', async () => {
    go('/tags')
    mockServer({
      'GET /api/v1/auth/session': { status: 200, body: sessionState() },
      'GET /api/v1/me/alerts': { status: 503, body: { error: { code: 'not_configured', message: 'alerts are not configured' } } },
    })
    render(<App />)
    expect(await screen.findByRole('heading', { name: 'Tags' })).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('button', { name: /^Alerts,/ })).not.toBeInTheDocument())
  })

  it('resolves account numbers to names for administrators', async () => {
    mockServer({
      'GET /api/v1/auth/session': { status: 200, body: adminSession() },
      'GET /api/v1/me/alerts': { status: 200, body: { items: [alert(4, { type: 'temporary_access_login', severity: 'info', title: 'Temporary password used', message: 'Account #12 signed in with a temporary password and must now choose a new one.', params: { account: 12 } })], nextBefore: null, unreadCount: 1 } },
      'GET /api/v1/me/alerts/preferences': { status: 200, body: { preferences: prefs } },
      'GET /api/v1/admin/users': { status: 200, body: { users: [{ id: 12, username: 'bob' }], hasMore: false } },
    })
    render(<App />)
    expect(await screen.findByText(/Account: bob \(#12\)/)).toBeInTheDocument()
  })
})

describe('admin alert settings', () => {
  beforeEach(() => go('/admin/notifications#alerts'))

  const adminAlerts = {
    settings: {
      inboxRetentionDays: 90, cooldownMinutes: 30, maxAttempts: 5,
      types: [
        { type: 'failed_login_block', audience: 'admins', severity: 'warning', opsAvailable: true, enabled: true, inApp: true, email: false, telegram: false, ops: true },
        { type: 'backup_failure', audience: 'admins', severity: 'critical', opsAvailable: false, enabled: true, inApp: true, email: false, telegram: false, ops: false },
      ],
    },
    delivery: { pending: 1, sent: 4, failed: 2, skipped: 0, droppedSinceStart: 0, byChannel: { ops_email: { sent: 4, failed: 2 }, telegram: { pending: 1 } } },
  }

  it('saves changed types and limits and shows delivery counts', async () => {
    const srv = mockServer({
      'GET /api/v1/auth/session': { status: 200, body: adminSession() },
      'GET /api/v1/admin/users': { status: 200, body: { users: [], hasMore: false } },
      'GET /api/v1/admin/health': { status: 200, body: { cpuPercent: null, memory: null, disk: null, uptimeSeconds: null, unavailable: [], dbReady: true, syncErrors: 0 } },
      'GET /api/v1/admin/activity': { status: 200, body: { items: [] } },
      'GET /api/v1/admin/settings': { status: 200, body: { settings: {} } },
      'GET /api/v1/admin/alerts': { status: 200, body: adminAlerts },
      'PUT /api/v1/admin/alerts': (call) => ({ status: 200, body: { ...adminAlerts, settings: { ...adminAlerts.settings, ...(call.body as object), types: adminAlerts.settings.types } } }),
    })
    render(<App />)
    const user = userEvent.setup()
    const section = (await screen.findByRole('heading', { name: 'Alerts', level: 2 })).closest('section')!
    const s = within(section)
    expect(await s.findByText('Operational email')).toBeInTheDocument()
    expect(s.queryByRole('checkbox', { name: 'Backup failed: operational recipients' })).not.toBeInTheDocument()
    await user.click(s.getByRole('checkbox', { name: 'Address blocked after failed sign-ins: personal Telegram by default' }))
    const cooldown = s.getByLabelText(/^Repeat cooldown/)
    await user.clear(cooldown)
    await user.type(cooldown, '45')
    await user.click(s.getByRole('button', { name: 'Save alert settings' }))
    await waitFor(() => expect(srv.find('PUT', '/api/v1/admin/alerts')).toHaveLength(1))
    expect(srv.find('PUT', '/api/v1/admin/alerts')[0].body).toEqual({
      inboxRetentionDays: 90, cooldownMinutes: 45, maxAttempts: 5,
      types: [{ type: 'failed_login_block', enabled: true, inApp: true, email: false, telegram: true, ops: true }],
    })
    expect(await s.findByText('Alert settings saved.')).toBeInTheDocument()
  })

  it('blocks saving out-of-range limits', async () => {
    mockServer({
      'GET /api/v1/auth/session': { status: 200, body: adminSession() },
      'GET /api/v1/admin/users': { status: 200, body: { users: [], hasMore: false } },
      'GET /api/v1/admin/health': { status: 200, body: { cpuPercent: null, memory: null, disk: null, uptimeSeconds: null, unavailable: [], dbReady: true, syncErrors: 0 } },
      'GET /api/v1/admin/activity': { status: 200, body: { items: [] } },
      'GET /api/v1/admin/settings': { status: 200, body: { settings: {} } },
      'GET /api/v1/admin/alerts': { status: 200, body: adminAlerts },
    })
    render(<App />)
    const user = userEvent.setup()
    const attempts = await screen.findByLabelText(/^Delivery attempts/)
    await user.clear(attempts)
    await user.type(attempts, '20')
    expect(screen.getByText(/Check the limits/)).toBeInTheDocument()
    const section = attempts.closest('section')!
    expect(within(section).getByRole('button', { name: 'Save alert settings' })).toBeDisabled()
  })
})
