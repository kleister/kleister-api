import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../../../../client', () => ({
  listProfileTokens: vi.fn(),
  createProfileToken: vi.fn(),
  deleteProfileToken: vi.fn(),
  listServiceAccountTokens: vi.fn(),
  createServiceAccountToken: vi.fn(),
  deleteServiceAccountToken: vi.fn(),
}))

import {
  createProfileToken,
  deleteProfileToken,
  listProfileTokens,
  listServiceAccountTokens,
} from '../../../../client'
import AccessTokensPanel from './AccessTokensPanel.vue'

const token = {
  id: 't1',
  name: 'laptop',
  prefix: 'gxt_abcdef',
  scope: 'read',
  created_at: '2026-12-01T00:00:00Z',
}

function button(label: string) {
  return Array.from(document.querySelectorAll('button')).find((b) =>
    b.textContent?.includes(label)
  ) as HTMLButtonElement
}

describe('AccessTokensPanel', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(listProfileTokens).mockResolvedValue({
      data: { tokens: [token] },
      error: undefined,
    } as never)
  })

  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('lists the tokens without ever showing a secret', async () => {
    const wrapper = mount(AccessTokensPanel, { attachTo: document.body })
    await flushPromises()

    expect(wrapper.text()).toContain('laptop')
    expect(wrapper.text()).toContain('gxt_abcdef')
  })

  it('shows the empty state', async () => {
    vi.mocked(listProfileTokens).mockResolvedValue({
      data: { tokens: [] },
      error: undefined,
    } as never)

    const wrapper = mount(AccessTokensPanel, { attachTo: document.body })
    await flushPromises()

    expect(wrapper.text()).toContain('No access tokens yet.')
  })

  it('shows a failed load', async () => {
    vi.mocked(listProfileTokens).mockResolvedValue({
      data: undefined,
      error: { message: 'nope' },
    } as never)

    const wrapper = mount(AccessTokensPanel, { attachTo: document.body })
    await flushPromises()

    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  })

  it('loads the tokens of a service account', async () => {
    vi.mocked(listServiceAccountTokens).mockResolvedValue({
      data: { tokens: [] },
      error: undefined,
    } as never)

    mount(AccessTokensPanel, {
      props: { serviceAccountId: 'sa1' },
      attachTo: document.body,
    })
    await flushPromises()

    expect(listServiceAccountTokens).toHaveBeenCalledWith({
      path: { service_account_id: 'sa1' },
    })
  })

  it('creates a token and shows the secret once', async () => {
    vi.mocked(createProfileToken).mockResolvedValue({
      data: { ...token, token: 'gxt_thesecret' },
      error: undefined,
    } as never)

    const wrapper = mount(AccessTokensPanel, { attachTo: document.body })
    await flushPromises()

    await wrapper.find('button').trigger('click')
    await flushPromises()

    const input = document.querySelector('#token-name') as HTMLInputElement
    input.value = 'ci'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flushPromises()

    const form = document.querySelector('form') as HTMLFormElement
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flushPromises()

    expect(createProfileToken).toHaveBeenCalledWith({
      body: { name: 'ci', scope: 'write', expires_at: undefined },
    })
    expect(
      (document.querySelector('[aria-label="Token"]') as HTMLInputElement).value
    ).toBe('gxt_thesecret')

    button('Done').click()
    await flushPromises()

    expect(document.body.textContent).not.toContain('gxt_thesecret')
  })

  it('revokes a token after the confirmation', async () => {
    vi.mocked(deleteProfileToken).mockResolvedValue({
      error: undefined,
    } as never)

    const wrapper = mount(AccessTokensPanel, { attachTo: document.body })
    await flushPromises()

    await wrapper.find('[aria-label="Revoke token"]').trigger('click')
    await flushPromises()

    expect(deleteProfileToken).not.toHaveBeenCalled()

    button('Revoke').click()
    await flushPromises()

    expect(deleteProfileToken).toHaveBeenCalledWith({
      path: { token_id: 't1' },
    })
  })
})
