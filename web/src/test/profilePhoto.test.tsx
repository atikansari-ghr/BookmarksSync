import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { App } from '../App'
import { centred, constrain, MAX_ZOOM, sourceRect, zoomAt } from '../components/PhotoCropper'
import { go, mockServer, sessionState, type Route } from './server'
import { readFileSync } from 'node:fs'

const account = (over: Record<string, unknown> = {}) => ({ id: 2, username: 'sam', fullName: 'Sam Lee', email: null, role: 'user', active: true, isAdmin: false, state: 'active', passwordChangeRequired: false, temporaryPasswordExpiresAt: null, createdAt: '2026-11-01T12:00:00Z', lastSignInAt: null, lastContactAt: null, bookmarkCount: 12, folderCount: 4, storageBytes: 2048, connectionCount: 1, themeDefault: null, photoUrl: null, ...over })
const PHOTO = '/api/v1/profile-photos/0123456789abcdef0123456789abcdef'

function routes(users: unknown[]): Record<string, Route> {
  const session = sessionState()
  session.user.isAdmin = true
  return {
    'GET /api/v1/auth/session': { status: 200, body: session },
    'GET /api/v1/me/settings': { status: 200, body: { settings: {} } },
    'GET /api/v1/admin/users': { status: 200, body: { users, page: 0, limit: 25, hasMore: false } },
    'GET /api/v1/admin/health': { status: 200, body: { cpuPercent: null, memory: null, disk: null, uptimeSeconds: null, unavailable: [], dbReady: true, syncErrors: 0 } },
    'GET /api/v1/admin/activity': { status: 200, body: { items: [] } },
    'GET /api/v1/admin/settings': { status: 200, body: { settings: {} } },
    'GET /api/v1/admin/network-access': { status: 200, body: { mode: 'allow', countries: [], geoDatabaseAvailable: false, geoDatabaseBuildTime: null, trustedProxyCount: 0 } },
    'GET /api/v1/admin/updates': { status: 200, body: { releases: [], updateAvailable: false } },
  }
}

describe('round crop geometry', () => {
  const wide = { width: 1200, height: 800 }

  it('starts centred and covering the circle', () => {
    const c = centred(wide)
    expect(c.zoom).toBe(1)
    expect(c.y).toBe(0)
    expect(c.x).toBeCloseTo(-0.25)
    const r = sourceRect(wide, c)
    expect(r.size).toBeCloseTo(800)
    expect(r.sx).toBeCloseTo(200)
    expect(r.sy).toBeCloseTo(0)
  })

  it('never lets the image leave a gap in the circle', () => {
    expect(constrain(wide, { zoom: 1, x: 0.4, y: 0.3 })).toEqual({ zoom: 1, x: 0, y: 0 })
    const far = constrain(wide, { zoom: 1, x: -9, y: -9 })
    expect(far.x).toBeCloseTo(-0.5)
    expect(far.y).toBeCloseTo(0)
    expect(constrain(wide, { zoom: 99, x: 0, y: 0 }).zoom).toBe(MAX_ZOOM)
    expect(constrain(wide, { zoom: 0.1, x: 0, y: 0 }).zoom).toBe(1)
  })

  it('zooms around the focus point and back out', () => {
    const start = centred(wide)
    const z = zoomAt(wide, start, 2)
    const r = sourceRect(wide, z)
    expect(r.size).toBeCloseTo(400)
    // The centre of the circle still shows the centre of the image.
    expect(r.sx + r.size / 2).toBeCloseTo(600)
    expect(r.sy + r.size / 2).toBeCloseTo(400)
    const corner = zoomAt(wide, start, 2, 0, 0)
    expect(sourceRect(wide, corner).sx).toBeCloseTo(200)
    const back = zoomAt(wide, z, 1)
    expect(back.zoom).toBe(1)
    expect(sourceRect(wide, back).size).toBeCloseTo(800)
  })
})

describe('admin profile photos', () => {
  beforeEach(() => go('/admin/users'))
  afterEach(() => vi.restoreAllMocks())

  it('shows photos in the account list', async () => {
    mockServer(routes([account({ photoUrl: PHOTO }), account({ id: 3, username: 'pat', fullName: 'Pat Doe' })]))
    const { container } = render(<App />)
    await screen.findByText('sam')
    const imgs = [...container.querySelectorAll('.admin-avatar img')] as HTMLImageElement[]
    expect(imgs.map((i) => i.getAttribute('src'))).toEqual([PHOTO])
    expect(screen.getByText('PD')).toBeInTheDocument()
  })

  it('crops a chosen image in a round frame with zoom and uploads only the square', async () => {
    const api = mockServer(routes([account()]))
    api.set('PUT /api/v1/admin/users/2/photo', { status: 200, body: account({ photoUrl: PHOTO }) })
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:chosen')
    vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
    const drawImage = vi.fn()
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({ drawImage, imageSmoothingEnabled: false, imageSmoothingQuality: 'low' } as unknown as CanvasRenderingContext2D)
    vi.spyOn(HTMLCanvasElement.prototype, 'toBlob').mockImplementation(function (this: HTMLCanvasElement, cb: BlobCallback) { cb(new Blob(['png'], { type: 'image/png' })) })

    const user = userEvent.setup({ applyAccept: false })
    render(<App />)
    await user.click(await screen.findByRole('button', { name: 'Manage sam' }))
    const dialog = screen.getByRole('dialog', { name: 'Manage sam' })
    await user.click(within(dialog).getByRole('button', { name: 'Add photo' }))
    expect(within(dialog).getByRole('button', { name: 'Save photo' })).toBeDisabled()

    // Unsupported files are refused before anything is read.
    const input = within(dialog).getByLabelText('Choose an image') as HTMLInputElement
    expect(input.accept).toBe('image/png,image/jpeg,image/webp')
    await user.upload(input, new File(['<svg/>'], 'x.svg', { type: 'image/svg+xml' }))
    expect(within(dialog).getByRole('alert')).toHaveTextContent('Choose a PNG, JPEG or WebP image.')

    await user.upload(input, new File(['jpeg'], 'me.jpg', { type: 'image/jpeg' }))
    const frame = within(dialog).getByRole('group', { name: /Photo for sam/ })
    const img = frame.querySelector('img') as HTMLImageElement
    expect(img.getAttribute('src')).toBe('blob:chosen')
    Object.defineProperty(img, 'naturalWidth', { value: 1200 })
    Object.defineProperty(img, 'naturalHeight', { value: 800 })
    fireEvent.load(img)

    const zoom = within(dialog).getByRole('slider', { name: 'Zoom' }) as HTMLInputElement
    await waitFor(() => expect(zoom).toBeEnabled())
    expect(within(dialog).getByRole('button', { name: 'Zoom out' })).toBeDisabled()
    await user.click(within(dialog).getByRole('button', { name: 'Zoom in' }))
    expect(Number(zoom.value)).toBeCloseTo(1.25)
    fireEvent.keyDown(frame, { key: '-' })
    fireEvent.keyDown(frame, { key: '-' })
    expect(Number(zoom.value)).toBe(1)
    fireEvent.change(zoom, { target: { value: '2' } })
    // Arrow keys move the photo inside the circle (ArrowLeft reveals more of the left side).
    fireEvent.keyDown(frame, { key: 'ArrowLeft', shiftKey: true })

    await user.click(within(dialog).getByRole('button', { name: 'Save photo' }))
    await waitFor(() => expect(api.find('PUT', '/api/v1/admin/users/2/photo')).toHaveLength(1))
    const body = api.find('PUT', '/api/v1/admin/users/2/photo')[0].body as FormData
    expect(body).toBeInstanceOf(FormData)
    expect((body.get('photo') as File).type).toBe('image/png')
    // At zoom 2 the circle shows a 400 px square, shifted left by 0.1 of the circle (40 px).
    const [, sx, sy, sw, sh, dx, dy, dw, dh] = drawImage.mock.calls[0]
    expect([sw, sh]).toEqual([400, 400])
    expect(sx).toBeCloseTo(360)
    expect(sy).toBeCloseTo(200)
    expect([dx, dy, dw, dh]).toEqual([0, 0, 400, 400])
    expect(await within(dialog).findByRole('status')).toHaveTextContent('Photo saved.')
  })

  it('removes a photo after confirmation', async () => {
    const api = mockServer(routes([account({ photoUrl: PHOTO })]))
    api.set('DELETE /api/v1/admin/users/2/photo', { status: 200, body: account() })
    const user = userEvent.setup()
    render(<App />)
    await user.click(await screen.findByRole('button', { name: 'Manage sam' }))
    const dialog = screen.getByRole('dialog', { name: 'Manage sam' })
    expect(within(dialog).getByRole('button', { name: 'Change photo' })).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Remove photo' }))
    await user.click(within(dialog).getByRole('button', { name: 'Remove photo' }))
    await waitFor(() => expect(api.find('DELETE', '/api/v1/admin/users/2/photo')).toHaveLength(1))
    expect(await within(dialog).findByRole('status')).toHaveTextContent('Photo removed.')
  })
})

describe('stylesheet', () => {
  it('has balanced braces, so later rules are not swallowed by an unclosed @media block', () => {
    // ?raw imports are empty under vitest (CSS is not processed), so read the file.
    const css = readFileSync(`${process.cwd()}/src/styles.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')
    let depth = 0
    const topLevel = new Set<string>()
    for (const [i, ch] of [...css].entries()) {
      if (ch === '{') {
        if (depth === 0) topLevel.add(css.slice(css.lastIndexOf('}', i) + 1, i).trim())
        depth++
      } else if (ch === '}') {
        depth--
        expect(depth).toBeGreaterThanOrEqual(0)
      }
    }
    expect(depth).toBe(0)
    for (const rule of ['.profile-avatar', '.photo-crop-frame', '.photo-crop-mask', '.header-avatar']) {
      expect([...topLevel].some((sel) => sel.split(',').map((s) => s.trim()).includes(rule))).toBe(true)
    }
  })
})

describe('profile picture on the account page', () => {
  const me = (over: Record<string, unknown> = {}) => ({ id: 1, username: 'alice', fullName: 'Alice Example', email: null, isAdmin: true, createdAt: '2026-11-01T12:00:00Z', photoUrl: PHOTO, ...over })
  function securityRoutes(user: Record<string, unknown>): Record<string, Route> {
    const session = sessionState()
    session.user.isAdmin = user.isAdmin as boolean
    return {
      'GET /api/v1/auth/session': { status: 200, body: session },
      'GET /api/v1/me': { status: 200, body: user },
      'GET /api/v1/auth/sessions': { status: 200, body: { sessions: [] } },
      'GET /api/v1/auth/passkeys': { status: 200, body: { passkeys: [] } },
      'GET /api/v1/auth/totp': { status: 200, body: { enabled: false, recoveryCodesRemaining: 0 } },
      'GET /api/v1/me/tokens': { status: 200, body: { tokens: [] } },
      'GET /api/v1/me/connections': { status: 200, body: { connections: [] } },
    }
  }
  beforeEach(() => go('/auth/security'))

  it('lets an administrator delete their own picture and shows it round in the header', async () => {
    const api = mockServer(securityRoutes(me()))
    api.set('DELETE /api/v1/admin/users/1/photo', { status: 200, body: {} })
    const user = userEvent.setup()
    const { container } = render(<App />)
    const profile = await screen.findByRole('region', { name: 'Profile' })
    await within(profile).findByRole('button', { name: 'Change photo' })
    expect(profile.querySelector('.profile-avatar img')?.getAttribute('src')).toBe(PHOTO)
    await waitFor(() => expect(container.querySelector('.header-avatar img')?.getAttribute('src')).toBe(PHOTO))
    await user.click(within(profile).getByRole('button', { name: 'Remove photo' }))
    const dialog = screen.getByRole('dialog', { name: 'Remove photo' })
    await user.click(within(dialog).getByRole('button', { name: 'Remove photo' }))
    await waitFor(() => expect(api.find('DELETE', '/api/v1/admin/users/1/photo')).toHaveLength(1))
    expect(await within(profile).findByRole('status')).toHaveTextContent('Photo removed.')
  })

  it('opens the round cropper from Change photo', async () => {
    mockServer(securityRoutes(me({ photoUrl: null })))
    const user = userEvent.setup()
    render(<App />)
    const profile = await screen.findByRole('region', { name: 'Profile' })
    expect(within(profile).queryByRole('button', { name: 'Remove photo' })).toBeNull()
    await user.click(await within(profile).findByRole('button', { name: 'Change photo' }))
    const dialog = screen.getByRole('dialog', { name: 'Change photo' })
    expect(within(dialog).getByLabelText('Choose an image')).toBeInTheDocument()
  })

  it('is read-only for regular users', async () => {
    mockServer(securityRoutes(me({ isAdmin: false })))
    render(<App />)
    const profile = await screen.findByRole('region', { name: 'Profile' })
    await waitFor(() => expect(profile.querySelector('.profile-avatar img')).not.toBeNull())
    expect(within(profile).queryByRole('button', { name: 'Change photo' })).toBeNull()
    expect(within(profile).queryByRole('button', { name: 'Remove photo' })).toBeNull()
    expect(within(profile).queryByRole('button', { name: 'Edit profile' })).toBeNull()
    expect(within(profile).getByRole('note')).toHaveTextContent('Profile details are read-only')
  })

  it('shows the profile summary and lets an administrator edit their own profile', async () => {
    const api = mockServer(securityRoutes(me({ photoUrl: null })))
    let body: unknown = null
    api.set('PATCH /api/v1/admin/users/1/profile', (c) => { body = c.body; return { status: 200, body: { ...me(), fullName: 'Atik Ansari' } } })
    const user = userEvent.setup()
    render(<App />)
    const profile = await screen.findByRole('region', { name: 'Profile' })
    expect(await within(profile).findByText('Administrator')).toBeInTheDocument()
    expect(within(profile).getByText(/Member since/)).toBeInTheDocument()
    await user.click(within(profile).getByRole('button', { name: 'Edit profile' }))
    const dialog = screen.getByRole('dialog', { name: 'Edit profile' })
    const name = within(dialog).getByLabelText('Full name')
    await user.clear(name)
    await user.type(name, 'Atik Ansari')
    await user.click(within(dialog).getByRole('button', { name: 'Save profile' }))
    await waitFor(() => expect(body).toEqual({ fullName: 'Atik Ansari' }))
    expect(await within(profile).findByRole('status')).toHaveTextContent('Profile saved.')
  })
})
