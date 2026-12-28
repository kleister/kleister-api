import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../../../client', () => ({
  listServiceAccounts: vi.fn(),
  createServiceAccount: vi.fn(),
  updateServiceAccount: vi.fn(),
  deleteServiceAccount: vi.fn(),
}))

import {
  createServiceAccount,
  deleteServiceAccount,
  listServiceAccounts,
  updateServiceAccount,
} from '../../../client'
import { useServiceAccountsStore } from './serviceAccounts'

const account = { id: 'sa1', username: 'deploy-bot', active: true }

describe('useServiceAccountsStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(listServiceAccounts).mockResolvedValue({
      data: { service_accounts: [account], total: 1, limit: 25, offset: 0 },
      error: undefined,
    } as never)
  })

  it('loads a sorted page', async () => {
    const store = useServiceAccountsStore()

    await store.load()

    expect(listServiceAccounts).toHaveBeenCalledWith({
      query: { sort: 'username', order: 'asc', limit: 25, offset: 0 },
    })
    expect(store.serviceAccounts).toEqual([account])
    expect(store.total).toBe(1)
  })

  it('keeps the error of a failed load', async () => {
    vi.mocked(listServiceAccounts).mockResolvedValue({
      data: undefined,
      error: { message: 'nope' },
    } as never)

    const store = useServiceAccountsStore()

    await store.load()

    expect(store.serviceAccounts).toEqual([])
    expect(store.error).toEqual({ message: 'nope' })
  })

  it('flips the order on the same column and resets the page', async () => {
    const store = useServiceAccountsStore()

    await store.setOffset(25)
    await store.sortBy('username')

    expect(store.order).toBe('desc')
    expect(store.offset).toBe(0)

    await store.sortBy('created_at')

    expect(store.sort).toBe('created_at')
    expect(store.order).toBe('asc')
  })

  it('creates and reloads', async () => {
    vi.mocked(createServiceAccount).mockResolvedValue({
      error: undefined,
    } as never)

    const store = useServiceAccountsStore()

    await store.create('deploy-bot', 'Deploy bot')

    expect(createServiceAccount).toHaveBeenCalledWith({
      body: { username: 'deploy-bot', fullname: 'Deploy bot' },
    })
    expect(listServiceAccounts).toHaveBeenCalledTimes(1)
  })

  it('activates and deactivates', async () => {
    vi.mocked(updateServiceAccount).mockResolvedValue({
      error: undefined,
    } as never)

    const store = useServiceAccountsStore()

    await store.setActive(account, false)

    expect(updateServiceAccount).toHaveBeenCalledWith({
      path: { service_account_id: 'sa1' },
      body: { active: false },
    })
  })

  it('removes', async () => {
    vi.mocked(deleteServiceAccount).mockResolvedValue({
      error: undefined,
    } as never)

    const store = useServiceAccountsStore()

    await store.remove(account)

    expect(deleteServiceAccount).toHaveBeenCalledWith({
      path: { service_account_id: 'sa1' },
    })
  })

  it('throws when a change fails', async () => {
    const failure = { error: { message: 'bad' } } as never

    vi.mocked(createServiceAccount).mockResolvedValue(failure)
    vi.mocked(updateServiceAccount).mockResolvedValue(failure)
    vi.mocked(deleteServiceAccount).mockResolvedValue(failure)

    const store = useServiceAccountsStore()

    await expect(store.create('x')).rejects.toEqual({ message: 'bad' })
    await expect(store.setActive(account, true)).rejects.toEqual({
      message: 'bad',
    })
    await expect(store.remove(account)).rejects.toEqual({ message: 'bad' })
  })
})
