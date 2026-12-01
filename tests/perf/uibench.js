// Browser timings for the bookmark organizer: cold load, warm return, folder switch, search.
// usage: node uibench.js <base> <user> <pw> <runs> [rttMs]
const { chromium } = require('playwright')
const [base, user, pw, runsArg, rttArg] = process.argv.slice(2)
const runs = Number(runsArg || 7), rtt = Number(rttArg || 0)
const med = (a) => { const s = [...a].sort((x, y) => x - y); return s[Math.floor(s.length / 2)] }
const p95 = (a) => { const s = [...a].sort((x, y) => x - y); return s[Math.min(s.length - 1, Math.ceil(s.length * 0.95) - 1)] }
;(async () => {
  const browser = await chromium.launch()
  const out = { cold: [], warm: [], warmBlank: [], folder: [], search: [], requests: [] }
  for (let i = 0; i < runs; i++) {
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } })
    const page = await ctx.newPage()
    // First bookmark row, timed inside the page from navigation start.
    await page.addInitScript(() => { const mo = new MutationObserver(() => { if (document.querySelector('[data-bm-id]')) { window.__rows = performance.now(); mo.disconnect() } }); document.addEventListener('DOMContentLoaded', () => mo.observe(document.body, { childList: true, subtree: true })) })
    if (rtt) { const c = await ctx.newCDPSession(page); await c.send('Network.enable'); await c.send('Network.emulateNetworkConditions', { offline: false, latency: rtt, downloadThroughput: -1, uploadThroughput: -1 }) }
    await page.goto(base + '/auth/login')
    await page.getByLabel('Username').fill(user)
    await page.getByLabel('Password', { exact: true }).fill(pw)
    await page.getByRole('button', { name: 'Sign in', exact: true }).click()
    await page.waitForURL((u) => !u.pathname.startsWith('/auth/login'))
    // Cold: full page load of /bookmarks until the first bookmark row is visible.
    let reqs = 0
    page.on('request', (r) => { if (r.url().includes('/api/')) reqs++ })
    let t = Date.now()
    await page.goto(base + '/bookmarks')
    await page.locator('[data-bm-id]').first().waitFor()
    out.cold.push(Math.round(await page.evaluate(() => window.__rows))); out.requests.push(reqs)
    // Folder switch: expand the first topic folder, then open its first subfolder (40 bookmarks).
    await page.evaluate(() => document.querySelectorAll('[data-folder-id]')[2].querySelector('.tree-toggle').click())
    await page.waitForFunction(() => document.querySelectorAll('[data-folder-id]')[3]?.getAttribute('aria-level') === '4')
    await page.waitForTimeout(200)
    const label = await page.evaluate(() => document.querySelectorAll('[data-folder-id]')[3].textContent.trim())
    const ms = await page.evaluate((l) => new Promise((resolve) => {
      const t0 = performance.now()
      const done = () => document.querySelector('.pane-head h2')?.textContent === l && !document.querySelector('.pane-list [aria-busy="true"]') && document.querySelectorAll('[data-bm-id]').length >= 40
      const mo = new MutationObserver(() => { if (done()) { mo.disconnect(); resolve(performance.now() - t0) } })
      mo.observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true })
      document.querySelectorAll('[data-folder-id]')[3].click()
    }), label)
    t = Date.now() - Math.round(ms)
    out.folder.push(Date.now() - t)
    // Search.
    const sms = await page.evaluate(() => new Promise((resolve) => {
      const input = document.querySelector('input[aria-label="Search bookmarks"]')
      const t0 = performance.now()
      const done = () => document.querySelector('.pane-head h2')?.textContent === 'Search results' && document.querySelector('[data-bm-id]') && !document.querySelector('.pane-list [aria-busy="true"]')
      const mo = new MutationObserver(() => { if (done()) { mo.disconnect(); resolve(performance.now() - t0) } })
      mo.observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true })
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set
      set.call(input, 'maple'); input.dispatchEvent(new Event('input', { bubbles: true }))
    }))
    t = Date.now() - Math.round(sms)
    out.search.push(Date.now() - t)
    await page.getByLabel('Search bookmarks').fill('')
    // Warm return: in-app navigation to Tags then back to Bookmarks.
    await page.getByRole('link', { name: 'Tags' }).first().click()
    await page.waitForURL('**/tags')
    await page.waitForTimeout(300)
    t = Date.now()
    const wms = await page.evaluate(() => new Promise((resolve) => {
      const t0 = performance.now()
      const ready = () => !!(document.querySelector('[data-bm-id]') || /No bookmarks/.test(document.querySelector('.pane-list')?.textContent || ''))
      const mo = new MutationObserver(() => { if (ready()) { mo.disconnect(); resolve(performance.now() - t0) } })
      mo.observe(document.body, { subtree: true, childList: true, characterData: true })
      ;[...document.querySelectorAll('a')].find((a) => a.textContent.trim() === 'Bookmarks').click()
    }))
    // Was the bookmark list visible on the first frame after navigation?
    out.warm.push(Math.round(wms)); out.warmBlank.push(wms > 50 ? 1 : 0)
    await ctx.close()
  }
  await browser.close()
  const row = (k) => `${k.padEnd(14)} median ${String(med(out[k])).padStart(5)} ms  p95 ${String(p95(out[k])).padStart(5)} ms  (n=${out[k].length})`
  console.log(`rtt=${rtt}ms runs=${runs} chromium=${browser.version?.() ?? ''}`)
  for (const k of ['cold', 'folder', 'search', 'warm']) console.log(row(k))
  console.log(`warm returns that needed a network round trip before rows (>50 ms): ${out.warmBlank.reduce((a, b) => a + b, 0)}/${runs}`)
  console.log(`API requests during cold /bookmarks load: median ${med(out.requests)}`)
})().catch((e) => { console.error(e); process.exit(1) })
