import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'
import { App } from '../App'
import { err, go, mockServer, sessionState, type Call, type Route } from './server'

const account = (over: Record<string, unknown> = {}) => ({ id: 2, username: 'sam', fullName: 'Sam Lee', email: null, role: 'user', active: true, isAdmin: false, state: 'active', passwordChangeRequired: false, temporaryPasswordExpiresAt: null, createdAt: '2026-11-01T12:00:00Z', lastSignInAt: null, lastContactAt: null, bookmarkCount: 12, folderCount: 4, storageBytes: 2048, connectionCount: 1, themeDefault: null, ...over })
const future = new Date(Date.now() + 86_400_000).toISOString()
const pat = account({ id: 3, username: 'pat', fullName: 'Pat Doe', active: false, state: 'pending', connectionCount: 0, bookmarkCount: 0, storageBytes: 0, invitation: { email: 'pat@example.com', state: 'open', delivery: 'failed', createdAt: '2026-11-29T12:00:00Z', expiresAt: future, deliveryAt: '2026-11-29T12:00:00Z' } })

function routes(users: unknown[] = [account(), pat]): Record<string, Route> {
  const session = sessionState()
  session.user.isAdmin = true
  return {
    'GET /api/v1/auth/session': { status: 200, body: session },
    'GET /api/v1/me/settings': { status: 200, body: { settings: {} } },
    'GET /api/v1/admin/users': { status: 200, body: { users, page: 0, limit: 25, hasMore: false } },
    'GET /api/v1/admin/health': { status: 200, body: { cpuPercent: null, memory: null, disk: null, uptimeSeconds: null, unavailable: [], dbReady: true, syncErrors: 0 } },
    'GET /api/v1/admin/activity': { status: 200, body: { items: [] } },
    'GET /api/v1/admin/settings': { status: 200, body: { settings: {} } },
    'GET /api/v1/admin/network-access': { status: 200, body: { mode: 'allow', countries: [], geoDatabaseAvailable: false, geoDatabaseBuildTime: null, trustedProxyCount: 0 } },
    'GET /api/v1/admin/updates': { status: 200, body: { releases: [], updateAvailable: false } },
    'GET /api/v1/admin/backups': { status: 200, body: { schedule: { weeklyEnabled: false, monthlyEnabled: false, timezone: 'UTC', weeklyDay: 0, weeklyHour: 3, weeklyMinute: 0, monthlyDay: 1, monthlyHour: 4, monthlyMinute: 0, weeklyRetention: 8, monthlyRetention: 12 }, destinations: [], runs: [], running: false } },
    'GET /api/v1/admin/notifications': { status: 200, body: { smtp: { host: '', port: 587, tlsMode: 'starttls', from: '', recipient: '', configured: false, authenticationConfigured: false }, telegram: { configured: false, chatConfigured: false }, adminAlerts: { backupSuccess: false, backupFailure: false, security: false }, deliveryFailures: 0, userDeliveryFailures: 0 } },
    'GET /api/v1/admin/site-icons': { status: 200, body: { enabled: false, origins: 0, cached: 0, missing: 0, blocked: 0, pending: 0, due: 0, cacheBytes: 0, fetchAttempts: 0, lastScanAt: null, lastFullScanAt: null, lastRefreshAt: null } },
  }
}

const usersSection = async () => (await screen.findByRole('heading', { name: 'Accounts' })).closest('section') as HTMLElement
const lastQuery = (calls: Call[]) => calls[calls.length - 1].query

async function manage(name: string) {
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: `Manage ${name}` }))
  return { user, dialog: screen.getByRole('dialog', { name: `Manage ${name}` }) }
}

describe('admin users', () => {
  beforeEach(() => go('/admin/users'))

  it('lists accounts with state, invitation and usage, and sends search and filters to the server', async () => {
    const api = mockServer(routes([account({ passwordChangeRequired: true, temporaryPasswordExpiresAt: future, lastSignInAt: '2026-11-28T09:00:00Z' }), pat]))
    const user = userEvent.setup()
    render(<App />)
    const section = await usersSection()
    await within(section).findByText('sam')
    expect(within(section).getByText('Sam Lee')).toBeInTheDocument()
    expect(within(section).getByText('Must change password')).toBeInTheDocument()
    expect(within(section).getByText('Pending', { selector: '.badge' })).toBeInTheDocument()
    expect(within(section).getByText('Delivery failed')).toBeInTheDocument()
    expect(within(section).getByText('To pat@example.com')).toBeInTheDocument()
    // Desktop shows the column header; the cell carries its own label for phone cards.
    expect(within(section).getByRole('columnheader', { name: 'Last sign-in' })).toBeInTheDocument()
    expect(within(section).getAllByText((_, el) => el?.tagName === 'SPAN' && el.textContent === 'Last sign-in: Never').length).toBeGreaterThan(0)
    expect(within(section).getByRole('rowheader', { name: /Sam Lee/ })).toHaveTextContent('sam')
    expect(within(section).getByText('12 bookmarks')).toBeInTheDocument()
    expect(within(section).getByText(/1 connection$/)).toBeInTheDocument()
    expect(lastQuery(api.find('GET', '/api/v1/admin/users')).get('limit')).toBe('25')

    await user.type(within(section).getByLabelText('Search accounts'), 'sam')
    await user.click(within(section).getByRole('button', { name: 'Search' }))
    await waitFor(() => expect(lastQuery(api.find('GET', '/api/v1/admin/users')).get('q')).toBe('sam'))
    await user.selectOptions(within(section).getByLabelText('Role'), 'admin')
    await waitFor(() => expect(lastQuery(api.find('GET', '/api/v1/admin/users')).get('role')).toBe('admin'))
    await user.selectOptions(within(section).getByLabelText('State'), 'pending')
    await waitFor(() => expect(lastQuery(api.find('GET', '/api/v1/admin/users')).get('state')).toBe('pending'))
    const q = lastQuery(api.find('GET', '/api/v1/admin/users'))
    expect([q.get('page'), q.get('q'), q.get('role'), q.get('state')]).toEqual(['0', 'sam', 'admin', 'pending'])
  })

  it('creates an invitation and shows the delivery result', async () => {
    const api = mockServer(routes())
    api.set('POST /api/v1/admin/users', { status: 201, body: account({ id: 9, username: 'robin', fullName: 'Robin Hart', state: 'pending', active: false, invitation: { email: 'robin@example.com', state: 'open', delivery: 'sent', createdAt: future, expiresAt: future, deliveryAt: future } }) })
    const user = userEvent.setup()
    render(<App />)
    await user.click(within(await usersSection()).getByRole('button', { name: 'Add user' }))
    const dialog = screen.getByRole('dialog', { name: 'Add user' })
    expect(within(dialog).getByLabelText('Email invitation')).toBeChecked()
    await user.type(within(dialog).getByLabelText('Login name'), 'robin')
    await user.type(within(dialog).getByLabelText('Full name'), 'Robin Hart')
    await user.type(within(dialog).getByLabelText('Email address'), 'robin@example.com')
    await user.click(within(dialog).getByLabelText('Administrator'))
    const before = api.find('GET', '/api/v1/admin/users').length
    await user.click(within(dialog).getByRole('button', { name: 'Send invitation' }))
    expect(await within(dialog).findByRole('status')).toHaveTextContent('Invitation sent to robin@example.com')
    expect(api.find('POST', '/api/v1/admin/users')[0].body).toEqual({ method: 'invitation', username: 'robin', fullName: 'Robin Hart', email: 'robin@example.com', isAdmin: true })
    await waitFor(() => expect(api.find('GET', '/api/v1/admin/users').length).toBeGreaterThan(before))
  })

  it('offers a temporary password when email is not configured and reveals it once', async () => {
    const api = mockServer(routes())
    api.set('POST /api/v1/admin/users', (call) => (call.body as { method: string }).method === 'invitation'
      ? err(409, 'email_not_configured', 'configure email delivery first, or create the account with a temporary password')
      : { status: 201, body: account({ id: 9, username: 'robin', passwordChangeRequired: true, temporaryPasswordExpiresAt: future, temporaryPassword: 'Tmp-pass-0123456789' }) })
    const user = userEvent.setup()
    render(<App />)
    await user.click(within(await usersSection()).getByRole('button', { name: 'Add user' }))
    const dialog = screen.getByRole('dialog', { name: 'Add user' })
    await user.type(within(dialog).getByLabelText('Login name'), 'robin')
    await user.type(within(dialog).getByLabelText('Email address'), 'robin@example.com')
    await user.click(within(dialog).getByRole('button', { name: 'Send invitation' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Email delivery is not configured')
    expect(api.find('POST', '/api/v1/admin/users')).toHaveLength(1)
    await user.click(within(dialog).getByRole('button', { name: 'Use a temporary password instead' }))
    expect(within(dialog).getByLabelText('Temporary password')).toBeChecked()
    expect(api.find('POST', '/api/v1/admin/users')).toHaveLength(1)
    await user.click(within(dialog).getByRole('button', { name: 'Create with temporary password' }))
    expect(await within(dialog).findByText('Tmp-pass-0123456789')).toBeInTheDocument()
    expect(api.find('POST', '/api/v1/admin/users')[1].body).toEqual({ method: 'temporary', username: 'robin', fullName: '', isAdmin: false })
    expect(within(dialog).getByRole('button', { name: 'Copy temporary password' })).toBeInTheDocument()
    expect(within(dialog).getByText(/will not be shown again/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'I have saved it' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.queryByText('Tmp-pass-0123456789')).not.toBeInTheDocument()
  })

  it('confirms before issuing a temporary password for an existing account', async () => {
    const api = mockServer(routes())
    api.set('POST /api/v1/admin/users/2/temporary-password', { status: 200, body: { temporaryPassword: 'Reset-pass-987654321', expiresAt: future } })
    render(<App />)
    const { user, dialog } = await manage('sam')
    await user.click(within(dialog).getByRole('button', { name: 'Issue temporary password' }))
    expect(within(dialog).getByText(/signs them out everywhere and revokes their personal API tokens/)).toBeInTheDocument()
    expect(api.find('POST', '/api/v1/admin/users/2/temporary-password')).toHaveLength(0)
    await user.click(within(dialog).getByRole('button', { name: 'Issue temporary password' }))
    expect(await within(dialog).findByText('Reset-pass-987654321')).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'I have saved it' }))
    expect(screen.queryByText('Reset-pass-987654321')).not.toBeInTheDocument()
  })

  it('warns before renaming an account with Floccus connections and explains the follow-up', async () => {
    const api = mockServer(routes())
    api.set('PATCH /api/v1/admin/users/2/profile', { status: 200, body: { ...account({ username: 'samuel' }), connectionsNeedUpdate: 1 } })
    render(<App />)
    const { user, dialog } = await manage('sam')
    await user.click(within(dialog).getByRole('button', { name: 'Edit profile' }))
    const login = within(dialog).getByLabelText('Login name')
    await user.clear(login)
    await user.type(login, 'samuel')
    await user.click(within(dialog).getByRole('button', { name: 'Save profile' }))
    expect(within(dialog).getByText(/must be edited to the new login name/)).toBeInTheDocument()
    expect(api.find('PATCH', '/api/v1/admin/users/2/profile')).toHaveLength(0)
    await user.click(within(dialog).getByRole('button', { name: 'Rename and update Floccus' }))
    await waitFor(() => expect(api.find('PATCH', '/api/v1/admin/users/2/profile')).toHaveLength(1))
    expect(api.find('PATCH', '/api/v1/admin/users/2/profile')[0].body).toEqual({ username: 'samuel', fullName: 'Sam Lee', acknowledgeConnectionImpact: true })
    expect(await within(dialog).findByText(/Update the username in 1 Floccus profile to/)).toHaveTextContent('samuel')
  })

  it('asks for confirmation when the server reports connections and explains name conflicts', async () => {
    const api = mockServer(routes([account({ connectionCount: 0 })]))
    api.set('PATCH /api/v1/admin/users/2/profile', (call) => {
      const body = call.body as { username: string; acknowledgeConnectionImpact?: boolean }
      if (body.username === 'taken') return err(409, 'conflict', 'resource conflicts with existing data')
      if (!body.acknowledgeConnectionImpact) return err(409, 'rename_affects_connections')
      return { status: 200, body: { ...account({ username: body.username }), connectionsNeedUpdate: 2 } }
    })
    render(<App />)
    const { user, dialog } = await manage('sam')
    await user.click(within(dialog).getByRole('button', { name: 'Edit profile' }))
    const login = within(dialog).getByLabelText('Login name')
    await user.clear(login)
    await user.type(login, 'taken')
    await user.click(within(dialog).getByRole('button', { name: 'Save profile' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('already used by another account')
    await user.clear(login)
    await user.type(login, 'sammy')
    await user.click(within(dialog).getByRole('button', { name: 'Save profile' }))
    await user.click(await within(dialog).findByRole('button', { name: 'Rename and update Floccus' }))
    expect(await within(dialog).findByText(/Update the username in 2 Floccus profiles to/)).toBeInTheDocument()
    expect(api.find('PATCH', '/api/v1/admin/users/2/profile').map((c) => (c.body as { acknowledgeConnectionImpact?: boolean }).acknowledgeConnectionImpact)).toEqual([undefined, undefined, true])
  })

  it('resends an invitation to a corrected address and cancels it', async () => {
    const api = mockServer(routes())
    api.set('POST /api/v1/admin/users/3/invitation', { status: 200, body: { invitation: { email: 'pat@example.org', state: 'open', delivery: 'sent', createdAt: future, expiresAt: future, deliveryAt: future } } })
    api.set('DELETE /api/v1/admin/users/3/invitation', { status: 204 })
    render(<App />)
    const { user, dialog } = await manage('pat')
    expect(within(dialog).queryByRole('button', { name: 'Suspend' })).not.toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Resend invitation' }))
    const address = within(dialog).getByLabelText('Invitation email')
    expect(address).toHaveValue('pat@example.com')
    await user.clear(address)
    await user.type(address, 'pat@example.org')
    await user.click(within(dialog).getByRole('button', { name: 'Send new invitation' }))
    expect(await within(dialog).findByRole('status')).toHaveTextContent('Invitation sent to pat@example.org')
    expect(api.find('POST', '/api/v1/admin/users/3/invitation')[0].body).toEqual({ email: 'pat@example.org' })
    await user.click(within(dialog).getByRole('button', { name: 'Cancel invitation' }))
    expect(within(dialog).getByText(/The account stays pending/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Cancel invitation' }))
    await waitFor(() => expect(api.find('DELETE', '/api/v1/admin/users/3/invitation')).toHaveLength(1))
    expect(await within(dialog).findByRole('status')).toHaveTextContent('pat stays pending')
  })

  it('confirms before suspending and shows the server reason when a change is refused', async () => {
    const api = mockServer(routes([account(), account({ id: 1, username: 'alice', fullName: 'Alice', isAdmin: true, role: 'admin', connectionCount: 0 })]))
    api.set('PATCH /api/v1/admin/users/2', { status: 200, body: account({ active: false, state: 'suspended' }) })
    api.set('PATCH /api/v1/admin/users/1', err(409, 'last_admin', 'at least one active administrator must remain'))
    render(<App />)
    const { user, dialog } = await manage('sam')
    await user.click(within(dialog).getByRole('button', { name: 'Suspend' }))
    expect(api.find('PATCH', '/api/v1/admin/users/2')).toHaveLength(0)
    await user.click(within(dialog).getByRole('button', { name: 'Suspend sam' }))
    await waitFor(() => expect(api.find('PATCH', '/api/v1/admin/users/2')).toHaveLength(1))
    expect(api.find('PATCH', '/api/v1/admin/users/2')[0].body).toEqual({ active: false })
    expect(await within(dialog).findByRole('status')).toHaveTextContent('sam suspended.')
    await user.click(within(dialog).getByRole('button', { name: 'Close' }))

    const self = await manage('alice')
    await self.user.click(within(self.dialog).getByRole('button', { name: 'Remove admin' }))
    expect(within(self.dialog).getByText(/This is your own account/)).toBeInTheDocument()
    await self.user.click(within(self.dialog).getByRole('button', { name: 'Remove admin' }))
    expect(await within(self.dialog).findByRole('alert')).toHaveTextContent('at least one active administrator must remain')
  })
})
