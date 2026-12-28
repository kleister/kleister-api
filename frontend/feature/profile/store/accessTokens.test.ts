import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../../../client', () => ({
  listProfileTokens: vi.fn(),
  createProfileToken: vi.fn(),
  deleteProfileToken: vi.fn(),
  listServiceAccountTokens: vi.fn(),
  createServiceAccountToken: vi.fn(),
  deleteServiceAccountToken: vi.fn(),
}))

import {
  createProfileToken,
  createServiceAccountToken,
  deleteProfileToken,
  deleteServiceAccountToken,
  listProfileTokens,
  listServiceAccountTokens,
} from '../../../client'
import { useAccessTokensStore } from './accessTokens'

const token = {
  id: 't1',
  name: 'laptop',
  prefix: 'gxt_abcdef',
  scope: 'write',
  created_at: '2026-12-01T00:00:00Z',
}

describe('useAccessTokensStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('loads the tokens of the user', async () => {
    vi.mocked(listProfileTokens).mockResolvedValue({
      data: { tokens: [token] },
      error: undefined,
    } as never)

    const store = useAccessTokensStore()

    await store.load()

    expect(store.tokens).toEqual([token])
    expect(store.isLoading).toBe(false)
  })

  it('loads the tokens of a service account', async () => {
    vi.mocked(listServiceAccountTokens).mockResolvedValue({
      data: { tokens: [token] },
      error: undefined,
    } as never)

    const store = useAccessTokensStore()

    await store.load('sa1')

    expect(listServiceAccountTokens).toHaveBeenCalledWith({
      path: { service_account_id: 'sa1' },
    })
    expect(store.tokens).toHaveLength(1)
  })

  it('keeps the error of a failed load', async () => {
    vi.mocked(listProfileTokens).mockResolvedValue({
      data: undefined,
      error: { message: 'nope' },
    } as never)

    const store = useAccessTokensStore()

    await store.load()

    expect(store.tokens).toEqual([])
    expect(store.error).toEqual({ message: 'nope' })
  })

  it('returns the secret once and keeps it out of the list', async () => {
    vi.mocked(createProfileToken).mockResolvedValue({
      data: { ...token, token: 'gxt_secret' },
      error: undefined,
    } as never)

    const store = useAccessTokensStore()

    const created = await store.create({ name: 'laptop' })

    expect(created.token).toBe('gxt_secret')
    expect(store.tokens).toEqual([token])
    expect(JSON.stringify(store.tokens)).not.toContain('gxt_secret')
  })

  it('creates a token for a service account', async () => {
    vi.mocked(createServiceAccountToken).mockResolvedValue({
      data: { ...token, token: 'gxt_secret' },
      error: undefined,
    } as never)

    const store = useAccessTokensStore()

    await store.create({ name: 'ci', scope: 'read' }, 'sa1')

    expect(createServiceAccountToken).toHaveBeenCalledWith({
      path: { service_account_id: 'sa1' },
      body: { name: 'ci', scope: 'read' },
    })
  })

  it('throws when the creation fails', async () => {
    vi.mocked(createProfileToken).mockResolvedValue({
      data: undefined,
      error: { message: 'invalid' },
    } as never)

    const store = useAccessTokensStore()

    await expect(store.create({ name: '' })).rejects.toEqual({
      message: 'invalid',
    })
  })

  it('revokes a token', async () => {
    vi.mocked(listProfileTokens).mockResolvedValue({
      data: { tokens: [token] },
      error: undefined,
    } as never)
    vi.mocked(deleteProfileToken).mockResolvedValue({
      error: undefined,
    } as never)

    const store = useAccessTokensStore()

    await store.load()
    await store.revoke('t1')

    expect(deleteProfileToken).toHaveBeenCalledWith({
      path: { token_id: 't1' },
    })
    expect(store.tokens).toEqual([])
  })

  it('revokes a token of a service account and throws on failure', async () => {
    vi.mocked(deleteServiceAccountToken).mockResolvedValue({
      error: { message: 'gone' },
    } as never)

    const store = useAccessTokensStore()

    await expect(store.revoke('t1', 'sa1')).rejects.toEqual({
      message: 'gone',
    })
    expect(deleteServiceAccountToken).toHaveBeenCalledWith({
      path: { service_account_id: 'sa1', token_id: 't1' },
    })
  })

  it('resets', () => {
    const store = useAccessTokensStore()

    store.tokens = [token] as never
    store.reset()

    expect(store.tokens).toEqual([])
  })
})
