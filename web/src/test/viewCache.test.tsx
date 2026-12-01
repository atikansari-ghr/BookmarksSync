import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { App } from '../App'
import { MAX_ENTRIES, MAX_WEIGHT, ownerKey, ViewCache, viewCache } from '../viewCache'
import { err, go, mockServer, sessionState, type Call, type Reply } from './server'
import { fakeWorkspace } from './workspace'

const tree = () => screen.getByRole('tree', { name: 'Folders' })
const rows = () => within(screen.getByRole('list', { name: 'Bookmarks' })).getAllByRole('listitem').map((li) => li.querySelector('.bm-title')?.textContent)

function deferred() {
  let resolve!: (r: Reply) => void
  const promise = new Promise<Reply>((r) => (resolve = r))
  return { promise, resolve }
}

describe('ViewCache', () => {
  const t0 = { user: { id: 1, isAdmin: false }, session: { id: 7 } }

  it('keys entries to one session and role', () => {
    const c = new ViewCache()
    c.bind(ownerKey(t0))
    expect(c.set('private', 'tree', ['a'], c.ticket('private'))).toBe(true)
    c.bind(ownerKey(t0))
    expect(c.get('private', 'tree')?.data).toEqual(['a'])
    // Another account, another session of the same account, or a role change: empty.
    for (const other of [
      { user: { id: 2, isAdmin: false }, session: { id: 7 } },
      { user: { id: 1, isAdmin: false }, session: { id: 8 } },
      { user: { id: 1, isAdmin: true }, session: { id: 7 } },
    ]) {
      c.bind(ownerKey(t0))
      c.set('private', 'tree', ['a'], c.ticket('private'))
      c.bind(ownerKey(other))
      expect(c.get('private', 'tree')).toBeUndefined()
    }
    c.bind('')
    expect(c.set('private', 'tree', ['x'], c.ticket('private'))).toBe(false)
  })

  it('discards responses that were in flight across sign-out, switch or a newer change', () => {
    const c = new ViewCache()
    c.bind(ownerKey(t0))
    const before = c.ticket('private')
    c.clear()
    expect(c.set('private', 'list|0', [1], before)).toBe(false)
    const read = c.ticket('private')
    c.mutated('private')
    expect(c.set('private', 'list|0', [1], read)).toBe(false)
    expect(c.set('private', 'list|0', [2], c.ticket('private'))).toBe(true)
    // Other scopes are unaffected by a change elsewhere.
    const share = c.ticket('share-4')
    c.mutated('private')
    expect(c.set('share-4', 'tree', [3], share)).toBe(true)
  })

  it('mutations drop content but keep view state; dropScope drops everything of one share', () => {
    const c = new ViewCache()
    c.bind(ownerKey(t0))
    c.set('private', 'view|bookmarks', { selectedId: 3 }, c.ticket('private'))
    c.set('private', 'list|3', [1], c.ticket('private'))
    c.set('share-4', 'tree', [1], c.ticket('share-4'))
    c.set('share-5', 'tree', [1], c.ticket('share-5'))
    c.mutated('private')
    expect(c.get('private', 'list|3')).toBeUndefined()
    expect(c.get('private', 'view|bookmarks')).toBeDefined()
    c.dropScope('share-4')
    expect(c.get('share-4', 'tree')).toBeUndefined()
    expect(c.get('share-5', 'tree')).toBeDefined()
  })

  it('stays within its entry and weight bounds, evicting the least recently used', () => {
    const c = new ViewCache()
    c.bind(ownerKey(t0))
    for (let i = 0; i < MAX_ENTRIES + 20; i++) c.set('private', `list|${i}`, i, c.ticket('private'))
    expect(c.size).toBe(MAX_ENTRIES)
    expect(c.get('private', 'list|0')).toBeUndefined()
    expect(c.get('private', `list|${MAX_ENTRIES + 19}`)).toBeDefined()
    c.set('private', 'big', 'x', c.ticket('private'), MAX_WEIGHT - 10)
    c.set('private', 'big2', 'y', c.ticket('private'), 500)
    expect(c.totalWeight).toBeLessThanOrEqual(MAX_WEIGHT)
    expect(c.get('private', 'big2')).toBeDefined()
  })
})

describe('safe cached return', () => {
  beforeEach(() => go('/bookmarks'))

  async function openWork(user: ReturnType<typeof userEvent.setup>) {
    await screen.findByRole('tree', { name: 'Folders' })
    await user.click(await within(tree()).findByRole('treeitem', { name: 'Work' }))
    await screen.findByText('GitHub', { selector: '.bm-title' })
  }

  async function leaveAndReturn(user: ReturnType<typeof userEvent.setup>) {
    await user.click(screen.getByRole('link', { name: 'Tags' }))
    await screen.findByRole('heading', { name: 'Tags', level: 1 })
    await user.click(screen.getByRole('link', { name: 'Bookmarks' }))
  }

  it('returns to the saved folder at once, then revalidates in the background', async () => {
    const ws = fakeWorkspace()
    const srv = mockServer(ws.routes)
    render(<App />)
    const user = userEvent.setup()
    await openWork(user)
    await user.click(screen.getByRole('button', { name: 'Grid view' }))

    // The next revalidation is held so the saved view can be observed.
    const hold = deferred()
    const list = ws.routes['GET /api/v1/bookmarks'] as (c: Call) => Reply
    srv.set('GET /api/v1/bookmarks', (c) => hold.promise.then(() => list(c)))
    ws.state.bookmarks.push({ id: 50, url: 'https://new.example', title: 'Synced elsewhere', tags: [], folders: [11], favorite: false })
    ws.state.order.get(11)?.push({ type: 'bookmark', id: 50 })
    await leaveAndReturn(user)

    // No blank loader: the folder, its rows and the layout come back immediately.
    expect(screen.queryByText('Loading your folders…')).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Work', level: 2 })).toBeInTheDocument()
    expect(rows()).toEqual(['GitHub', 'Debian', 'Proxmox'])
    expect(screen.getByRole('button', { name: 'Grid view' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByTestId('sync-status')).toHaveTextContent('Updating')

    hold.resolve({ status: 200 })
    await screen.findByText('Synced elsewhere', { selector: '.bm-title' })
    await waitFor(() => expect(screen.queryByTestId('sync-status')).not.toBeInTheDocument())
  })

  it('says when a refresh failed instead of showing an empty folder', async () => {
    const ws = fakeWorkspace()
    const srv = mockServer(ws.routes)
    render(<App />)
    const user = userEvent.setup()
    await openWork(user)
    srv.set('GET /api/v1/bookmarks', err(503, 'unavailable', 'service unavailable'))
    await leaveAndReturn(user)
    expect(await screen.findByText(/Couldn’t refresh/)).toBeInTheDocument()
    expect(rows()).toEqual(['GitHub', 'Debian', 'Proxmox'])
    expect(screen.queryByText('No bookmarks here yet.')).not.toBeInTheDocument()
    srv.set('GET /api/v1/bookmarks', ws.routes['GET /api/v1/bookmarks'])
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(screen.queryByTestId('sync-status')).not.toBeInTheDocument())
  })

  it('clears saved views on sign-out so the next account never sees them', async () => {
    const ws = fakeWorkspace()
    const srv = mockServer({ ...ws.routes, 'POST /api/v1/auth/logout': { status: 204 } })
    render(<App />)
    const user = userEvent.setup()
    await openWork(user)
    expect(viewCache.size).toBeGreaterThan(0)
    srv.set('GET /api/v1/auth/session', err(401, 'unauthenticated'))
    await user.click(screen.getByRole('button', { name: 'Sign out' }))
    await waitFor(() => expect(window.location.pathname).toBe('/auth/login'))
    expect(viewCache.size).toBe(0)
    expect(viewCache.boundTo).toBe('')
    // A different account signs in; its first view is a cold load from the server.
    srv.set('GET /api/v1/auth/session', { status: 200, body: { ...sessionState('bob', 'csrf-2', 9), user: { id: 2, username: 'bob', isAdmin: false } } })
    expect(viewCache.get('private', 'tree')).toBeUndefined()
  })

  it('discards a response that arrives after sign-out', async () => {
    const ws = fakeWorkspace()
    const hold = deferred()
    const srv = mockServer({ ...ws.routes, 'POST /api/v1/auth/logout': { status: 204 } })
    render(<App />)
    const user = userEvent.setup()
    await screen.findByRole('tree', { name: 'Folders' })
    srv.set('GET /api/v1/bookmarks', () => hold.promise)
    await user.click(within(tree()).getByRole('treeitem', { name: 'Work' }))
    srv.set('GET /api/v1/auth/session', err(401, 'unauthenticated'))
    await user.click(screen.getByRole('button', { name: 'Sign out' }))
    await waitFor(() => expect(window.location.pathname).toBe('/auth/login'))
    await act(async () => hold.resolve({ status: 200, body: { items: ws.state.bookmarks, page: 0, limit: 200, hasMore: false } }))
    expect(viewCache.size).toBe(0)
  })

  it('a 401 clears every saved view', async () => {
    const ws = fakeWorkspace()
    const srv = mockServer(ws.routes)
    render(<App />)
    const user = userEvent.setup()
    await openWork(user)
    srv.set('GET /api/v1/folders', err(401, 'unauthenticated'))
    srv.set('GET /api/v1/bookmarks', err(401, 'unauthenticated'))
    await act(async () => {
      fireEvent(window, new Event('focus'))
    })
    await leaveAndReturn(user)
    await waitFor(() => expect(viewCache.get('private', 'tree')).toBeUndefined())
  })

  it('drops a shared folder whose access was revoked', async () => {
    const share = { id: 4, folderId: 77, folderTitle: 'Team links', mode: 'view', owner: 'carol' }
    const ws = fakeWorkspace({ shares: [share] })
    const srv = mockServer(ws.routes)
    render(<App />)
    const user = userEvent.setup()
    await screen.findByRole('tree', { name: 'Folders' })
    await user.click(screen.getByRole('button', { name: /Team links/ }))
    await screen.findByText('GitHub', { selector: '.bm-title' })
    expect(viewCache.get('share-4', 'tree')).toBeDefined()

    srv.set('GET /api/v1/folders', err(404, 'not_found', 'resource not found'))
    srv.set('GET /api/v1/bookmarks', err(404, 'not_found', 'resource not found'))
    await leaveAndReturn(user)
    await screen.findByText(/could not be loaded/)
    expect(screen.queryByText('GitHub', { selector: '.bm-title' })).not.toBeInTheDocument()
    expect(viewCache.get('share-4', 'tree')).toBeUndefined()
  })

  it('a change in another tab of the same session is picked up on focus', async () => {
    const ws = fakeWorkspace()
    mockServer(ws.routes)
    render(<App />)
    const user = userEvent.setup()
    await openWork(user)
    ws.state.bookmarks.push({ id: 51, url: 'https://sync.example', title: 'From Floccus', tags: [], folders: [11], favorite: false })
    ws.state.order.get(11)?.push({ type: 'bookmark', id: 51 })
    const now = Date.now()
    const spy = vi.spyOn(Date, 'now').mockReturnValue(now + 20_000)
    await act(async () => {
      fireEvent(window, new Event('focus'))
    })
    await screen.findByText('From Floccus', { selector: '.bm-title' })
    spy.mockRestore()
  })
})
