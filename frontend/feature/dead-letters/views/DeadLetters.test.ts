import { flushPromises, mount } from '@vue/test-utils'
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

import DeadLetters from './DeadLetters.vue'

function letters() {
  return {
    data: {
      dead_letters: [
        {
          sequence: 4,
          queue: 'cleanup',
          attempts: 5,
          failed_at: '2026-01-01T00:00:00Z',
          reason: 'failed permanently',
          error: 'cannot parse',
        },
      ],
      total: 1,
      limit: 50,
      offset: 0,
    },
    error: undefined,
  }
}

describe('DeadLetters', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    listDeadLettersMock.mockReset()
    retryDeadLetterMock.mockReset()
    discardDeadLetterMock.mockReset()
    listDeadLettersMock.mockResolvedValue(letters())
    retryDeadLetterMock.mockResolvedValue({ error: undefined })
    discardDeadLetterMock.mockResolvedValue({ error: undefined })
  })

  it('lists the dead letters', async () => {
    const wrapper = mount(DeadLetters)
    await flushPromises()

    expect(wrapper.text()).toContain('cleanup')
    expect(wrapper.text()).toContain('cannot parse')
    expect(wrapper.text()).toContain('1 dead letter(s) total')
  })

  it('shows the empty state', async () => {
    listDeadLettersMock.mockResolvedValue({
      data: { dead_letters: [], total: 0, limit: 50, offset: 0 },
      error: undefined,
    })

    const wrapper = mount(DeadLetters)
    await flushPromises()

    expect(wrapper.text()).toContain('No dead letters')
  })

  it('shows the error state with a way to try again', async () => {
    listDeadLettersMock.mockResolvedValue({ data: undefined, error: {} })

    const wrapper = mount(DeadLetters)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').text()).toContain(
      'could not be loaded'
    )

    listDeadLettersMock.mockResolvedValue(letters())
    await wrapper.find('[role="alert"] button').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('cleanup')
  })

  it('sorts on the server when a header is clicked', async () => {
    const wrapper = mount(DeadLetters)
    await flushPromises()

    await wrapper.find('[data-testid="sort-queue"]').trigger('click')
    await flushPromises()

    expect(listDeadLettersMock).toHaveBeenLastCalledWith({
      query: { sort: 'queue', order: 'asc', limit: 50, offset: 0 },
    })
  })

  it('retries a job', async () => {
    const wrapper = mount(DeadLetters)
    await flushPromises()

    await wrapper.find('[aria-label="Retry job"]').trigger('click')
    await flushPromises()

    expect(retryDeadLetterMock).toHaveBeenCalledWith({ path: { sequence: 4 } })
  })

  it('does not discard a job before it is confirmed', async () => {
    const wrapper = mount(DeadLetters)
    await flushPromises()

    await wrapper.find('[aria-label="Cancel job"]').trigger('click')
    await flushPromises()

    expect(discardDeadLetterMock).not.toHaveBeenCalled()
  })
})
