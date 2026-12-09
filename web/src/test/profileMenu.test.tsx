import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'
import { App } from '../App'
import { go, mockServer, sessionState, type Route } from './server'

function routes(): Record<string, Route> {
  return {
    'GET /api/v1/auth/session': { status: 200, body: sessionState() },
    'GET /api/v1/me': { status: 200, body: { id: 2, username: 'sam', fullName: 'Sam Lee', email: null, isAdmin: false, createdAt: '2026-11-01T12:00:00Z', photoUrl: null } },
    'GET /api/v1/me/settings': { status: 200, body: { settings: {} } },
    'GET /api/v1/auth/oidc/providers': { status: 200, body: { providers: [] } },
    'GET /api/v1/auth/sessions': { status: 200, body: { sessions: [] } },
    'GET /api/v1/auth/passkeys': { status: 200, body: { passkeys: [] } },
    'GET /api/v1/auth/totp': { status: 200, body: { enabled: false, recoveryCodesRemaining: 0 } },
    'GET /api/v1/me/tokens': { status: 200, body: { tokens: [] } },
    'GET /api/v1/me/connections': { status: 200, body: { connections: [] } },
    'GET /api/v1/me/alerts?limit=5': { status: 200, body: { items: [], unreadCount: 0 } },
    'POST /api/v1/auth/logout': { status: 204 },
  }
}

describe('account menu under the header picture', () => {
  beforeEach(() => go('/account'))

  it('opens My profile, Appearance, Help and Sign out from the picture', async () => {
    mockServer(routes())
    const user = userEvent.setup()
    render(<App />)
    const button = await screen.findByRole('button', { name: /Account menu for/ })
    expect(button).toHaveAttribute('aria-haspopup', 'menu')
    expect(button).toHaveAttribute('aria-expanded', 'false')
    await user.click(button)
    const menu = screen.getByRole('menu', { name: 'Account' })
    expect(within(menu).getAllByRole('menuitem').map((i) => i.textContent)).toEqual(['My profile', 'Appearance', 'Help', 'Sign out'])
    expect(within(menu).getByRole('separator')).toBeInTheDocument()
    expect(within(menu).getByRole('menuitem', { name: 'Help' })).toHaveAttribute('href', '/help')
  })

  it('moves with the arrow keys and closes with Escape, returning focus', async () => {
    mockServer(routes())
    const user = userEvent.setup()
    render(<App />)
    const button = await screen.findByRole('button', { name: /Account menu for/ })
    button.focus()
    await user.keyboard('{ArrowDown}')
    const menu = screen.getByRole('menu', { name: 'Account' })
    expect(within(menu).getByRole('menuitem', { name: 'My profile' })).toHaveFocus()
    await user.keyboard('{ArrowDown}')
    expect(within(menu).getByRole('menuitem', { name: 'Appearance' })).toHaveFocus()
    await user.keyboard('{End}')
    expect(within(menu).getByRole('menuitem', { name: 'Sign out' })).toHaveFocus()
    await user.keyboard('{ArrowDown}')
    expect(within(menu).getByRole('menuitem', { name: 'My profile' })).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('menu')).toBeNull()
    expect(button).toHaveFocus()
  })

  it('closes on a click outside', async () => {
    mockServer(routes())
    const user = userEvent.setup()
    render(<App />)
    await user.click(await screen.findByRole('button', { name: /Account menu for/ }))
    expect(screen.getByRole('menu')).toBeInTheDocument()
    await user.click(screen.getByRole('heading', { level: 1 }))
    expect(screen.queryByRole('menu')).toBeNull()
  })

  it('switches to the Appearance tab when the account page is already open', async () => {
    mockServer(routes())
    const user = userEvent.setup()
    render(<App />)
    await user.click(await screen.findByRole('button', { name: /Account menu for/ }))
    await user.click(screen.getByRole('menuitem', { name: 'Appearance' }))
    await waitFor(() => expect(screen.getByRole('tab', { name: 'Appearance' })).toHaveAttribute('aria-selected', 'true'))
    expect(window.location.search).toBe('?tab=appearance')
    await user.click(screen.getByRole('button', { name: /Account menu for/ }))
    await user.click(screen.getByRole('menuitem', { name: 'My profile' }))
    await waitFor(() => expect(screen.getByRole('tab', { name: 'Security' })).toHaveAttribute('aria-selected', 'true'))
  })

  it('signs out from the menu', async () => {
    const api = mockServer(routes())
    const user = userEvent.setup()
    render(<App />)
    await user.click(await screen.findByRole('button', { name: /Account menu for/ }))
    api.set('GET /api/v1/auth/session', { status: 401, body: { error: 'unauthenticated' } })
    await user.click(screen.getByRole('menuitem', { name: 'Sign out' }))
    await waitFor(() => expect(api.find('POST', '/api/v1/auth/logout')).toHaveLength(1))
    await waitFor(() => expect(window.location.pathname).toBe('/auth/login'))
  })
})
