// Package i18n translates the texts the server renders for a recipient: the
// notices of push, mail and the chat bots, the content packs of the themes. The
// source language is English, the English text is the msgid, so a message that
// has no translation shows the source text. The translations are gettext PO
// catalogs (locales/<lang>.po) embedded into the binary; locales/messages.pot is
// the template that the translation services (Crowdin, Transifex, Weblate)
// read.
//
// Messages are identified by a context (msgctxt, a stable key) and the English
// text. The extractor (hack/i18n) finds the calls T, TC, N and NC of a
// Translator by their literal arguments, so the message ids have to be string
// literals at the call.
package i18n

//go:generate go run ../../hack/i18n extract -root ../..
//go:generate go run ../../hack/i18n merge -root ../..

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// Source is the language of the msgids.
const Source = "en"

// Vars are named arguments for the placeholders {name} of a text.
type Vars map[string]any

// catalog holds the usable translations of one language.
type catalog struct {
	lang   string
	plural Plural
	msgs   map[string][]string
}

// Bundle is the set of catalogs of the server. It is immutable after Load and
// safe for concurrent use. A nil *Bundle translates nothing, every Translator of
// it returns the English source.
type Bundle struct {
	catalogs map[string]*catalog
	langs    []string

	// known are the messages of the template (messages.pot), the ones the code
	// asks for, whether a language translated them or not.
	known map[string]bool
}

// Load reads every *.po file of dir (the file name is the language: de.po,
// pt_BR.po) from the file system. A file that does not parse is an error. Fuzzy
// and empty translations are ignored: they fall back to the source text.
func Load(fsys fs.FS, dir string) (*Bundle, error) {
	files, err := fs.Glob(fsys, path.Join(dir, "*.po"))

	if err != nil {
		return nil, err
	}

	b := &Bundle{catalogs: map[string]*catalog{}, known: map[string]bool{}}

	for _, name := range files {
		raw, err := fs.ReadFile(fsys, name)

		if err != nil {
			return nil, err
		}

		file, err := Parse(raw)

		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}

		lang := normalize(strings.TrimSuffix(path.Base(name), ".po"))
		c := &catalog{lang: lang, plural: PluralOf(lang), msgs: map[string][]string{}}

		for _, e := range file.Entries {
			if e.Translated() {
				c.msgs[e.Key()] = e.Str
			}
		}

		b.catalogs[lang] = c
		b.langs = append(b.langs, lang)
	}

	sort.Strings(b.langs)

	// The template tells which messages exist, also for the source language.
	if raw, err := fs.ReadFile(fsys, path.Join(dir, "messages.pot")); err == nil {
		file, err := Parse(raw)

		if err != nil {
			return nil, fmt.Errorf("messages.pot: %w", err)
		}

		for _, e := range file.Entries {
			b.known[e.Key()] = true
		}
	}

	return b, nil
}

// Known tells whether the message is one the code asks for (it is in the
// template). A text that is built at run time is not, it is never translated.
func (b *Bundle) Known(msgctxt, msgid string) bool {
	return b != nil && b.known[msgctxt+"\x04"+msgid]
}

// Languages lists the languages that have a catalog, plus the source language,
// sorted with the source first.
func (b *Bundle) Languages() []string {
	out := []string{Source}

	if b == nil {
		return out
	}

	for _, l := range b.langs {
		if l != Source {
			out = append(out, l)
		}
	}

	return out
}

// Has tells whether the language (or its base language) has a catalog or is
// the source.
func (b *Bundle) Has(lang string) bool {
	lang = normalize(lang)

	if BaseLanguage(lang) == Source {
		return true
	}

	if b == nil {
		return false
	}

	_, exact := b.catalogs[lang]
	_, base := b.catalogs[BaseLanguage(lang)]

	return exact || base
}

func normalize(tag string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(tag)), "_", "-")
}

// Translator translates into one language and falls back along the chain
// pt-br, pt, source.
type Translator struct {
	lang  string
	chain []*catalog
}

// Translator returns the translator for a language tag. An unknown language
// gets the source texts.
func (b *Bundle) Translator(lang string) *Translator {
	lang = normalize(lang)
	t := &Translator{lang: lang}

	if lang == "" {
		t.lang = Source
	}

	if b == nil {
		return t
	}

	for _, l := range []string{lang, BaseLanguage(lang)} {
		if c, ok := b.catalogs[l]; ok && l != Source && (len(t.chain) == 0 || t.chain[len(t.chain)-1] != c) {
			t.chain = append(t.chain, c)
		}
	}

	return t
}

// Language is the language the translator was made for.
func (t *Translator) Language() string { return t.lang }

// T translates a message without context. Arguments fill the placeholders: one
// Vars fills {name}, anything else is given to fmt.Sprintf for %v and friends.
func (t *Translator) T(msgid string, args ...any) string { return t.TC("", msgid, args...) }

// TC translates a message with a context, the stable key of the message.
func (t *Translator) TC(msgctxt, msgid string, args ...any) string {
	if t != nil {
		key := msgctxt + "\x04" + msgid

		for _, c := range t.chain {
			if s, ok := c.msgs[key]; ok && len(s) > 0 {
				return format(s[0], args)
			}
		}
	}

	return format(msgid, args)
}

// N translates a message that depends on a count: singular and plural source
// text, n picks the form of the language. {count} is set to n when the first
// argument is not a Vars; with Vars it is added unless the caller set it.
func (t *Translator) N(singular, plural string, n int, args ...any) string {
	return t.NC("", singular, plural, n, args...)
}

// NC is N with a context.
func (t *Translator) NC(msgctxt, singular, plural string, n int, args ...any) string {
	args = withCount(n, args)

	if t != nil {
		key := msgctxt + "\x04" + singular

		for _, c := range t.chain {
			if s, ok := c.msgs[key]; ok {
				i := c.plural.Index(n)

				if i < len(s) && s[i] != "" {
					return format(s[i], args)
				}
			}
		}
	}

	if PluralOf(Source).Index(n) == 0 {
		return format(singular, args)
	}

	return format(plural, args)
}

func withCount(n int, args []any) []any {
	if len(args) == 1 {
		if v, ok := args[0].(Vars); ok {
			if _, set := v["count"]; !set {
				c := Vars{"count": n}

				for k, x := range v {
					c[k] = x
				}

				return []any{c}
			}

			return args
		}
	}

	if len(args) == 0 {
		return []any{Vars{"count": n}}
	}

	return args
}

// format fills the placeholders. {name} tokens are replaced from a Vars, the
// printf verbs by fmt.Sprintf. A text without arguments is returned untouched,
// so a literal % in it is fine.
func format(s string, args []any) string {
	if len(args) == 0 {
		return s
	}

	if len(args) == 1 {
		if v, ok := args[0].(Vars); ok {
			return named(s, v)
		}
	}

	return fmt.Sprintf(s, args...)
}

func named(s string, v Vars) string {
	if !strings.Contains(s, "{") {
		return s
	}

	var b strings.Builder

	for i := 0; i < len(s); i++ {
		if s[i] == '{' {
			if j := strings.IndexByte(s[i:], '}'); j > 1 {
				name := s[i+1 : i+j]

				if value, ok := v[name]; ok {
					fmt.Fprint(&b, value)

					i += j

					continue
				}
			}
		}

		b.WriteByte(s[i])
	}

	return b.String()
}

type languageKey struct{}

// WithLanguage returns a context that carries the language chosen for the
// request or the recipient.
func WithLanguage(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, languageKey{}, lang)
}

// LanguageFrom returns the language of the context, Source if none was set.
func LanguageFrom(ctx context.Context) string {
	if lang, ok := ctx.Value(languageKey{}).(string); ok && lang != "" {
		return lang
	}

	return Source
}

// Lookup returns the translation of a message without interpolation and
// whether the language has one. The source language always has: it is the
// msgid itself.
func (t *Translator) Lookup(msgctxt, msgid string) (string, bool) {
	if t != nil {
		key := msgctxt + "\x04" + msgid

		for _, c := range t.chain {
			if s, ok := c.msgs[key]; ok && len(s) > 0 {
				return s[0], true
			}
		}
	}

	return msgid, t == nil || t.lang == Source || BaseLanguage(t.lang) == Source
}

// Fill puts the named values into the {name} placeholders of a text, for a
// caller that translated it with Lookup and has to escape it before.
func Fill(text string, v Vars) string { return named(text, v) }

// Dynamic is TC for a message that is not a literal at the call, because it
// comes from somewhere else that the extractor reads itself (the mail templates,
// the messages of the API). Nothing is extracted from a call of Dynamic.
func (t *Translator) Dynamic(msgctxt, msgid string, args ...any) string {
	return t.TC(msgctxt, msgid, args...)
}
