import { HttpError, type HttpOptions, userToken } from './http.js'
import { WardClient, type Ward } from './ward.js'

export interface WardSessionOptions extends Omit<HttpOptions, 'accessToken'> {
  appId: string
  organizationId?: string
  onError?: (error: unknown) => void
}

export interface SessionToken {
  readonly accessToken: string
  /** Unix milliseconds. */
  readonly expiresAt: number
}

function parse(tokens: Ward.Tokens): SessionToken {
  const expiresAt = Date.parse(tokens.accessTokenExpireTime ?? '')
  const accessToken = userToken(tokens.accessToken)
  if (!accessToken || tokens.secondFactor || !(expiresAt > Date.now())) {
    throw new TypeError('Expected a completed login with an unexpired access token')
  }
  return Object.freeze({ accessToken, expiresAt })
}

// A cancelled waiter must not cancel cookie rotation for other consumers.
function wait<T>(pending: Promise<T>, signal?: AbortSignal): Promise<T> {
  if (!signal) return pending
  return new Promise<T>((resolve, reject) => {
    const abort = () => reject(signal.reason)
    signal.addEventListener('abort', abort, { once: true })
    pending.then(resolve, reject).finally(() => signal.removeEventListener('abort', abort))
    if (signal.aborted) abort()
  })
}

/** One browser session per app, identity and organization. No persistent token storage. */
export class WardSession {
  readonly client: WardClient
  readonly #options: WardSessionOptions
  #current?: SessionToken
  #pending?: Promise<SessionToken>
  #controller = new AbortController()
  #timer?: ReturnType<typeof setTimeout>

  constructor(options: WardSessionOptions) {
    this.#options = { ...options }
    this.client = new WardClient({ ...options, accessToken: this.accessToken })
  }

  get current(): SessionToken | undefined {
    return this.#current && this.#current.expiresAt > Date.now() ? this.#current : undefined
  }

  /** Accept a completed login, invalidating any pending refresh. */
  accept(tokens: Ward.Tokens): SessionToken {
    const token = parse(tokens)
    this.clear()
    return this.#install(token)
  }

  readonly accessToken = async (): Promise<string> => (await this.token(false)).accessToken

  /** Compatible with PierSession.token. Only restore() may start a session from a cookie. */
  readonly token = async (fresh: boolean, signal?: AbortSignal): Promise<SessionToken> => {
    signal?.throwIfAborted()
    if (!this.#current && !this.#pending) throw new HttpError(401, 'UNAUTHENTICATED', 'Session unavailable')
    const current = this.current
    if (!fresh && current) return current
    return this.restore(signal)
  }

  async restore(signal?: AbortSignal): Promise<SessionToken> {
    signal?.throwIfAborted()
    if (!this.#pending) {
      clearTimeout(this.#timer)
      this.#pending = this.#renew(this.#controller.signal)
    }
    return wait(this.#pending, signal)
  }

  clear(): void {
    clearTimeout(this.#timer)
    this.#current = undefined
    this.#pending = undefined
    const controller = this.#controller
    this.#controller = new AbortController()
    controller.abort()
  }

  async logout(signal?: AbortSignal): Promise<void> {
    this.clear()
    await this.client.logout({}, signal)
  }

  async #renew(signal: AbortSignal): Promise<SessionToken> {
    try {
      const tokens = await this.client.refresh({ organizationId: this.#options.organizationId }, signal)
      signal.throwIfAborted()
      return this.#install(parse(tokens))
    } catch (error) {
      signal.throwIfAborted()
      if (error instanceof HttpError && [401, 403].includes(error.status)) this.clear()
      else if (this.current) this.#schedule(5000)
      throw error
    } finally {
      if (!signal.aborted) this.#pending = undefined
    }
  }

  #install(token: SessionToken): SessionToken {
    this.#current = token
    const remaining = token.expiresAt - Date.now()
    this.#schedule(remaining - Math.min(60000, remaining / 2))
    return token
  }

  #schedule(delay: number): void {
    const chunk = Math.min(2147483647, Math.max(1, delay))
    this.#timer = setTimeout(() => {
      if (delay > chunk) return this.#schedule(delay - chunk)
      const signal = this.#controller.signal
      void this.restore().catch(error => {
        if (!signal.aborted || error instanceof HttpError) this.#options.onError?.(error)
      })
    }, chunk)
  }
}
