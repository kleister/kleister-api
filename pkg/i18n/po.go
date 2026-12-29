package i18n

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// Entry is one message of a PO or POT file. A message is identified by its
// Context (msgctxt, may be empty) and its ID (msgid, the English source text).
type Entry struct {
	// Context is the msgctxt: a stable key like theme.cyberpunk.districts.harbor.name.
	Context string
	// ID is the msgid, the English source text.
	ID string
	// Plural is the msgid_plural, empty for a message without plural forms.
	Plural string
	// Str is msgstr (one element) or msgstr[0..n-1]. Empty strings mean
	// untranslated.
	Str []string
	// Comments are the translator comments (#.) the extractor writes.
	Comments []string
	// References are the source references (#:), "file:line".
	References []string
	// Flags are the flags (#,) except fuzzy, like python-brace-format.
	Flags []string
	// Fuzzy marks a translation a human has to review, it is not used at runtime.
	Fuzzy bool
}

// Key returns the identity of the entry.
func (e *Entry) Key() string { return e.Context + "\x04" + e.ID }

// Translated tells whether every form has a text and the entry is not fuzzy.
func (e *Entry) Translated() bool {
	if e.Fuzzy || len(e.Str) == 0 {
		return false
	}

	for _, s := range e.Str {
		if s == "" {
			return false
		}
	}

	return true
}

// File is a parsed PO or POT file.
type File struct {
	// Header holds the entries of the header (msgid ""), like Language and
	// Plural-Forms, in file order.
	Header  []HeaderField
	Entries []*Entry
}

// HeaderField is one "Name: value" line of the header.
type HeaderField struct{ Name, Value string }

// Get returns a header value, empty if absent.
func (f *File) Get(name string) string {
	for _, h := range f.Header {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}

	return ""
}

// Parse reads a PO or POT file. Obsolete entries (#~) are skipped.
func Parse(raw []byte) (*File, error) {
	p := &parser{file: &File{}}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	line := 0

	for sc.Scan() {
		line++

		if err := p.line(strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\xef\xbb\xbf"))); err != nil {
			return nil, fmt.Errorf("i18n: line %d: %w", line, err)
		}
	}

	if err := sc.Err(); err != nil {
		return nil, err
	}

	if err := p.flush(); err != nil {
		return nil, fmt.Errorf("i18n: end of file: %w", err)
	}

	return p.file, nil
}

type parser struct {
	file *File

	cur    *Entry
	field  *string // the string the continuation lines append to
	hasCtx bool
	hasID  bool
	str    map[int]*string
	fuzzy  bool
}

func (p *parser) reset() {
	p.cur = &Entry{}
	p.field = nil
	p.hasCtx, p.hasID = false, false
	p.str = map[int]*string{}
	p.fuzzy = false
}

func (p *parser) started() bool { return p.cur != nil }

func (p *parser) flush() error {
	if !p.started() {
		return nil
	}

	e := p.cur
	e.Fuzzy = p.fuzzy

	if !p.hasID {
		if len(p.str) == 0 && e.Context == "" && len(e.Comments)+len(e.References)+len(e.Flags) > 0 {
			p.cur = nil // only comments, nothing to keep

			return nil
		}

		return errors.New("an entry without msgid")
	}

	idx := make([]int, 0, len(p.str))

	for i := range p.str {
		idx = append(idx, i)
	}

	sort.Ints(idx)

	for n, i := range idx {
		if i != n {
			return fmt.Errorf("msgstr[%d] is missing in %q", n, e.ID)
		}

		e.Str = append(e.Str, *p.str[i])
	}

	if len(e.Str) == 0 {
		return fmt.Errorf("%q has no msgstr", e.ID)
	}

	p.cur = nil

	if e.ID == "" && !p.hasCtx {
		for _, l := range strings.Split(e.Str[0], "\n") {
			name, value, ok := strings.Cut(l, ":")

			if ok {
				p.file.Header = append(p.file.Header, HeaderField{Name: strings.TrimSpace(name), Value: strings.TrimSpace(value)})
			}
		}

		return nil
	}

	p.file.Entries = append(p.file.Entries, e)

	return nil
}

func (p *parser) line(l string) error {
	switch {
	case l == "":
		return p.flush()
	case strings.HasPrefix(l, "#~"):
		return nil // obsolete
	case strings.HasPrefix(l, "#"):
		if p.started() && p.hasID && len(p.str) > 0 {
			if err := p.flush(); err != nil {
				return err
			}
		}

		if !p.started() {
			p.reset()
		}

		p.comment(l)

		return nil
	case strings.HasPrefix(l, "\""):
		if p.field == nil {
			return errors.New("a string without a keyword")
		}

		s, err := unquote(l)

		if err != nil {
			return err
		}

		*p.field += s

		return nil
	}

	keyword, rest, _ := strings.Cut(l, " ")
	rest = strings.TrimSpace(rest)

	if (keyword == "msgctxt" || keyword == "msgid") && p.started() && p.hasID && len(p.str) > 0 {
		if err := p.flush(); err != nil {
			return err
		}
	}

	if !p.started() {
		p.reset()
	}

	s, err := unquote(rest)

	if err != nil {
		return err
	}

	switch {
	case keyword == "msgctxt":
		p.cur.Context, p.field, p.hasCtx = s, &p.cur.Context, true
	case keyword == "msgid":
		p.cur.ID, p.field, p.hasID = s, &p.cur.ID, true
	case keyword == "msgid_plural":
		p.cur.Plural, p.field = s, &p.cur.Plural
	case keyword == "msgstr":
		v := s
		p.str[0], p.field = &v, &v
	case strings.HasPrefix(keyword, "msgstr["):
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(keyword, "msgstr["), "]"))

		if err != nil {
			return fmt.Errorf("bad keyword %q", keyword)
		}

		v := s
		p.str[n], p.field = &v, &v
	default:
		return fmt.Errorf("unknown keyword %q", keyword)
	}

	return nil
}

func (p *parser) comment(l string) {
	switch {
	case strings.HasPrefix(l, "#."):
		p.cur.Comments = append(p.cur.Comments, strings.TrimSpace(l[2:]))
	case strings.HasPrefix(l, "#:"):
		p.cur.References = append(p.cur.References, strings.Fields(l[2:])...)
	case strings.HasPrefix(l, "#,"):
		for _, f := range strings.Split(l[2:], ",") {
			f = strings.TrimSpace(f)

			switch f {
			case "":
			case "fuzzy":
				p.fuzzy = true
			default:
				p.cur.Flags = append(p.cur.Flags, f)
			}
		}
	}
}

func unquote(s string) (string, error) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", fmt.Errorf("%q is not a quoted string", s)
	}

	s = s[1 : len(s)-1]

	if !strings.Contains(s, "\\") {
		return s, nil
	}

	var b strings.Builder

	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])

			continue
		}

		i++

		if i >= len(s) {
			return "", errors.New("a dangling backslash")
		}

		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '"':
			b.WriteByte('"')
		case '\\':
			b.WriteByte('\\')
		default:
			return "", fmt.Errorf("unknown escape \\%c", s[i])
		}
	}

	return b.String(), nil
}

func quote(s string) string {
	var b strings.Builder

	b.WriteByte('"')

	for _, r := range s {
		switch r {
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		default:
			b.WriteRune(r)
		}
	}

	b.WriteByte('"')

	return b.String()
}

// Write writes the file in the canonical layout: the header first, then the
// entries in the order given. The output is deterministic.
func Write(w io.Writer, f *File) error {
	var b strings.Builder

	b.WriteString("msgid \"\"\nmsgstr \"\"\n")

	for _, h := range f.Header {
		b.WriteString(quote(h.Name+": "+h.Value+"\n") + "\n")
	}

	for _, e := range f.Entries {
		b.WriteByte('\n')

		for _, c := range e.Comments {
			b.WriteString("#. " + c + "\n")
		}

		for _, r := range e.References {
			b.WriteString("#: " + r + "\n")
		}

		flags := append([]string(nil), e.Flags...)

		if e.Fuzzy {
			flags = append([]string{"fuzzy"}, flags...)
		}

		if len(flags) > 0 {
			b.WriteString("#, " + strings.Join(flags, ", ") + "\n")
		}

		if e.Context != "" {
			b.WriteString("msgctxt " + quote(e.Context) + "\n")
		}

		b.WriteString("msgid " + quote(e.ID) + "\n")

		if e.Plural != "" {
			b.WriteString("msgid_plural " + quote(e.Plural) + "\n")

			for i, s := range e.Str {
				fmt.Fprintf(&b, "msgstr[%d] %s\n", i, quote(s))
			}

			continue
		}

		s := ""

		if len(e.Str) > 0 {
			s = e.Str[0]
		}

		b.WriteString("msgstr " + quote(s) + "\n")
	}

	_, err := io.WriteString(w, b.String())

	return err
}
