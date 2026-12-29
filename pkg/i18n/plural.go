package i18n

import "strings"

// Plural describes the plural forms of a language: the number of forms and the
// rule that picks the index of the form for a count (CLDR cardinal rules,
// integers only). The rules are the ones of the Plural-Forms header that
// gettext tools write for the language.
type Plural struct {
	// N is the number of forms (nplurals).
	N int
	// Index returns the form for a count, 0 <= index < N.
	Index func(n int) int
	// Header is the Plural-Forms header value for PO files.
	Header string
}

func abs(n int) int {
	if n < 0 {
		return -n
	}

	return n
}

var (
	oneOther = Plural{N: 2, Header: "nplurals=2; plural=(n != 1);", Index: func(n int) int {
		if n == 1 {
			return 0
		}

		return 1
	}}
	oneOtherFrench = Plural{N: 2, Header: "nplurals=2; plural=(n > 1);", Index: func(n int) int {
		if n == 0 || n == 1 {
			return 0
		}

		return 1
	}}
	noPlural = Plural{N: 1, Header: "nplurals=1; plural=0;", Index: func(int) int { return 0 }}
	slavic3  = Plural{N: 3, Header: "nplurals=3; plural=(n%10==1 && n%100!=11 ? 0 : n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2);", Index: func(n int) int {
		n = abs(n)

		switch {
		case n%10 == 1 && n%100 != 11:
			return 0
		case n%10 >= 2 && n%10 <= 4 && (n%100 < 10 || n%100 >= 20):
			return 1
		}

		return 2
	}}
	polish = Plural{N: 3, Header: "nplurals=3; plural=(n==1 ? 0 : n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2);", Index: func(n int) int {
		n = abs(n)

		switch {
		case n == 1:
			return 0
		case n%10 >= 2 && n%10 <= 4 && (n%100 < 10 || n%100 >= 20):
			return 1
		}

		return 2
	}}
	czech = Plural{N: 3, Header: "nplurals=3; plural=((n==1) ? 0 : (n>=2 && n<=4) ? 1 : 2);", Index: func(n int) int {
		n = abs(n)

		switch {
		case n == 1:
			return 0
		case n >= 2 && n <= 4:
			return 1
		}

		return 2
	}}
)

// plurals are the rules per base language. A language that is not listed here
// uses the rule of English and German (one, other): add it here together with
// its catalog.
var plurals = map[string]Plural{
	"en": oneOther, "de": oneOther, "nl": oneOther, "sv": oneOther, "da": oneOther, "nb": oneOther, "no": oneOther,
	"it": oneOther, "es": oneOther, "fi": oneOther, "el": oneOther, "tr": oneOther, "hu": oneOther, "bg": oneOther,
	"fr": oneOtherFrench, "pt": oneOtherFrench,
	"ja": noPlural, "zh": noPlural, "ko": noPlural, "vi": noPlural, "id": noPlural,
	"ru": slavic3, "uk": slavic3, "pl": polish, "cs": czech, "sk": czech,
}

// PluralOf returns the plural rule of a language tag like "de" or "de-AT".
func PluralOf(lang string) Plural {
	if p, ok := plurals[BaseLanguage(lang)]; ok {
		return p
	}

	return oneOther
}

// BaseLanguage returns the lowercase language part of a tag: "de" for "de-AT"
// and "de_AT".
func BaseLanguage(tag string) string {
	tag = strings.ToLower(strings.TrimSpace(tag))

	if i := strings.IndexAny(tag, "-_"); i >= 0 {
		tag = tag[:i]
	}

	return tag
}
