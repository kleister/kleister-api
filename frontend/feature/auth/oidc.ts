// A small OpenID Connect client for the browser: authorization code flow with
// PKCE against the issuer the server announces at /auth/config. The tokens are
// the ones of the issuer, the API accepts them as Bearer credentials.

export interface OidcConfiguration {
  authorization_endpoint: string
  token_endpoint: string
  end_session_endpoint?: string
}

export interface OidcTokens {
  idToken: string
  accessToken: string
  refreshToken: string
  // Seconds since the epoch.
  expiresAt: number
}

export interface PendingLogin {
  state: string
  verifier: string
  issuer: string
  clientId: string
  redirect: string
}

interface TokenResponse {
  id_token?: string
  access_token?: string
  refresh_token?: string
  expires_in?: number
}

function base64Url(bytes: Uint8Array): string {
  let text = ''

  for (const byte of bytes) {
    text += String.fromCharCode(byte)
  }

  return btoa(text).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export function randomString(bytes = 32): string {
  return base64Url(crypto.getRandomValues(new Uint8Array(bytes)))
}

export async function challengeFor(verifier: string): Promise<string> {
  const digest = await crypto.subtle.digest(
    'SHA-256',
    new TextEncoder().encode(verifier)
  )

  return base64Url(new Uint8Array(digest))
}

export async function discover(issuer: string): Promise<OidcConfiguration> {
  const response = await fetch(
    `${issuer.replace(/\/+$/, '')}/.well-known/openid-configuration`
  )

  if (!response.ok) {
    throw new Error(`discovery failed with status ${response.status}`)
  }

  const document = (await response.json()) as OidcConfiguration

  if (!document.authorization_endpoint || !document.token_endpoint) {
    throw new Error('discovery document lacks the endpoints')
  }

  return document
}

export function authorizeUrl(
  configuration: OidcConfiguration,
  options: {
    clientId: string
    redirectUri: string
    scopes: string[]
    state: string
    challenge: string
  }
): string {
  const url = new URL(configuration.authorization_endpoint)

  url.searchParams.set('response_type', 'code')
  url.searchParams.set('client_id', options.clientId)
  url.searchParams.set('redirect_uri', options.redirectUri)
  url.searchParams.set('scope', options.scopes.join(' '))
  url.searchParams.set('state', options.state)
  url.searchParams.set('code_challenge', options.challenge)
  url.searchParams.set('code_challenge_method', 'S256')

  return url.toString()
}

async function requestTokens(
  configuration: OidcConfiguration,
  form: Record<string, string>,
  previousRefreshToken = ''
): Promise<OidcTokens> {
  const response = await fetch(configuration.token_endpoint, {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: new URLSearchParams(form),
  })

  if (!response.ok) {
    throw new Error(`token request failed with status ${response.status}`)
  }

  const body = (await response.json()) as TokenResponse

  if (!body.id_token) {
    throw new Error('the issuer returned no id token')
  }

  return {
    idToken: body.id_token,
    accessToken: body.access_token ?? '',
    // An issuer may rotate the refresh token or keep the old one.
    refreshToken: body.refresh_token ?? previousRefreshToken,
    expiresAt: Math.floor(Date.now() / 1000) + (body.expires_in ?? 300),
  }
}

export function exchangeCode(
  configuration: OidcConfiguration,
  options: {
    clientId: string
    redirectUri: string
    code: string
    verifier: string
  }
): Promise<OidcTokens> {
  return requestTokens(configuration, {
    grant_type: 'authorization_code',
    client_id: options.clientId,
    redirect_uri: options.redirectUri,
    code: options.code,
    code_verifier: options.verifier,
  })
}

export function refreshTokens(
  configuration: OidcConfiguration,
  options: { clientId: string; refreshToken: string }
): Promise<OidcTokens> {
  return requestTokens(
    configuration,
    {
      grant_type: 'refresh_token',
      client_id: options.clientId,
      refresh_token: options.refreshToken,
    },
    options.refreshToken
  )
}

export function endSessionUrl(
  configuration: OidcConfiguration,
  idToken: string,
  returnTo: string
): string | undefined {
  if (!configuration.end_session_endpoint) {
    return undefined
  }

  const url = new URL(configuration.end_session_endpoint)

  url.searchParams.set('id_token_hint', idToken)
  url.searchParams.set('post_logout_redirect_uri', returnTo)

  return url.toString()
}
