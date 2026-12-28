import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../../../client', () => ({
  listDeadLetters: vi.fn(),
  retryDeadLetter: vi.fn(),
  discardDeadLetter: vi.fn(),
}))

import {
  discardDeadLetter,
  listDeadLetters,
  retryDeadLetter,
} from '../../../client'
import { useDeadLettersStore } from './deadLetters'

const letter = {
  sequence: 1,
  queue: 'cleanup',
  error: 'boom',
  attempts: 5,
  failed_at: '2026-12-01T00:00:00Z',
  size: 3,
}

describe('useDeadLettersStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(listDeadLetters).mockResolvedValue({
      data: { dead_letters: [letter], total: 1, limit: 25, offset: 0 },
      error: undefined,
    } as never)
  })

  it('starts empty, newest first', () => {
    const store = useDeadLettersStore()

    expect(store.deadLetters).toEqual([])
    expect(store.order).toBe('desc')
  })

  it('loads a page with the sort order', async () => {
    const store = useDeadLettersStore()

    await store.load()

    expect(listDeadLetters).toHaveBeenCalledWith({
      query: { order: 'desc', limit: 25, offset: 0 },
    })
    expect(store.deadLetters).toEqual([letter])
    expect(store.total).toBe(1)
    expect(store.isLoading).toBe(false)
  })

  it('keeps the error and empties the list on a failed load', async () => {
    vi.mocked(listDeadLetters).mockResolvedValue({
      data: undefined,
      error: { message: 'nope' },
    } as never)

    const store = useDeadLettersStore()

    await store.load()

    expect(store.deadLetters).toEqual([])
    expect(store.error).toEqual({ message: 'nope' })
  })

  it('keeps the error of a rejected request', async () => {
    vi.mocked(listDeadLetters).mockRejectedValue(new Error('offline'))

    const store = useDeadLettersStore()

    await store.load()

    expect(store.error).toBeInstanceOf(Error)
    expect(store.isLoading).toBe(false)
  })

  it('resets the page when the order changes', async () => {
    const store = useDeadLettersStore()

    await store.setOffset(50)
    await store.setOrder('asc')

    expect(store.offset).toBe(0)
    expect(listDeadLetters).toHaveBeenLastCalledWith({
      query: { order: 'asc', limit: 25, offset: 0 },
    })
  })

  it('never pages below the first page', async () => {
    const store = useDeadLettersStore()

    await store.setOffset(-10)

    expect(store.offset).toBe(0)
  })

  it('retries and reloads', async () => {
    vi.mocked(retryDeadLetter).mockResolvedValue({ error: undefined } as never)

    const store = useDeadLettersStore()

    await store.retry(1)

    expect(retryDeadLetter).toHaveBeenCalledWith({ path: { sequence: 1 } })
    expect(listDeadLetters).toHaveBeenCalledTimes(1)
  })

  it('discards and reloads', async () => {
    vi.mocked(discardDeadLetter).mockResolvedValue({
      error: undefined,
    } as never)

    const store = useDeadLettersStore()

    await store.discard(1)

    expect(discardDeadLetter).toHaveBeenCalledWith({ path: { sequence: 1 } })
    expect(listDeadLetters).toHaveBeenCalledTimes(1)
  })

  it('throws when retry or discard fail', async () => {
    vi.mocked(retryDeadLetter).mockResolvedValue({
      error: { message: 'gone' },
    } as never)
    vi.mocked(discardDeadLetter).mockResolvedValue({
      error: { message: 'gone' },
    } as never)

    const store = useDeadLettersStore()

    await expect(store.retry(1)).rejects.toEqual({ message: 'gone' })
    await expect(store.discard(1)).rejects.toEqual({ message: 'gone' })
  })
})
