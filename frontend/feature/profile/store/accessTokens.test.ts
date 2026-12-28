import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const listMock = vi.fn()
const createMock = vi.fn()
const deleteMock = vi.fn()

vi.mock('../../../client', () => ({
  listProfileTokens: (...args: unknown[]) => listMock(...args),
  createProfileToken: (...args: unknown[]) => createMock(...args),
  deleteProfileToken: (...args: unknown[]) => deleteMock(...args),
}))

import { useAccessTokensStore } from './accessTokens'

describe('useAccessTokensStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    listMock.mockReset()
    createMock.mockReset()
    deleteMock.mockReset()
    listMock.mockResolvedValue({ data: { tokens: [{ id: 't1', name: 'laptop' }] } })
  })

  it('loads the tokens', async () => {
    const store = useAccessTokensStore()
    await store.load()

    expect(store.items).toHaveLength(1)
    expect(store.error).toBe(false)
    expect(store.isLoading).toBe(false)
  })

  it('flags a failed load', async () => {
    listMock.mockResolvedValue({ data: undefined, error: {} })

    const store = useAccessTokensStore()
    await store.load()

    expect(store.error).toBe(true)
  })

  it('returns the secret on create and reloads', async () => {
    createMock.mockResolvedValue({ data: { id: 't2', token: 'klt_pat_x' } })

    const store = useAccessTokensStore()
    const created = await store.create({ name: 'ci', scope: 'read' })

    expect(created?.token).toBe('klt_pat_x')
    expect(createMock).toHaveBeenCalledWith({
      body: { name: 'ci', scope: 'read' },
    })
    expect(listMock).toHaveBeenCalled()
  })

  it('answers null when the create is refused', async () => {
    createMock.mockResolvedValue({ data: undefined, error: {} })

    const store = useAccessTokensStore()

    expect(await store.create({ name: '', scope: 'write' })).toBeNull()
  })

  it('revokes a token', async () => {
    deleteMock.mockResolvedValue({ error: undefined })

    const store = useAccessTokensStore()

    expect(await store.revoke('t1')).toBe(true)
    expect(deleteMock).toHaveBeenCalledWith({ path: { token_id: 't1' } })
  })
})
