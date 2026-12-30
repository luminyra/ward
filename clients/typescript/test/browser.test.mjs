import assert from 'node:assert/strict'
import test from 'node:test'
import { WardPasskeys, wardOidc, completeSignIn } from '@luminyra/ward'

test('WebAuthn returns the response to the matching one-time challenge', async t => {
  const request = { challengeId: 'one', options: { challenge: 'abc' } }
  class PublicKeyCredential {
    static parseRequestOptionsFromJSON = o => o
    static parseCreationOptionsFromJSON = o => o
    toJSON() { return { id: 'key' } }
  }
  async function respond({ publicKey }) {
    assert.equal(publicKey, request.options)
    return new PublicKeyCredential()
  }
  for (const [key, value] of Object.entries({
    PublicKeyCredential, navigator: { credentials: { create: respond, get: respond } },
  })) {
    const previous = Object.getOwnPropertyDescriptor(globalThis, key)
    Object.defineProperty(globalThis, key, { value, configurable: true })
    t.after(() => previous ? Object.defineProperty(globalThis, key, previous) : delete globalThis[key])
  }
  const client = {
    beginPasskey: async () => request, beginPasskeyRegistration: async () => request,
    createPasskey: input => input, signInWithPasskey: input => input,
  }
  const passkeys = new WardPasskeys(client)
  assert.deepEqual(await passkeys.register('work'), { name: 'work', challengeId: 'one', credential: { id: 'key' } })
  assert.deepEqual(await passkeys.login(), { device: undefined, challengeId: 'one', credential: { id: 'key' } })
  client.beginPasskey = async () => ({})
  await assert.rejects(passkeys.login(), /Incomplete/)
})

test('Ward OIDC delegates PKCE, callback and token validation to the manager', async () => {
  class Manager {
    constructor(settings) { this.settings = settings }
    async signinRedirectCallback(url) { return url }
  }
  const issuer = 'https://id.test'
  const redirect = 'https://app.test/return'
  const oidc = wardOidc(Manager, issuer, 'app', redirect)
  assert.equal(oidc.manager.settings.disablePKCE, false)
  assert.equal(oidc.manager.settings.response_type, 'code')
  const valid = redirect + '?iss=' + encodeURIComponent(issuer) + '&state=s&code=c'
  assert.equal(await oidc.callback(valid), valid)
  await assert.rejects(oidc.callback(valid + '&iss=wrong'), /Unexpected/)
  await assert.rejects(oidc.callback(valid.replace('app.test', 'wrong.test')), /Unexpected/)
  assert.throws(() => wardOidc(Manager, 'http://id.test', 'app', redirect), /secure/)
})

test('MFA preserves the login challenge and skips cancelled or expired attempts', async () => {
  const result = { accessToken: 't' }
  const client = { verifyFactor: async input => {
    assert.deepEqual(input, { challengeId: 'c', code: '012345' })
    return result
  } }
  const tokens = { secondFactor: { challengeId: 'c', expireTime: new Date(Date.now() + 60000).toISOString() } }
  assert.equal(await completeSignIn(client, result, assert.fail), result)
  assert.equal(await completeSignIn(client, tokens, async () => ' 012345 '), result)
  await assert.rejects(completeSignIn(client, tokens, async () => null), { name: 'AbortError' })
  tokens.secondFactor.expireTime = new Date(0).toISOString()
  await assert.rejects(completeSignIn(client, tokens, assert.fail), /expired/)
})
