import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const discardMock = vi.fn()

vi.mock('../../store/deadLetters', () => ({
  useDeadLettersStore: () => ({ discard: discardMock }),
}))

import DialogDiscardDeadLetter from './DialogDiscardDeadLetter.vue'

const deadLetter = {
  sequence: 4,
  queue: 'cleanup',
  error: 'boom',
  attempts: 5,
  failed_at: '2026-12-01T00:00:00Z',
  size: 1,
}

describe('DialogDiscardDeadLetter', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    discardMock.mockReset()
    discardMock.mockResolvedValue(undefined)
  })

  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('asks before it discards', async () => {
    const wrapper = mount(DialogDiscardDeadLetter, {
      props: { deadLetter },
      attachTo: document.body,
    })

    await wrapper.find('button').trigger('click')
    await flushPromises()

    expect(discardMock).not.toHaveBeenCalled()
    expect(document.body.textContent).toContain('cannot be undone')
  })

  it('discards after the confirmation', async () => {
    const wrapper = mount(DialogDiscardDeadLetter, {
      props: { deadLetter },
      attachTo: document.body,
    })

    await wrapper.find('button').trigger('click')
    await flushPromises()

    const confirm = Array.from(document.querySelectorAll('button')).find(
      (button) => button.textContent === 'Discard'
    )!
    confirm.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()

    expect(discardMock).toHaveBeenCalledWith(4)
  })

  it('survives a failing discard', async () => {
    discardMock.mockRejectedValue(new Error('gone'))
    vi.spyOn(console, 'error').mockImplementation(() => {})

    const wrapper = mount(DialogDiscardDeadLetter, {
      props: { deadLetter },
      attachTo: document.body,
    })

    await wrapper.find('button').trigger('click')
    await flushPromises()

    const confirm = Array.from(document.querySelectorAll('button')).find(
      (button) => button.textContent === 'Discard'
    )!
    confirm.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    await flushPromises()

    expect(discardMock).toHaveBeenCalled()
  })
})
