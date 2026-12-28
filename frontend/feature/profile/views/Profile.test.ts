import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'

vi.mock('../components/AccessTokensPanel', () => ({
  default: { template: '<div data-panel="tokens">tokens</div>' },
}))

import Profile from './Profile.vue'

describe('Profile', () => {
  it('shows the access tokens section', () => {
    const wrapper = mount(Profile)

    expect(wrapper.text()).toContain('Account')
    expect(wrapper.find('[data-panel="tokens"]').exists()).toBe(true)
  })
})
