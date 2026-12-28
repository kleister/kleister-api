import { defineStore } from 'pinia'
import { ref } from 'vue'
import {
  type AccessToken,
  type AccessTokenCreated,
  createProfileToken,
  deleteProfileToken,
  listProfileTokens,
} from '../../../client'
import type { NewAccessToken } from '../../../components/common/access-tokens'

export const useAccessTokensStore = defineStore('access-tokens', () => {
  const items = ref<AccessToken[]>([])
  const isLoading = ref(false)
  const error = ref(false)

  async function load() {
    isLoading.value = true
    error.value = false

    try {
      const { data, error: failure } = await listProfileTokens()

      if (failure || !data) {
        error.value = true
        return
      }

      items.value = data.tokens
    } catch (failure) {
      console.error(failure)
      error.value = true
    } finally {
      isLoading.value = false
    }
  }

  // create answers the token with its secret, the only time the server
  // returns it, or null when it was refused.
  async function create(
    input: NewAccessToken
  ): Promise<AccessTokenCreated | null> {
    const { data, error: failure } = await createProfileToken({ body: input })

    if (failure || !data) {
      return null
    }

    await load()

    return data
  }

  async function revoke(id: string): Promise<boolean> {
    const { error: failure } = await deleteProfileToken({
      path: { token_id: id },
    })

    await load()

    return !failure
  }

  return { items, isLoading, error, load, create, revoke }
})
