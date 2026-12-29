package i18n_test

import (
	"bytes"
	"context"
	"testing"
	"testing/fstest"

	"github.com/kleister/kleister-api/pkg/i18n"
	"github.com/stretchr/testify/require"
)

const dePO = `msgid ""
msgstr ""
"Language: de\n"
"Plural-Forms: nplurals=2; plural=(n != 1);\n"

#. a comment
#: pkg/x.go:1
#, python-brace-format
msgctxt "x.greet"
msgid "Hello {name}"
msgstr "Hallo {name}"

msgid "Gold: %d"
msgstr "Gold: %d"

msgid "%d coin"
msgid_plural "%d coins"
msgstr[0] "%d Münze"
msgstr[1] "%d Münzen"

#, fuzzy
msgid "Fuzzy"
msgstr "Unscharf"

msgid "Open"
msgstr ""

msgctxt "a"
msgid "Same"
msgstr "Gleich A"

msgctxt "b"
msgid "Same"
msgstr "Gleich B"

msgid "Multi"
msgstr ""
"Zeile 1\n"
"Zeile \"2\""
`

func bundle(t *testing.T) *i18n.Bundle {
	t.Helper()

	b, err := i18n.Load(fstest.MapFS{"de.po": {Data: []byte(dePO)}, "pt_BR.po": {Data: []byte("msgid \"\"\nmsgstr \"\"\n\nmsgid \"Open\"\nmsgstr \"Abrir\"\n")}}, ".")
	require.NoError(t, err)

	return b
}

func TestTranslate(t *testing.T) {
	de := bundle(t).Translator("de")

	require.Equal(t, "Hallo Anna", de.TC("x.greet", "Hello {name}", i18n.Vars{"name": "Anna"}))
	require.Equal(t, "Gold: 5", de.T("Gold: %d", 5))
	require.Equal(t, "Gleich A", de.TC("a", "Same"))
	require.Equal(t, "Gleich B", de.TC("b", "Same"))
	require.Equal(t, "Zeile 1\nZeile \"2\"", de.T("Multi"))

	// Fuzzy, empty and unknown messages show the source text.
	require.Equal(t, "Fuzzy", de.T("Fuzzy"))
	require.Equal(t, "Open", de.T("Open"))
	require.Equal(t, "Nope 3", de.T("Nope %d", 3))
	require.Equal(t, "100%", de.T("100%"))
}

func TestPlurals(t *testing.T) {
	b := bundle(t)

	require.Equal(t, "1 Münze", b.Translator("de-AT").N("%d coin", "%d coins", 1, 1))
	require.Equal(t, "2 Münzen", b.Translator("de").N("%d coin", "%d coins", 2, 2))
	require.Equal(t, "0 Münzen", b.Translator("de").N("%d coin", "%d coins", 0, 0))
	require.Equal(t, "1 coin", b.Translator("en").N("%d coin", "%d coins", 1, 1))
	require.Equal(t, "5 coins", b.Translator("fr-XX").N("{count} coin", "{count} coins", 5))
	require.Equal(t, "2 coins", b.Translator("").N("{count} coin", "{count} coins", 2))

	require.Equal(t, 0, i18n.PluralOf("fr").Index(1))
	require.Equal(t, 1, i18n.PluralOf("ru").Index(3))
	require.Equal(t, 2, i18n.PluralOf("ru").Index(11))
	require.Equal(t, 0, i18n.PluralOf("ja").Index(5))
}

func TestFallbackChain(t *testing.T) {
	b := bundle(t)

	require.Equal(t, "Abrir", b.Translator("pt-BR").T("Open"))
	require.Equal(t, "Open", b.Translator("pt").T("Open"))
	require.Equal(t, "Open", b.Translator("xx").T("Open"))
	require.Equal(t, "Hallo", (*i18n.Bundle)(nil).Translator("de").T("Hallo"))
	require.Equal(t, "x", (*i18n.Translator)(nil).T("x"))
	require.Equal(t, []string{"en", "de", "pt-br"}, b.Languages())
}

func TestNegotiate(t *testing.T) {
	b := bundle(t)

	for header, want := range map[string]string{
		"":                           "en",
		"de":                         "de",
		"de-AT,de;q=0.9,en;q=0.8":    "de",
		"fr;q=0.9, de;q=0.8":         "de",
		"en-GB, de;q=0.5":            "en",
		"pt-BR":                      "pt-br",
		"pt":                         "en",
		"*":                          "en",
		"xx, yy;q=0.5":               "en",
		"de;q=0, en":                 "en",
		"de;q=abc":                   "en",
		"ja, de;q=0.1":               "de",
		"  DE-ch ; q=0.7 , en;q=0.2": "de",
	} {
		require.Equalf(t, want, b.Negotiate(header), "%q", header)
	}
}

func TestContext(t *testing.T) {
	require.Equal(t, "en", i18n.LanguageFrom(context.Background()))
	require.Equal(t, "de", i18n.LanguageFrom(i18n.WithLanguage(context.Background(), "de")))
}

func TestParseWriteRoundTrip(t *testing.T) {
	f, err := i18n.Parse([]byte(dePO))
	require.NoError(t, err)
	require.Equal(t, "de", f.Get("language"))
	require.Len(t, f.Entries, 8)
	require.True(t, f.Entries[3].Fuzzy)
	require.Equal(t, []string{"pkg/x.go:1"}, f.Entries[0].References)

	var out bytes.Buffer
	require.NoError(t, i18n.Write(&out, f))

	again, err := i18n.Parse(out.Bytes())
	require.NoError(t, err)
	require.Equal(t, f, again)
}

func TestParseErrors(t *testing.T) {
	for _, in := range []string{"msgid \"a\"\n", "msgstr \"a\"\n", "foo \"a\"\n", "msgid a\nmsgstr \"\"\n", "msgid \"a\\q\"\nmsgstr \"\"\n"} {
		_, err := i18n.Parse([]byte(in))
		require.Errorf(t, err, "%q", in)
	}
}

func TestDefaultBundleLoads(t *testing.T) {
	b, err := i18n.Default()
	require.NoError(t, err)
	require.True(t, b.Has("de"))
}

func TestKnownComesFromTheTemplate(t *testing.T) {
	bundle, err := i18n.Load(fstest.MapFS{
		"messages.pot": {Data: []byte("msgid \"\"\nmsgstr \"\"\n\nmsgctxt \"api\"\nmsgid \"Hello\"\nmsgstr \"\"\n")},
	}, ".")
	require.NoError(t, err)
	require.True(t, bundle.Known("api", "Hello"))
	require.False(t, bundle.Known("api", "Other"))
	require.False(t, (*i18n.Bundle)(nil).Known("api", "Hello"))
}
