import {
  createServiceAccount,
  deleteServiceAccount,
  listServiceAccounts,
  updateServiceAccount,
  type ServiceAccount,
} from '../../../client'
import { defineStore } from 'pinia'
import { ref } from 'vue'

export type ServiceAccountOrder = 'asc' | 'desc'

export const useServiceAccountsStore = defineStore('service-accounts', () => {
  const serviceAccounts = ref<ServiceAccount[]>([])
  const total = ref(0)
  const limit = ref(25)
  const offset = ref(0)
  const sort = ref('username')
  const order = ref<ServiceAccountOrder>('asc')
  const isLoading = ref(false)
  const error = ref<unknown>(null)

  async function load() {
    isLoading.value = true
    error.value = null

    try {
      const { data, error: failure } = await listServiceAccounts({
        query: {
          sort: sort.value,
          order: order.value,
          limit: limit.value,
          offset: offset.value,
        },
      })

      if (failure) {
        serviceAccounts.value = []
        total.value = 0
        error.value = failure

        return
      }

      serviceAccounts.value = data.service_accounts
      total.value = data.total
    } catch (failure) {
      serviceAccounts.value = []
      total.value = 0
      error.value = failure
    } finally {
      isLoading.value = false
    }
  }

  async function sortBy(column: string) {
    if (sort.value === column) {
      order.value = order.value === 'asc' ? 'desc' : 'asc'
    } else {
      sort.value = column
      order.value = 'asc'
    }

    offset.value = 0

    await load()
  }

  async function setOffset(next: number) {
    offset.value = Math.max(0, next)

    await load()
  }

  async function create(username: string, fullname?: string) {
    const { error: failure } = await createServiceAccount({
      body: { username, fullname },
    })

    if (failure) {
      throw failure
    }

    await load()
  }

  async function setActive(account: ServiceAccount, active: boolean) {
    const { error: failure } = await updateServiceAccount({
      path: { service_account_id: account.id },
      body: { active },
    })

    if (failure) {
      throw failure
    }

    await load()
  }

  async function remove(account: ServiceAccount) {
    const { error: failure } = await deleteServiceAccount({
      path: { service_account_id: account.id },
    })

    if (failure) {
      throw failure
    }

    await load()
  }

  return {
    serviceAccounts,
    total,
    limit,
    offset,
    sort,
    order,
    isLoading,
    error,
    load,
    sortBy,
    setOffset,
    create,
    setActive,
    remove,
  }
})
