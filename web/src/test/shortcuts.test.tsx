import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'
import { App } from '../App'
import { templateProblem } from '../pages/ShortcutsPage'
import { err, go, mockServer, sessionState, type Call } from './server'

const ok = (body: unknown, status = 200) => ({ status, body })

const wiki = { id: 1, alias: 'wiki', name: 'Wikipedia', kind: 'search', available: true, bookmarkId: null, template: 'https://en.wikipedia.org/w/index.php?search={query}', url: null, bookmarkTitle: null, createdAt: '', updatedAt: '' }
const router = { id: 2, alias: 'router', name: 'router', kind: 'bookmark', available: true, bookmarkId: 7, template: null, url: 'https://router.lan/', bookmarkTitle: 'Router', createdAt: '', updatedAt: '' }
const gone = { ...router, id: 3, alias: 'gone', name: 'gone', available: false, url: null, bookmarkTitle: null }

function shortcutServer() {
  let items: unknown[] = [gone, router, wiki]
  return mockServer({
    'GET /api/v1/auth/session': ok(sessionState()),
    'GET /api/v1/shares/incoming': ok({ shares: [] }),
    'GET /api/v1/shortcuts': () => ok({ shortcuts: items }),
    'GET /api/v1/bookmarks': ok({ items: [{ id: 7, url: 'https://router.lan/', title: 'Router', tags: [], folders: [1], favorite: false }], page: 0, limit: 20, hasMore: false }),
    'POST /api/v1/shortcuts': (c: Call) => {
      const b = c.body as { alias: string }
      if (b.alias.toLowerCase() === 'wiki') return err(409, 'conflict')
      const created = { ...router, id: 9, ...b, name: b.alias }
      items = [...items, created]
      return ok(created, 201)
    },
    'POST /api/v1/shortcuts/launch': (c: Call) => {
      const input = (c.body as { input: string }).input.trim()
      const [alias, ...rest] = input.split(/\s+/)
      const q = rest.join(' ')
      if (alias === 'wiki') return ok(q ? { status: 'ok', url: `https://en.wikipedia.org/w/index.php?search=${encodeURIComponent(q)}`, queryIgnored: false, shortcut: wiki } : { status: 'missing_query', url: null, queryIgnored: false, shortcut: wiki })
      if (alias === 'router') return ok({ status: 'ok', url: 'https://router.lan/', queryIgnored: q !== '', shortcut: router })
      if (alias === 'gone') return ok({ status: 'unavailable', url: null, queryIgnored: false, shortcut: gone })
      return err(404, 'not_found')
    },
    'DELETE /api/v1/shortcuts/1': { status: 204 },
  })
}

describe('shortcuts', () => {
  beforeEach(() => go('/shortcuts'))

  it('lists shortcuts and marks unavailable ones without a URL', async () => {
    shortcutServer()
    render(<App />)
    const list = await screen.findByRole('list', { name: 'Shortcuts' })
    const items = within(list).getAllByRole('listitem')
    expect(items).toHaveLength(3)
    expect(items[0]).toHaveTextContent('Unavailable')
    expect(items[0]).not.toHaveTextContent('router.lan')
    expect(items[1]).toHaveTextContent('https://router.lan/')
    expect(screen.getByText(/not copied into your browser/)).toBeInTheDocument()
  })

  it('runs a search shortcut only on explicit action and guides missing queries', async () => {
    const srv = shortcutServer()
    render(<App />)
    const user = userEvent.setup()
    const input = await screen.findByPlaceholderText(/wiki networking/)
    await user.type(input, 'wiki')
    await user.click(screen.getByRole('button', { name: 'Go' }))
    expect(await screen.findByText(/Type what to search for after it/)).toBeInTheDocument()
    await user.type(input, ' open shortest path')
    await user.keyboard('{Enter}')
    const open = await screen.findByRole('link', { name: 'Open' })
    expect(open).toHaveAttribute('href', 'https://en.wikipedia.org/w/index.php?search=open%20shortest%20path')
    expect(open).toHaveAttribute('target', '_blank')
    expect(open).toHaveAttribute('rel', 'noopener noreferrer')
    expect(srv.find('POST', '/api/v1/shortcuts/launch').at(-1)?.body).toEqual({ input: 'wiki open shortest path' })

    await user.clear(input)
    await user.type(input, 'router admin{Enter}')
    expect(await screen.findByText(/extra words were ignored/)).toBeInTheDocument()
    await user.clear(input)
    await user.type(input, 'gone{Enter}')
    expect(await screen.findByText(/can no longer open/)).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Open' })).not.toBeInTheDocument()
    await user.clear(input)
    await user.type(input, 'nope{Enter}')
    expect(await screen.findByRole('alert')).toHaveTextContent('No shortcut called “nope”.')
  })

  it('creates a bookmark shortcut and explains alias conflicts', async () => {
    const srv = shortcutServer()
    render(<App />)
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'New shortcut' }))
    const dialog = await screen.findByRole('dialog', { name: 'New shortcut' })
    await user.type(within(dialog).getByLabelText('Keyword'), '9bad')
    expect(within(dialog).getByText(/starting with a letter/)).toHaveClass('error')
    await user.clear(within(dialog).getByLabelText('Keyword'))
    await user.type(within(dialog).getByLabelText('Keyword'), 'wiki')
    await user.type(within(dialog).getByRole('searchbox', { name: 'Find a bookmark' }), 'rout')
    await user.click(await within(dialog).findByRole('button', { name: 'Router' }))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('already have a shortcut')
    await user.clear(within(dialog).getByLabelText('Keyword'))
    await user.type(within(dialog).getByLabelText('Keyword'), 'gw')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Saved the shortcut “gw”.')).toBeInTheDocument()
    expect(srv.find('POST', '/api/v1/shortcuts').at(-1)?.body).toEqual({ alias: 'gw', kind: 'bookmark', bookmarkId: 7 })
  })

  it('validates search templates like the server', () => {
    expect(templateProblem('https://en.wikipedia.org/w/index.php?search={query}')).toBe('')
    expect(templateProblem('https://example.test/search/{query}')).toBe('')
    expect(templateProblem('https://example.test/')).toMatch(/exactly once/)
    expect(templateProblem('https://{query}.example.test/')).toMatch(/not in the site name/)
    expect(templateProblem('https://example.test/#{query}')).toMatch(/not in the site name/)
    expect(templateProblem('javascript:alert({query})')).toMatch(/http and https/)
    expect(templateProblem('https://u:p@example.test/?q={query}')).toMatch(/username/)
  })
})
