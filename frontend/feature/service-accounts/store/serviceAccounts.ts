import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import {
  type AccessToken,
  type AccessTokenCreated,
  type ServiceAccount,
  createServiceAccount,
  createServiceAccountToken,
  deleteServiceAccount,
  deleteServiceAccountToken,
  listServiceAccountTokens,
  listServiceAccounts,
  updateServiceAccount,
} from '../../../client'
import type { NewAccessToken } from '../../../components/common/access-tokens'

export const useServiceAccountsStore = defineStore('service-accounts', () => {
  const items = ref<ServiceAccount[]>([])
  const total = ref(0)
  const isLoading = ref(false)
  const error = ref(false)

  const sort = ref<'username' | 'active' | 'created'>('username')
  const order = ref<'asc' | 'desc'>('asc')
  const pageSize = ref(50)
  const page = ref(0)

  const pageCount = computed(() =>
    Math.max(Math.ceil(total.value / pageSize.value), 1)
  )

  async function load() {
    isLoading.value = true
    error.value = false

    try {
      const { data, error: failure } = await listServiceAccounts({
        query: {
          sort: sort.value,
          order: order.value,
          limit: pageSize.value,
          offset: page.value * pageSize.value,
        },
      })

      if (failure || !data) {
        error.value = true
        return
      }

      items.value = data.service_accounts
      total.value = data.total
    } catch (failure) {
      console.error(failure)
      error.value = true
    } finally {
      isLoading.value = false
    }
  }

  async function sortBy(column: 'username' | 'active' | 'created') {
    if (sort.value === column) {
      order.value = order.value === 'asc' ? 'desc' : 'asc'
    } else {
      sort.value = column
      order.value = 'asc'
    }

    page.value = 0

    await load()
  }

  async function goTo(index: number) {
    page.value = Math.min(Math.max(index, 0), pageCount.value - 1)

    await load()
  }

  async function create(username: string, fullname?: string) {
    const { error: failure } = await createServiceAccount({
      body: { username, fullname },
    })

    await load()

    return !failure
  }

  async function setActive(account: ServiceAccount, active: boolean) {
    const { error: failure } = await updateServiceAccount({
      path: { service_account_id: account.id! },
      body: { active },
    })

    await load()

    return !failure
  }

  async function remove(account: ServiceAccount) {
    const { error: failure } = await deleteServiceAccount({
      path: { service_account_id: account.id! },
    })

    await load()

    return !failure
  }

  return {
    items,
    total,
    isLoading,
    error,
    sort,
    order,
    pageSize,
    page,
    pageCount,
    load,
    sortBy,
    goTo,
    create,
    setActive,
    remove,
  }
})

// useServiceAccountTokensStore holds the tokens of the service account that
// is selected, it provides what the access token list works on.
export const useServiceAccountTokensStore = defineStore(
  'service-account-tokens',
  () => {
    const accountId = ref('')
    const items = ref<AccessToken[]>([])
    const isLoading = ref(false)
    const error = ref(false)

    async function select(id: string) {
      accountId.value = id
      items.value = []

      await load()
    }

    async function load() {
      if (!accountId.value) {
        return
      }

      isLoading.value = true
      error.value = false

      try {
        const { data, error: failure } = await listServiceAccountTokens({
          path: { service_account_id: accountId.value },
        })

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

    async function create(
      input: NewAccessToken
    ): Promise<AccessTokenCreated | null> {
      const { data, error: failure } = await createServiceAccountToken({
        path: { service_account_id: accountId.value },
        body: input,
      })

      if (failure || !data) {
        return null
      }

      await load()

      return data
    }

    async function revoke(id: string): Promise<boolean> {
      const { error: failure } = await deleteServiceAccountToken({
        path: { service_account_id: accountId.value, token_id: id },
      })

      await load()

      return !failure
    }

    return { accountId, items, isLoading, error, select, load, create, revoke }
  }
)
