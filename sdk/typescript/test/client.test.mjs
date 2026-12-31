import assert from 'node:assert/strict'
import test from 'node:test'
import { WardClient, HttpError } from '@luminyra/ward'

const baseUrl = 'https://gateway.test/api/'
function recording(...responses) {
  const calls = []
  const fetch = async (url, init) => {
    calls.push({ url, ...init })
    return responses.shift() ?? Response.json({})
  }
  return { options: { baseUrl, fetch, accessToken: 'current' }, calls }
}

test('only the reviewed user methods are exposed', () => {
  assert.equal(Object.getOwnPropertyNames(WardClient.prototype).length - 1, 51)
})

test('Ward sends the browser app ID on every call and isolates its refresh cookie', async () => {
  const { options, calls } = recording(Response.json({ accessToken: 'new' }))
  let token
  const client = new WardClient({ ...options, appId: 'app', accessToken: async () => token })
  token = (await client.login({ identifier: 'ada', password: 'example' })).accessToken
  await client.getProfile()
  token = 'rotated'
  await client.getProfile()
  await client.refresh()
  await client.logout()
  for (const call of calls) assert.equal(call.headers.get('X-Ward-App'), 'app')
  for (const i of [0, 3, 4]) {
    assert.equal(calls[i].credentials, 'include')
    assert.equal(calls[i].headers.has('Authorization'), false)
  }
  assert.equal(calls[0].url, baseUrl + 'v1/sessions:login')
  assert.equal(calls[1].url, baseUrl + 'v1/me')
  assert.equal(calls[1].credentials, 'omit')
  assert.equal(calls[1].headers.get('Authorization'), 'Bearer new')
  assert.equal(calls[2].headers.get('Authorization'), 'Bearer rotated')
  assert.equal(calls[3].body, '{}')
  assert.equal(calls[4].body, '{}')
})

test('app ID required', () => {
  assert.throws(() => new WardClient({ baseUrl, appId: '' }), TypeError)
})

test('rejects explicit refresh tokens in JavaScript callers', async () => {
  const { options, calls } = recording()
  const client = new WardClient({ ...options, appId: 'app' })
  await assert.rejects(client.refresh({ refreshToken: 'secret' }), TypeError)
  await assert.rejects(client.logout({ refresh_token: 'secret' }), TypeError)
  assert.equal(calls.length, 0)
})

test('rejects service keys and reports HTTP errors', async () => {
  const options = { baseUrl: 'https://gateway.test', appId: 'app',
    fetch: async () => Response.json({ code: 'DENIED' }, { status: 403 }) }
  for (const accessToken of ['sk_example', 'ward_sk_example', 'till_sk_example', 'parley_sk_example', 'berth_enroll_example', 'my-app_enroll_example']) {
    await assert.rejects(new WardClient({ ...options, accessToken }).getProfile(), TypeError)
  }
  await assert.rejects(new WardClient({ ...options, accessToken: 'user' }).getProfile(),
    error => error instanceof HttpError && error.status === 403 && error.code === 'DENIED')
})
