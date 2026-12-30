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
