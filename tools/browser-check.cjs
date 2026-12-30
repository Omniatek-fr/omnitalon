// Checks the local server with a real browser: the page of the program works, the page of another site gets nothing.
// Needs Playwright with its Chromium, and go on PATH.
//
//	NODE_PATH=<folder of playwright> node tools/browser-check.cjs
const { chromium } = require('playwright')
const { spawn, execFileSync } = require('node:child_process')
const { mkdtempSync, rmSync } = require('node:fs')
const { tmpdir } = require('node:os')
const { join } = require('node:path')
const http = require('node:http')

let failures = 0
function check(name, ok, seen) {
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${name}${ok ? '' : `: ${JSON.stringify(seen)}`}`)
  if (!ok) failures++
}

async function main() {
  const dir = mkdtempSync(join(tmpdir(), 'omnitalon-check-'))
  const demo = join(dir, 'demo')
  execFileSync('go', ['build', '-o', demo, './tools/demo'], { cwd: join(__dirname, '..'), stdio: 'inherit' })
  const program = spawn(demo, ['-scene', 'done', '-step', '150ms'], { stdio: ['ignore', 'pipe', 'inherit'] })
  const addresses = [], waiting = []
  let rest = ''
  program.stdout.on('data', (data) => {
    const lines = (rest + data).split('\n')
    rest = lines.pop()
    for (const line of lines) waiting.length ? waiting.shift()(line) : addresses.push(line)
  })
  const nextAddress = () => addresses.length ? addresses.shift() : new Promise((done) => waiting.push(done))

  const other = http.createServer((_, res) => res.setHeader('Content-Type', 'text/html').end('<title>another site</title>'))
  await new Promise((done) => other.listen(0, '127.0.0.1', done))
  const browser = await chromium.launch({ args: ['--host-resolver-rules=MAP *.test 127.0.0.1'] })
  try {
    const context = await browser.newContext()
    const page = await context.newPage()
    const address = await nextAddress()
    const [origin, token] = address.split('/#t=')
    await page.goto(address)

    // What the page of the program does.
    const signIn = (t) => fetch('/api/v1/session', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ token: t }) }).then((r) => r.status)
    check('the token opens the session', await page.evaluate(signIn, token) === 204)
    check('the cookie is out of reach of scripts', await page.evaluate(() => document.cookie) === '')
    await page.evaluate(() => {
      window.seen = { run: [], live: 0, errors: 0 }
      window.source = new EventSource('/api/v1/events')
      source.addEventListener('run', (e) => seen.run.push(JSON.parse(e.data).state))
      source.addEventListener('live', () => seen.live++)
      source.onerror = () => seen.errors++
    })
    await page.waitForFunction(() => seen.run.length > 0, null, { timeout: 5000 }).catch(() => {})
    const first = await page.evaluate(() => seen)
    check('EventSource receives the state on connection', first.run[0] === 'done' && first.errors === 0, first)
    check('a write goes through', await page.evaluate(() => fetch('/api/v1/run/start', { method: 'POST' }).then((r) => r.status)) === 200)
    await page.waitForFunction(() => seen.run.length > 2 && seen.run.at(-1) === 'done', null, { timeout: 15000 }).catch(() => {})
    const played = await page.evaluate(() => seen)
    check('the trial is followed to its end', played.run.at(-1) === 'done' && played.live > 0 && played.errors === 0, played)

    // Double clicks open many tabs: the browser must keep a connection for the requests.
    for (let i = 0; i < 7; i++) {
      const tab = await context.newPage()
      await tab.goto(origin)
      await tab.evaluate(() => { new EventSource('/api/v1/events') })
    }
    const answered = await Promise.race([
      page.evaluate(() => fetch('/api/v1/need').then((r) => r.status)), new Promise((done) => setTimeout(done, 5000, 'nothing'))])
    check('eight tabs leave a free connection', answered === 200, answered)
    for (const tab of context.pages().slice(1)) await tab.close()

    // What the page of another site can do, in the same browser. localhost and 127.0.0.1 with other ports are the closest.
    for (const site of [`http://127.0.0.1:${other.address().port}`, `http://localhost:${other.address().port}`, `http://evil.test:${other.address().port}`]) {
      const visitor = await context.newPage()
      await visitor.goto(site)
      const got = await visitor.evaluate(async (target) => {
        const attempt = (path, options) => fetch(target + path, { credentials: 'include', ...options }).then((r) => r.type === 'opaque' ? 'opaque' : 'answered', () => 'refused')
        const events = await new Promise((done) => {
          const source = new EventSource(target + '/api/v1/events', { withCredentials: true })
          source.addEventListener('run', () => done('received'))
          source.onerror = () => { source.close(); done('refused') }
        })
        const frame = document.createElement('iframe')
        frame.src = target
        document.body.append(frame)
        return { read: await attempt('/api/v1/run'), json: await attempt('/api/v1/run/start', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' }),
          blind: await attempt('/api/v1/run/start', { method: 'POST', mode: 'no-cors' }), events }
      }, origin)
      check(`nothing is readable from ${new URL(site).hostname}, another port`,
        got.read === 'refused' && got.json === 'refused' && got.blind !== 'answered' && got.events === 'refused', got)
      await visitor.waitForTimeout(200)
      check('  its frame stays empty', !visitor.frames().some((f) => f.url().startsWith(origin)), visitor.frames().map((f) => f.url()))
      await visitor.evaluate((target) => {
        const form = Object.assign(document.createElement('form'), { method: 'POST', action: target + '/api/v1/quit' })
        document.body.append(form)
        form.submit()
      }, origin)
      await visitor.waitForLoadState()
      await visitor.close()
    }
    const state = await page.evaluate(() => fetch('/api/v1/run').then((r) => r.json()))
    check('no write of these sites had an effect', state.state === 'done' && state.id === 2, state)
    const rebound = await context.newPage()
    const answer = await rebound.goto(`http://rebound.test:${new URL(origin).port}/`)
    check('a name made to point here is refused', answer.status() === 421, answer.status())

    const stranger = await (await browser.newContext()).newPage() // another profile, or a page restored without its cookie
    await stranger.goto(origin)
    check('a used token opens nothing', await stranger.evaluate(signIn, token) === 401)
    check('the next one does', await stranger.evaluate(signIn, (await nextAddress()).split('/#t=')[1]) === 204)

    // Two double clicks while the browser starts: two tabs load the same address together. The page reads again after a 401.
    const enter = async (t) => {
      const post = await fetch('/api/v1/session', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ token: t }) })
      if (post.status !== 401) return post.status
      await new Promise((done) => setTimeout(done, 500))
      return (await fetch('/api/v1/run')).status === 200 ? 'read again' : 'refused'
    }
    const pairs = []
    for (let i = 0; i < 20; i++) {
      const fresh = await browser.newContext()
      const tabs = [await fresh.newPage(), await fresh.newPage()]
      const [, t] = (await nextAddress()).split('/#t=')
      await Promise.all(tabs.map((tab) => tab.goto(origin)))
      pairs.push(...await Promise.all(tabs.map((tab) => tab.evaluate(enter, t))))
      await fresh.close()
    }
    check(`two tabs with the same token both open (${pairs.filter((p) => p === 'read again').length} of 20 read again)`, !pairs.includes('refused'), pairs)

    await page.evaluate(() => { seen.errors = 0; return fetch('/api/v1/quit', { method: 'POST' }) })
    const ended = await Promise.race([new Promise((done) => program.exitCode !== null ? done(program.exitCode) : program.on('exit', done)),
      new Promise((done) => setTimeout(done, 5000, 'still running'))])
    check('quit ends the program', ended === 0, ended)
  } finally {
    await browser.close()
    other.close()
    program.kill()
    rmSync(dir, { recursive: true, force: true })
  }
}

main().then(() => { process.exitCode = failures ? 1 : 0 }, (error) => { console.error(error); process.exitCode = 1 })
