import { HttpError, type HttpOptions, userToken } from './http.js'
import { WardClient, type Ward } from './ward.js'

export interface WardSessionOptions extends Omit<HttpOptions, 'accessToken'> {
  appId: string
  organizationId?: string
  onError?: (error: unknown) => void
  /**
   * Remembers across reloads which session was signed out, never a token.
   * Defaults to localStorage, or to memory where there is none.
   */
  logoutStorage?: WardLogoutStorage
}

export type WardLogoutStorage = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>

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

/** The session of the browser's cookie, and whether its sign-out still has to reach ward. */
interface CookieSession {
  session?: string
  pending?: boolean
}

function sessionId(token?: string): string | undefined {
  try {
    const claims = token!.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')
    const { sid } = JSON.parse(atob(claims))
    return typeof sid === 'string' ? sid : undefined
  } catch {
    return undefined
  }
}

function defaultStorage(): WardLogoutStorage {
  try {
    if (globalThis.localStorage) return globalThis.localStorage
  } catch {
    // Browsers may refuse access to storage altogether.
  }
  const values = new Map<string, string>()
  return {
    getItem: key => values.get(key) ?? null,
    setItem: (key, value) => { values.set(key, value) },
    removeItem: key => { values.delete(key) },
  }
}

const signIns = /\/v1\/sessions:(?:login|signInWithCode|verifyFactor|signInWithPasskey|signInWithDevice)$/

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

/** One browser session per app, identity and organization. Tokens are never stored: the refresh token is the browser's HttpOnly cookie. */
export class WardSession {
  readonly client: WardClient
  readonly #options: WardSessionOptions
  #current?: SessionToken
  #pending?: Promise<SessionToken>
  #controller = new AbortController()
  #timer?: ReturnType<typeof setTimeout>
  readonly #storage: WardLogoutStorage
  /** Tabs share one cookie per app and host, and so this lock and record. */
  readonly #key: string

  constructor(options: WardSessionOptions) {
    this.#options = { ...options }
    this.#storage = options.logoutStorage ?? defaultStorage()
    this.#key = 'luminyra.ward:' + new URL(options.baseUrl, globalThis.location?.href).host + ':' + options.appId
    this.client = new WardClient({ ...options, accessToken: this.accessToken, fetch: this.#fetch })
  }

  // A sign-in replaces the cookie. Keep it apart from other tabs' refreshes and
  // sign-outs, and record it before one of them can act on the new cookie.
  readonly #fetch: typeof fetch = (input, init) => {
    const send = this.#options.fetch ?? globalThis.fetch
    if (!signIns.test(String(input))) return send(input, init)
    return this.#exclusive(async () => {
      const response = await send(input, init)
      if (response.ok) {
        const tokens = await response.clone().json().catch(() => undefined) as Ward.Tokens | undefined
        if (tokens?.accessToken) this.#record({ session: sessionId(tokens.accessToken) })
      }
      return response
    }, init?.signal ?? undefined)
  }

  /** One tab at a time where the browser has Web Locks: ward ends a session whose replaced token comes back late. */
  #exclusive<T>(work: () => Promise<T>, signal?: AbortSignal): Promise<T> {
    const locks = globalThis.navigator?.locks
    return locks ? locks.request(this.#key, { signal }, work) as Promise<T> : work()
  }

  get #cookie(): CookieSession {
    try {
      return JSON.parse(this.#storage.getItem(this.#key) ?? '{}') ?? {}
    } catch {
      return {}
    }
  }

  #record(value?: CookieSession): void {
    try {
      if (value?.session || value?.pending) this.#storage.setItem(this.#key, JSON.stringify(value))
      else this.#storage.removeItem(this.#key)
    } catch (error) {
      this.#options.onError?.(error)
    }
  }

  get current(): SessionToken | undefined {
    return this.#current && this.#current.expiresAt > Date.now() ? this.#current : undefined
  }

  /** Accept a completed login, invalidating any pending refresh. */
  accept(tokens: Ward.Tokens): SessionToken {
    const token = parse(tokens)
    this.clear()
    this.#record({ session: sessionId(token.accessToken) })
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

  /** Resume from the cookie. A sign-out that did not reach ward is completed first. */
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
    globalThis.removeEventListener?.('online', this.#retryLogout)
    this.#current = undefined
    this.#pending = undefined
    const controller = this.#controller
    this.#controller = new AbortController()
    controller.abort()
  }

  /**
   * Signs out here at once. If ward cannot be reached this rejects, and the
   * sign-out is completed when the browser is online again or by restore(),
   * which refuses the old session until then.
   */
  async logout(signal?: AbortSignal): Promise<void> {
    const token = this.current?.accessToken
    const mine = sessionId(this.#current?.accessToken)
    this.clear()
    const { session, pending } = this.#cookie
    if (mine && session && session !== mine) {
      // Another tab signed in since. The cookie is that session's, so end only this one.
      if (token) await new WardClient({ ...this.#options, accessToken: token }).revokeSession({ sessionId: mine }, signal)
      return
    }
    if (!pending) this.#record({ session: mine ?? session, pending: true })
    try {
      await this.#exclusive(async () => {
        if (!this.#cookie.pending) return // A newer sign-in replaced the cookie, or another tab was faster.
        await this.client.logout({}, signal)
        this.#record()
      }, signal)
    } catch (error) {
      if (this.#cookie.pending && !this.#current) globalThis.addEventListener?.('online', this.#retryLogout)
      throw error
    }
  }

  readonly #retryLogout = (): void => {
    const { signal } = this.#controller
    void this.#exclusive(() => this.#finishLogout(signal), signal)
      .then(() => globalThis.removeEventListener?.('online', this.#retryLogout))
      .catch(error => { if (!signal.aborted) this.#options.onError?.(error) })
  }

  /** Under the lock. Returns the tokens of a newer sign-in if the cookie turns out to be that one's. */
  async #finishLogout(signal: AbortSignal): Promise<Ward.Tokens | undefined> {
    const { session, pending } = this.#cookie
    if (!pending) return
    try {
      if (session) {
        // The cookie is unreadable, so ask whose it is before ending anything.
        const tokens = await this.client.refresh({}, signal)
        const found = sessionId(tokens.accessToken)
        if (found && found !== session) {
          this.#record({ session: found })
          return tokens
        }
      }
      await this.client.logout({}, signal)
    } catch (error) {
      if (!(error instanceof HttpError && error.status === 401)) throw error
    }
    this.#record()
  }

  async #renew(signal: AbortSignal): Promise<SessionToken> {
    try {
      return await this.#exclusive(async () => {
        if (this.#cookie.pending && !await this.#finishLogout(signal)) {
          throw new HttpError(401, 'UNAUTHENTICATED', 'Signed out')
        }
        const tokens = await this.client.refresh({ organizationId: this.#options.organizationId }, signal)
        signal.throwIfAborted()
        const token = parse(tokens)
        this.#record({ session: sessionId(token.accessToken) })
        return this.#install(token)
      }, signal)
    } catch (error) {
      signal.throwIfAborted()
      // Ward refuses a refresh for good with 401 only. A 403 is a wrong origin or setup and keeps the cookie.
      if (error instanceof HttpError && error.status === 401) this.clear()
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
