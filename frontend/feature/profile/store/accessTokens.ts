import {
  createProfileToken,
  createServiceAccountToken,
  deleteProfileToken,
  deleteServiceAccountToken,
  listProfileTokens,
  listServiceAccountTokens,
  type AccessToken,
  type AccessTokenCreated,
  type CreateAccessTokenBody,
} from '../../../client'
import { defineStore } from 'pinia'
import { ref } from 'vue'

// The store serves the tokens of the signed-in user and, with a service
// account id, the tokens of that service account. The secret of a new token
// is only returned by create and never kept in the store.
export const useAccessTokensStore = defineStore('access-tokens', () => {
  const tokens = ref<AccessToken[]>([])
  const isLoading = ref(false)
  const error = ref<unknown>(null)

  async function load(serviceAccountId?: string) {
    isLoading.value = true
    error.value = null

    try {
      const { data, error: failure } = serviceAccountId
        ? await listServiceAccountTokens({
            path: { service_account_id: serviceAccountId },
          })
        : await listProfileTokens()

      if (failure) {
        tokens.value = []
        error.value = failure

        return
      }

      tokens.value = data.tokens
    } catch (failure) {
      tokens.value = []
      error.value = failure
    } finally {
      isLoading.value = false
    }
  }

  async function create(
    body: CreateAccessTokenBody,
    serviceAccountId?: string
  ): Promise<AccessTokenCreated> {
    const { data, error: failure } = serviceAccountId
      ? await createServiceAccountToken({
          path: { service_account_id: serviceAccountId },
          body,
        })
      : await createProfileToken({ body })

    if (failure || !data) {
      throw failure
    }

    // The list shows the token without its secret.
    const { token: _secret, ...token } = data

    tokens.value = [token, ...tokens.value]

    return data
  }

  async function revoke(id: string, serviceAccountId?: string) {
    const { error: failure } = serviceAccountId
      ? await deleteServiceAccountToken({
          path: { service_account_id: serviceAccountId, token_id: id },
        })
      : await deleteProfileToken({ path: { token_id: id } })

    if (failure) {
      throw failure
    }

    tokens.value = tokens.value.filter((token) => token.id !== id)
  }

  function reset() {
    tokens.value = []
    error.value = null
  }

  return { tokens, isLoading, error, load, create, revoke, reset }
})
