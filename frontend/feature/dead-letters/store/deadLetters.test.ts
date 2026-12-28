import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const listDeadLettersMock = vi.fn()
const retryDeadLetterMock = vi.fn()
const discardDeadLetterMock = vi.fn()

vi.mock('../../../client', () => ({
  listDeadLetters: (...args: unknown[]) => listDeadLettersMock(...args),
  retryDeadLetter: (...args: unknown[]) => retryDeadLetterMock(...args),
  discardDeadLetter: (...args: unknown[]) => discardDeadLetterMock(...args),
}))

import { useDeadLettersStore } from './deadLetters'

function page(count: number, total = count) {
  return {
    data: {
      dead_letters: Array.from({ length: count }, (_, index) => ({
        sequence: index + 1,
        queue: 'cleanup',
      })),
      total,
      limit: 50,
      offset: 0,
    },
    error: undefined,
  }
}

describe('useDeadLettersStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    listDeadLettersMock.mockReset()
    retryDeadLetterMock.mockReset()
    discardDeadLetterMock.mockReset()
    listDeadLettersMock.mockResolvedValue(page(2))
  })

  it('loads the newest first page', async () => {
    const store = useDeadLettersStore()

    await store.load()

    expect(listDeadLettersMock).toHaveBeenCalledWith({
      query: { sort: 'failed_at', order: 'desc', limit: 50, offset: 0 },
    })
    expect(store.items).toHaveLength(2)
    expect(store.total).toBe(2)
    expect(store.error).toBe(false)
    expect(store.isLoading).toBe(false)
  })

  it('flags an error and keeps the loading state clean', async () => {
    listDeadLettersMock.mockResolvedValue({ data: undefined, error: {} })
    const store = useDeadLettersStore()

    await store.load()

    expect(store.error).toBe(true)
    expect(store.isLoading).toBe(false)
  })

  it('flags an error when the request throws', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    listDeadLettersMock.mockRejectedValue(new Error('offline'))
    const store = useDeadLettersStore()

    await store.load()

    expect(store.error).toBe(true)
  })

  it('sorts on the server and flips the order for the same column', async () => {
    const store = useDeadLettersStore()

    await store.sortBy('queue')
    expect(listDeadLettersMock).toHaveBeenLastCalledWith({
      query: { sort: 'queue', order: 'asc', limit: 50, offset: 0 },
    })

    await store.sortBy('queue')
    expect(listDeadLettersMock).toHaveBeenLastCalledWith({
      query: { sort: 'queue', order: 'desc', limit: 50, offset: 0 },
    })
  })

  it('pages with an offset and stays inside the page count', async () => {
    listDeadLettersMock.mockResolvedValue(page(50, 120))
    const store = useDeadLettersStore()

    await store.load()
    expect(store.pageCount).toBe(3)

    await store.goTo(2)
    expect(listDeadLettersMock).toHaveBeenLastCalledWith({
      query: { sort: 'failed_at', order: 'desc', limit: 50, offset: 100 },
    })

    await store.goTo(9)
    expect(store.page).toBe(2)
  })

  it('retries and discards, reloads and reports the result', async () => {
    retryDeadLetterMock.mockResolvedValue({ error: undefined })
    discardDeadLetterMock.mockResolvedValue({ error: { status: 404 } })
    const store = useDeadLettersStore()

    expect(await store.retry(7)).toBe(true)
    expect(retryDeadLetterMock).toHaveBeenCalledWith({ path: { sequence: 7 } })

    expect(await store.discard(8)).toBe(false)
    expect(discardDeadLetterMock).toHaveBeenCalledWith({
      path: { sequence: 8 },
    })

    expect(listDeadLettersMock).toHaveBeenCalledTimes(2)
  })
})
