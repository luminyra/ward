import { WardClient, type HttpOptions, type Ward } from '@luminyra/ward'

declare const options: HttpOptions
declare const appId: string
const ward = new WardClient({ ...options, appId })
const login: Promise<Ward.Tokens> = ward.login({ identifier: 'ada', password: 'example' })
// @ts-expect-error Browser refresh uses the HttpOnly cookie.
ward.refresh({ refreshToken: 'secret' })
// @ts-expect-error An application key cannot be supplied instead of an app ID.
new WardClient({ ...options, secretKey: 'secret' })

import { WardSession, type SessionToken } from '@luminyra/ward'
const session = new WardSession({ ...options, appId })
const token: SessionToken = await session.token(false, new AbortController().signal)
new WardClient({ ...options, appId, accessToken: session.accessToken })
