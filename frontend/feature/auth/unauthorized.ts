import { client } from '../../client/client.gen'
import { useAuthStore } from './store/auth'

// The requests in flight, kept as a copy because the body of a sent request
// cannot be read again.
const copies = new WeakMap<Request, Request>()

/**
 * Handles the 401 of the API for a signed in user: the tokens are renewed
 * through the refresh flow of the issuer (concurrent requests share one
 * renewal) and the request is repeated once with the new token. If the renewal
 * fails or the repeated request is refused as well, the session ends and the
 * user is sent to the sign in with the current route as the target. A 401
 * while nobody is signed in is left to the caller.
 */
export function handleUnauthorized(authStore: ReturnType<typeof useAuthStore>) {
  const request = client.interceptors.request.use((req) => {
    copies.set(req, req.clone())

    return req
  })

  const response = client.interceptors.response.use(
    async (res, req, options) => {
      const copy = copies.get(req)

      copies.delete(req)

      if (res.status !== 401 || !authStore.isAuthenticated || !copy) {
        return res
      }

      const sent = req.headers.get('Authorization')
      const current = `Bearer ${authStore.tokens?.idToken}`

      // Another request renewed the tokens already, this one only used the old.
      if (sent !== current || (await authStore.refresh())) {
        const retry = new Request(copy)

        retry.headers.set(
          'Authorization',
          `Bearer ${authStore.tokens?.idToken}`
        )

        const again = await (options.fetch ?? fetch)(retry)

        if (again.status !== 401) {
          return again
        }

        await authStore.expireSession()

        return again
      }

      // The failed renewal ended the session already.
      return res
    }
  )

  return { request, response }
}
