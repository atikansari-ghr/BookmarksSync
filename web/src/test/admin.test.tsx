import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { App } from '../App'
import { err, go, mockServer, sessionState, type Route } from './server'

function adminSession() {
  const s = sessionState()
  s.user.isAdmin = true
  return s
}

const account = (over: Record<string, unknown> = {}) => ({ id: 2, username: 'sam', fullName: 'Sam Lee', email: null, role: 'user', active: true, isAdmin: false, state: 'active', passwordChangeRequired: false, temporaryPasswordExpiresAt: null, createdAt: '2026-11-01T12:00:00Z', lastSignInAt: null, lastContactAt: null, bookmarkCount: 12, folderCount: 4, storageBytes: 2048, connectionCount: 1, themeDefault: null, ...over })

function policyState() {
  return { version: 3, confirmed: { id: 3, state: 'confirmed', kind: 'migrated', createdAt: '2026-11-20T12:00:00Z' }, policy: { geoEnabled: true, mode: 'allow', countries: ['IN', 'SA'], unknownCountry: 'deny', allowances: [], rules: [], timeZone: 'Asia/Riyadh' }, pending: null, database: { available: false, buildTime: null, edition: '' }, hostSettings: { source: 'environment', trustedProxyCount: 1, managementNetworkCount: 0, youAreInManagement: false }, connection: { ip: '192.0.2.1', viaTrustedProxy: true, decision: { allowed: true, reason: 'country_allowed', country: 'SA' } }, confirmWindowSeconds: 120, serverTime: '2026-11-20T12:00:00Z' }
}

function geoState(over: Record<string, unknown> = {}) {
  return {
    mode: 'app', writable: true, canStoreKey: true, editions: ['GeoLite2-Country', 'GeoIP2-Country'],
    settings: { accountId: '', licenseKeySaved: false, edition: 'GeoLite2-Country', scheduleEnabled: true, weekday: 3, time: '03:00', timeZone: 'Asia/Riyadh' },
    database: { available: false, buildTime: null, edition: '' }, active: null, lastSuccess: null, lastSuccessLocal: '', runs: [],
    nextScheduled: null, nextScheduledLocal: '', errorMessages: { auth_failed: 'MaxMind rejected the account ID or license key' }, maxUploadBytes: 67108864, ...over,
  }
}

function adminRoutes(): Record<string, Route> {
  return {
    'GET /api/v1/auth/session': { status: 200, body: adminSession() },
    'GET /api/v1/me/settings': { status: 200, body: { settings: {} } },
    'GET /api/v1/admin/users': { status: 200, body: { users: [account()], page: 0, limit: 50, hasMore: false } },
    'GET /api/v1/admin/health': { status: 200, body: { cpuPercent: 12, memory: { totalBytes: 1000, usedBytes: 400, percent: 40 }, disk: null, uptimeSeconds: 1000, unavailable: ['disk'], dbReady: true, syncErrors: 2 } },
    'GET /api/v1/admin/updates': { status: 200, body: { installedCommit: 'dddddddddddddddddddddddddddddddddddddddd', updateAvailable: true, releases: [{ tag: 'build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', commit: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', publishedAt: '2026-11-23T12:00:00Z', url: 'https://github.com/atikansari-ghr/BookmarksSync/releases/tag/build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' }], latest: { tag: 'build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', commit: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', publishedAt: '2026-11-23T12:00:00Z', url: 'https://github.com/atikansari-ghr/BookmarksSync/releases/tag/build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' } } },
    'POST /api/v1/admin/updates/approve': { status: 202, body: { status: 'accepted', tag: 'build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', job: 'bookmarksync-update-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' } },
    'GET /api/v1/admin/settings': { status: 200, body: { settings: { 'branding.app-title': 'BookmarksSync' } } },
    'GET /api/v1/admin/network-policy': { status: 200, body: policyState() },
    'GET /api/v1/admin/geoip': { status: 200, body: geoState() },
    'PUT /api/v1/admin/geoip/settings': { status: 200, body: geoState({ settings: { accountId: '123456', licenseKeySaved: true, edition: 'GeoLite2-Country', scheduleEnabled: true, weekday: 3, time: '03:00', timeZone: 'Asia/Riyadh' }, nextScheduledLocal: 'Wed 2026-12-02 03:00' }) },
    'GET /api/v1/admin/network-policy/revisions': { status: 200, body: { items: [{ id: 3, state: 'confirmed', kind: 'migrated', createdAt: '2026-11-20T12:00:00Z' }] } },
    'GET /api/v1/admin/activity': { status: 200, body: { items: [{ id: 1, actorId: 1, action: 'user_created', targetType: 'user', targetId: 2, createdAt: '2026-11-20T12:00:00Z' }] } },
    'GET /api/v1/admin/backups': { status: 200, body: { schedule: { weeklyEnabled: false, monthlyEnabled: false, timezone: 'Asia/Riyadh', weeklyDay: 0, weeklyHour: 3, weeklyMinute: 0, monthlyDay: 1, monthlyHour: 4, monthlyMinute: 0, weeklyRetention: 8, monthlyRetention: 12 }, destinations: [{ id: '0123456789abcdef0123456789abcdef', label: 'NAS', kind: 'rclone', reference: 'nas:bookmarks', enabled: true, encrypted: true, hasRecoveryKey: true }], runs: [], running: false } },
    'GET /api/v1/admin/notifications': { status: 200, body: { smtp: { host: '', port: 587, tlsMode: 'starttls', from: '', recipient: '', configured: false, authenticationConfigured: false }, telegram: { configured: false, chatConfigured: false }, adminAlerts: { backupSuccess: false, backupFailure: false, security: false }, deliveryFailures: 0, userDeliveryFailures: 0 } },
    'PUT /api/v1/admin/notifications': { status: 200, body: { smtp: { host: 'smtp.example.com', port: 465, tlsMode: 'tls', from: 'bookmarks@example.com', recipient: 'admin@example.com', configured: true, authenticationConfigured: true }, telegram: { configured: true, chatConfigured: true }, adminAlerts: { backupSuccess: false, backupFailure: false, security: false }, deliveryFailures: 0, userDeliveryFailures: 0 } },
    'POST /api/v1/admin/notifications/test': { status: 200, body: { status: 'ok' } },
    'GET /api/v1/admin/site-icons': { status: 200, body: { enabled: false, origins: 4, cached: 2, missing: 1, blocked: 1, pending: 0, due: 0, cacheBytes: 2048, fetchAttempts: 0, lastScanAt: null, lastFullScanAt: null, lastRefreshAt: null } },
    'PATCH /api/v1/admin/site-icons': { status: 200, body: { enabled: true, origins: 4, cached: 2, missing: 1, blocked: 1, pending: 0, due: 0, cacheBytes: 2048, fetchAttempts: 0, lastScanAt: null, lastFullScanAt: null, lastRefreshAt: null } },
    'GET /api/v1/admin/security/settings': { status: 200, body: { settings: { failureThreshold: 20, failureWindowMinutes: 60, blockMinutes: 60, auditRetentionDays: 365, trafficEnabled: true, trafficRetentionDays: 90 }, auditKeptForever: false } },
    'GET /api/v1/admin/security/blocks': { status: 200, body: { items: [], yourAddress: '192.0.2.99' } },
    'GET /api/v1/admin/security/audit': { status: 200, body: { items: [], nextBefore: null, retentionDays: 365 } },
    'GET /api/v1/admin/security/traffic': { status: 200, body: { summary: { from: '2026-11-20T12:00:00Z', to: '2026-11-21T12:00:00Z', total: 0, byCategory: [], byStatus: [], byDecision: [], byCountry: [], syncErrors: 0, hourly: [], authOutcomes: {} }, recorder: { enabled: true, recordedRequests: 0, droppedRequests: 0, pendingKeys: 0, flushes: 0, flushErrors: 0, lastFlushMillis: 0, failureAuditDropped: 0, trackedAddresses: 0, activeBlocksCached: 0 } } },
    'POST /api/v1/admin/site-icons/refresh': { status: 202, body: { queued: 1 } },
    'GET /api/v1/admin/backups/destinations/0123456789abcdef0123456789abcdef/recovery-key': { status: 200, body: { recoveryKey: 'a'.repeat(64) } },
    'PUT /api/v1/admin/backups/schedule': { status: 200, body: { schedule: { weeklyEnabled: true, monthlyEnabled: false, timezone: 'Asia/Riyadh', weeklyDay: 0, weeklyHour: 3, weeklyMinute: 0, monthlyDay: 1, monthlyHour: 4, monthlyMinute: 0, weeklyRetention: 8, monthlyRetention: 12 } } },
    'POST /api/v1/admin/backups/destinations/test': { status: 200, body: { status: 'ok' } },
    'POST /api/v1/admin/backups/destinations': { status: 201, body: { id: 'abcdef0123456789abcdef0123456789' } },
    'POST /api/v1/admin/backups/run': { status: 202, body: { batchId: '0123456789abcdef0123456789abcdef', status: 'accepted' } },
    'PATCH /api/v1/admin/settings': { status: 200, body: { settings: {} } },
    'POST /api/v1/admin/network-policy': { status: 202, body: { ...policyState(), pending: { id: 4, state: 'pending', kind: 'apply', createdAt: '2026-11-20T12:00:00Z', confirmBy: '2026-11-20T12:02:00Z', secondsLeft: 120, policy: { ...policyState().policy, mode: 'block', countries: ['GB', 'US'] } } } },
    'POST /api/v1/admin/network-policy/preview': { status: 200, body: { you: { ip: '192.0.2.1', current: { allowed: true, reason: 'country_allowed', country: 'SA' }, proposed: { allowed: true, reason: 'country_allowed', country: 'SA' } }, test: { ip: '198.51.100.7', current: { allowed: false, reason: 'country_denied', country: 'US' }, proposed: { allowed: false, reason: 'country_denied', country: 'US' } }, warnings: [] } },
    'POST /api/v1/admin/network-policy/4/confirm': { status: 200, body: policyState() },
    'POST /api/v1/admin/settings/assets': { status: 201, body: { url: '/api/v1/auth/presentation/assets/0123456789abcdef0123456789abcdef' } },
    'GET /api/v1/admin/users/2/settings': { status: 200, body: { settings: {} } },
    'PATCH /api/v1/admin/users/2/settings': { status: 200, body: { settings: { 'ui.theme': 'midnight-glass' } } },
  }
}

describe('admin workspace', () => {
  beforeEach(() => go('/admin'))

  it('shows server health and real summaries on the overview without private data', async () => {
    mockServer(adminRoutes())
    render(<App />)
    expect(await screen.findByRole('heading', { name: 'Server health' })).toBeInTheDocument()
    expect(await screen.findByText('12%')).toBeInTheDocument()
    expect(screen.getByText('2 server errors')).toBeInTheDocument()
    const accounts = (await screen.findByRole('heading', { name: 'Accounts' })).closest('section') as HTMLElement
    expect(await within(accounts).findByText('2 KB')).toBeInTheDocument()
    expect(within(accounts).getByText(/does not prove that a sync finished/)).toBeInTheDocument()
    const backups = screen.getByRole('heading', { name: 'Backups' }).closest('section') as HTMLElement
    expect(await within(backups).findByText('None yet')).toBeInTheDocument()
    expect(within(backups).getByText('1 enabled')).toBeInTheDocument()
    const updates = screen.getByRole('heading', { name: 'Updates' }).closest('section') as HTMLElement
    expect(await within(updates).findByText('Update available')).toBeInTheDocument()
    const security = screen.getByRole('heading', { name: 'Security' }).closest('section') as HTMLElement
    expect(await within(security).findByText('Blocked addresses')).toBeInTheDocument()
    expect(screen.getByRole('navigation', { name: 'Administration' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Overview' })).toHaveAttribute('aria-current', 'page')
  })

  it('reports a failing overview card on its own', async () => {
    const routes = adminRoutes()
    routes['GET /api/v1/admin/security/blocks'] = err(503, 'not_configured', 'security protection is not configured')
    mockServer(routes)
    render(<App />)
    const security = (await screen.findByRole('heading', { name: 'Security' })).closest('section') as HTMLElement
    expect(await within(security).findByRole('alert')).toHaveTextContent('security protection is not configured')
    expect(await screen.findByText('12%')).toBeInTheDocument()
  })

  it('lists accounts and administrative activity on their own pages', async () => {
    go('/admin/users')
    mockServer(adminRoutes())
    const { unmount } = render(<App />)
    expect(await screen.findByText('sam')).toBeInTheDocument()
    expect(screen.getByText(/^2 KB · /)).toBeInTheDocument()
    unmount()
    go('/admin/activity#admin')
    render(<App />)
    expect(await screen.findByText('User created')).toBeInTheDocument()
  })

  it('shows the installed build and available release without auto-installing', async () => {
    go('/admin/updates')
    mockServer(adminRoutes())
    render(<App />)
    await screen.findByRole('heading', { name: 'Software updates' })
    expect(await screen.findByText('Update available')).toBeInTheDocument()
    expect(screen.getByText(/build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/)).toBeInTheDocument()
    expect(screen.getByText(/does not have the restricted browser updater/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'View release' })).toHaveAttribute('href', 'https://github.com/atikansari-ghr/BookmarksSync/releases/tag/build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')
  })

  it('keeps the admin workspace usable when the server reports no eligible releases', async () => {
    go('/admin/updates')
    // Legacy empty-catalog responses used null. Keep the workspace usable even
    // if such a response reaches the client; the server now guarantees an array.
    const routes = adminRoutes()
    routes['GET /api/v1/admin/updates'] = { status: 200, body: { releases: null, updateAvailable: false, applyAvailable: false } }
    const errors = vi.spyOn(console, 'error').mockImplementation(() => undefined)
    mockServer(routes)
    render(<App />)
    expect(await screen.findByText('No eligible published Linux builds were found.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
    expect(errors).not.toHaveBeenCalled()
  })

  it('requires explicit confirmation before queueing an update', async () => {
    go('/admin/updates')
    const routes = adminRoutes()
    routes['GET /api/v1/admin/updates'] = { status: 200, body: { installedCommit: 'dddddddddddddddddddddddddddddddddddddddd', updateAvailable: true, applyAvailable: true, releases: [{ tag: 'build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', commit: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', publishedAt: '2026-11-23T12:00:00Z', url: 'https://github.com/atikansari-ghr/BookmarksSync/releases/tag/build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' }], latest: { tag: 'build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', commit: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', publishedAt: '2026-11-23T12:00:00Z', url: 'https://github.com/atikansari-ghr/BookmarksSync/releases/tag/build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' } } }
    const api = mockServer(routes)
    render(<App />)
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: 'Software updates' })
    const confirm = await screen.findByRole('checkbox', { name: /I approve installing this release/ })
    const apply = screen.getByRole('button', { name: 'Install selected update' })
    expect(apply).toBeDisabled()
    await user.click(confirm)
    expect(apply).toBeEnabled()
    await user.click(apply)
    await waitFor(() => expect(api.find('POST', '/api/v1/admin/updates/approve')).toHaveLength(1))
    expect(api.find('POST', '/api/v1/admin/updates/approve')[0].body).toEqual({ tag: 'build-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' })
    expect(await screen.findByText(/was queued as/)).toBeInTheDocument()
  })

  it('saves MaxMind credentials without echoing the key and shows host-managed status', async () => {
    go('/admin/security')
    const api = mockServer(adminRoutes())
    render(<App />)
    fireEvent.click(await screen.findByRole('tab', { name: 'Country database' }))
    await screen.findByRole('heading', { name: 'Country database' })
    fireEvent.change(await screen.findByLabelText('MaxMind account ID'), { target: { value: '123456' } })
    fireEvent.change(screen.getByLabelText('MaxMind license key'), { target: { value: 'abcdefghijklmnop_KEY' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save settings' }))
    await waitFor(() => expect(api.find('PUT', '/api/v1/admin/geoip/settings')).toHaveLength(1))
    expect(api.find('PUT', '/api/v1/admin/geoip/settings')[0].body).toMatchObject({ accountId: '123456', licenseKey: 'abcdefghijklmnop_KEY', weekday: 3, time: '03:00', timeZone: 'Asia/Riyadh' })
    expect(await screen.findByText(/stored encrypted and will not be shown again/)).toBeInTheDocument()
    expect(screen.getByLabelText('MaxMind license key')).toHaveValue('')
    expect(screen.getByText('Wed 2026-12-02 03:00')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Update now' })).toBeEnabled()
  })

  it('shows a host-managed country database as read-only', async () => {
    const routes = adminRoutes()
    routes['GET /api/v1/admin/geoip'] = { status: 200, body: geoState({ mode: 'host', database: { available: true, buildTime: '2026-11-25T00:00:00Z', edition: 'GeoLite2-Country' } }) }
    go('/admin/security')
    mockServer(routes)
    render(<App />)
    fireEvent.click(await screen.findByRole('tab', { name: 'Country database' }))
    expect(await screen.findByText('The server host')).toBeInTheDocument()
    expect(screen.queryByLabelText('MaxMind license key')).not.toBeInTheDocument()
    expect(screen.getByText(/BOOKMARKSYNC_GEOIP_UPDATES=app/)).toBeInTheDocument()
  })

  it('previews and applies an access policy with confirmation', async () => {
    go('/admin/security')
    const api = mockServer(adminRoutes())
    render(<App />)
    await screen.findByRole('tab', { name: 'Access policy' })
    expect(await screen.findByText('192.0.2.1')).toBeInTheDocument()
    expect(screen.getByText('Through a trusted proxy')).toBeInTheDocument()
    expect(screen.getByText('Not available')).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Country rule'), { target: { value: 'block' } })
    fireEvent.change(screen.getByLabelText('Country codes'), { target: { value: 'gb, us' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add rule' }))
    fireEvent.change(screen.getByLabelText('Rule 1 address'), { target: { value: '203.0.113.0/24' } })
    fireEvent.click(screen.getByRole('button', { name: 'Add allowance' }))
    fireEvent.change(screen.getByLabelText('Allowance 1 country'), { target: { value: 'US' } })
    fireEvent.change(screen.getByLabelText('Allowance 1 start'), { target: { value: '2026-12-01T09:00' } })
    fireEvent.change(screen.getByLabelText('Allowance 1 end'), { target: { value: '2026-12-02T09:00' } })
    fireEvent.change(screen.getByLabelText('Allowance 1 reason'), { target: { value: 'Trip' } })
    fireEvent.change(screen.getByLabelText('Test address'), { target: { value: '198.51.100.7' } })
    fireEvent.click(screen.getByRole('button', { name: 'Preview' }))
    await waitFor(() => expect(api.find('POST', '/api/v1/admin/network-policy/preview')).toHaveLength(1))
    expect(await screen.findByText(/198\.51\.100\.7: now/)).toBeInTheDocument()
    const applied = adminRoutes()['POST /api/v1/admin/network-policy']
    api.set('GET /api/v1/admin/network-policy', { ...(applied as { status: number; body: unknown }), status: 200 })
    fireEvent.click(screen.getByRole('button', { name: 'Apply change' }))
    await waitFor(() => expect(api.find('POST', '/api/v1/admin/network-policy')).toHaveLength(1))
    expect(api.find('POST', '/api/v1/admin/network-policy')[0].body).toEqual({
      baseVersion: 3, acceptLockoutRisk: false,
      policy: { geoEnabled: true, mode: 'block', countries: ['gb', 'us'], unknownCountry: 'deny', timeZone: 'Asia/Riyadh',
        rules: [{ action: 'block', cidr: '203.0.113.0/24', description: '', expiresAt: '' }],
        allowances: [{ country: 'US', start: '2026-12-01T09:00', end: '2026-12-02T09:00', reason: 'Trip' }] },
    })
    expect(await screen.findByText(/A change is active and waiting for confirmation/)).toBeInTheDocument()
    api.set('GET /api/v1/admin/network-policy', { status: 200, body: policyState() })
    fireEvent.click(screen.getByRole('button', { name: 'Keep this change' }))
    await waitFor(() => expect(api.find('POST', '/api/v1/admin/network-policy/4/confirm')).toHaveLength(1))
    expect(await screen.findByText('Change kept.')).toBeInTheDocument()
  })

  it('keeps other admin sections available if the access policy request fails', async () => {
    go('/admin/security')
    const routes = adminRoutes()
    routes['GET /api/v1/admin/network-policy'] = err(503, 'network_policy_unavailable')
    mockServer(routes)
    render(<App />)
    expect(await screen.findByText(/policy|unavailable|could not be loaded/i, { selector: '[role=alert]' })).toBeInTheDocument()
    expect(screen.getByRole('navigation', { name: 'Administration' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sign out' })).toBeInTheDocument()
  })

  it('saves the backup schedule, tests a destination, and starts a manual run', async () => {
    go('/admin/backups')
    const api = mockServer(adminRoutes())
    const user = userEvent.setup()
    render(<App />)
    await screen.findByRole('heading', { name: 'System backups' })
    await screen.findByText('NAS')
    await user.click(screen.getByLabelText('Weekly backups'))
    await user.click(screen.getByRole('button', { name: 'Save schedule' }))
    await waitFor(() => expect(api.find('PUT', '/api/v1/admin/backups/schedule')).toHaveLength(1))
    expect(api.find('PUT', '/api/v1/admin/backups/schedule')[0].body).toMatchObject({ weeklyEnabled: true, timezone: 'Asia/Riyadh' })
    await user.click(screen.getByRole('button', { name: 'Test destination' }))
    await waitFor(() => expect(api.find('POST', '/api/v1/admin/backups/destinations/test')).toHaveLength(1))
    await user.click(screen.getByRole('button', { name: 'Run backup now' }))
    await waitFor(() => expect(api.find('POST', '/api/v1/admin/backups/run')).toHaveLength(1))
  })

  it('shows encryption state and confirms before requesting a recovery key', async () => {
    go('/admin/backups')
    const api = mockServer(adminRoutes())
    const user = userEvent.setup()
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:recovery-key')
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => undefined)
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined)
    render(<App />)
    const destinationRow = (await screen.findByText('NAS')).closest('li')
    expect(destinationRow?.textContent).toContain('Encrypted')
    expect(screen.getByText(/losing it makes encrypted archives unrecoverable/i)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Download recovery key' }))
    await waitFor(() => expect(api.find('GET', '/api/v1/admin/backups/destinations/0123456789abcdef0123456789abcdef/recovery-key')).toHaveLength(1))
    expect(confirm).toHaveBeenCalledWith(expect.stringContaining('store it separately'))
    expect(await screen.findByText('Recovery key downloaded. Store it separately from your backup files.')).toBeInTheDocument()
  })

  it('keeps destination encryption off by default and saves the selected setting', async () => {
    go('/admin/backups')
    const api = mockServer(adminRoutes())
    render(<App />)
    await screen.findByRole('heading', { name: 'System backups' })
    const encryptToggle = await screen.findByRole('checkbox', { name: 'Encrypt backup archives at this destination' })
    expect(encryptToggle).not.toBeChecked()
    fireEvent.change(screen.getByLabelText('Label'), { target: { value: 'Encrypted NAS' } })
    fireEvent.change(screen.getByPlaceholderText('/mnt/backup/bookmarksync'), { target: { value: '/mnt/backup/encrypted' } })
    fireEvent.click(encryptToggle)
    fireEvent.click(screen.getByRole('button', { name: 'Save destination' }))
    await waitFor(() => expect(api.find('POST', '/api/v1/admin/backups/destinations')).toHaveLength(1))
    expect(api.find('POST', '/api/v1/admin/backups/destinations')[0].body).toMatchObject({ encrypted: true, enabled: true })
  })

  it('adds an SMB share with a write-only password and mounts an NFS share through the helper', async () => {
    go('/admin/backups')
    const routes = adminRoutes()
    const nfsID = 'fedcba9876543210fedcba9876543210'
    const smbID = '00112233445566778899aabbccddeeff'
    routes['GET /api/v1/admin/backups'] = { status: 200, body: { schedule: { weeklyEnabled: false, monthlyEnabled: false, timezone: 'Asia/Riyadh', weeklyDay: 0, weeklyHour: 3, weeklyMinute: 0, monthlyDay: 1, monthlyHour: 4, monthlyMinute: 0, weeklyRetention: 8, monthlyRetention: 12 }, runs: [], running: false, shareHelper: true, nfsOptions: ['hard', 'soft', 'nolock'],
      destinations: [
        { id: nfsID, label: 'Synology NFS', kind: 'nfs_share', reference: 'nas:/volume1/bms', enabled: true, encrypted: false, share: { host: 'nas', export: '/volume1/bms' }, mount: { state: 'unmounted' } },
        { id: smbID, label: 'Office SMB', kind: 'smb', reference: '//files/backups', enabled: true, encrypted: false, share: { host: 'files', share: 'backups', username: 'svc', hasPassword: true } },
      ] } }
    routes[`POST /api/v1/admin/backups/destinations/${nfsID}/mount`] = { status: 200, body: { state: 'mounted' } }
    routes[`PUT /api/v1/admin/backups/destinations/${smbID}`] = { status: 200, body: { id: smbID } }
    const api = mockServer(routes)
    const user = userEvent.setup()
    render(<App />)
    const nfsRow = (await screen.findByText('Synology NFS')).closest('li') as HTMLElement
    expect(nfsRow.textContent).toContain('Not mounted')
    await user.click(within(nfsRow).getByRole('button', { name: 'Mount' }))
    await waitFor(() => expect(api.find('POST', `/api/v1/admin/backups/destinations/${nfsID}/mount`)).toHaveLength(1))
    expect(await screen.findByText('Share mounted.')).toBeInTheDocument()

    const smbRow = screen.getByText('Office SMB').closest('li') as HTMLElement
    await user.click(within(smbRow).getByRole('button', { name: 'Edit' }))
    expect(screen.getByLabelText('Password')).toHaveValue('')
    expect(screen.getByLabelText('Password')).toHaveAttribute('placeholder', 'Saved; leave empty to keep it')
    fireEvent.change(screen.getByLabelText('Label'), { target: { value: 'Office SMB 2' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save destination' }))
    await waitFor(() => expect(api.find('PUT', `/api/v1/admin/backups/destinations/${smbID}`)).toHaveLength(1))
    const body = api.find('PUT', `/api/v1/admin/backups/destinations/${smbID}`)[0].body as { share: Record<string, unknown> }
    expect(body).toMatchObject({ kind: 'smb', label: 'Office SMB 2', share: { host: 'files', share: 'backups', username: 'svc' } })
    expect(body.share).not.toHaveProperty('password')
    expect(body.share).not.toHaveProperty('hasPassword')
    expect(body).not.toHaveProperty('mount')
  })

  it('explains how to install the share helper when it is missing', async () => {
    go('/admin/backups')
    mockServer(adminRoutes())
    render(<App />)
    await screen.findByRole('heading', { name: 'System backups' })
    fireEvent.change(await screen.findByLabelText('Type'), { target: { value: 'nfs_share' } })
    expect(await screen.findByText(/share helper is not installed/i)).toBeInTheDocument()
    expect(screen.getByLabelText('Export path')).toBeInTheDocument()
  })

  it('saves provider settings without echoing secrets and sends explicit test messages', async () => {
    go('/admin/notifications')
    const api = mockServer(adminRoutes())
    const user = userEvent.setup()
    render(<App />)
    await screen.findByRole('heading', { level: 1, name: 'Notifications' })
    await user.type(screen.getByLabelText('SMTP server'), 'smtp.example.com')
    await user.clear(screen.getByLabelText('Sender address'))
    await user.type(screen.getByLabelText('Sender address'), 'bookmarks@example.com')
    await user.type(screen.getByLabelText('Administrator alert recipient'), 'admin@example.com')
    await user.type(screen.getByLabelText('SMTP username'), 'mailer')
    await user.type(screen.getByLabelText('SMTP password'), 'smtp-private')
    await user.type(screen.getByLabelText('Bot token'), '123456:ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghi')
    await user.type(screen.getByLabelText('Administrator chat ID'), '987654321')
    await user.click(screen.getByRole('button', { name: 'Save notification settings' }))
    await waitFor(() => expect(api.find('PUT', '/api/v1/admin/notifications')).toHaveLength(1))
    const body = api.find('PUT', '/api/v1/admin/notifications')[0].body as { smtp: { password: string }; telegram: { botToken: string; chatId: string } }
    expect(body.smtp.password).toBe('smtp-private')
    expect(body.telegram.botToken).toContain('123456:')
    expect(body.telegram.chatId).toBe('987654321')
    await user.click(screen.getByRole('button', { name: 'Send email test' }))
    await waitFor(() => expect(api.find('POST', '/api/v1/admin/notifications/test')).toHaveLength(1))
    expect(api.find('POST', '/api/v1/admin/notifications/test')[0].body).toEqual({ channel: 'smtp' })
  })

  it('turns site icons on and requests a bounded refresh without showing any site', async () => {
    go('/admin/settings')
    const api = mockServer(adminRoutes())
    const user = userEvent.setup()
    render(<App />)
    await user.click(await screen.findByRole('tab', { name: 'Site icons' }))
    const section = (await screen.findByRole('heading', { name: 'Site icons' })).closest('section') as HTMLElement
    await within(section).findByText('Icons cached')
    expect(section.textContent).not.toMatch(/https?:/)
    expect(within(section).getByRole('button', { name: 'Retry sites without icons' })).toBeDisabled()
    await user.click(within(section).getByRole('button', { name: 'Turn on site icons' }))
    await waitFor(() => expect(api.find('PATCH', '/api/v1/admin/site-icons')).toHaveLength(1))
    expect(api.find('PATCH', '/api/v1/admin/site-icons')[0].body).toEqual({ enabled: true })
    await user.click(await within(section).findByRole('button', { name: 'Retry sites without icons' }))
    await waitFor(() => expect(api.find('POST', '/api/v1/admin/site-icons/refresh')).toHaveLength(1))
    expect(api.find('POST', '/api/v1/admin/site-icons/refresh')[0].body).toEqual({ scope: 'failed' })
  })

  it('limits branding text fields to the server accepted lengths', async () => {
    go('/admin/settings')
    mockServer(adminRoutes())
    render(<App />)
    expect(await screen.findByLabelText('Application title')).toHaveAttribute('maxLength', '80')
    expect(screen.getByLabelText('Sign-in title')).toHaveAttribute('maxLength', '100')
    expect(screen.getByLabelText('Tagline')).toHaveAttribute('maxLength', '160')
    expect(screen.getByLabelText('Supporting line')).toHaveAttribute('maxLength', '240')
  })

  it('pages through accounts on the server instead of loading every account at once', async () => {
    go('/admin/users')
    const routes = adminRoutes()
    routes['GET /api/v1/admin/users'] = (call) => call.query.get('page') === '1'
      ? { status: 200, body: { users: [account({ id: 3, username: 'lee', fullName: '', bookmarkCount: 0, folderCount: 2, storageBytes: 0, connectionCount: 0 })], page: 1, limit: 25, hasMore: false } }
      : { status: 200, body: { users: [account()], page: 0, limit: 25, hasMore: true } }
    const api = mockServer(routes)
    const user = userEvent.setup()
    render(<App />)
    await screen.findByText('sam')
    expect(screen.queryByText('lee')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Previous' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Next' }))
    expect(await screen.findByText('lee')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Next' })).toBeDisabled()
    // The page also loads account names (limit 200) for the sign-in protection and audit cards.
    expect(api.find('GET', '/api/v1/admin/users').filter((call) => call.query.get('limit') !== '200').map((call) => [call.query.get('page'), call.query.get('limit')])).toEqual([['0', '25'], ['1', '25']])
  })

  it('saves branding preferences', async () => {
    go('/admin/settings')
    const api = mockServer(adminRoutes())
    render(<App />)
    fireEvent.change(await screen.findByLabelText('Application title'), { target: { value: 'My Bookmarks' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save branding' }))
    await waitFor(() => expect(api.find('PATCH', '/api/v1/admin/settings')).toHaveLength(1))
    expect(api.find('PATCH', '/api/v1/admin/settings')[0].body).toEqual({ 'branding.app-title': 'My Bookmarks' })
  })

  it('saves per-user style defaults and shows a carried-over theme default as its style', async () => {
    go('/admin/users')
    const routes = adminRoutes()
    routes['GET /api/v1/admin/users'] = { status: 200, body: { users: [account({ themeDefault: 'warm-glass', styleDefault: null })], page: 0, limit: 25, hasMore: false } }
    const api = mockServer(routes)
    render(<App />)
    const style = await screen.findByLabelText('Interface style default for sam')
    expect(style).toHaveValue('glass')
    fireEvent.change(style, { target: { value: 'clean' } })
    await waitFor(() => expect(api.find('PATCH', '/api/v1/admin/users/2/settings')).toHaveLength(1))
    expect(api.find('PATCH', '/api/v1/admin/users/2/settings')[0].body).toEqual({ 'ui.style': 'clean' })
  })

  it('keeps an unset user style default selectable and rolls back failed saves', async () => {
    go('/admin/users')
    const routes = adminRoutes()
    routes['PATCH /api/v1/admin/users/2/settings'] = err(500, 'server_error')
    const api = mockServer(routes)
    render(<App />)
    const user = userEvent.setup()
    const style = await screen.findByLabelText('Interface style default for sam')
    expect(style).toHaveValue('')
    await user.selectOptions(style, 'glass')
    await waitFor(() => expect(api.find('PATCH', '/api/v1/admin/users/2/settings')).toHaveLength(1))
    expect(style).toHaveValue('')
    expect(await screen.findByRole('alert')).toHaveTextContent('server_error')
  })

  it('clears a saved branding override when the admin restores the built-in default', async () => {
    go('/admin/settings')
    const routes = adminRoutes()
    routes['GET /api/v1/admin/settings'] = { status: 200, body: { settings: { 'branding.tagline': 'Custom tagline' } } }
    const api = mockServer(routes)
    render(<App />)
    const user = userEvent.setup()
    const tagline = await screen.findByLabelText('Tagline')
    await user.clear(tagline)
    await user.type(tagline, 'Your bookmarks. Your browsers. Your control.')
    await user.click(screen.getByRole('button', { name: 'Save branding' }))
    await waitFor(() => expect(api.find('PATCH', '/api/v1/admin/settings')).toHaveLength(1))
    expect(api.find('PATCH', '/api/v1/admin/settings')[0].body).toEqual({ 'branding.tagline': null })
  })

  it('uploads a logo as multipart data and shows the new preview', async () => {
    go('/admin/settings')
    const api = mockServer(adminRoutes())
    render(<App />)
    await screen.findByLabelText('Login logo image')
    const file = new File(['small image'], 'logo.png', { type: 'image/png' })
    fireEvent.change(screen.getByLabelText('Login logo image'), { target: { files: [file] } })
    await waitFor(() => expect(api.find('POST', '/api/v1/admin/settings/assets')).toHaveLength(1))
    const call = api.find('POST', '/api/v1/admin/settings/assets')[0]
    expect(call.body).toBeInstanceOf(FormData)
    expect((call.body as FormData).get('kind')).toBe('logo')
    expect((call.body as FormData).get('asset')).toBe(file)
    expect(call.headers.has('content-type')).toBe(false)
    expect(await screen.findByAltText('Current login logo')).toHaveAttribute('src', '/api/v1/auth/presentation/assets/0123456789abcdef0123456789abcdef')
  })

  it('reauthenticates and retries a branding image upload when the recent sign-in window expires', async () => {
    go('/admin/settings')
    let uploads = 0
    const api = mockServer(adminRoutes())
    api.set('POST /api/v1/admin/settings/assets', (call) => {
      uploads++
      if (call.headers.get('X-CSRF-Token') !== 'csrf-2') return err(403, 'reauthentication_required')
      return { status: 201, body: { url: '/api/v1/auth/presentation/assets/0123456789abcdef0123456789abcdef' } }
    })
    api.set('POST /api/v1/auth/reauthenticate', (call) => {
      if ((call.body as { password: string }).password !== 'right password') return err(401, 'invalid_credentials')
      const refreshed = adminSession()
      refreshed.csrfToken = 'csrf-2'
      return { status: 200, body: refreshed }
    })
    render(<App />)
    const user = userEvent.setup()
    fireEvent.change(await screen.findByLabelText('Login logo image'), { target: { files: [new File(['image'], 'logo.png', { type: 'image/png' })] } })
    const dialog = await screen.findByRole('dialog', { name: 'Confirm your password' })
    await user.type(screen.getByLabelText('Password'), 'right password')
    await user.click(within(dialog).getByRole('button', { name: 'Confirm' }))
    await screen.findByAltText('Current login logo')
    expect(uploads).toBe(2)
    expect(api.find('POST', '/api/v1/auth/reauthenticate')).toHaveLength(1)
    expect(api.find('POST', '/api/v1/admin/settings/assets')[1].headers.get('X-CSRF-Token')).toBe('csrf-2')
  })
})
