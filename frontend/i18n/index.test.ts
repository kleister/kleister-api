import { beforeEach, describe, expect, it } from 'vitest'
import { detectLocale, i18n, pickLocale, setLocale } from './index'

describe('pickLocale', () => {
  it('takes the first translated candidate', () => {
    expect(pickLocale(['fr-FR', 'de-AT', 'en'])).toBe('de')
  })

  it('matches the language of a region and ignores the case', () => {
    expect(pickLocale(['DE_ch'])).toBe('de')
  })

  it('falls back to english', () => {
    expect(pickLocale([])).toBe('en')
    expect(pickLocale([null, undefined, 'fr'])).toBe('en')
  })
})

describe('detectLocale', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('prefers the stored choice over the browser', () => {
    localStorage.setItem('kleister.locale', 'de')

    expect(detectLocale()).toBe('de')
  })

  it('uses the browser without a choice', () => {
    expect(['en', 'de']).toContain(detectLocale())
  })
})

describe('setLocale', () => {
  it('switches the language and remembers it', () => {
    setLocale('de')

    expect(i18n.global.locale.value).toBe('de')
    expect(localStorage.getItem('kleister.locale')).toBe('de')

    setLocale('en')
  })
})
