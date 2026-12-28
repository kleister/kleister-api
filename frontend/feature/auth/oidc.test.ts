import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  authorizeUrl,
  challengeFor,
  discover,
  endSessionUrl,
  exchangeCode,
  randomString,
  refreshTokens,
} from './oidc'

const configuration = {
  authorization_endpoint: 'https://idp.example.com/auth',
  token_endpoint: 'https://idp.example.com/token',
  end_session_endpoint: 'https://idp.example.com/logout',
}

function respond(body: unknown, status = 200) {
  return vi.fn().mockResolvedValue({
    ok: status >= 200 && status < 300,
    status,
    json: async () => body,
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('oidc', () => {
  it('derives the S256 challenge of the RFC 7636 example', async () => {
    expect(
      await challengeFor('dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk')
    ).toBe('E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM')
  })

  it('creates url safe random strings', () => {
    const value = randomString()

    expect(value).toMatch(/^[A-Za-z0-9_-]+$/)
    expect(value).not.toBe(randomString())
  })

  it('builds the authorization url with PKCE', () => {
    const url = new URL(
      authorizeUrl(configuration, {
        clientId: 'web',
        redirectUri: 'https://kleister.example.com/auth/callback',
        scopes: ['openid', 'email'],
        state: 's1',
        challenge: 'c1',
      })
    )

    expect(url.origin + url.pathname).toBe('https://idp.example.com/auth')
    expect(url.searchParams.get('response_type')).toBe('code')
    expect(url.searchParams.get('client_id')).toBe('web')
    expect(url.searchParams.get('scope')).toBe('openid email')
    expect(url.searchParams.get('code_challenge_method')).toBe('S256')
    expect(url.searchParams.get('state')).toBe('s1')
  })

  it('discovers the endpoints and refuses an incomplete document', async () => {
    const fetchMock = respond(configuration)
    vi.stubGlobal('fetch', fetchMock)

    expect(await discover('https://idp.example.com/')).toEqual(configuration)
    expect(fetchMock).toHaveBeenCalledWith(
      'https://idp.example.com/.well-known/openid-configuration'
    )

    vi.stubGlobal('fetch', respond({}))
    await expect(discover('https://idp.example.com')).rejects.toThrow()

    vi.stubGlobal('fetch', respond({}, 500))
    await expect(discover('https://idp.example.com')).rejects.toThrow('500')
  })

  it('exchanges a code for tokens', async () => {
    const fetchMock = respond({
      id_token: 'id',
      access_token: 'access',
      refresh_token: 'refresh',
      expires_in: 100,
    })
    vi.stubGlobal('fetch', fetchMock)

    const tokens = await exchangeCode(configuration, {
      clientId: 'web',
      redirectUri: 'https://kleister.example.com/auth/callback',
      code: 'code',
      verifier: 'verifier',
    })

    expect(tokens.idToken).toBe('id')
    expect(tokens.refreshToken).toBe('refresh')
    expect(tokens.expiresAt).toBeGreaterThan(Date.now() / 1000)

    const body = fetchMock.mock.calls[0][1].body as URLSearchParams

    expect(body.get('grant_type')).toBe('authorization_code')
    expect(body.get('code_verifier')).toBe('verifier')
  })

  it('keeps the refresh token when the issuer does not rotate it', async () => {
    vi.stubGlobal('fetch', respond({ id_token: 'id2', expires_in: 60 }))

    const tokens = await refreshTokens(configuration, {
      clientId: 'web',
      refreshToken: 'old',
    })

    expect(tokens.refreshToken).toBe('old')
  })

  it('fails on a refused or incomplete token response', async () => {
    vi.stubGlobal('fetch', respond({}, 400))
    await expect(
      refreshTokens(configuration, { clientId: 'web', refreshToken: 'x' })
    ).rejects.toThrow('400')

    vi.stubGlobal('fetch', respond({ access_token: 'only' }))
    await expect(
      refreshTokens(configuration, { clientId: 'web', refreshToken: 'x' })
    ).rejects.toThrow('id token')
  })

  it('builds the end session url only when the issuer has one', () => {
    const url = new URL(
      endSessionUrl(configuration, 'id', 'https://kleister.example.com/')!
    )

    expect(url.searchParams.get('id_token_hint')).toBe('id')
    expect(
      endSessionUrl(
        { ...configuration, end_session_endpoint: undefined },
        'id',
        'https://kleister.example.com/'
      )
    ).toBeUndefined()
  })
})
