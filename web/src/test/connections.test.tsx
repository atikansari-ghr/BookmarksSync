import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'
import { App } from '../App'
import { diagnose, suggestedRules, type Connection } from '../components/AdminConnections'
import { go, mockServer, sessionState, type Route } from './server'

function adminSession() {
  const s = sessionState()
  s.user.isAdmin = true
  return s
}

const base: Connection = { client: '', peer: '', peerTrustedProxy: false, forwardedFor: '', realIp: '', country: '', decision: 'allowed', reason: '', rule: '', user: '', userAgent: '', category: 'api', lastStatus: 200, requests: 1, firstSeen: '2026-12-09T06:00:00Z', lastSeen: '2026-12-09T06:01:00Z' }
const allowed: Connection = { ...base, client: '100.90.128.2', peer: '10.0.0.1', peerTrustedProxy: true, forwardedFor: '100.90.128.2', reason: 'trusted_rule', rule: '100.90.128.0/24', user: 'alice', userAgent: 'Floccus', category: 'sync', requests: 12 }
const viaUntrusted: Connection = { ...base, client: '192.168.5.9', peer: '192.168.5.9', forwardedFor: '198.51.100.7', decision: 'denied_network', reason: 'unknown_country_denied', lastStatus: 403, requests: 3 }
const tunnelDenied: Connection = { ...base, client: '100.90.128.2', peer: '100.90.128.2', decision: 'denied_network', reason: 'unknown_country_denied', lastStatus: 403 }

function routes(): Record<string, Route> {
  return {
    'GET /api/v1/auth/session': { status: 200, body: adminSession() },
    'GET /api/v1/me/settings': { status: 200, body: { settings: {} } },
    'GET /api/v1/admin/users': { status: 200, body: { users: [], hasMore: false } },
    'GET /api/v1/admin/security/connections': { status: 200, body: { items: [allowed, viaUntrusted, tunnelDenied], since: '2026-12-09T05:00:00Z', capacity: 500, trustedProxies: ['10.0.0.1/32'], yourAddress: '203.0.113.50' } },
  }
}

describe('admin connections view', () => {
  beforeEach(() => go('/admin/security#connections'))

  it('lists allowed and refused connections and filters them', async () => {
    mockServer(routes())
    render(<App />)
    const section = (await screen.findByRole('heading', { name: 'Connections' })).closest('section')!
    const list = await within(section).findByRole('list')
    expect(within(list).getAllByRole('listitem')).toHaveLength(3)
    expect(within(list).getByText('alice')).toBeInTheDocument()
    expect(within(list).getByText(/Trusted network rule · 100.90.128.0\/24/)).toBeInTheDocument()
    expect(within(section).getByText('10.0.0.1/32')).toBeInTheDocument()
    expect(within(list).getByText(/is not a trusted proxy, so the server judged the proxy address/)).toBeInTheDocument()
    expect(within(list).getByRole('button', { name: 'Copy trust rule 100.90.128.2/32' })).toBeInTheDocument()
    expect(within(list).getByRole('button', { name: 'Copy trusted-proxy setting' })).toBeInTheDocument()

    const user = userEvent.setup()
    await user.click(within(section).getByRole('radio', { name: 'Refused (2)' }))
    expect(within(section).getAllByRole('listitem')).toHaveLength(2)
    await user.click(within(section).getByRole('radio', { name: 'Allowed (1)' }))
    expect(within(section).getAllByRole('listitem')).toHaveLength(1)
    await user.click(within(section).getByRole('button', { name: 'Details' }))
    expect(within(section).getByText('Floccus')).toBeInTheDocument()
  })
})

describe('connection diagnosis helpers', () => {
  it('suggests host and /24 rules', () => {
    expect(suggestedRules('100.90.128.2')).toEqual(['100.90.128.2/32', '100.90.128.0/24'])
    expect(suggestedRules('2001:db8::1')).toEqual(['2001:db8::1/128'])
    expect(suggestedRules('')).toEqual([])
  })
  it('explains tunnel addresses without a country', () => {
    expect(diagnose(tunnelDenied, [])[0]).toMatch(/private or tunnel \(CGNAT/)
  })
  it('explains a trusted proxy that omits X-Forwarded-For', () => {
    expect(diagnose({ ...base, peer: '10.0.0.1', peerTrustedProxy: true, decision: 'denied_network', reason: 'client_address_unresolved' }, ['10.0.0.1/32'])[0]).toMatch(/sent no usable X-Forwarded-For/)
  })
})
