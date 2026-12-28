import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

let query: Record<string, string> = {}
const replace = vi.fn()

vi.mock('vue-router', () => ({
  useRoute: () => ({ query }),
  useRouter: () => ({ replace }),
}))

const store = { completeSignIn: vi.fn() }

vi.mock('../store/auth', () => ({ useAuthStore: () => store }))

import Callback from './Callback.vue'

describe('Callback', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    query = {}
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  it('completes the sign in and goes to the target', async () => {
    query = { code: 'c', state: 's' }
    store.completeSignIn.mockResolvedValue('/demo/templates')

    mount(Callback)
    await flushPromises()

    expect(store.completeSignIn).toHaveBeenCalledWith('c', 's')
    expect(replace).toHaveBeenCalledWith('/demo/templates')
  })

  it('never follows a redirect to another site', async () => {
    query = { code: 'c', state: 's' }
    store.completeSignIn.mockResolvedValue('//evil.example.com')

    mount(Callback)
    await flushPromises()

    expect(replace).toHaveBeenCalledWith('/')
  })

  it('shows the error of the issuer', async () => {
    query = { error: 'access_denied', error_description: 'Not allowed' }

    const wrapper = mount(Callback)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').text()).toBe('Not allowed')
    expect(store.completeSignIn).not.toHaveBeenCalled()
  })

  it('refuses an incomplete answer', async () => {
    query = { code: 'c' }

    const wrapper = mount(Callback)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').text()).toContain('incomplete')
  })

  it('shows a failure and offers another try', async () => {
    query = { code: 'c', state: 's' }
    store.completeSignIn.mockRejectedValue(new Error('state'))

    const wrapper = mount(Callback)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(true)

    await wrapper.find('button').trigger('click')

    expect(replace).toHaveBeenCalledWith({ name: 'signin' })
  })
})
