package main

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/kleister/kleister-api/pkg/i18n"
)

// check verifies the template against the code and every catalog against the
// template. It prints all findings and fails if there is an error; fuzzy
// entries and untranslated entries of languages that are not required are
// reported as warnings.
func check(root string, required []string) error {
	var errs, warns []string

	entries, err := scan(root)

	if err != nil {
		return err
	}

	pot, err := readFile(potPath(root))

	if err != nil {
		return fmt.Errorf("%w (run task be:i18n:extract)", err)
	}

	inCode := map[string]*i18n.Entry{}

	for _, e := range entries {
		inCode[e.Key()] = e
	}

	inPOT := map[string]*i18n.Entry{}

	for _, e := range pot.Entries {
		if _, dup := inPOT[e.Key()]; dup {
			errs = append(errs, fmt.Sprintf("messages.pot: the message %q with context %q is listed twice", e.ID, e.Context))
		}

		inPOT[e.Key()] = e
	}

	for key, e := range inCode {
		if _, ok := inPOT[key]; !ok {
			errs = append(errs, fmt.Sprintf("%s: the msgid %q (context %q) is not in messages.pot", e.References[0], e.ID, e.Context))
		}
	}

	for key, e := range inPOT {
		if _, ok := inCode[key]; !ok {
			errs = append(errs, fmt.Sprintf("messages.pot: the msgid %q (context %q) is stale, nothing in the code uses it", e.ID, e.Context))
		}
	}

	if len(errs) == 0 {
		want, err := render(templateFile(entries))

		if err != nil {
			return err
		}

		have, err := os.ReadFile(potPath(root))

		if err != nil {
			return err
		}

		if string(want) != string(have) {
			errs = append(errs, "messages.pot differs from what the extractor writes (references, comments or flags changed)")
		}
	}

	files, err := poFiles(root)

	if err != nil {
		return err
	}

	for _, lang := range required {
		if _, ok := files[lang]; !ok {
			errs = append(errs, fmt.Sprintf("locales/%s.po is missing, the language is required", lang))
		}
	}

	langs := make([]string, 0, len(files))

	for l := range files {
		langs = append(langs, l)
	}

	sort.Strings(langs)

	for _, lang := range langs {
		e, w := checkCatalog(lang, files[lang], inPOT, slices.Contains(required, lang))
		errs = append(errs, e...)
		warns = append(warns, w...)
	}

	for _, w := range warns {
		fmt.Println("warning:", w)
	}

	if len(errs) > 0 {
		sort.Strings(errs)

		for _, e := range errs {
			fmt.Fprintln(os.Stderr, "error:", e)
		}

		fmt.Fprintln(os.Stderr, "\nRun `task be:i18n:extract` to update the template and the catalogs, then translate what is new.")

		return fmt.Errorf("i18n: %d problems", len(errs))
	}

	fmt.Printf("i18n: %d messages, %d languages ok\n", len(entries), len(langs))

	return nil
}

func nplurals(header string) int {
	for _, part := range strings.Split(header, ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "nplurals="); ok {
			n, _ := strconv.Atoi(v)

			return n
		}
	}

	return 0
}

func placeholders(texts ...string) map[string]bool {
	out := map[string]bool{}

	for _, t := range texts {
		for _, m := range bracePlaceholder.FindAllString(t, -1) {
			out[m] = true
		}

		for _, m := range printfVerb.FindAllString(strings.ReplaceAll(t, "%%", ""), -1) {
			out[m] = true
		}
	}

	return out
}

func checkCatalog(lang, path string, pot map[string]*i18n.Entry, required bool) (errs, warns []string) {
	name := "locales/" + lang + ".po"

	f, err := readFile(path)

	if err != nil {
		return []string{err.Error()}, nil
	}

	if got := f.Get("Language"); got != lang {
		errs = append(errs, fmt.Sprintf("%s: the header Language is %q, expected %q", name, got, lang))
	}

	plural := i18n.PluralOf(lang)

	if n := nplurals(f.Get("Plural-Forms")); n != plural.N {
		errs = append(errs, fmt.Sprintf("%s: the header Plural-Forms has %d forms, the rule of %s has %d (pkg/i18n/plural.go)", name, n, lang, plural.N))
	}

	seen := map[string]bool{}
	untranslated, fuzzy := 0, 0

	for _, e := range f.Entries {
		at := fmt.Sprintf("%s: %q (context %q)", name, e.ID, e.Context)

		if seen[e.Key()] {
			errs = append(errs, at+" is listed twice")

			continue
		}

		seen[e.Key()] = true

		src, ok := pot[e.Key()]

		if !ok {
			errs = append(errs, at+" is not in messages.pot (obsolete, remove it or run task be:i18n:extract)")

			continue
		}

		if src.Plural != e.Plural {
			errs = append(errs, fmt.Sprintf("%s: msgid_plural is %q, the template has %q", at, e.Plural, src.Plural))

			continue
		}

		want := 1

		if e.Plural != "" {
			want = plural.N
		}

		if len(e.Str) != want {
			errs = append(errs, fmt.Sprintf("%s: has %d plural forms, %s needs %d", at, len(e.Str), lang, want))

			continue
		}

		if e.Fuzzy {
			fuzzy++

			continue
		}

		empty := 0

		for _, s := range e.Str {
			if s == "" {
				empty++
			}
		}

		if empty == len(e.Str) {
			untranslated++

			continue
		}

		if empty > 0 {
			errs = append(errs, at+": some plural forms are empty")

			continue
		}

		allowed := placeholders(src.ID, src.Plural)

		for i, s := range e.Str {
			got := placeholders(s)

			if e.Plural == "" {
				if !sameSet(got, allowed) {
					errs = append(errs, fmt.Sprintf("%s: the placeholders %v of the translation differ from %v of the source", at, keys(got), keys(allowed)))
				}

				continue
			}

			for p := range got {
				if !allowed[p] {
					errs = append(errs, fmt.Sprintf("%s: form %d uses the placeholder %s that the source does not have", at, i, p))
				}
			}
		}
	}

	for key, src := range pot {
		if !seen[key] {
			errs = append(errs, fmt.Sprintf("%s: %q (context %q) is missing (run task be:i18n:extract)", name, src.ID, src.Context))
		}
	}

	if untranslated > 0 {
		msg := fmt.Sprintf("%s: %d messages are not translated (translate them or mark them fuzzy)", name, untranslated)

		if required {
			errs = append(errs, msg)
		} else {
			warns = append(warns, msg)
		}
	}

	if fuzzy > 0 {
		warns = append(warns, fmt.Sprintf("%s: %d fuzzy messages wait for review and show the English text until then", name, fuzzy))
	}

	return errs, warns
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}

	for k := range a {
		if !b[k] {
			return false
		}
	}

	return true
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))

	for k := range m {
		out = append(out, k)
	}

	sort.Strings(out)

	return out
}
