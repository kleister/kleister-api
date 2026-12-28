import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = {
  listServiceAccounts: vi.fn(),
  createServiceAccount: vi.fn(),
  updateServiceAccount: vi.fn(),
  deleteServiceAccount: vi.fn(),
  listServiceAccountTokens: vi.fn(),
  createServiceAccountToken: vi.fn(),
  deleteServiceAccountToken: vi.fn(),
}

vi.mock('../../../client', () => ({
  listServiceAccounts: (...a: unknown[]) => mocks.listServiceAccounts(...a),
  createServiceAccount: (...a: unknown[]) => mocks.createServiceAccount(...a),
  updateServiceAccount: (...a: unknown[]) => mocks.updateServiceAccount(...a),
  deleteServiceAccount: (...a: unknown[]) => mocks.deleteServiceAccount(...a),
  listServiceAccountTokens: (...a: unknown[]) =>
    mocks.listServiceAccountTokens(...a),
  createServiceAccountToken: (...a: unknown[]) =>
    mocks.createServiceAccountToken(...a),
  deleteServiceAccountToken: (...a: unknown[]) =>
    mocks.deleteServiceAccountToken(...a),
}))

import {
  useServiceAccountTokensStore,
  useServiceAccountsStore,
} from './serviceAccounts'

describe('useServiceAccountsStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    Object.values(mocks).forEach((m) => m.mockReset())
    mocks.listServiceAccounts.mockResolvedValue({
      data: {
        service_accounts: [{ id: 'a1', username: 'deploy' }],
        total: 120,
      },
    })
    mocks.createServiceAccount.mockResolvedValue({ error: undefined })
    mocks.updateServiceAccount.mockResolvedValue({ error: undefined })
    mocks.deleteServiceAccount.mockResolvedValue({ error: undefined })
  })

  it('loads and computes the page count', async () => {
    const store = useServiceAccountsStore()
    await store.load()

    expect(store.items).toHaveLength(1)
    expect(store.total).toBe(120)
    expect(store.pageCount).toBe(3)
  })

  it('flags a failed load', async () => {
    mocks.listServiceAccounts.mockResolvedValue({ data: undefined, error: {} })

    const store = useServiceAccountsStore()
    await store.load()

    expect(store.error).toBe(true)
  })

  it('sorts on the server and flips the order', async () => {
    const store = useServiceAccountsStore()

    await store.sortBy('username')
    expect(store.order).toBe('desc')

    await store.sortBy('active')
    expect(store.sort).toBe('active')
    expect(store.order).toBe('asc')
    expect(mocks.listServiceAccounts).toHaveBeenLastCalledWith({
      query: { sort: 'active', order: 'asc', limit: 50, offset: 0 },
    })
  })

  it('keeps the page in range', async () => {
    const store = useServiceAccountsStore()
    await store.load()
    await store.goTo(99)

    expect(store.page).toBe(2)
  })

  it('creates, toggles and removes', async () => {
    const store = useServiceAccountsStore()

    expect(await store.create('deploy', 'bot')).toBe(true)
    expect(await store.setActive({ id: 'a1', username: 'deploy' }, false)).toBe(
      true
    )
    expect(mocks.updateServiceAccount).toHaveBeenCalledWith({
      path: { service_account_id: 'a1' },
      body: { active: false },
    })
    expect(await store.remove({ id: 'a1', username: 'deploy' })).toBe(true)
  })
})

describe('useServiceAccountTokensStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    Object.values(mocks).forEach((m) => m.mockReset())
    mocks.listServiceAccountTokens.mockResolvedValue({ data: { tokens: [{ id: 't1' }] } })
  })

  it('loads the tokens of the selected account', async () => {
    const store = useServiceAccountTokensStore()
    await store.select('a1')

    expect(store.items).toHaveLength(1)
    expect(mocks.listServiceAccountTokens).toHaveBeenCalledWith({
      path: { service_account_id: 'a1' },
    })
  })

  it('creates and revokes for the selected account', async () => {
    mocks.createServiceAccountToken.mockResolvedValue({
      data: { id: 't2', token: 'klt_sat_x' },
    })
    mocks.deleteServiceAccountToken.mockResolvedValue({ error: undefined })

    const store = useServiceAccountTokensStore()
    await store.select('a1')

    expect((await store.create({ name: 'ci', scope: 'write' }))?.token).toBe(
      'klt_sat_x'
    )
    expect(await store.revoke('t1')).toBe(true)
    expect(mocks.deleteServiceAccountToken).toHaveBeenCalledWith({
      path: { service_account_id: 'a1', token_id: 't1' },
    })
  })
})
