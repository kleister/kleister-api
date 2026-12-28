import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import AccessTokens from './AccessTokens.vue'
import type { TokenSource } from './source'

function source(over: Partial<TokenSource> = {}) {
  return reactive<TokenSource>({
    items: [
      {
        id: 't1',
        name: 'laptop',
        prefix: 'klt_pat_AbCdEf', created_at: '2026-01-01T00:00:00Z',
        scope: 'read',
      },
    ],
    isLoading: false,
    error: false,
    load: vi.fn().mockResolvedValue(undefined),
    create: vi.fn().mockResolvedValue({ id: 't2', token: 'klt_pat_secret' }),
    revoke: vi.fn().mockResolvedValue(true),
    ...over,
  })
}

describe('AccessTokens', () => {
  it('loads and lists the tokens without a secret', async () => {
    const src = source()
    const wrapper = mount(AccessTokens, { props: { source: src } })
    await flushPromises()

    expect(src.load).toHaveBeenCalled()
    expect(wrapper.text()).toContain('laptop')
    expect(wrapper.text()).toContain('klt_pat_AbCd')
    expect(wrapper.text()).toContain('Read-only')
  })

  it('shows the empty state', async () => {
    const wrapper = mount(AccessTokens, {
      props: { source: source({ items: [] }) },
    })
    await flushPromises()

    expect(wrapper.text()).toContain('No access tokens')
  })

  it('shows the error state with a retry', async () => {
    const src = source({ error: true })
    const wrapper = mount(AccessTokens, { props: { source: src } })
    await flushPromises()

    const alert = wrapper.find('[role="alert"]')
    expect(alert.text()).toContain('could not be loaded')

    await alert.find('button').trigger('click')
    expect(src.load).toHaveBeenCalledTimes(2)
  })
})
