// Live E2E browser driver. One invocation = one step file (JS body run with page in scope).
// Keeps the session in a persistent profile; logs console + Gateway traffic; screenshots on demand.
// Usage: E2E_DIR=<out dir> node drive.mjs <step.js> [url]   (Chromium started with --remote-debugging-port=9222)
import { chromium } from 'playwright'
import { appendFileSync, mkdirSync, readFileSync } from 'node:fs'
import path from 'node:path'

const OUT = process.env.E2E_DIR ?? path.resolve('e2e-out')
const SHOTS = path.join(OUT, 'screenshots')
mkdirSync(SHOTS, { recursive: true })
const stepFile = process.argv[2]
const startUrl = process.argv[3]
const stepName = path.basename(stepFile, '.js')
const log = (file, obj) => appendFileSync(path.join(OUT, file), JSON.stringify({ t: new Date().toISOString(), step: stepName, ...obj }) + '\n')

const browser = await chromium.connectOverCDP('http://localhost:9222')
const ctx = browser.contexts()[0]
const page = ctx.pages()[0] ?? await ctx.newPage()
await page.setViewportSize({ width: 1440, height: 900 })
page.setDefaultTimeout(20000)
page.on('console', m => log('browser-console.jsonl', { type: m.type(), text: m.text().slice(0, 500) }))
page.on('pageerror', e => log('browser-console.jsonl', { type: 'pageerror', text: String(e).slice(0, 500) }))
page.on('response', async r => {
  const u = r.url()
  if (!u.includes(':8000/')) return
  const req = r.request()
  log('network.jsonl', { method: req.method(), url: u.replace(/^https?:\/\/[^/]+/, ''), status: r.status(),
    request_id: r.headers()['x-request-id'] ?? null, cors: r.headers()['access-control-allow-origin'] ?? null })
})

let n = 0
const shot = async (label, opts = {}) => {
  const f = path.join(SHOTS, `${stepName}-${String(++n).padStart(2, '0')}-${label}.png`)
  await page.screenshot({ path: f, fullPage: opts.full ?? true })
  console.log('shot', path.basename(f))
}
const look = async () => {  // visible text + controls, for finding selectors
  const text = (await page.locator('body').innerText()).slice(0, 2500)
  const controls = await page.$$eval('button, a, input, select, textarea, [role=button], [role=tab]', els => els
    .filter(e => e.offsetParent !== null)
    .map(e => `${e.tagName.toLowerCase()}${e.type ? '[' + e.type + ']' : ''} name=${e.name || ''} aria=${e.getAttribute('aria-label') || ''} text=${(e.innerText || e.value || e.placeholder || '').trim().slice(0, 50)}`))
  console.log('URL', page.url(), '\n--- TEXT\n' + text + '\n--- CONTROLS\n' + controls.join('\n'))
}

try {
  if (startUrl) await page.goto(startUrl, { waitUntil: 'networkidle' })
  const body = readFileSync(stepFile, 'utf8')
  const fn = new Function('page', 'shot', 'look', 'log', `return (async () => { ${body} })()`)
  await fn(page, shot, look, log)
} catch (e) {
  console.log('STEP ERROR', String(e).slice(0, 800))
  await shot('error').catch(() => {})
} finally {
  await browser.close()  // disconnect only; the browser and its session stay up
}
