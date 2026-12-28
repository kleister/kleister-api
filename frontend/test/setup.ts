import { config } from '@vue/test-utils'
import { beforeEach } from 'vitest'
import { i18n } from '../i18n'

// Components render through vue-i18n, tests run in English unless they switch.
config.global.plugins = [i18n]

beforeEach(() => {
  i18n.global.locale.value = 'en'
})
