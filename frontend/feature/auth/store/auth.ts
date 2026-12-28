import { client } from '../../../client/client.gen'
import { showAuthConfig, showProfile, type AuthIssuer } from '../../../client'
import { defineStore } from 'pinia'
import { computed, reactive, ref, unref } from 'vue'
import { useRouter } from 'vue-router'
import {
  authorizeUrl,
  challengeFor,
  discover,
  endSessionUrl,
  exchangeCode,
  randomString,
  refreshTokens,
  type OidcTokens,
  type PendingLogin,
} from '../oidc'

const STORAGE_KEYS = Object.freeze({
  session: 'kleister.auth.session',
  pending: 'kleister.auth.pending',
})

// Refresh this long before the token ends.
const REFRESH_MARGIN_SECONDS = 60

interface StoredSession {
  tokens: OidcTokens
  issuer: string
  clientId: string
}

interface User {
  displayName: string
  email: string
  profile: string
  isAdmin: boolean
}

function readStorage<T>(key: string): T | undefined {
  try {
    const value = sessionStorage.getItem(key)

    return value ? (JSON.parse(value) as T) : undefined
  } catch {
    return undefined
  }
}

function writeStorage(key: string, value: unknown) {
  try {
    sessionStorage.setItem(key, JSON.stringify(value))
  } catch {
    // The session then lives in memory only and ends with a reload.
  }
}

function removeStorage(key: string) {
  try {
    sessionStorage.removeItem(key)
  } catch {
    // Nothing to remove.
  }
}

function redirectUri() {
  return `${window.location.origin}/auth/callback`
}

export const useAuthStore = defineStore('auth', () => {
  const router = useRouter()

  const user = reactive<User>({
    displayName: '',
    email: '',
    profile: '',
    isAdmin: false,
  })
  const tokens = ref<OidcTokens | undefined>()
  const session = ref<{ issuer: string; clientId: string } | undefined>()

  let refreshTimer: ReturnType<typeof setTimeout> | undefined
  let initializing: Promise<void> | undefined
  let refreshing: Promise<boolean> | undefined

  const isAuthenticated = computed(() => unref(tokens) !== undefined)

  function clearSession() {
    if (refreshTimer) {
      clearTimeout(refreshTimer)
      refreshTimer = undefined
    }

    tokens.value = undefined
    session.value = undefined

    Object.assign(user, {
      displayName: '',
      email: '',
      profile: '',
      isAdmin: false,
    })

    removeStorage(STORAGE_KEYS.session)
    client.setConfig({ headers: { Authorization: undefined } })
  }

  function scheduleRefresh() {
    if (refreshTimer) {
      clearTimeout(refreshTimer)
    }

    const current = unref(tokens)

    if (!current?.refreshToken) {
      return
    }

    const wait = Math.max(
      current.expiresAt - REFRESH_MARGIN_SECONDS - Date.now() / 1000,
      1
    )

    refreshTimer = setTimeout(() => void refresh(), wait * 1000)
  }

  function applyTokens(next: OidcTokens, issuer: string, clientId: string) {
    tokens.value = next
    session.value = { issuer, clientId }

    writeStorage(STORAGE_KEYS.session, {
      tokens: next,
      issuer,
      clientId,
    } satisfies StoredSession)

    client.setConfig({ headers: { Authorization: `Bearer ${next.idToken}` } })
    scheduleRefresh()
  }

  async function loadProfile() {
    const { data, error } = await showProfile()

    if (error || !data) {
      throw new Error('failed to load the profile')
    }

    Object.assign(user, {
      displayName: data.fullname || data.username || '',
      email: data.email ?? '',
      profile: data.profile ?? '',
      isAdmin: data.admin ?? false,
    })
  }

  // Renews the tokens with the refresh token, a failure ends the session.
  // Callers that ask while a renewal runs share it, a refresh token is used
  // once.
  function refresh(): Promise<boolean> {
    refreshing ??= renew().finally(() => {
      refreshing = undefined
    })

    return refreshing
  }

  async function renew(): Promise<boolean> {
    const current = unref(tokens)
    const known = unref(session)

    if (!current?.refreshToken || !known) {
      return false
    }

    try {
      const configuration = await discover(known.issuer)

      applyTokens(
        await refreshTokens(configuration, {
          clientId: known.clientId,
          refreshToken: current.refreshToken,
        }),
        known.issuer,
        known.clientId
      )

      return true
    } catch (error) {
      console.error(error)
      await expireSession()

      return false
    }
  }

  async function issuers(): Promise<AuthIssuer[]> {
    const { data, error } = await showAuthConfig()

    if (error || !data) {
      throw new Error('failed to load the sign in configuration')
    }

    return data.issuers
  }

  // Sends the browser to the issuer, the way back is /auth/callback.
  async function startSignIn(issuer: AuthIssuer, redirect = '/') {
    const configuration = await discover(issuer.issuer)
    const verifier = randomString(48)
    const state = randomString(16)

    writeStorage(STORAGE_KEYS.pending, {
      state,
      verifier,
      issuer: issuer.issuer,
      clientId: issuer.client_id,
      redirect,
    } satisfies PendingLogin)

    window.location.assign(
      authorizeUrl(configuration, {
        clientId: issuer.client_id,
        redirectUri: redirectUri(),
        scopes: issuer.scopes?.length
          ? issuer.scopes
          : ['openid', 'profile', 'email', 'groups', 'offline_access'],
        state,
        challenge: await challengeFor(verifier),
      })
    )
  }

  // Finishes the sign in at the callback and returns where to go next.
  async function completeSignIn(code: string, state: string): Promise<string> {
    const pending = readStorage<PendingLogin>(STORAGE_KEYS.pending)

    removeStorage(STORAGE_KEYS.pending)

    if (!pending || pending.state !== state) {
      throw new Error('the sign in does not match a request of this browser')
    }

    const configuration = await discover(pending.issuer)

    applyTokens(
      await exchangeCode(configuration, {
        clientId: pending.clientId,
        redirectUri: redirectUri(),
        code,
        verifier: pending.verifier,
      }),
      pending.issuer,
      pending.clientId
    )

    try {
      await loadProfile()
    } catch (error) {
      clearSession()

      throw error
    }

    return pending.redirect
  }

  // Restores a session of this tab, safe to call more than once.
  function init(): Promise<void> {
    initializing ??= (async () => {
      const stored = readStorage<StoredSession>(STORAGE_KEYS.session)

      if (!stored?.tokens) {
        return
      }

      applyTokens(stored.tokens, stored.issuer, stored.clientId)

      if (stored.tokens.expiresAt <= Date.now() / 1000) {
        if (!(await refresh())) {
          return
        }
      }

      try {
        await loadProfile()
      } catch (error) {
        console.error(error)
        clearSession()
      }
    })()

    return initializing
  }

  async function signOutUser() {
    const current = unref(tokens)
    const known = unref(session)

    let logout: string | undefined

    if (current && known) {
      try {
        logout = endSessionUrl(
          await discover(known.issuer),
          current.idToken,
          `${window.location.origin}/auth/signin`
        )
      } catch {
        logout = undefined
      }
    }

    clearSession()

    if (logout) {
      window.location.assign(logout)

      return
    }

    await router.push({ name: 'signin' })
  }

  // Used when the server stops accepting the token (expired, revoked, user
  // gone): sign out and return to the page the user was on after signing in.
  async function expireSession() {
    const redirect = router.currentRoute.value.fullPath

    clearSession()

    await router.push({
      name: 'signin',
      query: {
        reason: 'expired',
        ...(redirect && redirect !== '/' && !redirect.startsWith('/auth/')
          ? { redirect }
          : {}),
      },
    })
  }

  return {
    user,
    tokens,
    isAuthenticated,
    issuers,
    startSignIn,
    completeSignIn,
    init,
    refresh,
    signOutUser,
    expireSession,
  }
})
