// Screenshots for the repository README (docs/images/readme/*.png).
//
// Same safety rules as screenshots.mjs: a disposable server built from this checkout, a
// fresh data directory, the approved public demo identity (Atik Ansari, avatar initials MAA),
// fictional accounts and synthetic bookmarks on reserved example domains only. Pictures are
// taken at 1280×800 (desktop) and 390×844 (phone) at device scale 2, without browser chrome.
//
//   BH_GO_EXE=$(command -v go) BH_PLAYWRIGHT_DIR=<playwright package dir> node readme-screenshots.mjs
//
// Then, from the repository root:
//   python3 -I scripts/optimize_screenshots.py docs/images/readme
//   python3 -I scripts/privacy_check.py
// Exit codes: 0 PASS, 1 FAIL, 2 NOT_RUN.
import crypto from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { loadPlaywright, REPO_ROOT } from './lib/harness.mjs'
import { Api, seed, signIn, settle, setAppearance } from './lib/demo-seed.mjs'
import { findGo, makeRunRoot, pickLoopbackPort, removeRunRoot, runCommand, startProcessServer } from './lib/server-sync.mjs'

const OUT = path.join(REPO_ROOT, 'docs', 'images', 'readme')
const DESKTOP = { width: 1280, height: 800 }
const MOBILE = { width: 390, height: 844 }
const SCALE = 2
const log = (m) => console.log(m)
const taken = []

async function shot(page, name) {
  await page.mouse.move(0, 0).catch(() => {})
  fs.mkdirSync(OUT, { recursive: true })
  await page.screenshot({ path: path.join(OUT, `${name}.png`), animations: 'disabled' })
  taken.push(name)
  log(`shot ${name}`)
}

/** Extra synthetic data for the README pictures, on top of the shared demo seed. */
async function seedExtras(base, passwords) {
  const admin = new Api(base)
  await admin.login('atik.demo', passwords.atik)
  const list = (await admin.req('GET', '/api/v1/bookmarks?limit=200')).items
  const byTitle = (t) => list.find((b) => b.title === t)
  const shortcuts = [
    { alias: 'mail', name: 'Mail', kind: 'bookmark', bookmarkId: byTitle('Mail')?.id },
    { alias: 'status', name: 'Service status', kind: 'bookmark', bookmarkId: byTitle('Service status')?.id },
    { alias: 'runbook', name: 'Runbooks', kind: 'bookmark', bookmarkId: byTitle('Runbooks')?.id },
    { alias: 'wiki', name: 'Search the wiki', kind: 'search', template: 'https://wiki.example.net/search?q={query}' },
    { alias: 'maps', name: 'Find a place', kind: 'search', template: 'https://maps.example.org/?q={query}' },
  ]
  for (const s of shortcuts) {
    if (s.kind === 'bookmark' && !s.bookmarkId) continue
    await admin.req('POST', '/api/v1/shortcuts', s)
  }
  // A local backup destination with a generic temporary path (it is shown in the picture),
  // and one finished backup. Removed again when the run ends.
  try {
    const dir = path.join(os.tmpdir(), 'bookmarksync-demo-backups')
    fs.rmSync(dir, { recursive: true, force: true })
    fs.mkdirSync(dir, { recursive: true, mode: 0o700 })
    await admin.req('POST', '/api/v1/admin/backups/destinations', { label: 'Local disk', kind: 'local', reference: dir, enabled: true })
    await admin.req('POST', '/api/v1/admin/backups/run')
    for (let i = 0; i < 30; i++) {
      const snap = await admin.req('GET', '/api/v1/admin/backups')
      if (!snap.running) break
      await new Promise((r) => setTimeout(r, 500))
    }
  } catch (e) { log('note: backup seed skipped: ' + e.message.slice(0, 160)) }
  // Two wrong passwords for a fictional account, so the audit and Connections views have rows.
  // Kept below the blocking threshold so the loopback client is never blocked.
  for (let i = 0; i < 2; i++) {
    await new Api(base).login('sam.demo', 'not-the-password').catch(() => {})
  }
}

async function main() {
  const go = findGo({ env: { ...process.env, BH_GO_EXE: process.env.BH_GO_EXE } })
  if (go.missing) { log('NOT_RUN Go toolchain not found (set BH_GO_EXE)'); return 2 }
  let pw
  try { pw = loadPlaywright() } catch (e) { log('NOT_RUN ' + e.message); return 2 }
  const runRoot = makeRunRoot()
  let server, browser
  try {
    const exe = path.join(runRoot, 'bookmarksync')
    const build = await runCommand({ command: go.exe, args: ['build', '-o', exe, './cmd/bookmarksync'], cwd: REPO_ROOT,
      env: { CGO_ENABLED: '0', GOCACHE: process.env.GOCACHE ?? path.join(REPO_ROOT, '.tools', 'go-cache'), GOPATH: process.env.GOPATH ?? path.join(process.env.HOME ?? '', 'go') }, timeoutMs: 300000 })
    if (build.code !== 0) { log('FAIL build: ' + build.stderr.slice(-400)); return 1 }
    const dataDir = path.join(runRoot, 'data')
    const port = await pickLoopbackPort()
    const base = `http://localhost:${port}`
    const passwords = { atik: crypto.randomBytes(18).toString('base64url'), sam: crypto.randomBytes(18).toString('base64url'), other: crypto.randomBytes(18).toString('base64url') }
    const create = await runCommand({ command: exe, args: ['user', 'create', '--username', 'atik.demo', '--password-stdin', '--admin', '--data-dir', dataDir], stdin: passwords.atik + '\n' })
    if (create.code !== 0) { log('FAIL create user'); return 1 }
    server = await startProcessServer({ command: exe, args: ['serve', '--listen', `127.0.0.1:${port}`, '--data-dir', dataDir, '--public-url', base],
      readyUrl: `http://127.0.0.1:${port}/readyz`, secrets: Object.values(passwords) })

    browser = await pw.playwright.chromium.launch({ headless: true })
    const newPage = async (viewport = DESKTOP, opts = {}) => {
      const ctx = await browser.newContext({ viewport, deviceScaleFactor: SCALE, colorScheme: 'light', reducedMotion: 'reduce', ...opts })
      return ctx.newPage()
    }

    const scratch = await newPage()
    await scratch.goto(base + '/auth/login')
    await seed(base, passwords, scratch)
    await scratch.context().close()
    await seedExtras(base, passwords)

    // ---- signed out ----
    const anon = await newPage()
    await anon.goto(base + '/auth/login'); await anon.getByLabel('Username').waitFor(); await settle(anon)
    await shot(anon, 'sign-in')
    await anon.context().close()

    // ---- administrator ----
    const page = await newPage()
    await signIn(page, base, 'atik.demo', passwords.atik)
    const visit = async (route, ready, name) => {
      await page.goto(base + route); await ready(page); await settle(page); await shot(page, name)
    }
    await visit('/dashboard', (p) => p.getByRole('heading').first().waitFor(), 'dashboard')
    await visit('/bookmarks', (p) => p.locator('[data-bm-id]').first().waitFor(), 'bookmarks')
    await visit('/favorites', (p) => p.locator('[data-bm-id]').first().waitFor(), 'favorites')
    await visit('/shared', (p) => p.getByText('Team links').first().waitFor(), 'shared-with-me')
    await visit('/tags', (p) => p.getByText('ops').first().waitFor(), 'tags')
    await visit('/shortcuts', (p) => p.getByText('wiki').first().waitFor(), 'shortcuts')
    await visit('/connections', (p) => p.getByRole('region', { name: 'Floccus connections' }).waitFor(), 'floccus-connections')
    await visit('/alerts', (p) => p.getByRole('heading').first().waitFor(), 'alerts')
    await visit('/account', (p) => p.getByText('Atik Ansari').first().waitFor(), 'account-profile')
    await page.getByRole('tab', { name: 'Appearance' }).click(); await settle(page)
    await shot(page, 'account-appearance')

    // Header profile menu.
    await page.goto(base + '/bookmarks'); await page.locator('[data-bm-id]').first().waitFor(); await settle(page)
    await page.getByRole('button', { name: /^Account menu for/ }).click()
    await page.getByRole('menu', { name: 'Account' }).waitFor(); await page.waitForTimeout(200)
    await page.screenshot({ path: path.join(OUT, 'profile-menu.png'), animations: 'disabled' }); taken.push('profile-menu'); log('shot profile-menu')
    await page.keyboard.press('Escape')

    await visit('/admin', (p) => p.getByRole('heading', { name: 'Server health' }).waitFor(), 'admin-overview')
    await visit('/admin/users', (p) => p.getByRole('table', { name: 'Accounts' }).waitFor(), 'admin-users')
    await visit('/admin/security', (p) => p.getByRole('tab', { name: 'Access policy' }).waitFor(), 'admin-access-policy')
    for (const [tab, name] of [['Connections', 'admin-connections'], ['Country database', 'admin-country-database'], ['Sign-in protection', 'admin-sign-in-protection']]) {
      await page.getByRole('tab', { name: tab }).click(); await settle(page); await page.waitForTimeout(300)
      await shot(page, name)
    }
    await visit('/admin/activity', (p) => p.getByRole('heading').first().waitFor(), 'admin-activity')
    await visit('/admin/notifications', (p) => p.getByRole('heading').first().waitFor(), 'admin-notifications')
    await visit('/admin/backups', (p) => p.getByRole('heading').first().waitFor(), 'admin-backups')
    await visit('/help', (p) => p.getByRole('heading', { name: 'User guides' }).waitFor(), 'help')

    // ---- styles ----
    for (const [style, scheme] of [['glass', 'dark'], ['clean', 'dark'], ['hybrid', 'dark']]) {
      await setAppearance(page, base, style, scheme)
      await visit('/bookmarks', (p) => p.locator('[data-bm-id]').first().waitFor(), `style-${style}-${scheme}`)
    }
    await setAppearance(page, base, 'hybrid', 'light')
    await page.context().close()

    // ---- phone ----
    const phone = await newPage(MOBILE, { isMobile: true, hasTouch: true, deviceScaleFactor: 3 })
    await signIn(phone, base, 'atik.demo', passwords.atik)
    await phone.goto(base + '/bookmarks'); await phone.locator('[data-bm-id]').first().waitFor(); await settle(phone)
    await shot(phone, 'phone-bookmarks')
    await phone.goto(base + '/dashboard'); await settle(phone)
    await shot(phone, 'phone-dashboard')
    await phone.context().close()

    log(`PASS ${taken.length} screenshots in ${path.relative(REPO_ROOT, OUT)}`)
    return 0
  } catch (e) {
    log('FAIL ' + String(e?.stack || e).split('\n').slice(0, 6).join('\n'))
    return 1
  } finally {
    await browser?.close().catch(() => {})
    await server?.stop().catch(() => {})
    removeRunRoot(runRoot)
    fs.rmSync(path.join(os.tmpdir(), 'bookmarksync-demo-backups'), { recursive: true, force: true })
  }
}

process.exitCode = await main()
