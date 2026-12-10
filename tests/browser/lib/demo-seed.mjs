// Shared demo-data seeding for the screenshot scripts (screenshots.mjs, readme-screenshots.mjs).
// Only the approved public demo identity (Atik Ansari, avatar initials MAA), fictional accounts
// and reserved example domains are used. Nothing here may reference a live server or real data.

/** A signed-in API session for seeding (cookie header set by hand: the cookie is __Host- and Secure). */
export class Api {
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
export const BAR_HTML = `<!DOCTYPE NETSCAPE-Bookmark-file-1>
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
export const TEAM_HTML = `<!DOCTYPE NETSCAPE-Bookmark-file-1>
<DL><p>
<DT><H3>Team links</H3>
<DL><p>
<DT><A HREF="https://handbook.example.com/onboarding" TAGS="team">Onboarding checklist</A>
<DT><A HREF="https://meet.example.org/standup" TAGS="team">Daily stand-up room</A>
<DT><A HREF="https://files.example.net/shared" TAGS="team">Shared files</A>
</DL><p>
</DL><p>
`

export async function monogram(page, text) {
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

export async function seed(base, passwords, page) {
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

export async function signIn(page, base, username, password) {
  await page.goto(base + '/auth/login')
  await page.getByLabel('Username').fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  await page.waitForURL((u) => !u.pathname.startsWith('/auth/login'))
}

export async function settle(page) {
  await page.waitForLoadState('networkidle').catch(() => {})
  await page.evaluate(() => document.fonts?.ready)
  await page.waitForTimeout(250)
}

export async function setAppearance(page, base, style, scheme, accent = 'ocean') {
  await page.evaluate(async ([s, c, a]) => {
    const session = await (await fetch('/api/v1/auth/session')).json()
    await fetch('/api/v1/me/settings', { method: 'PATCH', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': session.csrfToken }, body: JSON.stringify({ 'ui.style': s, 'ui.color-scheme': c, 'ui.accent': a }) })
  }, [style, scheme, accent])
}

