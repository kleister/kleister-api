import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const query: Record<string, string> = {}

vi.mock('vue-router', () => ({
  useRoute: () => ({ query }),
  useRouter: () => ({ replace: vi.fn() }),
}))

const store = {
  issuers: vi.fn(),
  startSignIn: vi.fn(),
}

vi.mock('../store/auth', () => ({ useAuthStore: () => store }))

import Signin from './Signin.vue'

const dex = {
  name: 'dex',
  display: 'Kleister',
  issuer: 'https://i',
  client_id: 'web',
}
const other = { name: 'corp', issuer: 'https://c', client_id: 'web' }

describe('Signin', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    delete query.reason
    delete query.redirect
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  it('goes straight to a single issuer', async () => {
    store.issuers.mockResolvedValue([dex])
    query.redirect = '/demo'

    mount(Signin)
    await flushPromises()

    expect(store.startSignIn).toHaveBeenCalledWith(dex, '/demo')
  })

  it('lets the user choose between issuers', async () => {
    store.issuers.mockResolvedValue([dex, other])

    const wrapper = mount(Signin)
    await flushPromises()

    expect(store.startSignIn).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Sign in with Kleister')
    expect(wrapper.text()).toContain('Sign in with corp')

    await wrapper.findAll('button')[1].trigger('click')

    expect(store.startSignIn).toHaveBeenCalledWith(other, '/')
  })

  it('waits for a click after the session ended', async () => {
    store.issuers.mockResolvedValue([dex])
    query.reason = 'expired'

    const wrapper = mount(Signin)
    await flushPromises()

    expect(store.startSignIn).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Your session has ended')
  })

  it('shows an error and retries', async () => {
    store.issuers.mockRejectedValueOnce(new Error('down'))

    const wrapper = mount(Signin)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(true)

    store.issuers.mockResolvedValue([dex, other])
    await wrapper.find('button').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('Sign in with corp')
  })

  it('says so when no issuer is configured', async () => {
    store.issuers.mockResolvedValue([])

    const wrapper = mount(Signin)
    await flushPromises()

    expect(wrapper.text()).toContain('No sign in method')
  })
})
