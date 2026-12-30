import test from 'node:test'
import assert from 'node:assert/strict'
import { WardSession } from '@luminyra/ward'

// sdk/contract/server_test.go starts ward and sets these.
const { WARD_URL: baseUrl, WARD_APP_ID: appId, WARD_ORIGIN: origin } = process.env

/** The cookies of one browser, which JavaScript in the page cannot read. */
function browser() {
  const jar = new Map()
  return async (url, init) => {
    const headers = new Headers(init.headers)
    headers.set('Origin', origin)
    if (init.credentials === 'include' && jar.size) headers.set('Cookie', [...jar].map(pair => pair.join('=')).join('; '))
    const response = await fetch(url, { ...init, headers })
    for (const cookie of response.headers.getSetCookie()) {
      const [, name, value] = /^([^=]+)=([^;]*)/.exec(cookie)
      if (value && !/max-age=0/i.test(cookie)) jar.set(name, value)
      else jar.delete(name)
    }
    return response
  }
}

test('signs up, in, refreshes and out against ward', { skip: !baseUrl && 'WARD_URL is not set' }, async t => {
  const fetch = browser()
  const values = new Map()
  const logoutStorage = {
    getItem: key => values.get(key) ?? null,
    setItem: (key, value) => { values.set(key, value) },
    removeItem: key => { values.delete(key) },
  }
  const open = () => {
    const session = new WardSession({ baseUrl, appId, fetch, logoutStorage })
    t.after(() => session.clear())
    return session
  }
  const username = 'web' + Date.now()
  const password = 'correct horse battery'
  const session = open()
  await session.client.register({ username, password })
  await assert.rejects(session.client.login({ identifier: username, password: 'wrong password!!' }), { status: 401, code: 'INVALID_LOGIN' })
  const tokens = await session.client.login({ identifier: username, password })
  assert.equal(tokens.refreshToken, undefined)
  const first = session.accept(tokens).accessToken
  assert.equal((await session.client.getProfile()).username, username)
  assert.notEqual((await session.token(true)).accessToken, first)

  const reloaded = open()
  await reloaded.restore()
  assert.equal((await reloaded.client.getProfile()).username, username)
  await reloaded.logout()
  assert.equal(values.size, 0)
  await assert.rejects(open().restore(), { status: 401 })
})
