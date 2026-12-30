import test from 'node:test'
import assert from 'node:assert/strict'
import { setImmediate } from 'node:timers/promises'
import { WardSession } from '@luminyra/ward'

function tokens(accessToken, ttl = 10000) {
  return { accessToken, accessTokenExpireTime: new Date(Date.now() + ttl).toISOString() }
}

function managed(t, fetch, onError) {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'], now: 100000 })
  const session = new WardSession({ baseUrl: 'https://auth.test', appId: 'app', organizationId: 'org', fetch, onError })
  t.after(() => session.clear())
  return session
}

test('rotates once for concurrent consumers and isolates cancellation', async t => {
  let requests = 0
  const session = managed(t, async (url, request) => {
    requests++
    assert.match(url, /sessions:refresh$/)
    assert.equal(request.credentials, 'include')
    assert.equal(request.headers.get('authorization'), null)
    assert.deepEqual(JSON.parse(request.body), { organizationId: 'org' })
    await setImmediate()
    assert.equal(request.signal.aborted, false)
    return Response.json(tokens('new'))
  })
  const controller = new AbortController()
  const aborted = session.restore(controller.signal)
  const shared = session.token(true)
  const first = session.accessToken()
  controller.abort()
  await assert.rejects(aborted, { name: 'AbortError' })
  assert.equal((await shared).accessToken, 'new')
  assert.equal(await first, 'new')
  assert.equal(requests, 1)
})

test('renews before expiry, retries transient errors and stops on revocation', async t => {
  const errors = []
  let calls = 0
  const session = managed(t, () => {
    if (++calls === 1) throw new TypeError('offline')
    return calls === 2 ? Response.json(tokens('new')) : new Response(null, { status: 401 })
  }, error => errors.push(error))
  session.accept(tokens('old', 20000))
  t.mock.timers.tick(10000)
  await setImmediate()
  assert.equal(await session.accessToken(), 'old')
  t.mock.timers.tick(5000)
  await setImmediate()
  assert.equal(await session.accessToken(), 'new')
  t.mock.timers.tick(5000)
  await setImmediate()
  assert.equal(session.current, undefined)
  await assert.rejects(session.accessToken(), { status: 401 })
  assert.equal(errors[0].message, 'offline')
  assert.equal(errors[1].status, 401)
  t.mock.timers.tick(60000)
  assert.equal(calls, 3)
})

test('an old account cannot overwrite a new login and failed logout clears the local session', async t => {
  const session = managed(t, async url => {
    if (url.endsWith(':logout')) return new Response(null, { status: 503 })
    await setImmediate()
    return Response.json(tokens('old'))
  })
  const stale = session.restore()
  session.accept(tokens('new'))
  await assert.rejects(stale, { name: 'AbortError' })
  assert.equal(await session.accessToken(), 'new')
  await assert.rejects(session.logout(), { status: 503 })
  assert.equal(session.current, undefined)
  await assert.rejects(session.token(true), { status: 401 })
})

test('rejects incomplete logins, expired tokens and machine credentials', t => {
  const session = managed(t)
  assert.throws(() => session.accept({ ...tokens('user'), secondFactor: {} }), TypeError)
  assert.throws(() => session.accept(tokens('user', 0)), TypeError)
  assert.throws(() => session.accept(tokens('ward_sk_example')), TypeError)
  assert.equal(session.current, undefined)
})

const jwt = sid => 'h.' + Buffer.from(JSON.stringify({ sid })).toString('base64url') + '.s'

/** Ward with the one cookie that all tabs of a browser share. Each session keeps its latest token only. */
function browser() {
  const values = new Map()
  const ward = { cookie: undefined, ended: [], offline: false, calls: [], status: undefined, running: 0, overlap: false }
  let serial = 0
  const answer = sid => {
    ward.cookie = { sid, token: ++serial }
    ward.latest = { ...ward.latest, [sid]: serial }
    return Response.json(tokens(jwt(sid), 60000))
  }
  ward.fetch = async (url, init) => {
    const call = url.split('/v1/')[1]
    ward.calls.push(call)
    if (ward.offline) throw new TypeError('offline')
    if (ward.status) return new Response(null, { status: ward.status })
    ward.overlap ||= ++ward.running > 1
    const sent = ward.cookie
    await setImmediate()
    ward.running--
    if (call === 'sessions:login') return answer(JSON.parse(init.body).identifier)
    if (call === 'sessions:logout') {
      if (sent) ward.ended.push(sent.sid)
      ward.cookie = undefined
      return Response.json({})
    }
    if (call.endsWith(':revoke')) {
      ward.ended.push(call.split(/[/:]/)[2])
      return Response.json({})
    }
    if (!sent || ward.ended.includes(sent.sid) || ward.latest[sent.sid] !== sent.token) {
      if (sent) ward.ended.push(sent.sid)
      return new Response(null, { status: 401 })
    }
    return answer(sent.sid)
  }
  const logoutStorage = {
    getItem: key => values.get(key) ?? null,
    setItem: (key, value) => { values.set(key, value) },
    removeItem: key => { values.delete(key) },
  }
  const open = (extra = {}) => new WardSession({ baseUrl: 'https://auth.test', appId: 'app', fetch: ward.fetch, logoutStorage, ...extra })
  const signIn = async (session, identifier) => session.accept(await session.client.login({ identifier }))
  return { ward, values, open, signIn }
}

test('a failed logout survives a reload and is completed before anything is restored', async () => {
  const { ward, values, open, signIn } = browser()
  const before = open()
  await signIn(before, 'ada')
  ward.offline = true
  await assert.rejects(before.logout(), { message: 'offline' })
  before.clear()
  assert.deepEqual([...values.values()].map(value => JSON.parse(value)), [{ session: 'ada', pending: true }])
  const after = open() // The page was loaded again.
  await assert.rejects(after.restore(), { message: 'offline' })
  assert.equal(after.current, undefined)
  ward.offline = false
  await assert.rejects(after.restore(), { status: 401 })
  assert.deepEqual(ward.ended, ['ada'])
  assert.equal(ward.cookie, undefined)
  assert.equal(values.size, 0)
})

test('a logout is retried when the browser is online again', async t => {
  const { ward, open, signIn } = browser()
  const events = new EventTarget()
  for (const name of ['addEventListener', 'removeEventListener']) {
    globalThis[name] = events[name].bind(events)
    t.after(() => { delete globalThis[name] })
  }
  const session = open()
  await signIn(session, 'ada')
  ward.offline = true
  await assert.rejects(session.logout())
  ward.offline = false
  events.dispatchEvent(new Event('online'))
  for (let i = 0; i < 20 && !ward.ended.length; i++) await setImmediate()
  assert.deepEqual(ward.ended, ['ada'])
})

test('a pending logout never ends a newer login', async () => {
  const { ward, open, signIn } = browser()
  const first = open()
  await signIn(first, 'ada')
  ward.offline = true
  await assert.rejects(first.logout())
  ward.offline = false
  await signIn(first, 'grace')
  const reloaded = open()
  assert.equal((await reloaded.restore()).accessToken, jwt('grace'))
  reloaded.clear()
  first.clear()

  // Even if the sign-in went around the session, so that the mark is still there.
  ward.offline = true
  const second = open()
  await assert.rejects(second.logout())
  ward.offline = false
  await ward.fetch('https://auth.test/v1/sessions:login', { body: '{"identifier":"lin"}' })
  const third = open()
  assert.equal((await third.restore()).accessToken, jwt('lin'))
  assert.deepEqual(ward.ended, [])
  third.clear()
  second.clear()
})

test('a tab signs out only its own session after another tab signed in', async () => {
  const { ward, open, signIn } = browser()
  const old = open()
  await signIn(old, 'ada')
  const other = open()
  await signIn(other, 'grace')
  await old.logout()
  assert.deepEqual(ward.ended, ['ada'])
  assert.equal((await other.token(true)).accessToken, jwt('grace'))
  other.clear()
})

test('tabs take turns refreshing the shared cookie', { skip: !globalThis.navigator?.locks && 'no Web Locks' }, async () => {
  const { ward, open, signIn } = browser()
  const tabs = [open(), open(), open()]
  await signIn(tabs[0], 'ada')
  await Promise.all(tabs.map(tab => tab.restore()))
  assert.equal(ward.overlap, false)
  assert.deepEqual(ward.ended, [])
  tabs.forEach(tab => tab.clear())
})

test('works without storage and keeps the session on 403', async () => {
  const { ward, open, signIn } = browser()
  const session = open({ logoutStorage: undefined })
  await signIn(session, 'ada')
  ward.status = 403
  await assert.rejects(session.token(true), { status: 403 })
  assert.equal(session.current.accessToken, jwt('ada'))
  ward.status = undefined
  await session.logout()
  assert.deepEqual(ward.ended, ['ada'])
  await assert.rejects(session.restore(), { status: 401 })
})
