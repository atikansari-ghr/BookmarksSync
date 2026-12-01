// Real screenshots for the guides and the verification gallery (spec section 8).
//
// Builds the server with the embedded UI into a disposable run directory, starts it on
// http://localhost:<port> with a fresh data directory, seeds the approved public demo
// identity (Atik Ansari, avatar initials MAA) plus fictional accounts and synthetic
// bookmarks that only use reserved example domains, and captures the screens with
// Playwright's Chromium. Nothing from a live server, real address, licence key or
// private URL is used, and page screenshots never include browser chrome.
//
//   BH_GO_EXE=$(command -v go) BH_PLAYWRIGHT_DIR=<playwright package dir> node screenshots.mjs
//
// Output (overwritten on each run):
//   docs/screenshots/*.png            verification gallery (every state, theme and mode)
//   docs/screenshots/manifest.json    build commit, browser version, viewport, file list
//   docs/guides/user/images/*.png     screenshots used by the user guides
//   docs/guides/admin/images/*.png    screenshots used by the administrator guides
// Then run `python3 -I scripts/optimize_screenshots.py` to palette-compress the PNGs and
// strip metadata, and `python3 -I scripts/privacy_check.py` before committing.
// Exit codes: 0 PASS, 1 FAIL, 2 NOT_RUN.
import crypto from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import { execFileSync } from 'node:child_process'
import { loadPlaywright, REPO_ROOT } from './lib/harness.mjs'
import { findGo, makeRunRoot, pickLoopbackPort, removeRunRoot, runCommand, startProcessServer } from './lib/server-sync.mjs'

const GALLERY = path.join(REPO_ROOT, 'docs', 'screenshots')
const USER_IMAGES = path.join(REPO_ROOT, 'docs', 'guides', 'user', 'images')
const ADMIN_IMAGES = path.join(REPO_ROOT, 'docs', 'guides', 'admin', 'images')
const DESKTOP = { width: 1280, height: 800 }
const MOBILE = { width: 390, height: 844 }

const shots = []
const log = (m) => console.log(m)

/** A signed-in API session for seeding (cookie header set by hand: the cookie is __Host- and Secure). */
class Api {
  constructor(base) { this.base = base; this.cookie = ''; this.csrf = '' }
  async req(method, p, body, { ctype = 'application/json', raw = false } = {}) {
    const headers = { Accept: 'application/json', Origin: this.base }
    if (this.cookie) headers.Cookie = this.cookie
    if (this.csrf) headers['X-CSRF-Token'] = this.csrf
    let data
    if (body instanceof FormData) data = body
    else if (body !== undefined) { headers['Content-Type'] = ctype; data = typeof body === 'string' ? body : JSON.stringify(body) }
    const r = await fetch(this.base + p, { method, headers, body: data, redirect: 'manual' })
    const sc = r.headers.get('set-cookie')
    if (sc) this.cookie = sc.split(';')[0]
    const text = await r.text()
    if (!r.ok) throw new Error(`${method} ${p}: ${r.status} ${text.slice(0, 200)}`)
    return raw ? text : (text ? JSON.parse(text) : null)
  }
  async login(username, password) {
    const s = await this.req('POST', '/api/v1/auth/login', { username, password })
    this.csrf = s.csrfToken
    return s
  }
}

// Synthetic collection: reserved example domains only.
const BAR_HTML = `<!DOCTYPE NETSCAPE-Bookmark-file-1>
<DL><p>
<DT><H3>Work</H3>
<DL><p>
<DT><A HREF="https://handbook.example.com/" TAGS="team,docs">Team handbook</A>
<DT><A HREF="https://status.example.com/" TAGS="ops">Service status</A>
<DT><A HREF="https://tickets.example.org/board" TAGS="ops,planning">Ticket board</A>
<DT><A HREF="https://wiki.example.net/runbooks" TAGS="ops,docs">Runbooks</A>
<DT><A HREF="https://design.example.com/system" TAGS="design">Design system</A>
<DT><A HREF="https://calendar.example.org/" TAGS="planning">Release calendar</A>
</DL><p>
<DT><H3>Reading</H3>
<DL><p>
<DT><A HREF="https://journal.example.org/articles/offline-first" TAGS="reading,web">Offline-first web apps</A>
<DT><A HREF="https://blog.example.net/sqlite-tips" TAGS="reading,databases">Practical SQLite tips</A>
<DT><A HREF="https://news.example.com/technology" TAGS="news">Technology news</A>
</DL><p>
<DT><H3>Recipes</H3>
<DL><p>
<DT><A HREF="https://kitchen.example.com/lentil-soup" TAGS="recipes">Lentil soup</A>
<DT><A HREF="https://kitchen.example.com/flatbread" TAGS="recipes">Quick flatbread</A>
</DL><p>
<DT><H3>Travel</H3>
<DL><p>
<DT><A HREF="https://maps.example.org/" TAGS="travel">Maps</A>
<DT><A HREF="https://trains.example.net/timetable" TAGS="travel">Train timetable</A>
</DL><p>
<DT><A HREF="https://mail.example.com/" TAGS="daily">Mail</A>
<DT><A HREF="https://docs.example.org/" TAGS="daily,docs">Documents</A>
<DT><A HREF="https://photos.example.net/" TAGS="personal">Photo library</A>
<DT><A HREF="https://learn.example.com/courses" TAGS="learning">Online courses</A>
</DL><p>
`
const TEAM_HTML = `<!DOCTYPE NETSCAPE-Bookmark-file-1>
<DL><p>
<DT><H3>Team links</H3>
<DL><p>
<DT><A HREF="https://handbook.example.com/onboarding" TAGS="team">Onboarding checklist</A>
<DT><A HREF="https://meet.example.org/standup" TAGS="team">Daily stand-up room</A>
<DT><A HREF="https://files.example.net/shared" TAGS="team">Shared files</A>
</DL><p>
</DL><p>
`

async function monogram(page, text) {
  // Drawn in the page so the photo is a plain, synthetic image (no camera, no metadata).
  const dataUrl = await page.evaluate((t) => {
    const c = document.createElement('canvas'); c.width = 512; c.height = 512
    const g = c.getContext('2d')
    const grad = g.createLinearGradient(0, 0, 512, 512); grad.addColorStop(0, '#0f766e'); grad.addColorStop(1, '#155e75')
    g.fillStyle = grad; g.fillRect(0, 0, 512, 512)
    g.fillStyle = '#ffffff'; g.font = '600 168px system-ui, sans-serif'; g.textAlign = 'center'; g.textBaseline = 'middle'
    g.fillText(t, 256, 270)
    return c.toDataURL('image/png')
  }, text)
  return Buffer.from(dataUrl.split(',')[1], 'base64')
}

async function seed(base, passwords, page) {
  const admin = new Api(base)
  await admin.login('atik.demo', passwords.atik)
  const me = await admin.req('GET', '/api/v1/me')
  await admin.req('PATCH', `/api/v1/admin/users/${me.id}/profile`, { fullName: 'Atik Ansari' })
  const photo = new FormData()
  photo.append('photo', new Blob([await monogram(page, 'MAA')], { type: 'image/png' }), 'monogram.png')
  await admin.req('PUT', `/api/v1/admin/users/${me.id}/photo`, photo)
  await admin.req('POST', '/api/v1/admin/users', { username: 'sam.demo', fullName: 'Sam Rivera', method: 'password', password: passwords.sam })
  await admin.req('POST', '/api/v1/admin/users', { username: 'nora.demo', fullName: 'Nora Lindqvist', method: 'password', password: passwords.other, isAdmin: true })
  await admin.req('POST', '/api/v1/admin/users', { username: 'lee.demo', fullName: 'Lee Morgan', method: 'temporary' })
  await admin.req('POST', '/api/v1/admin/users', { username: 'alexandra.montgomery-whitfield', fullName: 'Alexandra Montgomery-Whitfield', method: 'password', password: passwords.other })
  const jo = await admin.req('POST', '/api/v1/admin/users', { username: 'jo.demo', fullName: 'Jo Park', method: 'password', password: passwords.other })
  await admin.req('PATCH', `/api/v1/admin/users/${jo.id}`, { active: false })

  const roots = (await admin.req('GET', '/api/v1/folders?parent=-1&depth=1')).folders
  const bar = roots[0].id
  await admin.req('POST', `/api/v1/import?folder=${bar}`, BAR_HTML, { ctype: 'text/html' })
  const list = (await admin.req('GET', '/api/v1/bookmarks?limit=200')).items
  for (const b of list.filter((x) => ['Team handbook', 'Runbooks', 'Mail'].includes(x.title))) await admin.req('PUT', `/api/v1/bookmarks/${b.id}/favorite`)
  await admin.req('PATCH', '/api/v1/me/settings', { 'ui.help-intro-dismissed': 'true', 'ui.style': 'hybrid', 'ui.accent': 'ocean', 'ui.color-scheme': 'light' })

  const sam = new Api(base)
  await sam.login('sam.demo', passwords.sam)
  const samBar = (await sam.req('GET', '/api/v1/folders?parent=-1&depth=1')).folders[0].id
  await sam.req('POST', `/api/v1/import?folder=${samBar}`, TEAM_HTML, { ctype: 'text/html' })
  await sam.req('POST', `/api/v1/import?folder=${samBar}`, BAR_HTML, { ctype: 'text/html' })
  const team = (await sam.req('GET', `/api/v1/folders?parent=${samBar}&depth=1`)).folders.find((f) => f.title === 'Team links')
  await sam.req('POST', '/api/v1/shares', { folderId: team.id, recipient: 'atik.demo', mode: 'view' })

  const share = (await admin.req('GET', '/api/v1/shares/incoming')).shares[0]
  await admin.req('POST', '/api/v1/me/connections', { label: 'Chrome on work laptop', mode: 'edit' })
  await admin.req('POST', '/api/v1/me/connections', { label: 'Firefox at home', mode: 'edit' })
  await admin.req('POST', '/api/v1/me/connections', { label: 'Team links on tablet', mode: 'view', shareId: share.id })
}

async function signIn(page, base, username, password) {
  await page.goto(base + '/auth/login')
  await page.getByLabel('Username').fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  await page.waitForURL((u) => !u.pathname.startsWith('/auth/login'))
}

async function settle(page) {
  await page.waitForLoadState('networkidle').catch(() => {})
  await page.evaluate(() => document.fonts?.ready)
  await page.waitForTimeout(250)
}

async function shot(page, name, { dirs = [GALLERY], caption, full = false, clip } = {}) {
  await page.mouse.move(0, 0).catch(() => {})
  for (const dir of dirs) {
    fs.mkdirSync(dir, { recursive: true })
    await page.screenshot({ path: path.join(dir, `${name}.png`), fullPage: full, clip, animations: 'disabled' })
  }
  shots.push({ name: `${name}.png`, caption, viewport: page.viewportSize(), dirs: dirs.map((d) => path.relative(REPO_ROOT, d).replaceAll('\\', '/')) })
  log(`shot ${name}`)
}

async function setAppearance(page, base, style, scheme, accent = 'ocean') {
  await page.evaluate(async ([s, c, a]) => {
    const session = await (await fetch('/api/v1/auth/session')).json()
    await fetch('/api/v1/me/settings', { method: 'PATCH', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': session.csrfToken }, body: JSON.stringify({ 'ui.style': s, 'ui.color-scheme': c, 'ui.accent': a }) })
  }, [style, scheme, accent])
}

async function main() {
  const go = findGo({ env: { ...process.env, BH_GO_EXE: process.env.BH_GO_EXE } })
  if (go.missing) { log('NOT_RUN Go toolchain not found (set BH_GO_EXE)'); return 2 }
  let pw
  try { pw = loadPlaywright() } catch (e) { log('NOT_RUN ' + e.message); return 2 }
  const commit = execFileSync('git', ['-C', REPO_ROOT, 'rev-parse', '--short=12', 'HEAD']).toString().trim()
  const dirty = execFileSync('git', ['-C', REPO_ROOT, 'status', '--porcelain', '--', 'cmd', 'internal', 'web/src']).toString().trim() !== ''
  const version = `docs-${commit}${dirty ? '-dirty' : ''}`
  const runRoot = makeRunRoot()
  let server, browser
  try {
    const exe = path.join(runRoot, 'bookmarksync')
    const build = await runCommand({ command: go.exe, args: ['build', '-ldflags', `-X github.com/atikansari-ghr/BookmarksSync/internal/version.Version=${version}`, '-o', exe, './cmd/bookmarksync'], cwd: REPO_ROOT,
      env: { CGO_ENABLED: '0', GOCACHE: process.env.GOCACHE ?? path.join(REPO_ROOT, '.tools', 'go-cache'), GOPATH: process.env.GOPATH ?? path.join(process.env.HOME ?? '', 'go') }, timeoutMs: 300000 })
    if (build.code !== 0) { log('FAIL build: ' + build.stderr.slice(-400)); return 1 }
    const dataDir = path.join(runRoot, 'data')
    const port = await pickLoopbackPort()
    const base = `http://localhost:${port}`
    const passwords = { atik: crypto.randomBytes(18).toString('base64url'), sam: crypto.randomBytes(18).toString('base64url'), other: crypto.randomBytes(18).toString('base64url') }
    const create = await runCommand({ command: exe, args: ['user', 'create', '--username', 'atik.demo', '--password-stdin', '--admin', '--data-dir', dataDir], stdin: passwords.atik + '\n' })
    if (create.code !== 0) { log('FAIL create user'); return 1 }
    server = await startProcessServer({ command: exe, args: ['serve', '--listen', `127.0.0.1:${port}`, '--data-dir', dataDir, '--public-url', base], readyUrl: `http://127.0.0.1:${port}/readyz`, secrets: Object.values(passwords) })

    browser = await pw.playwright.chromium.launch({ headless: true })
    const browserVersion = browser.version()
    const newPage = async (viewport = DESKTOP, opts = {}) => {
      const ctx = await browser.newContext({ viewport, deviceScaleFactor: 1, colorScheme: 'light', reducedMotion: 'reduce', ...opts })
      return ctx.newPage()
    }

    const scratch = await newPage()
    await scratch.goto(base + '/auth/login')
    await seed(base, passwords, scratch)
    await scratch.context().close()

    // ---- administrator: Atik Ansari ----
    const page = await newPage()
    await signIn(page, base, 'atik.demo', passwords.atik)

    await page.goto(base + '/admin/users'); await page.getByRole('table', { name: 'Accounts' }).waitFor(); await settle(page)
    await shot(page, 'users-desktop', { dirs: [GALLERY, ADMIN_IMAGES], caption: 'Administration → Users: the aligned account table with role, state, usage and last sign-in.' })

    await page.goto(base + '/account'); await page.getByText('Atik Ansari').first().waitFor(); await settle(page)
    await shot(page, 'profile-admin', { dirs: [GALLERY, ADMIN_IMAGES], caption: 'An administrator\'s profile summary with Edit profile, Change photo and Remove photo, above the Security, Sessions and Appearance tabs.' })
    await page.getByRole('tab', { name: 'Sessions' }).click(); await settle(page)
    await shot(page, 'account-sessions', { caption: 'Account → Sessions tab.' })
    await page.getByRole('tab', { name: 'Appearance' }).click(); await settle(page)
    await shot(page, 'account-appearance', { dirs: [GALLERY, USER_IMAGES], caption: 'Account → Appearance tab: style, accent and light or dark colors.' })
    // Tooltip on the Style explanation.
    await page.getByRole('button', { name: 'About interface styles' }).hover(); await page.getByRole('tooltip').waitFor(); await page.waitForTimeout(150)
    await page.screenshot({ path: path.join(GALLERY, 'tooltip.png'), animations: 'disabled' }); shots.push({ name: 'tooltip.png', caption: 'A contextual tooltip on hover or focus, placed clear of its button.', viewport: DESKTOP, dirs: ['docs/screenshots'] }); log('shot tooltip')

    await page.goto(base + '/admin/security'); await page.getByRole('tab', { name: 'Access policy' }).waitFor(); await settle(page)
    await shot(page, 'admin-security-tabs', { dirs: [GALLERY, ADMIN_IMAGES], caption: 'Administration → Security & Access with rounded tabs for the access policy, country database and sign-in protection.' })

    await page.goto(base + '/connections'); await page.getByRole('region', { name: 'Floccus connections' }).waitFor(); await settle(page)
    await shot(page, 'connections', { dirs: [GALLERY, USER_IMAGES], caption: 'Connections: create a Floccus connection and manage existing ones.' })

    // ---- bookmark states ----
    // Cold: first visit while the server is slow, so the loading state is visible.
    await page.route('**/api/v1/bookmarks?**', async (r) => { await new Promise((res) => setTimeout(res, 2500)); await r.continue().catch(() => {}) })
    await page.goto(base + '/bookmarks'); await page.getByText('Loading bookmarks…').waitFor()
    await page.waitForTimeout(300)
    await shot(page, 'bookmarks-cold', { caption: 'Cold load: the folder tree is ready while the first rows load.' })
    await page.unroute('**/api/v1/bookmarks?**')
    await page.locator('[data-bm-id]').first().waitFor(); await settle(page)
    await shot(page, 'bookmarks-refreshed', { dirs: [GALLERY, USER_IMAGES], caption: 'Bookmarks after loading: folders, tag filters and rows in sync order.' })
    // Warm: leave and come back inside the app; the saved view shows at once while it revalidates.
    await page.route('**/api/v1/**', async (r) => { if (r.request().method() === 'GET' && /\/api\/v1\/(folders|bookmarks|tags)/.test(r.request().url())) await new Promise((res) => setTimeout(res, 4000)); await r.continue().catch(() => {}) })
    await page.getByRole('link', { name: 'Dashboard' }).click(); await page.waitForURL('**/dashboard')
    await page.getByRole('link', { name: 'Bookmarks', exact: true }).click()
    await page.getByText('Showing saved view · Updating…').waitFor(); await page.waitForTimeout(150)
    await shot(page, 'bookmarks-warm', { caption: 'Warm return: the saved view appears at once with "Updating…" while it checks the server.' })
    await page.unroute('**/api/v1/**')
    await settle(page)
    // Error: the background check fails; the saved view stays with a Retry.
    await page.route('**/api/v1/**', async (r) => { if (r.request().method() === 'GET' && /\/api\/v1\/(folders|bookmarks|tags)/.test(r.request().url())) await r.fulfill({ status: 503, contentType: 'application/json', body: '{"error":{"code":"unavailable","message":"temporarily unavailable"}}' }); else await r.continue().catch(() => {}) })
    await page.getByRole('link', { name: 'Dashboard' }).click(); await page.waitForURL('**/dashboard')
    await page.getByRole('link', { name: 'Bookmarks', exact: true }).click()
    await page.getByText(/Couldn.t refresh/).waitFor(); await page.waitForTimeout(150)
    await shot(page, 'bookmarks-error', { caption: 'Refresh failed: the saved view stays visible, clearly marked, with Retry.' })
    await page.unroute('**/api/v1/**')
    await page.getByRole('button', { name: 'Retry' }).click(); await settle(page)

    // ---- help overlays ----
    await page.getByRole('button', { name: 'Learn more' }).click()
    await page.getByRole('dialog', { name: 'Organize, search and favorite bookmarks' }).waitFor(); await settle(page)
    await shot(page, 'help-popup', { caption: 'Learn more opens the screen\'s guide in a dialog without leaving the page.' })
    await page.keyboard.press('Escape')
    await page.getByRole('button', { name: 'Show me how' }).click()
    const card = page.getByTestId('tour-card')
    await card.getByRole('heading', { name: 'Your folders' }).waitFor()
    await card.getByRole('button', { name: 'Next' }).click(); await card.getByRole('heading', { name: 'Search' }).waitFor(); await page.waitForTimeout(300)
    await shot(page, 'walkthrough', { caption: 'Show me how: a walkthrough step anchored to the search box. It only points; it never changes anything.' })
    await page.keyboard.press('Escape')

    await page.goto(base + '/help'); await page.getByRole('heading', { name: 'User guides' }).waitFor(); await settle(page)
    await shot(page, 'help-home', { dirs: [GALLERY, USER_IMAGES], caption: 'Help & Guides: search and topic cards for users and administrators.' })
    await page.goto(base + '/help?article=user/floccus'); await page.getByRole('article').waitFor(); await settle(page)
    await shot(page, 'help-article', { caption: 'A guide with breadcrumbs, a table of contents, notes and related topics.' })

    // ---- themes: every style in light and dark ----
    for (const style of ['hybrid', 'clean', 'glass']) {
      for (const scheme of ['light', 'dark']) {
        await setAppearance(page, base, style, scheme)
        await page.goto(base + '/bookmarks'); await page.locator('[data-bm-id]').first().waitFor(); await settle(page)
        await shot(page, `theme-${style}-${scheme}`, { caption: `${style[0].toUpperCase() + style.slice(1)} style, ${scheme} colors, My Bookmarks.` })
      }
    }
    await setAppearance(page, base, 'hybrid', 'dark')
    await page.goto(base + '/admin'); await page.getByRole('heading', { name: 'Server health' }).waitFor(); await settle(page)
    await shot(page, 'theme-hybrid-dark-admin', { caption: 'Hybrid style, dark colors, Administration (compact and solid).' })
    await setAppearance(page, base, 'hybrid', 'light')

    // ---- mobile ----
    const phone = await newPage(MOBILE, { isMobile: true, hasTouch: true })
    await signIn(phone, base, 'atik.demo', passwords.atik)
    await phone.goto(base + '/admin/users'); await phone.locator('.users-table').waitFor(); await settle(phone)
    await shot(phone, 'users-mobile', { dirs: [GALLERY], caption: 'Users on a phone: each account becomes a card with labelled details and Manage.', full: true })
    await phone.goto(base + '/help?article=user/sign-in'); await phone.getByRole('article').waitFor(); await settle(phone)
    await shot(phone, 'help-article-mobile', { caption: 'A guide on a phone: one column, readable wrapping, table of contents below.' })
    await phone.context().close()

    // ---- regular user: Sam Rivera ----
    const user = await newPage()
    await signIn(user, base, 'sam.demo', passwords.sam)
    await user.goto(base + '/dashboard'); await user.getByRole('complementary', { name: 'Help & Guides' }).waitFor(); await settle(user)
    await shot(user, 'help-intro', { caption: 'The first sign-in message introducing Help & Guides. It is dismissed once per account; no tour starts on its own.' })
    await user.getByRole('complementary', { name: 'Help & Guides' }).getByRole('button', { name: 'Dismiss' }).click()
    await user.goto(base + '/account'); await user.getByText('Profile details are read-only.', { exact: false }).waitFor(); await settle(user)
    await shot(user, 'profile-readonly', { dirs: [GALLERY, USER_IMAGES], caption: 'A regular user\'s read-only profile summary above the account tabs.' })
    await user.goto(base + '/help'); await user.getByRole('heading', { name: 'User guides' }).waitFor(); await settle(user)
    await shot(user, 'help-home-user', { caption: 'Help & Guides for a regular user: administrator topics are not listed.' })
    await user.context().close()

    const manifest = {
      app: { version, commit, dirtySourceTree: dirty },
      browser: `Chromium ${browserVersion}`,
      viewports: { desktop: DESKTOP, mobile: MOBILE },
      deviceScaleFactor: 1,
      identity: 'Seeded disposable demo data: Atik Ansari (avatar initials MAA) and fictional accounts; reserved example domains only.',
      created: new Date().toISOString().slice(0, 10),
      shots,
    }
    fs.writeFileSync(path.join(GALLERY, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n')
    const readme = ['# Verification screenshots', '',
      `Real screenshots of build \`${version}\` in Chromium ${browserVersion}, captured by \`tests/browser/screenshots.mjs\` from a disposable server seeded with the approved demo identity (Atik Ansari, avatar initials MAA), fictional accounts and synthetic bookmarks on reserved example domains. No live data is shown. Desktop shots are ${DESKTOP.width}×${DESKTOP.height}, phone shots ${MOBILE.width} wide, at device scale 1.`, '',
      'This gallery covers every state, style and color scheme for review. The guides in `docs/guides` use a smaller selection. To regenerate, see `tests/browser/README.md`.', '',
      ...shots.flatMap((x) => [`## ${x.name.replace(/\.png$/, '')}`, '', `![${x.caption}](${x.name})`, '', x.caption, '']),
    ].join('\n')
    fs.writeFileSync(path.join(GALLERY, 'README.md'), readme)
    log(`PASS ${shots.length} screenshots, build ${version}, Chromium ${browserVersion}`)
    return 0
  } catch (e) {
    log('FAIL ' + String(e?.stack || e).split('\n').slice(0, 6).join('\n'))
    return 1
  } finally {
    await browser?.close().catch(() => {})
    await server?.stop().catch(() => {})
    removeRunRoot(runRoot)
  }
}

process.exitCode = await main()
