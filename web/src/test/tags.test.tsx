import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'
import { App } from '../App'
import { err, go, mockServer, sessionState, type Call } from './server'

const ok = (body: unknown) => ({ status: 200, body })

function tagServer(opts: { shares?: unknown[] } = {}) {
  let tags = [{ name: 'dev', count: 2 }, { name: 'Dev', count: 1 }, { name: 'infra', count: 3 }]
  const srv = mockServer({
    'GET /api/v1/auth/session': ok(sessionState()),
    'GET /api/v1/shares/incoming': ok({ shares: opts.shares ?? [] }),
    'GET /api/v1/tags': (c: Call) => {
      const q = (c.query.get('q') ?? '').toLowerCase()
      const list = tags.filter((t) => t.name.toLowerCase().includes(q))
      return ok({ tags: list, total: list.length, page: 0, limit: 50, hasMore: false })
    },
    'POST /api/v1/tags/rename': (c: Call) => {
      const b = c.body as { from: string; to: string; preview: boolean }
      if (tags.some((t) => t.name === b.to)) return err(409, 'conflict', 'resource conflicts with existing data')
      const hit = tags.find((t) => t.name === b.from)
      if (!b.preview && hit) tags = tags.map((t) => (t.name === b.from ? { ...t, name: b.to } : t))
      return ok({ affected: hit?.count ?? 0, preview: b.preview, scope: 'private' })
    },
    'POST /api/v1/tags/merge': (c: Call) => {
      const b = c.body as { sources: string[]; target: string; preview: boolean }
      return ok({ affected: 3, preview: b.preview, scope: 'private' })
    },
    'POST /api/v1/tags/delete': (c: Call) => {
      const b = c.body as { tags: string[]; preview: boolean }
      if (!b.preview) tags = tags.filter((t) => !b.tags.includes(t.name))
      return ok({ affected: 3, preview: b.preview, scope: 'private' })
    },
  })
  return srv
}

describe('tag manager', () => {
  beforeEach(() => go('/tags'))

  it('lists tags with counts and searches', async () => {
    const srv = tagServer()
    render(<App />)
    const list = await screen.findByRole('list', { name: 'Tags' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(3)
    expect(screen.getByText('3 tags')).toBeInTheDocument()
    await userEvent.setup().type(screen.getByRole('searchbox', { name: 'Search tags' }), 'inf')
    await waitFor(() => expect(within(screen.getByRole('list', { name: 'Tags' })).getAllByRole('listitem')).toHaveLength(1))
    expect(srv.find('GET', '/api/v1/tags').at(-1)?.query.get('q')).toBe('inf')
    expect(screen.getByRole('link', { name: 'Tags' })).toHaveAttribute('aria-current', 'page')
  })

  it('previews a rename, explains collisions and renames', async () => {
    const srv = tagServer()
    render(<App />)
    const user = userEvent.setup()
    await user.click(await screen.findByRole('button', { name: 'Rename infra' }))
    const dialog = await screen.findByRole('dialog', { name: 'Rename “infra”' })
    const name = within(dialog).getByLabelText('New name')
    expect(within(dialog).getByRole('button', { name: 'Rename' })).toBeDisabled()
    await user.clear(name)
    await user.type(name, 'dev')
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Use Merge')
    await user.clear(name)
    await user.type(name, 'ops')
    expect(await within(dialog).findByText('This changes 3 bookmarks in your bookmarks.')).toBeInTheDocument()
    expect(srv.find('POST', '/api/v1/tags/rename').every((c) => (c.body as { preview: boolean }).preview)).toBe(true)
    await user.click(within(dialog).getByRole('button', { name: 'Rename' }))
    expect(await screen.findByRole('status')).toHaveTextContent('Renamed “infra” to “ops” on 3 bookmarks.')
    expect(srv.find('POST', '/api/v1/tags/rename').at(-1)?.body).toEqual({ from: 'infra', to: 'ops', preview: false })
    expect(srv.find('POST', '/api/v1/tags/rename').at(-1)?.headers.get('X-CSRF-Token')).toBe('csrf-1')
  })

  it('merges and removes selected tags after a preview', async () => {
    const srv = tagServer()
    render(<App />)
    const user = userEvent.setup()
    await user.click(await screen.findByRole('checkbox', { name: 'Select dev' }))
    await user.click(screen.getByRole('checkbox', { name: 'Select Dev' }))
    await user.click(screen.getByRole('button', { name: 'Merge selected' }))
    let dialog = await screen.findByRole('dialog', { name: 'Merge tags' })
    await within(dialog).findByText(/This changes 3 bookmarks/)
    await user.click(within(dialog).getByRole('button', { name: 'Merge' }))
    await screen.findByText(/Merged 2 tags into “dev”/)
    expect(srv.find('POST', '/api/v1/tags/merge').at(-1)?.body).toEqual({ sources: ['dev', 'Dev'], target: 'dev', preview: false })

    await user.click(screen.getByRole('button', { name: 'Remove infra' }))
    dialog = await screen.findByRole('dialog', { name: 'Remove “infra”' })
    expect(dialog).toHaveTextContent('The bookmarks themselves stay.')
    await within(dialog).findByText(/This changes 3 bookmarks/)
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))
    await screen.findByText(/Removed “infra” on 3 bookmarks/)
  })

  it('shows view-only shares without edit actions', async () => {
    tagServer({ shares: [{ id: 5, ownerId: 2, folderId: 9, recipientId: 1, mode: 'view', folderTitle: 'Team' }] })
    render(<App />)
    const user = userEvent.setup()
    await user.selectOptions(await screen.findByLabelText('Collection'), 'share-5')
    expect(await screen.findByRole('note')).toHaveTextContent('view-only')
    await screen.findByRole('list', { name: 'Tags' })
    expect(screen.queryByRole('button', { name: /Rename/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
  })
})
