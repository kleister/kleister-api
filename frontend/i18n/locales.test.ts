import { describe, expect, it } from 'vitest'
import de from './locales/de.json'
import en from './locales/en.json'

function keys(tree: Record<string, unknown>, prefix = ''): string[] {
  return Object.entries(tree).flatMap(([key, value]) =>
    typeof value === 'object' && value !== null
      ? keys(value as Record<string, unknown>, `${prefix}${key}.`)
      : [`${prefix}${key}`]
  )
}

function placeholders(text: string) {
  return [...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort()
}

describe('locales', () => {
  it('have the same keys', () => {
    expect(keys(de)).toEqual(keys(en))
  })

  it('keep the keys sorted', () => {
    expect(keys(en)).toEqual([...keys(en)].sort())
  })

  it('use the same placeholders', () => {
    const flat = (tree: Record<string, unknown>) =>
      Object.fromEntries(
        keys(tree).map((key) => [
          key,
          key
            .split('.')
            .reduce<unknown>(
              (node, part) => (node as Record<string, unknown>)[part],
              tree
            ) as string,
        ])
      )

    const german = flat(de)

    for (const [key, text] of Object.entries(flat(en))) {
      expect(placeholders(german[key]), key).toEqual(placeholders(text))
    }
  })
})
