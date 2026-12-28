import { createI18n } from 'vue-i18n'
import de from './locales/de.json'
import en from './locales/en.json'

export const supportedLocales = ['en', 'de'] as const

export type Locale = (typeof supportedLocales)[number]

export const fallbackLocale: Locale = 'en'

const storageKey = 'kleister.locale'

// pickLocale returns the first candidate the interface is translated to,
// "de-AT" matches "de", and falls back to English.
export function pickLocale(candidates: readonly (string | null | undefined)[]) {
  for (const candidate of candidates) {
    const language = candidate?.toLowerCase().split(/[-_]/)[0]

    const match = supportedLocales.find((locale) => locale === language)

    if (match) {
      return match
    }
  }

  return fallbackLocale
}

function storedLocale() {
  try {
    return localStorage.getItem(storageKey)
  } catch {
    return null
  }
}

// detectLocale prefers the choice of the user, then the languages of the
// browser. The profile of the API carries no locale yet.
export function detectLocale() {
  const languages =
    typeof navigator === 'undefined'
      ? []
      : [...(navigator.languages ?? []), navigator.language]

  return pickLocale([storedLocale(), ...languages])
}

export const i18n = createI18n({
  legacy: false,
  locale: detectLocale(),
  fallbackLocale,
  messages: { en, de },
})

// setLocale switches the language and remembers it.
export function setLocale(locale: Locale) {
  i18n.global.locale.value = locale

  try {
    localStorage.setItem(storageKey, locale)
  } catch {
    // Without storage the choice only lasts for this page.
  }
}
