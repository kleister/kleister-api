import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../../../client', () => ({
  listServiceAccounts: vi.fn(),
  createServiceAccount: vi.fn(),
  updateServiceAccount: vi.fn(),
  deleteServiceAccount: vi.fn(),
}))

vi.mock('../../profile/components/AccessTokensPanel', () => ({
  default: {
    props: ['serviceAccountId'],
    template: '<div data-panel="tokens">{{ serviceAccountId }}</div>',
  },
}))

import {
  deleteServiceAccount,
  listServiceAccounts,
  updateServiceAccount,
} from '../../../client'
import ServiceAccounts from './ServiceAccounts.vue'

const account = {
  id: 'sa1',
  username: 'deploy-bot',
  fullname: 'Bot',
  active: true,
}

function button(label: string) {
  return Array.from(document.querySelectorAll('button')).find(
    (b) => b.textContent?.trim() === label
  ) as HTMLButtonElement
}

describe('ServiceAccounts', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(listServiceAccounts).mockResolvedValue({
      data: { service_accounts: [account], total: 1, limit: 25, offset: 0 },
      error: undefined,
    } as never)
  })

  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('lists the service accounts', async () => {
    const wrapper = mount(ServiceAccounts, { attachTo: document.body })
    await flushPromises()

    expect(wrapper.text()).toContain('deploy-bot')
    expect(wrapper.text()).toContain('Active')
    expect(wrapper.text()).toContain('1 service account(s) total')
  })

  it('shows the empty state', async () => {
    vi.mocked(listServiceAccounts).mockResolvedValue({
      data: { service_accounts: [], total: 0, limit: 25, offset: 0 },
      error: undefined,
    } as never)

    const wrapper = mount(ServiceAccounts, { attachTo: document.body })
    await flushPromises()

    expect(wrapper.text()).toContain('No service accounts yet.')
  })

  it('shows an error', async () => {
    vi.mocked(listServiceAccounts).mockResolvedValue({
      data: undefined,
      error: { message: 'nope' },
    } as never)

    const wrapper = mount(ServiceAccounts, { attachTo: document.body })
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  })

  it('sorts on the server', async () => {
    const wrapper = mount(ServiceAccounts, { attachTo: document.body })
    await flushPromises()

    await wrapper.find('[aria-label="Sort by username"]').trigger('click')
    await flushPromises()

    expect(listServiceAccounts).toHaveBeenLastCalledWith({
      query: { sort: 'username', order: 'desc', limit: 25, offset: 0 },
    })
  })

  it('disables an account', async () => {
    vi.mocked(updateServiceAccount).mockResolvedValue({
      error: undefined,
    } as never)

    const wrapper = mount(ServiceAccounts, { attachTo: document.body })
    await flushPromises()

    await wrapper.find('[aria-label="Disable"]').trigger('click')
    await flushPromises()

    expect(updateServiceAccount).toHaveBeenCalledWith({
      path: { service_account_id: 'sa1' },
      body: { active: false },
    })
  })

  it('confirms before it deletes', async () => {
    vi.mocked(deleteServiceAccount).mockResolvedValue({
      error: undefined,
    } as never)

    const wrapper = mount(ServiceAccounts, { attachTo: document.body })
    await flushPromises()

    await wrapper.find('[aria-label="Delete service account"]').trigger('click')
    await flushPromises()

    expect(deleteServiceAccount).not.toHaveBeenCalled()

    button('Delete').click()
    await flushPromises()

    expect(deleteServiceAccount).toHaveBeenCalledWith({
      path: { service_account_id: 'sa1' },
    })
  })

  it('opens the tokens of an account', async () => {
    const wrapper = mount(ServiceAccounts, { attachTo: document.body })
    await flushPromises()

    await wrapper.find('[aria-label="Manage tokens"]').trigger('click')
    await flushPromises()

    expect(document.querySelector('[data-panel="tokens"]')?.textContent).toBe(
      'sa1'
    )
  })
})
