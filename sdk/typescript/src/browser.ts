import type { Ward, WardClient } from './ward.js'

async function credentialFor(request: Ward.PasskeyRequest, create: boolean, signal?: AbortSignal) {
  const { challengeId, options } = request
  if (!challengeId || !options) throw new Error('Incomplete Ward passkey challenge')
  if (!globalThis.PublicKeyCredential || !navigator.credentials ||
      !PublicKeyCredential.parseRequestOptionsFromJSON || !PublicKeyCredential.parseCreationOptionsFromJSON) {
    throw new Error('This browser does not support WebAuthn JSON')
  }
  const answer = create
    ? await navigator.credentials.create({
        publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(options as unknown as PublicKeyCredentialCreationOptionsJSON),
        signal,
      })
    : await navigator.credentials.get({
        publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(options as unknown as PublicKeyCredentialRequestOptionsJSON),
        signal,
      })
  if (!(answer instanceof PublicKeyCredential)) throw new Error('No passkey returned')
  return { challengeId, credential: { ...answer.toJSON() } }
}

/** Call from a user gesture. The authenticator, not the SDK, owns the private key. */
export class WardPasskeys {
  constructor(private readonly client: WardClient) {}

  async register(name: string, password?: string, signal?: AbortSignal) {
    const challenge = await this.client.beginPasskeyRegistration({ password }, signal)
    const answer = await credentialFor(challenge, true, signal)
    return this.client.createPasskey({ ...answer, name }, signal)
  }

  async login(device?: Ward.Device, signal?: AbortSignal) {
    const challenge = await this.client.beginPasskey({}, signal)
    const answer = await credentialFor(challenge, false, signal)
    return this.client.signInWithPasskey({ ...answer, device }, signal)
  }
}

interface RedirectManager {
  signinRedirect(): Promise<void>
  signinRedirectCallback(url: string): Promise<{ access_token: string, expires_at?: number }>
}

interface WardOidcSettings {
  authority: string
  client_id: string
  redirect_uri: string
  response_type: 'code'
  scope: string
  disablePKCE: false
  automaticSilentRenew: boolean
}

/**
 * Inject oidc-client-ts UserManager. It performs discovery, S256 PKCE, state
 * and token checks and owns OIDC refresh. Do not mix with cookie refresh.
 */
export function wardOidc<T extends RedirectManager>(
  Manager: new (settings: WardOidcSettings) => T,
  issuer: string, appId: string, redirectUri: string, scope = 'openid profile',
) {
  const redirect = new URL(redirectUri)
  for (const url of [new URL(issuer), redirect]) {
    if (url.username || url.password || url.hash || url.search ||
        !(url.protocol === 'https:' || (url.protocol === 'http:' &&
          ['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)))) {
      throw new TypeError('Expected a secure issuer and callback without query or fragment')
    }
  }
  if (!appId.trim() || !scope.split(/\s+/).includes('openid')) throw new TypeError('Missing app ID or openid scope')
  const manager = new Manager({
    authority: issuer, client_id: appId, redirect_uri: redirectUri, response_type: 'code',
    scope, disablePKCE: false, automaticSilentRenew: true,
  })
  return {
    manager,
    login: () => manager.signinRedirect(),
    async callback(url = location.href) {
      const result = new URL(url)
      const issuers = result.searchParams.getAll('iss')
      if (result.origin !== redirect.origin || result.pathname !== redirect.pathname ||
          result.username || result.password || result.hash || issuers.length !== 1 || issuers[0] !== issuer) {
        throw new Error('Unexpected Ward redirect or issuer')
      }
      return manager.signinRedirectCallback(url)
    },
  }
}

/** Finish a password or one-time-code login. Pass the result to WardSession.accept. */
export async function completeSignIn(
  client: Pick<WardClient, 'verifyFactor'>,
  tokens: Ward.Tokens,
  prompt: (challenge: Readonly<Ward.SecondFactor>, signal?: AbortSignal) => Promise<string | null>,
  signal?: AbortSignal,
): Promise<Ward.Tokens> {
  signal?.throwIfAborted()
  const factor = tokens.secondFactor
  if (!factor) return tokens
  const { challengeId } = factor
  const deadline = Date.parse(factor.expireTime ?? '')
  if (!challengeId || !(deadline > Date.now())) throw new Error('Invalid or expired Ward challenge')
  const code = (await prompt(factor, signal))?.trim()
  signal?.throwIfAborted()
  if (!code) throw new DOMException('Second factor cancelled', 'AbortError')
  if (deadline <= Date.now()) throw new Error('Expired Ward challenge')
  return client.verifyFactor({ challengeId, code }, signal)
}
