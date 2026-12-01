import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'
import { App } from '../App'
import { landingPath, safeNext } from '../appearance'
import { err, go, mockServer, sessionState, type Route } from './server'

const dashboard = { totalBookmarks: 1, duplicateCount: 0, lastContactAt: null, recentChanges: { counts: { created: 0, updated: 0, deleted: 0 }, items: [] } }

function admin() {
  const s = sessionState()
  s.user.isAdmin = true
  return s
}

function routes(session = sessionState(), settings: Record<string, string> = {}): Record<string, Route> {
  return {
    'GET /api/v1/auth/session': { status: 200, body: session },
    'GET /api/v1/me/settings': { status: 200, body: { settings } },
    'PATCH /api/v1/me/settings': { status: 200, body: { settings: {} } },
    'GET /api/v1/me/dashboard': { status: 200, body: dashboard },
    'GET /api/v1/admin/health': { status: 200, body: { cpuPercent: null, memory: null, disk: null, uptimeSeconds: null, unavailable: [], dbReady: true, syncErrors: 0 } },
    'GET /api/v1/admin/users': { status: 200, body: { users: [], page: 0, limit: 200, hasMore: false } },
    'GET /api/v1/auth/oidc/providers': { status: 200, body: { providers: [] } },
    'GET /api/v1/auth/passkeys': { status: 200, body: { passkeys: [] } },
    'GET /api/v1/auth/totp': { status: 200, body: { enabled: false } },
    'GET /api/v1/auth/sessions': { status: 200, body: { sessions: [] } },
    'GET /api/v1/auth/tokens': { status: 200, body: { tokens: [] } },
    'GET /api/v1/shares/incoming': { status: 200, body: { shares: [] } },
    'GET /api/v1/trash': { status: 200, body: { items: [] } },
  }
}

describe('landing rules', () => {
  it('sends administrators to their last workspace and everyone else to My Bookmarks', () => {
    expect(landingPath(true, undefined)).toBe('/admin')
    expect(landingPath(true, 'admin')).toBe('/admin')
    expect(landingPath(true, 'bookmarks')).toBe('/dashboard')
    expect(landingPath(false, 'admin')).toBe('/dashboard')
  })

  it('honours valid internal deep links, but never an administration link for a regular user', () => {
    expect(landingPath(false, undefined, '/tags')).toBe('/tags')
    expect(landingPath(false, undefined, '/admin/users')).toBe('/dashboard')
    expect(landingPath(true, 'bookmarks', '/admin/users')).toBe('/admin/users')
    for (const bad of ['https://evil.example/tags', '//evil.example/tags', '/unknown', 'tags', '/admin/../auth', '/\\evil.example']) {
      expect(safeNext(bad)).toBe('')
    }
    expect(safeNext('/bookmarks?x=1')).toBe('/bookmarks?x=1')
  })
})

describe('workspace shells', () => {
  beforeEach(() => go('/dashboard'))

  it('gives regular users only My Bookmarks, with grouped navigation and no switch', async () => {
    mockServer(routes())
    render(<App />)
    const nav = await screen.findByRole('navigation', { name: 'Workspace' })
    for (const name of ['Dashboard', 'Bookmarks', 'Favorites', 'Shared with me', 'Tags', 'Shortcuts', 'Duplicates', 'Link checks', 'Trash', 'Connections', 'Notifications', 'Security & appearance']) {
      expect(within(nav).getByRole('link', { name })).toBeInTheDocument()
    }
    expect(within(nav).getByRole('link', { name: 'Dashboard' })).toHaveAttribute('aria-current', 'page')
    expect(screen.queryByRole('navigation', { name: 'Switch workspace' })).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Administration' })).not.toBeInTheDocument()
  })

  it('refuses the Administration shell to a regular user without loading admin data', async () => {
    go('/admin/users')
    const srv = mockServer(routes())
    render(<App />)
    expect(await screen.findByRole('heading', { level: 1, name: 'Administrators only' })).toBeInTheDocument()
    expect(screen.queryByRole('navigation', { name: 'Administration' })).not.toBeInTheDocument()
    expect(srv.calls.some((c) => c.path.startsWith('/api/v1/admin/'))).toBe(false)
  })

  it('lets administrators switch workspaces and remembers the one they use', async () => {
    go('/admin')
    const srv = mockServer(routes(admin(), { 'ui.last-workspace': 'admin' }))
    render(<App />)
    const user = userEvent.setup()
    const sw = await screen.findByRole('navigation', { name: 'Switch workspace' })
    expect(within(sw).getByRole('link', { name: 'Administration' })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('navigation', { name: 'Administration' })).toBeInTheDocument()
    await user.click(within(sw).getByRole('link', { name: 'My Bookmarks' }))
    await waitFor(() => expect(window.location.pathname).toBe('/dashboard'))
    await waitFor(() => expect(srv.find('PATCH', '/api/v1/me/settings').map((c) => c.body)).toEqual([{ 'ui.last-workspace': 'bookmarks' }]))
    expect(screen.getByRole('navigation', { name: 'Workspace' })).toBeInTheDocument()
  })

  it('does not rewrite the saved workspace when it already matches', async () => {
    go('/admin')
    const srv = mockServer(routes(admin(), { 'ui.last-workspace': 'admin' }))
    render(<App />)
    await screen.findByRole('navigation', { name: 'Administration' })
    await screen.findByRole('heading', { name: 'Server health' })
    expect(srv.find('PATCH', '/api/v1/me/settings')).toHaveLength(0)
  })

  it('sends a signed-out visitor to sign-in with the page kept as a deep link', async () => {
    go('/tags')
    mockServer({ ...routes(), 'GET /api/v1/auth/session': err(401, 'unauthenticated') })
    render(<App />)
    await waitFor(() => expect(window.location.pathname).toBe('/auth/login'))
    expect(new URLSearchParams(window.location.search).get('next')).toBe('/tags')
  })

  it('opens the phone menu with a button and closes it with Escape', async () => {
    mockServer(routes())
    render(<App />)
    const button = await screen.findByRole('button', { name: 'Menu' })
    expect(button).toHaveAttribute('aria-expanded', 'false')
    fireEvent.click(button)
    expect(screen.getByRole('button', { name: 'Close menu' })).toHaveAttribute('aria-expanded', 'true')
    fireEvent.keyDown(window, { key: 'Escape' })
    expect(screen.getByRole('button', { name: 'Menu' })).toHaveAttribute('aria-expanded', 'false')
  })

  it('shows an empty state when nothing is shared, and a separate Trash page', async () => {
    go('/shared')
    mockServer(routes())
    const { unmount } = render(<App />)
    expect(await screen.findByRole('heading', { name: 'Nothing is shared with you yet' })).toBeInTheDocument()
    unmount()
    go('/trash')
    render(<App />)
    expect(await screen.findByRole('heading', { level: 1, name: 'Trash' })).toBeInTheDocument()
    expect(await screen.findByText(/Trash is empty/i)).toBeInTheDocument()
  })
})

describe('interface styles', () => {
  beforeEach(() => go('/account?tab=appearance'))

  it('opens new accounts in Hybrid and reads an older theme as its style and accent', async () => {
    mockServer(routes())
    const { unmount } = render(<App />)
    await screen.findByRole('heading', { name: 'Appearance' })
    await waitFor(() => expect(document.documentElement.dataset.style).toBe('hybrid'))
    expect(screen.getByRole('radio', { name: /Hybrid/ })).toBeChecked()
    unmount()
    mockServer(routes(sessionState('bob', 'csrf-1', 8), { 'ui.theme': 'classic', 'ui.color-scheme': 'dark' }))
    render(<App />)
    await waitFor(() => expect(document.documentElement.dataset.style).toBe('clean'))
    expect(document.documentElement.dataset.accent).toBe('slate')
    expect(document.documentElement.dataset.scheme).toBe('dark')
  })

  it('saves style, colors, accent, transparency and motion separately', async () => {
    const srv = mockServer(routes())
    render(<App />)
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: 'Appearance' })
    await user.click(screen.getByRole('radio', { name: /Glass/ }))
    await waitFor(() => expect(document.documentElement.dataset.style).toBe('glass'))
    await user.click(screen.getByRole('radio', { name: 'Dark' }))
    await user.selectOptions(screen.getByLabelText('Accent'), 'warm')
    await user.click(screen.getByRole('checkbox', { name: /Reduce transparency/ }))
    await user.click(screen.getByRole('checkbox', { name: /Reduce motion/ }))
    await waitFor(() => expect(document.documentElement.dataset.reducedMotion).toBe('true'))
    expect(srv.find('PATCH', '/api/v1/me/settings').map((c) => c.body)).toEqual([
      { 'ui.style': 'glass' },
      { 'ui.color-scheme': 'dark' },
      { 'ui.accent': 'warm' },
      { 'ui.reduced-transparency': 'true' },
      { 'ui.reduced-motion': 'true' },
    ])
  })

  it('rolls back a style that could not be saved, but never undoes a newer choice', async () => {
    let failFirst!: (reply: { status: number; body: unknown }) => void
    let writes = 0
    mockServer({
      ...routes(),
      'PATCH /api/v1/me/settings': () => {
        writes++
        if (writes === 1) return new Promise((resolve) => { failFirst = resolve })
        if (writes === 3) return err(500, 'save_failed')
        return { status: 200, body: { settings: {} } }
      },
    })
    render(<App />)
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: 'Appearance' })
    await user.click(screen.getByRole('radio', { name: /Glass/ }))
    await user.click(screen.getByRole('radio', { name: /Clean/ }))
    await waitFor(() => expect(document.documentElement.dataset.style).toBe('clean'))
    failFirst({ status: 500, body: { error: { code: 'save_failed', message: 'save failed' } } })
    await new Promise((r) => setTimeout(r, 20))
    expect(document.documentElement.dataset.style).toBe('clean')
    await user.click(screen.getByRole('radio', { name: /Hybrid/ }))
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(document.documentElement.dataset.style).toBe('clean')
    expect(screen.getByRole('radio', { name: /Clean/ })).toBeChecked()
  })
})
