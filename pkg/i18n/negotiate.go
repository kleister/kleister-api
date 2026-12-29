package i18n

import (
	"sort"
	"strconv"
	"strings"
)

// Negotiate picks the language for an Accept-Language header from the
// languages the bundle serves. It matches the exact tag, then the base
// language, honours the q values and falls back to Source. An empty or
// malformed header gives Source.
func (b *Bundle) Negotiate(header string) string {
	type choice struct {
		tag string
		q   float64
		pos int
	}

	var choices []choice

	for pos, part := range strings.Split(header, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		tag = strings.TrimSpace(tag)
		q := 1.0

		if params != "" {
			name, value, _ := strings.Cut(strings.TrimSpace(params), "=")

			if strings.TrimSpace(name) == "q" {
				v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)

				if err != nil {
					continue
				}

				q = v
			}
		}

		if tag == "" || tag == "*" || q <= 0 {
			continue
		}

		choices = append(choices, choice{tag: tag, q: q, pos: pos})
	}

	sort.SliceStable(choices, func(i, j int) bool { return choices[i].q > choices[j].q })

	for _, c := range choices {
		if lang, ok := b.match(c.tag); ok {
			return lang
		}
	}

	return Source
}

// Match returns the supported language for a single tag like "de-AT" (the tag
// itself if it has a catalog, else its base language), false if none.
func (b *Bundle) Match(tag string) (string, bool) { return b.match(tag) }

func (b *Bundle) match(tag string) (string, bool) {
	tag = normalize(tag)

	if b != nil {
		if _, ok := b.catalogs[tag]; ok {
			return tag, true
		}
	}

	base := BaseLanguage(tag)

	if base == Source {
		return Source, true
	}

	if b != nil {
		if _, ok := b.catalogs[base]; ok {
			return base, true
		}
	}

	return "", false
}
