// Command i18n maintains the translation catalogs of the server.
//
//	i18n extract   scan the code, write locales/messages.pot
//	i18n merge     bring every locales/<lang>.po in line with the template
//	i18n check     verify the template and the catalogs (task be:i18n:check)
//
// The template is deterministic: entries sorted by msgctxt and msgid, source
// references sorted, no timestamps, so a stale file shows up as a diff.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kleister/kleister-api/pkg/i18n"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: i18n extract|merge|check [-root dir] [-require de,...]")
		os.Exit(2)
	}

	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	root := fs.String("root", ".", "repository root")
	require := fs.String("require", "", "languages that have to be fully translated (comma separated)")

	if err := fs.Parse(os.Args[2:]); err != nil {
		os.Exit(2)
	}

	var err error

	switch cmd {
	case "extract":
		err = extract(*root)
	case "merge":
		err = merge(*root)
	case "check":
		err = check(*root, splitList(*require))
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func splitList(s string) []string {
	var out []string

	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}

	return out
}

func potPath(root string) string { return filepath.Join(root, "locales", "messages.pot") }

func extract(root string) error {
	entries, err := scan(root)

	if err != nil {
		return err
	}

	raw, err := render(templateFile(entries))

	if err != nil {
		return err
	}

	return writeIfChanged(potPath(root), raw)
}

func writeIfChanged(path string, raw []byte) error {
	if old, err := os.ReadFile(path); err == nil && string(old) == string(raw) {
		return nil
	}

	return os.WriteFile(path, raw, 0o644)
}

func templateFile(entries []*i18n.Entry) *i18n.File {
	return &i18n.File{
		Header: []i18n.HeaderField{
			{Name: "Project-Id-Version", Value: "kleister-api"},
			{Name: "MIME-Version", Value: "1.0"},
			{Name: "Content-Type", Value: "text/plain; charset=UTF-8"},
			{Name: "Content-Transfer-Encoding", Value: "8bit"},
			{Name: "Language", Value: ""},
			{Name: "Plural-Forms", Value: i18n.PluralOf(i18n.Source).Header},
			{Name: "X-Source-Language", Value: i18n.Source},
		},
		Entries: entries,
	}
}

func render(f *i18n.File) ([]byte, error) {
	var b strings.Builder

	if err := i18n.Write(&b, f); err != nil {
		return nil, err
	}

	return []byte(b.String()), nil
}

func sortEntries(entries []*i18n.Entry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Context != entries[j].Context {
			return entries[i].Context < entries[j].Context
		}

		return entries[i].ID < entries[j].ID
	})
}

// poFiles lists the catalogs of the repository, language to path.
func poFiles(root string) (map[string]string, error) {
	paths, err := filepath.Glob(filepath.Join(root, "locales", "*.po"))

	if err != nil {
		return nil, err
	}

	out := map[string]string{}

	for _, p := range paths {
		out[strings.TrimSuffix(filepath.Base(p), ".po")] = p
	}

	return out, nil
}

func readFile(path string) (*i18n.File, error) {
	raw, err := os.ReadFile(path)

	if err != nil {
		return nil, err
	}

	f, err := i18n.Parse(raw)

	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	return f, nil
}

// merge writes every catalog again: entries in the order of the template, with
// the translations of the old file. A message that is new has an empty msgstr,
// one whose English text changed under the same msgctxt keeps the old
// translation marked fuzzy, one that is gone is dropped.
func merge(root string) error {
	pot, err := readFile(potPath(root))

	if err != nil {
		return err
	}

	files, err := poFiles(root)

	if err != nil {
		return err
	}

	for lang, path := range files {
		old, err := readFile(path)

		if err != nil {
			return err
		}

		out, err := mergeFile(pot, old, lang)

		if err != nil {
			return err
		}

		if err := writeIfChanged(path, out); err != nil {
			return err
		}
	}

	return nil
}

func mergeFile(pot, old *i18n.File, lang string) ([]byte, error) {
	plural := i18n.PluralOf(lang)
	exact := map[string]*i18n.Entry{}
	byContext := map[string]*i18n.Entry{}

	for _, e := range old.Entries {
		exact[e.Key()] = e

		if e.Context != "" {
			byContext[e.Context] = e
		}
	}

	f := &i18n.File{Header: []i18n.HeaderField{
		{Name: "Project-Id-Version", Value: "kleister-api"},
		{Name: "MIME-Version", Value: "1.0"},
		{Name: "Content-Type", Value: "text/plain; charset=UTF-8"},
		{Name: "Content-Transfer-Encoding", Value: "8bit"},
		{Name: "Language", Value: lang},
		{Name: "Plural-Forms", Value: plural.Header},
	}}

	for _, e := range pot.Entries {
		n := &i18n.Entry{Context: e.Context, ID: e.ID, Plural: e.Plural, Comments: e.Comments, References: e.References, Flags: e.Flags}
		forms := 1

		if e.Plural != "" {
			forms = plural.N
		}

		n.Str = make([]string, forms)

		if prev, ok := exact[e.Key()]; ok {
			copy(n.Str, prev.Str)

			n.Fuzzy = prev.Fuzzy
		} else if prev, ok := byContext[e.Context]; ok && e.Context != "" && prev.Translated() {
			copy(n.Str, prev.Str)

			n.Fuzzy = true // the English text changed, a human has to look again
		}

		f.Entries = append(f.Entries, n)
	}

	return render(f)
}
