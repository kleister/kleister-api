import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../../../client', () => ({
  listDeadLetters: vi.fn(),
  retryDeadLetter: vi.fn(),
  discardDeadLetter: vi.fn(),
}))

import { listDeadLetters, retryDeadLetter } from '../../../client'
import { i18n } from '../../../i18n'
import DeadLetters from './DeadLetters.vue'

const letters = [
  {
    sequence: 1,
    queue: 'cleanup',
    error: 'boom',
    attempts: 5,
    failed_at: '2026-12-01T10:00:00Z',
    trace_id: 'abc123',
    size: 3,
  },
]

describe('DeadLetters', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(listDeadLetters).mockResolvedValue({
      data: { dead_letters: letters, total: 1, limit: 25, offset: 0 },
      error: undefined,
    } as never)
  })

  it('shows the loading state first', async () => {
    vi.mocked(listDeadLetters).mockReturnValue(new Promise(() => {}) as never)

    const wrapper = mount(DeadLetters)
    await flushPromises()

    expect(wrapper.text()).toContain('Loading...')
  })

  it('renders in german when the locale is german', async () => {
    i18n.global.locale.value = 'de'

    const wrapper = mount(DeadLetters)
    await flushPromises()

    expect(wrapper.text()).toContain('Hintergrundjobs')
    expect(wrapper.text()).toContain('Fehlgeschlagen am')
    expect(wrapper.text()).toContain('1 Dead Letter(s) insgesamt')
    expect(wrapper.text()).not.toContain('Previous')
  })

  it('lists the dead letters', async () => {
    const wrapper = mount(DeadLetters)
    await flushPromises()

    expect(wrapper.text()).toContain('cleanup')
    expect(wrapper.text()).toContain('boom')
    expect(wrapper.text()).toContain('abc123')
    expect(wrapper.text()).toContain('1 dead letter(s) total')
  })

  it('shows the empty state', async () => {
    vi.mocked(listDeadLetters).mockResolvedValue({
      data: { dead_letters: [], total: 0, limit: 25, offset: 0 },
      error: undefined,
    } as never)

    const wrapper = mount(DeadLetters)
    await flushPromises()

    expect(wrapper.text()).toContain('No dead letters')
  })

  it('shows an error', async () => {
    vi.mocked(listDeadLetters).mockResolvedValue({
      data: undefined,
      error: { message: 'nope' },
    } as never)

    const wrapper = mount(DeadLetters)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  })

  it('sorts on the server when the header is clicked', async () => {
    const wrapper = mount(DeadLetters)
    await flushPromises()

    await wrapper.find('[aria-label="Sort by failure time"]').trigger('click')
    await flushPromises()

    expect(listDeadLetters).toHaveBeenLastCalledWith({
      query: { order: 'asc', limit: 25, offset: 0 },
    })
  })

  it('retries a job', async () => {
    vi.mocked(retryDeadLetter).mockResolvedValue({ error: undefined } as never)

    const wrapper = mount(DeadLetters)
    await flushPromises()

    await wrapper.find('[aria-label="Retry job"]').trigger('click')
    await flushPromises()

    expect(retryDeadLetter).toHaveBeenCalledWith({ path: { sequence: 1 } })
  })

  it('offers to cancel a job', async () => {
    const wrapper = mount(DeadLetters)
    await flushPromises()

    expect(wrapper.find('[aria-label="Cancel job"]').exists()).toBe(true)
  })
})
