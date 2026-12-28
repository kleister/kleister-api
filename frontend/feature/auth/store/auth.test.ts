import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const mockSetConfig = vi.fn()

// Mock the generated API client so we don't need a real server.
vi.mock('../../../client/client.gen', () => ({
  client: { setConfig: (...args: unknown[]) => mockSetConfig(...args) },
}))

const mockShowProfile = vi.fn()
const mockShowAuthConfig = vi.fn()

vi.mock('../../../client', () => ({
  showProfile: (...args: unknown[]) => mockShowProfile(...args),
  showAuthConfig: (...args: unknown[]) => mockShowAuthConfig(...args),
}))

// Mock vue-router so the store can call useRouter() without a real app.
const mockRouterPush = vi.fn()
const mockCurrentRoute = { value: { fullPath: '/demo/templates' } }
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: mockRouterPush, currentRoute: mockCurrentRoute }),
}))

const mockDiscover = vi.fn()
const mockExchange = vi.fn()
const mockRefresh = vi.fn()

vi.mock('../oidc', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../oidc')>()),
  discover: (...args: unknown[]) => mockDiscover(...args),
  exchangeCode: (...args: unknown[]) => mockExchange(...args),
  refreshTokens: (...args: unknown[]) => mockRefresh(...args),
}))

// Import after mocks are registered.
import { useAuthStore } from './auth'

const configuration = {
  authorization_endpoint: 'https://idp.example.com/auth',
  token_endpoint: 'https://idp.example.com/token',
  end_session_endpoint: 'https://idp.example.com/logout',
}

const issuer = {
  name: 'dex',
  issuer: 'https://idp.example.com',
  client_id: 'web',
}

function tokens(expiresIn = 3600, refreshToken = 'refresh') {
  return {
    idToken: 'id-token',
    accessToken: 'access-token',
    refreshToken,
    expiresAt: Math.floor(Date.now() / 1000) + expiresIn,
  }
}

function storeSession(value = tokens()) {
  sessionStorage.setItem(
    'kleister.auth.session',
    JSON.stringify({ tokens: value, issuer: issuer.issuer, clientId: 'web' })
  )
}

const profile = {
  data: {
    username: 'admin',
    fullname: 'Admin User',
    email: 'admin@test.com',
    admin: true,
  },
}

describe('useAuthStore', () => {
  const assign = vi.fn()

  beforeEach(() => {
    setActivePinia(createPinia())
    sessionStorage.clear()
    vi.clearAllMocks()
    vi.useFakeTimers()

    mockDiscover.mockResolvedValue(configuration)
    mockShowProfile.mockResolvedValue(profile)

    vi.stubGlobal('location', {
      origin: 'https://kleister.example.com',
      assign,
    })
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    sessionStorage.clear()
  })

  it('is not authenticated by default', () => {
    expect(useAuthStore().isAuthenticated).toBe(false)
  })

  describe('init', () => {
    it('restores the session of the tab and loads the profile', async () => {
      storeSession()

      const store = useAuthStore()
      await store.init()

      expect(store.isAuthenticated).toBe(true)
      expect(store.user).toEqual({
        displayName: 'Admin User',
        email: 'admin@test.com',
        profile: '',
        isAdmin: true,
      })
      expect(mockSetConfig).toHaveBeenCalledWith({
        headers: { Authorization: 'Bearer id-token' },
      })
    })

    it('does nothing without a stored session', async () => {
      const store = useAuthStore()
      await store.init()

      expect(store.isAuthenticated).toBe(false)
      expect(mockShowProfile).not.toHaveBeenCalled()
    })

    it('ignores a damaged or unreadable storage', async () => {
      sessionStorage.setItem('kleister.auth.session', '{broken')

      const store = useAuthStore()
      await store.init()

      expect(store.isAuthenticated).toBe(false)
    })

    it('renews an expired token with the refresh token', async () => {
      storeSession(tokens(-10))
      mockRefresh.mockResolvedValue({ ...tokens(), idToken: 'renewed' })

      const store = useAuthStore()
      await store.init()

      expect(mockRefresh).toHaveBeenCalledOnce()
      expect(store.tokens?.idToken).toBe('renewed')
      expect(store.isAuthenticated).toBe(true)
    })

    it('ends the session when the refresh fails', async () => {
      storeSession(tokens(-10))
      mockRefresh.mockRejectedValue(new Error('revoked'))
      vi.spyOn(console, 'error').mockImplementation(() => {})

      const store = useAuthStore()
      await store.init()

      expect(store.isAuthenticated).toBe(false)
      expect(sessionStorage.getItem('kleister.auth.session')).toBeNull()
    })

    it('drops the session when the API refuses the profile', async () => {
      storeSession()
      mockShowProfile.mockResolvedValue({ error: { status: 401 } })
      vi.spyOn(console, 'error').mockImplementation(() => {})

      const store = useAuthStore()
      await store.init()

      expect(store.isAuthenticated).toBe(false)
    })

    it('runs once', async () => {
      storeSession()

      const store = useAuthStore()
      await Promise.all([store.init(), store.init()])

      expect(mockShowProfile).toHaveBeenCalledOnce()
    })
  })

  describe('startSignIn', () => {
    it('remembers the request and sends the browser to the issuer', async () => {
      const store = useAuthStore()
      await store.startSignIn(issuer, '/demo/templates')

      const pending = JSON.parse(
        sessionStorage.getItem('kleister.auth.pending')!
      )

      expect(pending.redirect).toBe('/demo/templates')
      expect(pending.verifier).toBeTruthy()

      const url = new URL(assign.mock.calls[0][0])

      expect(url.searchParams.get('state')).toBe(pending.state)
      expect(url.searchParams.get('code_challenge_method')).toBe('S256')
      expect(url.searchParams.get('redirect_uri')).toBe(
        'https://kleister.example.com/auth/callback'
      )
      expect(url.searchParams.get('scope')).toContain('offline_access')
    })
  })

  describe('completeSignIn', () => {
    async function pending() {
      const store = useAuthStore()
      await store.startSignIn(issuer, '/demo')

      return {
        store,
        state: JSON.parse(sessionStorage.getItem('kleister.auth.pending')!)
          .state,
      }
    }

    it('exchanges the code, loads the profile and returns the target', async () => {
      const { store, state } = await pending()
      mockExchange.mockResolvedValue(tokens())

      expect(await store.completeSignIn('code', state)).toBe('/demo')

      expect(mockExchange).toHaveBeenCalledWith(
        configuration,
        expect.objectContaining({ code: 'code', clientId: 'web' })
      )
      expect(store.isAuthenticated).toBe(true)
      expect(store.user.isAdmin).toBe(true)
      expect(sessionStorage.getItem('kleister.auth.pending')).toBeNull()
      expect(sessionStorage.getItem('kleister.auth.session')).toContain(
        'id-token'
      )
    })

    it('refuses a state that is not ours', async () => {
      const { store } = await pending()

      await expect(store.completeSignIn('code', 'forged')).rejects.toThrow(
        'does not match'
      )
      expect(mockExchange).not.toHaveBeenCalled()
      expect(store.isAuthenticated).toBe(false)
    })

    it('refuses a callback without a pending sign in', async () => {
      await expect(
        useAuthStore().completeSignIn('code', 'state')
      ).rejects.toThrow()
    })

    it('does not stay signed in when the API refuses the user', async () => {
      const { store, state } = await pending()
      mockExchange.mockResolvedValue(tokens())
      mockShowProfile.mockResolvedValue({ error: { status: 401 } })

      await expect(store.completeSignIn('code', state)).rejects.toThrow()
      expect(store.isAuthenticated).toBe(false)
    })
  })

  describe('silent refresh', () => {
    it('renews the token shortly before it ends', async () => {
      storeSession(tokens(120))
      mockRefresh.mockResolvedValue({ ...tokens(), idToken: 'second' })

      const store = useAuthStore()
      await store.init()

      await vi.advanceTimersByTimeAsync(61 * 1000)

      expect(mockRefresh).toHaveBeenCalledOnce()
      expect(store.tokens?.idToken).toBe('second')
    })
  })

  describe('refresh', () => {
    it('shares one renewal between concurrent callers', async () => {
      storeSession()
      mockRefresh.mockResolvedValue({ ...tokens(), idToken: 'shared' })

      const store = useAuthStore()
      await store.init()

      const results = await Promise.all([store.refresh(), store.refresh()])

      expect(results).toEqual([true, true])
      expect(mockRefresh).toHaveBeenCalledOnce()
      expect(store.tokens?.idToken).toBe('shared')
    })
  })

  describe('issuers', () => {
    it('loads the issuers of the server', async () => {
      mockShowAuthConfig.mockResolvedValue({ data: { issuers: [issuer] } })

      expect(await useAuthStore().issuers()).toEqual([issuer])
    })

    it('fails when the configuration is not available', async () => {
      mockShowAuthConfig.mockResolvedValue({ error: { status: 500 } })

      await expect(useAuthStore().issuers()).rejects.toThrow()
    })
  })

  describe('signOutUser', () => {
    it('clears the state and ends the session at the issuer', async () => {
      storeSession()

      const store = useAuthStore()
      await store.init()
      await store.signOutUser()

      expect(store.isAuthenticated).toBe(false)
      expect(store.user.displayName).toBe('')
      expect(sessionStorage.getItem('kleister.auth.session')).toBeNull()

      const url = new URL(assign.mock.calls[0][0])

      expect(url.origin + url.pathname).toBe('https://idp.example.com/logout')
      expect(url.searchParams.get('id_token_hint')).toBe('id-token')
    })

    it('goes to the sign in page when the issuer has no logout', async () => {
      storeSession()
      mockDiscover.mockResolvedValue({
        ...configuration,
        end_session_endpoint: undefined,
      })

      const store = useAuthStore()
      await store.init()
      await store.signOutUser()

      expect(assign).not.toHaveBeenCalled()
      expect(mockRouterPush).toHaveBeenCalledExactlyOnceWith({ name: 'signin' })
    })
  })

  describe('expireSession', () => {
    it('clears the session and remembers the current page', async () => {
      storeSession()

      const store = useAuthStore()
      await store.init()
      await store.expireSession()

      expect(store.isAuthenticated).toBe(false)
      expect(sessionStorage.getItem('kleister.auth.session')).toBeNull()
      expect(mockRouterPush).toHaveBeenCalledExactlyOnceWith({
        name: 'signin',
        query: { reason: 'expired', redirect: '/demo/templates' },
      })
    })

    it('does not remember the root or auth pages', async () => {
      const store = useAuthStore()

      for (const path of ['/', '/auth/signin']) {
        mockRouterPush.mockClear()
        mockCurrentRoute.value.fullPath = path

        await store.expireSession()

        expect(mockRouterPush).toHaveBeenCalledWith({
          name: 'signin',
          query: { reason: 'expired' },
        })
      }
    })
  })
})
