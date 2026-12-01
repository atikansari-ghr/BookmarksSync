import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'
import { App } from '../App'
import { err, go, mockServer, sessionState, type Route } from './server'

const TOKEN = 'bmi1.abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG'
const PASSWORD = 'correct horse battery'

const preview = { username: 'bob', fullName: 'Bob Example', email: 'bob@example.test', expiresAt: '2026-12-02T09:00:00Z' }

function base(extra: Record<string, Route> = {}): Record<string, Route> {
  return {
    'GET /api/v1/version': { status: 200, body: { version: '1.0.0' } },
    'GET /api/v1/auth/session': err(401, 'unauthenticated'),
    'GET /api/v1/auth/oidc/providers': { status: 200, body: { providers: [] } },
    ...extra,
  }
}

const restricted = () => ({ ...sessionState('carol', 'csrf-r'), passwordChangeRequired: true })

describe('invitation page', () => {
  it('reads the token from the fragment, removes it, inspects, accepts and signs in', async () => {
    go('/auth/invite#token=' + TOKEN)
    const srv = mockServer(base({
      'POST /api/v1/auth/invitation/inspect': { status: 200, body: preview },
      'POST /api/v1/auth/invitation/accept': { status: 200, body: sessionState('bob', 'csrf-new') },
    }))
    render(<App />)
    const user = userEvent.setup()
    expect(await screen.findByRole('heading', { name: 'Welcome, Bob Example' })).toBeInTheDocument()
    // The token is kept in memory only, never in the address bar or history.
    expect(window.location.hash).toBe('')
    expect(window.location.href).not.toContain(TOKEN)
    expect(srv.find('POST', '/api/v1/auth/invitation/inspect')[0].body).toEqual({ token: TOKEN })
    expect(screen.getByText('bob')).toBeInTheDocument()
    expect(screen.getByText('bob@example.test')).toBeInTheDocument()
    expect(screen.getByLabelText('New password')).toHaveAttribute('autocomplete', 'new-password')
    expect(document.querySelector('input[autocomplete="username"]')).toHaveValue('bob')

    await user.type(screen.getByLabelText('New password'), PASSWORD)
    await user.type(screen.getByLabelText('Confirm new password'), PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Set password and sign in' }))
    await waitFor(() => expect(window.location.pathname).toBe('/dashboard'))
    expect(srv.find('POST', '/api/v1/auth/invitation/accept')[0].body).toEqual({ token: TOKEN, password: PASSWORD })
    expect(await screen.findByRole('heading', { level: 1, name: 'Dashboard' })).toBeInTheDocument()
    expect(await screen.findByText('Welcome! Your account is ready.')).toBeInTheDocument()
  })

  it('explains an invalid, expired or used link and links to sign in', async () => {
    go('/auth/invite#token=' + TOKEN)
    mockServer(base({ 'POST /api/v1/auth/invitation/inspect': err(404, 'invitation_invalid') }))
    render(<App />)
    expect(await screen.findByRole('alert')).toHaveTextContent('This invitation link is invalid, expired or already used. Ask your administrator for a new one.')
    expect(screen.getByRole('link', { name: 'Go to sign in' })).toHaveAttribute('href', '/auth/login')
    expect(screen.queryByLabelText('New password')).not.toBeInTheDocument()
  })

  it('explains a link without a token without calling the server', async () => {
    go('/auth/invite')
    const srv = mockServer(base())
    render(<App />)
    expect(await screen.findByRole('alert')).toHaveTextContent(/invalid, expired or already used/)
    expect(srv.find('POST', '/api/v1/auth/invitation/inspect')).toHaveLength(0)
  })

  it('blocks submitting passwords that do not match or are too short', async () => {
    go('/auth/invite#token=' + TOKEN)
    const srv = mockServer(base({ 'POST /api/v1/auth/invitation/inspect': { status: 200, body: preview } }))
    render(<App />)
    const user = userEvent.setup()
    await user.type(await screen.findByLabelText('New password'), PASSWORD)
    await user.type(screen.getByLabelText('Confirm new password'), PASSWORD + 'x')
    await user.click(screen.getByRole('button', { name: 'Set password and sign in' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('The two passwords do not match.')
    await user.clear(screen.getByLabelText('New password'))
    await user.type(screen.getByLabelText('New password'), 'short')
    await user.click(screen.getByRole('button', { name: 'Set password and sign in' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Use at least 12 characters.')
    expect(srv.find('POST', '/api/v1/auth/invitation/accept')).toHaveLength(0)
  })

  it('reports a link used in another tab when accepting', async () => {
    go('/auth/invite#token=' + TOKEN)
    mockServer(base({
      'POST /api/v1/auth/invitation/inspect': { status: 200, body: preview },
      'POST /api/v1/auth/invitation/accept': err(404, 'invitation_invalid'),
    }))
    render(<App />)
    const user = userEvent.setup()
    await user.type(await screen.findByLabelText('New password'), PASSWORD)
    await user.type(screen.getByLabelText('Confirm new password'), PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Set password and sign in' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(/invalid, expired or already used/)
  })
})

describe('enrollment page', () => {
  beforeEach(() => go('/bookmarks'))

  it('replaces every page for a restricted session and calls nothing else', async () => {
    const srv = mockServer(base({ 'GET /api/v1/auth/session': { status: 200, body: restricted() } }))
    render(<App />)
    expect(await screen.findByRole('heading', { name: 'Choose a new password' })).toBeInTheDocument()
    expect(screen.getByText(/temporary password/)).toBeInTheDocument()
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument()
    // Only the bootstrap calls the restricted session may make (and App's public or
    // settings lookups, which fail harmlessly) — no workspace data requests.
    const allowed = new Set(['/api/v1/auth/session', '/api/v1/auth/csrf', '/api/v1/auth/presentation', '/api/v1/version', '/api/v1/me/settings'])
    const others = srv.calls.map((c) => c.path).filter((p) => !allowed.has(p))
    expect(others).toEqual([])
  })

  it('asks for a password different from the temporary one', async () => {
    mockServer(base({
      'GET /api/v1/auth/session': { status: 200, body: restricted() },
      'POST /api/v1/auth/enrollment/password': err(400, 'same_password', 'choose a password different from the temporary one'),
    }))
    render(<App />)
    const user = userEvent.setup()
    await user.type(await screen.findByLabelText('New password'), PASSWORD)
    await user.type(screen.getByLabelText('Confirm new password'), PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Set new password' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Choose a password different from the temporary one.')
    expect(screen.getByRole('heading', { name: 'Choose a new password' })).toBeInTheDocument()
  })

  it('leaves the enrollment page once the new password is set', async () => {
    const srv = mockServer(base({
      'GET /api/v1/auth/session': { status: 200, body: restricted() },
      'POST /api/v1/auth/enrollment/password': { status: 200, body: sessionState('carol', 'csrf-fresh') },
      // The security page's own sections, so none of them replaces the notice.
      'GET /api/v1/me/notifications': { status: 200, body: { channels: [], securityAlerts: false, sharingAlerts: false } },
    }))
    render(<App />)
    const user = userEvent.setup()
    await user.type(await screen.findByLabelText('New password'), PASSWORD)
    await user.type(screen.getByLabelText('Confirm new password'), PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Set new password' }))
    await waitFor(() => expect(window.location.pathname).toBe('/dashboard'))
    const call = srv.find('POST', '/api/v1/auth/enrollment/password')[0]
    expect(call.body).toEqual({ newPassword: PASSWORD })
    expect(call.headers.get('X-CSRF-Token')).toBe('csrf-r')
    await waitFor(() => expect(screen.getAllByRole('status').some((el) => el.textContent?.includes('Your new password is set.'))).toBe(true))
    expect(screen.queryByRole('heading', { name: 'Choose a new password' })).not.toBeInTheDocument()
  })

  it('signs out from the enrollment page', async () => {
    let signedOut = false
    const srv = mockServer(base({
      'GET /api/v1/auth/session': () => (signedOut ? err(401, 'unauthenticated') : { status: 200, body: restricted() }),
      'POST /api/v1/auth/logout': () => { signedOut = true; return { status: 204 } },
    }))
    render(<App />)
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Sign out' }))
    await waitFor(() => expect(window.location.pathname).toBe('/auth/login'))
    expect(srv.find('POST', '/api/v1/auth/logout')).toHaveLength(1)
  })
})

describe('profile section', () => {
  beforeEach(() => go('/auth/security'))

  it('shows the read-only profile from /me', async () => {
    mockServer(base({
      'GET /api/v1/auth/session': { status: 200, body: sessionState() },
      'GET /api/v1/me': { status: 200, body: { id: 1, username: 'alice', fullName: 'Alice Liddell', email: null, isAdmin: false, createdAt: '2026-01-05T10:00:00Z' } },
    }))
    render(<App />)
    const profile = await screen.findByRole('region', { name: 'Profile' })
    expect(await within(profile).findByText('Alice Liddell')).toBeInTheDocument()
    expect(within(profile).getByText('alice')).toBeInTheDocument()
    expect(within(profile).getByText('No verified email')).toBeInTheDocument()
    expect(within(profile).getByText('User')).toBeInTheDocument()
    expect(within(profile).getByText('AL')).toBeInTheDocument()
    expect(within(profile).getByText(/Only an administrator can change/)).toBeInTheDocument()
    expect(within(profile).queryByRole('textbox')).not.toBeInTheDocument()
    // The only control is the explanation of why the profile is read-only.
    expect(within(profile).getAllByRole('button').map((b) => b.getAttribute('aria-label'))).toEqual(['About profile changes'])
  })
})
