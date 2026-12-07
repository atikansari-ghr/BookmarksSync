import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { App } from '../App'
import { MAX_REMEMBERED, REMEMBERED_KEY, forgetAccount, initials, loadRemembered, rememberAccount } from '../remembered'
import { err, go, mockServer, sessionState } from './server'
import { memoryStorage } from './setup'

const hintA = 'A'.repeat(43)
const hintB = 'B'.repeat(43)

const base = () => ({
  'GET /api/v1/version': { status: 200, body: { version: '0.4.2', commit: 'abc', build_date: '' } },
  'GET /api/v1/auth/session': err(401, 'unauthenticated'),
  'GET /api/v1/auth/oidc/providers': { status: 200, body: { providers: [] } },
  'GET /api/v1/auth/sessions': { status: 200, body: { sessions: [] } },
})

const remembered = (over: Record<string, unknown> = {}) => ({
  status: 200,
  body: { accountHint: hintA, username: 'alice', fullName: 'Alice Example', hasPasskey: true, ...over },
})

function stored(): unknown[] {
  const raw = memoryStorage.get(`local:${REMEMBERED_KEY}`)
  return raw ? JSON.parse(raw) : []
}

function stubPasskey(get = vi.fn(async () => ({
  id: 'cred', rawId: new Uint8Array([1]).buffer, type: 'public-key',
  response: { authenticatorData: new Uint8Array([2]).buffer, clientDataJSON: new Uint8Array([3]).buffer, signature: new Uint8Array([4]).buffer },
  getClientExtensionResults: () => ({}),
}))) {
  vi.stubGlobal('PublicKeyCredential', function PublicKeyCredential() {})
  Object.defineProperty(navigator, 'credentials', { value: { get, create: vi.fn() }, configurable: true })
  return get
}

const begin = { status: 200, body: { flowId: 'pk-flow', options: { publicKey: { challenge: 'AQID', rpId: 'bookmarks.test', userVerification: 'required' } } } }

async function signInWithPassword(remember: boolean) {
  const user = userEvent.setup()
  await user.type(await screen.findByLabelText('Username'), 'alice')
  await user.type(screen.getByLabelText('Password'), 'correct horse battery')
  if (remember) await user.click(screen.getByLabelText('Remember this account on this browser'))
  await user.click(screen.getByRole('button', { name: /^Sign in$/ }))
  await waitFor(() => expect(window.location.pathname).toBe('/dashboard'))
}

describe('remembered account picker', () => {
  beforeEach(() => go('/auth/login'))

  it('shows the ordinary sign-in on a fresh browser and remembers nothing without opt-in', async () => {
    const srv = mockServer({ ...base(), 'POST /api/v1/auth/login': { status: 200, body: sessionState() }, 'GET /api/v1/auth/remembered-account': remembered() })
    render(<App />)
    expect(screen.queryByRole('list', { name: /remembered/i })).not.toBeInTheDocument()
    await signInWithPassword(false)
    expect(srv.find('GET', '/api/v1/auth/remembered-account')).toHaveLength(0)
    expect(stored()).toEqual([])
  })

  it('remembers only minimal display data after an opted-in password sign-in', async () => {
    mockServer({ ...base(), 'POST /api/v1/auth/login': { status: 200, body: sessionState() }, 'GET /api/v1/auth/remembered-account': remembered() })
    render(<App />)
    await signInWithPassword(true)
    const list = stored() as Record<string, unknown>[]
    expect(list).toHaveLength(1)
    expect(Object.keys(list[0]).sort()).toEqual(['fullName', 'hasPasskey', 'hint', 'lastUsed', 'username'])
    expect(list[0]).toMatchObject({ hint: hintA, username: 'alice', fullName: 'Alice Example', hasPasskey: true })
    const everything = [...memoryStorage.values()].join('\n')
    expect(everything).not.toContain('correct horse battery')
    expect(everything).not.toContain('csrf-1')
  })

  it('remembers after a second-factor sign-in when the box was ticked', async () => {
    mockServer({
      ...base(),
      'POST /api/v1/auth/login': { status: 202, body: { status: 'second_factor_required', flowId: 'flow', methods: ['totp', 'recoveryCode'] } },
      'POST /api/v1/auth/login/second-factor': { status: 200, body: sessionState() },
      'GET /api/v1/auth/remembered-account': remembered(),
    })
    render(<App />)
    const user = userEvent.setup()
    await user.type(await screen.findByLabelText('Username'), 'alice')
    await user.type(screen.getByLabelText('Password'), 'pw')
    await user.click(screen.getByLabelText('Remember this account on this browser'))
    await user.click(screen.getByRole('button', { name: /^Sign in$/ }))
    await user.type(await screen.findByLabelText('Authentication code'), '123456')
    await user.click(screen.getByRole('button', { name: 'Verify' }))
    await waitFor(() => expect(window.location.pathname).toBe('/dashboard'))
    expect(stored()).toHaveLength(1)
    expect(memoryStorage.has('session:bookmarksync.rememberIntent')).toBe(false)
  })

  it('does not remember a restricted enrollment session', async () => {
    const srv = mockServer({ ...base(), 'POST /api/v1/auth/login': { status: 200, body: { ...sessionState(), passwordChangeRequired: true } }, 'GET /api/v1/auth/remembered-account': remembered() })
    render(<App />)
    const user = userEvent.setup()
    await user.type(await screen.findByLabelText('Username'), 'alice')
    await user.type(screen.getByLabelText('Password'), 'temporary')
    await user.click(screen.getByLabelText('Remember this account on this browser'))
    await user.click(screen.getByRole('button', { name: /^Sign in$/ }))
    await waitFor(() => expect(srv.find('POST', '/api/v1/auth/login')).toHaveLength(1))
    await new Promise((r) => setTimeout(r, 20))
    expect(srv.find('GET', '/api/v1/auth/remembered-account')).toHaveLength(0)
    expect(stored()).toEqual([])
  })

  it('signs in a remembered account with its own passkey', async () => {
    rememberAccount({ hint: hintA, username: 'alice', fullName: 'Alice Example', hasPasskey: true })
    const get = stubPasskey()
    const srv = mockServer({
      ...base(),
      'POST /api/v1/auth/passkey/login/begin': begin,
      'POST /api/v1/auth/passkey/login/finish': { status: 200, body: sessionState() },
      'GET /api/v1/auth/remembered-account': remembered({ username: 'alice2', fullName: 'Alice Renamed' }),
    })
    render(<App />)
    const user = userEvent.setup()
    expect(await screen.findByRole('list', { name: 'Accounts remembered on this browser' })).toBeInTheDocument()
    expect(screen.getByText(/Anyone who uses this browser profile can see these accounts/)).toBeInTheDocument()
    expect(screen.queryByLabelText('Password')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Sign in as Alice Example (alice)' }))
    await waitFor(() => expect(window.location.pathname).toBe('/dashboard'))
    expect(get).toHaveBeenCalledTimes(1)
    expect(srv.find('POST', '/api/v1/auth/passkey/login/begin')[0].body).toEqual({ accountHint: hintA })
    // Display details refresh after the sign-in (a rename shows up next time).
    expect(stored()).toMatchObject([{ hint: hintA, username: 'alice2', fullName: 'Alice Renamed' }])
  })

  it('offers the password when the passkey fails, and keeps the account remembered', async () => {
    rememberAccount({ hint: hintA, username: 'alice', fullName: '', hasPasskey: true })
    stubPasskey()
    const srv = mockServer({
      ...base(),
      'POST /api/v1/auth/passkey/login/begin': begin,
      'POST /api/v1/auth/passkey/login/finish': err(401, 'invalid_passkey', 'passkey sign-in failed'),
      'POST /api/v1/auth/login': { status: 200, body: sessionState() },
      'GET /api/v1/auth/remembered-account': remembered({ fullName: '' }),
    })
    render(<App />)
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Sign in as alice' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('That passkey could not sign you in as alice.')
    await user.click(screen.getByRole('button', { name: 'Use your password instead' }))
    expect(screen.getByLabelText('Username')).toHaveValue('alice')
    await waitFor(() => expect(screen.getByLabelText('Password')).toHaveFocus())
    await user.type(screen.getByLabelText('Password'), 'pw')
    await user.click(screen.getByRole('button', { name: /^Sign in$/ }))
    await waitFor(() => expect(window.location.pathname).toBe('/dashboard'))
    expect(srv.find('POST', '/api/v1/auth/login')[0].body).toEqual({ username: 'alice', password: 'pw' })
    expect(stored()).toHaveLength(1)
  })

  it('goes to the password form for a remembered account without a passkey', async () => {
    rememberAccount({ hint: hintA, username: 'alice', fullName: '', hasPasskey: false })
    stubPasskey()
    const srv = mockServer(base())
    render(<App />)
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Sign in as alice' }))
    expect(screen.getByLabelText('Username')).toHaveValue('alice')
    expect(srv.find('POST', '/api/v1/auth/passkey/login/begin')).toHaveLength(0)
  })

  it('forgets an account on this browser only, and switches to another account', async () => {
    rememberAccount({ hint: hintA, username: 'alice', fullName: '', hasPasskey: true }, 1)
    rememberAccount({ hint: hintB, username: 'bob', fullName: 'Bob Builder', hasPasskey: true }, 2)
    const srv = mockServer(base())
    render(<App />)
    const user = userEvent.setup()
    const items = await screen.findAllByRole('button', { name: /^Sign in as/ })
    expect(items.map((b) => b.getAttribute('aria-label'))).toEqual(['Sign in as Bob Builder (bob)', 'Sign in as alice'])
    await user.click(screen.getByRole('button', { name: 'Forget Bob Builder on this browser' }))
    expect(screen.queryByText('Bob Builder')).not.toBeInTheDocument()
    expect((stored() as { username: string }[]).map((a) => a.username)).toEqual(['alice'])
    // No server call forgets anything: the account and passkeys stay.
    expect(srv.calls.filter((c) => c.method !== 'GET')).toHaveLength(0)
    // Another account: the Password tab; the Passkey tab goes back to the remembered list.
    await user.click(screen.getByRole('tab', { name: 'Password' }))
    expect(screen.getByLabelText('Username')).toHaveValue('')
    await user.click(screen.getByRole('tab', { name: 'Passkey' }))
    await user.click(screen.getByRole('button', { name: 'Forget alice on this browser' }))
    expect(await screen.findByLabelText('Username')).toBeInTheDocument()
    expect(memoryStorage.has(`local:${REMEMBERED_KEY}`)).toBe(false)
  })

  it('keeps sign-in working when browser storage is unavailable', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new DOMException('denied', 'SecurityError') })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new DOMException('denied', 'QuotaExceededError') })
    mockServer({ ...base(), 'POST /api/v1/auth/login': { status: 200, body: sessionState() }, 'GET /api/v1/auth/remembered-account': remembered() })
    render(<App />)
    await signInWithPassword(true)
  })
})

describe('remembered account storage', () => {
  it('caps the list and evicts the least recently used entry', () => {
    for (let i = 0; i < MAX_REMEMBERED + 2; i++) {
      rememberAccount({ hint: String(i).padStart(43, 'x'), username: `user${i}`, fullName: '', hasPasskey: false }, 1000 + i)
    }
    const list = loadRemembered()
    expect(list).toHaveLength(MAX_REMEMBERED)
    expect(list[0].username).toBe(`user${MAX_REMEMBERED + 1}`)
    expect(list.map((a) => a.username)).not.toContain('user0')
    expect(list.map((a) => a.username)).not.toContain('user1')
    // Signing in again moves an entry to the front instead of duplicating it.
    rememberAccount({ hint: String(5).padStart(43, 'x'), username: 'user5', fullName: '', hasPasskey: false }, 5000)
    expect(loadRemembered()[0].username).toBe('user5')
    expect(loadRemembered()).toHaveLength(MAX_REMEMBERED)
  })

  it('ignores malformed stored data', () => {
    memoryStorage.set(`local:${REMEMBERED_KEY}`, JSON.stringify([{ hint: 'short', username: 'x' }, { hint: hintA, username: 'ok', password: 'leak' }, 'junk']))
    const list = loadRemembered()
    expect(list).toHaveLength(1)
    expect(list[0]).not.toHaveProperty('password')
    memoryStorage.set(`local:${REMEMBERED_KEY}`, '{not json')
    expect(loadRemembered()).toEqual([])
    expect(forgetAccount(hintA)).toEqual([])
  })

  it('draws initials from the full name or the login name', () => {
    expect(initials({ fullName: 'Alice van Example', username: 'alice' })).toBe('AE')
    expect(initials({ fullName: '', username: 'bob.builder' })).toBe('BB')
    expect(initials({ fullName: '', username: 'carol' })).toBe('C')
  })
})

describe('remembered account thumbnails', () => {
  const hint = 'A'.repeat(43)
  const thumb = 'data:image/jpeg;base64,' + 'QUJD'.repeat(20)
  it('keeps a valid local thumbnail, replaces or removes it, and drops anything else', () => {
    rememberAccount({ hint, username: 'alice', fullName: 'Alice', hasPasskey: true, photo: thumb })
    expect(loadRemembered()[0].photo).toBe(thumb)
    rememberAccount({ hint, username: 'alice', fullName: 'Alice', hasPasskey: true })
    expect(loadRemembered()[0].photo).toBe(thumb)
    rememberAccount({ hint, username: 'alice', fullName: 'Alice', hasPasskey: true, photo: null })
    expect(loadRemembered()[0].photo).toBeUndefined()
    for (const bad of ['https://evil.example/x.png', 'data:image/svg+xml;base64,PHN2Zz4=', 'data:image/jpeg;base64,' + 'A'.repeat(50_000)]) {
      rememberAccount({ hint, username: 'alice', fullName: 'Alice', hasPasskey: true, photo: bad })
      expect(loadRemembered()[0].photo).toBeUndefined()
    }
  })
})
