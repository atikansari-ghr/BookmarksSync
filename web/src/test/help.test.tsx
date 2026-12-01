import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { readFileSync } from 'node:fs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { App } from '../App'
import { MARGIN, place } from '../help/overlay'
import { parseMarkdown } from '../help/markdown'
import { SCREEN_HELP, TOURS } from '../help/tours'
import { ICON_NAMES } from '../help/icons'
import { go, mockServer, sessionState, type Route } from './server'
import { fakeWorkspace } from './workspace'

const userArticle = {
  article: { audience: 'user', slug: 'bookmarks', title: 'Organize, search and favorite bookmarks', summary: 'Browse folders.', icon: 'bookmark', order: 30, screen: '/bookmarks', tour: 'bookmarks-basics' },
  body: '# Organize, search and favorite bookmarks\n\n## Add and edit\n\n- **New bookmark** adds one.\n- See [Trash](user/trash).\n\n> **Warning:** Careful <script>alert(1)</script>\n\n![Bookmarks page](images/bookmarks.png)\n_The bookmarks page._\n\n```sh\nbookmarksync --help\n```\n',
  related: [{ audience: 'user', slug: 'trash', title: 'Trash and restoring items' }],
}
const index = (admin: boolean) => ({
  admin,
  articles: [
    { audience: 'user', slug: 'bookmarks', title: 'Organize, search and favorite bookmarks', summary: 'Browse folders.', icon: 'bookmark', order: 30 },
    ...(admin ? [{ audience: 'admin', slug: 'users', title: 'Users, invitations and roles', summary: 'Add accounts.', icon: 'users', order: 10 }] : []),
  ],
})

function helpRoutes(session = sessionState(), settings: Record<string, string> = { 'ui.help-intro-dismissed': 'true' }): Record<string, Route> {
  return {
    'GET /api/v1/auth/session': { status: 200, body: session },
    'GET /api/v1/me/settings': { status: 200, body: { settings } },
    'PATCH /api/v1/me/settings': { status: 200, body: { settings: {} } },
    'GET /api/v1/me': { status: 200, body: { id: 1, username: session.user.username, fullName: 'Atik Ansari', email: null, isAdmin: session.user.isAdmin, createdAt: '2026-11-01T00:00:00Z' } },
    'GET /api/v1/help': { status: 200, body: index(session.user.isAdmin) },
    'GET /api/v1/help/search': (c) => ({ status: 200, body: { results: c.query.get('q') === 'trash' ? [{ audience: 'user', slug: 'trash', title: 'Trash and restoring items', summary: 'Restore items.', icon: 'trash', snippet: 'Deleting a bookmark moves it to Trash.' }] : [] } }),
    'GET /api/v1/help/user/articles/bookmarks': { status: 200, body: userArticle },
    'GET /api/v1/me/alerts': { status: 200, body: { items: [], unread: 0, nextBefore: null } },
  }
}

describe('help content rendering', () => {
  it('parses the guide subset without ever producing markup from text', () => {
    const blocks = parseMarkdown(userArticle.body)
    expect(blocks.map((b) => b.kind)).toEqual(['heading', 'heading', 'list', 'callout', 'image', 'code'])
    expect(blocks[3]).toMatchObject({ kind: 'callout', tone: 'warning' })
    expect(blocks[4]).toMatchObject({ kind: 'image', alt: 'Bookmarks page', caption: 'The bookmarks page.' })
  })

  it('places overlays inside the viewport, flipping and shifting near edges', () => {
    const vp = { width: 400, height: 300 }
    const size = { width: 200, height: 100 }
    // Room below: stays below.
    expect(place({ top: 20, left: 100, width: 40, height: 20 }, size, vp, 'bottom').side).toBe('bottom')
    // No room below: flips above.
    const flipped = place({ top: 250, left: 100, width: 40, height: 20 }, size, vp, 'bottom')
    expect(flipped.side).toBe('top')
    expect(flipped.top + 100).toBeLessThanOrEqual(250)
    // Near the right edge: shifted left to keep the margin.
    const shifted = place({ top: 20, left: 380, width: 16, height: 16 }, size, vp, 'bottom')
    expect(shifted.left + 200).toBeLessThanOrEqual(vp.width - MARGIN)
    expect(shifted.left).toBeGreaterThanOrEqual(MARGIN)
    // A box wider than the screen is limited to the visible width.
    const narrow = place({ top: 20, left: 10, width: 16, height: 16 }, { width: 900, height: 80 }, { width: 320, height: 600 }, 'bottom')
    expect(narrow.maxWidth).toBe(320 - 2 * MARGIN)
  })
})

describe('route and target inventory', () => {
  const sources = ['pages/OrganizerPage.tsx', 'sections/Profile.tsx', 'pages/SecurityPage.tsx', 'sections/Connections.tsx', 'components/AdminUsers.tsx', 'components/AdminNetworkPolicy.tsx', 'pages/AdminPage.tsx', 'help/HelpPage.tsx']
    .map((f) => readFileSync(`${process.cwd()}/src/${f}`, 'utf8')).join('\n')
  const workspacePages = readFileSync(`${process.cwd()}/../internal/webui/webui.go`, 'utf8')

  it('points every walkthrough step at a data-tour target that exists in the source', () => {
    for (const tour of TOURS) {
      expect(workspacePages).toContain(`"${tour.route}"`)
      for (const step of tour.steps) expect(sources, `${tour.id}: ${step.target}`).toContain(`data-tour="${step.target}"`)
    }
  })

  it('links every screen to a bundled guide that exists, with a known icon', () => {
    const ids = new Set(TOURS.map((t) => t.id))
    for (const [screenKey, h] of Object.entries(SCREEN_HELP)) {
      const [aud, slug] = h!.article.split('/')
      const md = readFileSync(`${process.cwd()}/../docs/guides/${aud}/${slug}.md`, 'utf8')
      const icon = /\nicon: ([a-z]+)\n/.exec(md)?.[1]
      expect(ICON_NAMES, `${screenKey} icon`).toContain(icon)
      if (h!.tour) expect(ids.has(h!.tour), `${screenKey} tour`).toBe(true)
      const tour = /\ntour: ([a-z-]+)\n/.exec(md)?.[1]
      if (tour) expect(ids.has(tour), `${slug} front matter tour`).toBe(true)
    }
  })
})

describe('help page', () => {
  beforeEach(() => go('/help'))

  it('lists only user topics for a regular user and searches through the server', async () => {
    const srv = mockServer(helpRoutes())
    render(<App />)
    const user = userEvent.setup()
    await screen.findByRole('heading', { name: 'User guides' })
    expect(screen.queryByRole('heading', { name: 'Administrator guides' })).not.toBeInTheDocument()
    expect(screen.queryByText('Users, invitations and roles')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Manage users' })).not.toBeInTheDocument()
    await user.type(screen.getByRole('searchbox', { name: 'Search the guides' }), 'trash')
    await user.click(screen.getByRole('button', { name: 'Search' }))
    await screen.findByText('Deleting a bookmark moves it to Trash.')
    expect(srv.find('GET', '/api/v1/help/search')[0].query.get('q')).toBe('trash')
    expect(window.location.search).toBe('?q=trash')
  })

  it('shows administrator topics to administrators', async () => {
    const s = sessionState()
    s.user.isAdmin = true
    mockServer(helpRoutes(s))
    render(<App />)
    await screen.findByRole('heading', { name: 'Administrator guides' })
    expect(screen.getByText('Users, invitations and roles')).toBeInTheDocument()
  })

  it('renders an article with breadcrumbs, a table of contents, callouts and safe links', async () => {
    go('/help?article=user/bookmarks')
    mockServer(helpRoutes())
    render(<App />)
    const article = await screen.findByRole('article')
    expect(within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getByText('User guides')).toBeInTheDocument()
    expect(within(screen.getByRole('navigation', { name: 'On this page' })).getByRole('link', { name: 'Add and edit' })).toBeInTheDocument()
    expect(within(article).getByRole('note')).toHaveTextContent('Careful <script>alert(1)</script>')
    expect(article.querySelector('script')).toBeNull()
    expect(within(article).getByRole('link', { name: 'Trash' })).toHaveAttribute('href', '/help?article=user/trash')
    expect(within(article).getByRole('img', { name: 'Bookmarks page' })).toHaveAttribute('src', '/api/v1/help/user/images/bookmarks.png')
    expect(within(screen.getByRole('navigation', { name: 'Related guides' })).getByRole('link', { name: 'Trash and restoring items' })).toBeInTheDocument()
    expect(within(article).getByRole('button', { name: 'Show me how' })).toBeInTheDocument()
  })
})

describe('first sign-in introduction', () => {
  beforeEach(() => go('/dashboard'))

  it('offers the guides once and remembers the dismissal for the account', async () => {
    const srv = mockServer({ ...helpRoutes(sessionState(), {}), 'GET /api/v1/me/dashboard': { status: 200, body: { totalBookmarks: 0, duplicateCount: 0, lastContactAt: null, recentChanges: { counts: { created: 0, updated: 0, deleted: 0 }, items: [] } } } })
    render(<App />)
    const intro = await screen.findByRole('complementary', { name: 'Help & Guides' })
    expect(within(intro).getByRole('link', { name: 'Open Help & Guides' })).toHaveAttribute('href', '/help')
    expect(screen.queryByTestId('tour-card')).not.toBeInTheDocument() // no automatic tour
    fireEvent.click(within(intro).getByRole('button', { name: 'Dismiss' }))
    await waitFor(() => expect(srv.find('PATCH', '/api/v1/me/settings').some((c) => (c.body as Record<string, string>)['ui.help-intro-dismissed'] === 'true')).toBe(true))
    expect(screen.queryByRole('complementary', { name: 'Help & Guides' })).not.toBeInTheDocument()
  })

  it('stays hidden once dismissed', async () => {
    mockServer({ ...helpRoutes(), 'GET /api/v1/me/dashboard': { status: 200, body: { totalBookmarks: 0, duplicateCount: 0, lastContactAt: null, recentChanges: { counts: { created: 0, updated: 0, deleted: 0 }, items: [] } } } })
    render(<App />)
    await screen.findByRole('button', { name: 'Learn more' })
    expect(screen.queryByRole('complementary', { name: 'Help & Guides' })).not.toBeInTheDocument()
  })
})

describe('walkthroughs and help popups', () => {
  let rect: ReturnType<typeof vi.spyOn>
  beforeEach(() => {
    go('/bookmarks')
    // jsdom has no layout; give every element a box so targets count as visible.
    rect = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({ top: 100, left: 100, width: 120, height: 32, right: 220, bottom: 132, x: 100, y: 100, toJSON: () => ({}) } as DOMRect)
  })
  afterEach(() => rect.mockRestore())

  it('starts only on Show me how, steps through targets, and never sends a change', async () => {
    const ws = fakeWorkspace()
    const srv = mockServer({ ...ws.routes, ...helpRoutes() })
    render(<App />)
    const user = userEvent.setup()
    await screen.findByRole('button', { name: 'New bookmark' })
    expect(screen.queryByTestId('tour-card')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Show me how' }))
    const card = await screen.findByTestId('tour-card')
    await within(card).findByRole('heading', { name: 'Your folders' })
    expect(within(card).getByText(/Step 1 of 5/)).toBeInTheDocument()
    expect(within(card).getByRole('button', { name: 'Back' })).toBeDisabled()
    await user.click(within(card).getByRole('button', { name: 'Next' }))
    await within(card).findByRole('heading', { name: 'Search' })
    await user.click(within(card).getByRole('button', { name: 'Back' }))
    await within(card).findByRole('heading', { name: 'Your folders' })
    for (const title of ['Search', 'List or grid', 'Add a bookmark', 'Bookmarks in this folder']) {
      await user.click(within(card).getByRole('button', { name: 'Next' }))
      await within(card).findByRole('heading', { name: title })
    }
    await user.click(within(card).getByRole('button', { name: 'Done' }))
    expect(screen.queryByTestId('tour-card')).not.toBeInTheDocument()
    await screen.findByText(/Walkthrough finished/)
    expect(srv.calls.filter((c) => c.method !== 'GET' && c.path !== '/api/v1/me/settings')).toEqual([])
  })

  it('closes with Escape and when a modal dialog opens', async () => {
    const ws = fakeWorkspace()
    mockServer({ ...ws.routes, ...helpRoutes() })
    render(<App />)
    const user = userEvent.setup()
    await screen.findByRole('button', { name: 'New bookmark' })
    await user.click(screen.getByRole('button', { name: 'Show me how' }))
    await screen.findByTestId('tour-card')
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByTestId('tour-card')).not.toBeInTheDocument())

    await user.click(screen.getByRole('button', { name: 'Show me how' }))
    await screen.findByTestId('tour-card')
    await user.click(screen.getByRole('button', { name: 'New bookmark' }))
    await waitFor(() => expect(screen.queryByTestId('tour-card')).not.toBeInTheDocument())
    await screen.findByText(/Walkthrough closed so you can finish in the dialog/)
  })

  it('explains a required target that never appears instead of pointing at nothing', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const ws = fakeWorkspace()
      mockServer({ ...ws.routes, ...helpRoutes() })
      render(<App />)
      await screen.findByRole('button', { name: 'New bookmark' })
      document.querySelector('[data-tour="folder-tree"]')?.removeAttribute('data-tour')
      fireEvent.click(screen.getByRole('button', { name: 'Show me how' }))
      await act(async () => { await vi.advanceTimersByTimeAsync(3500) })
      const card = await screen.findByTestId('tour-card')
      expect(within(card).getByText(/isn't showing right now/)).toBeInTheDocument()
      expect(document.querySelector('.tour-ring')).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('opens Learn more as a modal guide that returns focus to its button', async () => {
    const ws = fakeWorkspace()
    mockServer({ ...ws.routes, ...helpRoutes() })
    render(<App />)
    const user = userEvent.setup()
    const learn = await screen.findByRole('button', { name: 'Learn more' })
    await user.click(learn)
    const dialog = await screen.findByRole('dialog', { name: 'Organize, search and favorite bookmarks' })
    await within(dialog).findByText('Browse folders.')
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(learn).toHaveFocus()
  })
})

describe('tooltips', () => {
  beforeEach(() => go('/account?tab=appearance'))

  it('shows on focus, describes its button, closes with Escape and keeps one open at a time', async () => {
    mockServer({
      ...helpRoutes(),
      'GET /api/v1/auth/oidc/providers': { status: 200, body: { providers: [] } },
    })
    render(<App />)
    const user = userEvent.setup()
    const styleTip = await screen.findByRole('button', { name: 'About interface styles' })
    const profileTip = await screen.findByRole('button', { name: 'About profile changes' })
    styleTip.focus()
    const tip = await screen.findByRole('tooltip')
    expect(styleTip).toHaveAttribute('aria-describedby', tip.id)
    expect(tip).toHaveTextContent('Hybrid keeps Administration')
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('tooltip')).not.toBeInTheDocument())
    await user.click(styleTip)
    await screen.findByRole('tooltip')
    await user.click(profileTip)
    await waitFor(() => expect(screen.getAllByRole('tooltip')).toHaveLength(1))
    expect(screen.getByRole('tooltip')).toHaveTextContent('Only administrators can change')
  })
})
