import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const listMock = vi.fn()
const tokensMock = vi.fn()

vi.mock('../../../client', () => ({
  listServiceAccounts: (...a: unknown[]) => listMock(...a),
  createServiceAccount: vi.fn(),
  updateServiceAccount: vi.fn(),
  deleteServiceAccount: vi.fn(),
  listServiceAccountTokens: (...a: unknown[]) => tokensMock(...a),
  createServiceAccountToken: vi.fn(),
  deleteServiceAccountToken: vi.fn(),
}))

import ServiceAccounts from './ServiceAccounts.vue'

describe('ServiceAccounts', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    listMock.mockReset()
    tokensMock.mockReset()
    tokensMock.mockResolvedValue({ data: [] })
    listMock.mockResolvedValue({
      data: {
        service_accounts: [{ id: 'a1', username: 'deploy', active: true }],
        total: 1,
      },
    })
  })

  it('lists the accounts', async () => {
    const wrapper = mount(ServiceAccounts)
    await flushPromises()

    expect(wrapper.text()).toContain('deploy')
    expect(wrapper.text()).toContain('Active')
    expect(wrapper.text()).toContain('1 service account(s) total')
  })

  it('shows the empty state', async () => {
    listMock.mockResolvedValue({
      data: { service_accounts: [], total: 0 },
    })

    const wrapper = mount(ServiceAccounts)
    await flushPromises()

    expect(wrapper.text()).toContain('No service accounts')
  })

  it('shows the error state', async () => {
    listMock.mockResolvedValue({ data: undefined, error: {} })

    const wrapper = mount(ServiceAccounts)
    await flushPromises()

    expect(wrapper.find('[role="alert"]').text()).toContain(
      'could not be loaded'
    )
  })

  it('sorts on the server', async () => {
    const wrapper = mount(ServiceAccounts)
    await flushPromises()

    await wrapper.find('[data-testid="sort-username"]').trigger('click')
    await flushPromises()

    expect(listMock).toHaveBeenLastCalledWith({
      query: { sort: 'username', order: 'desc', limit: 50, offset: 0 },
    })
  })

  it('shows the tokens of an account', async () => {
    const wrapper = mount(ServiceAccounts)
    await flushPromises()

    const button = wrapper.findAll('button').find((b) => b.text() === 'Tokens')!
    await button.trigger('click')
    await flushPromises()

    expect(tokensMock).toHaveBeenCalledWith({
      path: { service_account_id: 'a1' },
    })
    expect(wrapper.text()).toContain('Tokens of deploy')
  })
})
