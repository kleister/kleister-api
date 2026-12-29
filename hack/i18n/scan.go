package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kleister/kleister-api/pkg/i18n"
)

const i18nImport = "github.com/kleister/kleister-api/pkg/i18n"

// Weblate flags for the checks of the placeholders and the length limits.
var (
	bracePlaceholder = regexp.MustCompile(`\{[A-Za-z_][A-Za-z0-9_]*\}`)
	printfVerb       = regexp.MustCompile(`%[#0\- +]*[0-9]*(?:\.[0-9]+)?[vdsfqxXtgeGEbcoUTp]`)
)

func flagsOf(text string) []string {
	var flags []string

	if bracePlaceholder.MatchString(text) {
		flags = append(flags, "python-brace-format")
	}

	if printfVerb.MatchString(strings.ReplaceAll(text, "%%", "")) {
		flags = append(flags, "c-format")
	}

	return flags
}

type collector struct {
	entries map[string]*i18n.Entry
	errs    []string
}

func (c *collector) add(ctx, id, plural, ref string, comments []string, flags []string) {
	key := ctx + "\x04" + id
	e, ok := c.entries[key]

	if !ok {
		e = &i18n.Entry{Context: ctx, ID: id, Plural: plural, Str: []string{""}}

		if plural != "" {
			e.Str = []string{"", ""}
		}

		c.entries[key] = e
	}

	if e.Plural != plural {
		c.errs = append(c.errs, fmt.Sprintf("%s: the message %q (context %q) is used with different plural texts (%q and %q)", ref, id, ctx, e.Plural, plural))
	}

	e.References = appendUnique(e.References, ref)

	for _, cm := range comments {
		e.Comments = appendUnique(e.Comments, cm)
	}

	for _, f := range flags {
		e.Flags = appendUnique(e.Flags, f)
	}
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}

	return append(list, v)
}

// scan collects every message of the code.
func scan(root string) ([]*i18n.Entry, error) {
	c := &collector{entries: map[string]*i18n.Entry{}}

	for _, dir := range []string{"cmd", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}

			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}

			return c.goFile(root, path)
		})

		if err != nil {
			return nil, err
		}
	}

	if err := c.templates(root); err != nil {
		return nil, err
	}

	if len(c.errs) > 0 {
		sort.Strings(c.errs)

		return nil, fmt.Errorf("i18n: %s", strings.Join(c.errs, "\ni18n: "))
	}

	out := make([]*i18n.Entry, 0, len(c.entries))

	for _, e := range c.entries {
		sort.Strings(e.References)
		sort.Strings(e.Comments)
		sort.Strings(e.Flags)

		out = append(out, e)
	}

	sortEntries(out)

	return out, nil
}

func rel(root, path string) string {
	r, err := filepath.Rel(root, path)

	if err != nil {
		r = path
	}

	return filepath.ToSlash(r)
}

// literal evaluates a string literal or a concatenation of them.
func literal(e ast.Expr) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind != token.STRING {
			return "", false
		}

		s, err := strconv.Unquote(v.Value)

		return s, err == nil
	case *ast.BinaryExpr:
		if v.Op != token.ADD {
			return "", false
		}

		l, ok := literal(v.X)

		if !ok {
			return "", false
		}

		r, ok := literal(v.Y)

		return l + r, ok
	case *ast.ParenExpr:
		return literal(v.X)
	}

	return "", false
}

// callShape is how many leading string arguments each method takes: the
// message context and text(s) that the extractor reads.
var callShape = map[string]struct {
	strs   int  // leading literal arguments
	ctx    bool // the first is the msgctxt
	plural bool // the last literal is the plural text
}{
	"T":  {1, false, false},
	"TC": {2, true, false},
	"N":  {2, false, true},
	"NC": {3, true, true},
}

func (c *collector) goFile(root, path string) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)

	if err != nil {
		return err
	}

	uses := false

	for _, imp := range file.Imports {
		if p, _ := strconv.Unquote(imp.Path.Value); p == i18nImport {
			uses = true
		}
	}

	if inAPI(root, path) {
		c.apiMessages(root, path, file)
	}

	if !uses {
		return nil
	}

	notes := map[int][]string{} // line -> "i18n:" comments

	for _, group := range file.Comments {
		for _, cm := range group.List {
			text := strings.TrimSpace(strings.TrimPrefix(cm.Text, "//"))

			if note, ok := strings.CutPrefix(text, "i18n:"); ok {
				notes[fset.Position(cm.Pos()).Line] = append(notes[fset.Position(cm.Pos()).Line], strings.TrimSpace(note))
			}
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)

		if !ok {
			return true
		}

		sel, ok := call.Fun.(*ast.SelectorExpr)

		if !ok {
			return true
		}

		shape, ok := callShape[sel.Sel.Name]

		if !ok || len(call.Args) < shape.strs {
			return true
		}

		pos := fset.Position(call.Pos())
		// Files only: line numbers change with every edit and would make the
		// check fail until the template is extracted again.
		ref := rel(root, path)

		strs := make([]string, shape.strs)

		for i := range strs {
			s, ok := literal(call.Args[i])

			if !ok {
				if i == 0 && !shape.ctx && !shape.plural {
					// A T(...) of something else that is not a translator
					// (a type with a method T) is not our business unless it
					// has a literal text.
					return true
				}

				c.errs = append(c.errs, ref+": the arguments of "+sel.Sel.Name+" naming the message have to be string literals")

				return true
			}

			strs[i] = s
		}

		var ctx, id, plural string

		switch {
		case shape.ctx && shape.plural:
			ctx, id, plural = strs[0], strs[1], strs[2]
		case shape.ctx:
			ctx, id = strs[0], strs[1]
		case shape.plural:
			id, plural = strs[0], strs[1]
		default:
			id = strs[0]
		}

		var comments []string

		for _, l := range []int{pos.Line - 1, pos.Line} {
			comments = append(comments, notes[l]...)
		}

		flags := flagsOf(id + plural)

		c.add(ctx, id, plural, ref, comments, flags)

		return true
	})

	return nil
}

// inAPI tells whether the file belongs to the handlers of the API.
func inAPI(root, path string) bool {
	return strings.HasPrefix(rel(root, path), "pkg/api/v1/")
}

// apiMessages collects the literal texts of the answers of the handlers: the
// `Message: ToPtr("...")` of a Notification and the `notify(status, "...")`
// helper the handlers define for it. Texts built at run time are not found and
// stay English.
func (c *collector) apiMessages(root, path string, file *ast.File) {
	ref := rel(root, path)

	add := func(e ast.Expr) {
		if s, ok := literal(e); ok && s != "" {
			c.add(i18n.APIContext, s, "", ref, nil, flagsOf(s))
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.CompositeLit:
			if name, ok := v.Type.(*ast.Ident); !ok || name.Name != "Notification" {
				return true
			}

			for _, el := range v.Elts {
				kv, ok := el.(*ast.KeyValueExpr)

				if !ok {
					continue
				}

				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Message" {
					if call, ok := kv.Value.(*ast.CallExpr); ok && len(call.Args) == 1 {
						if fn, ok := call.Fun.(*ast.Ident); ok && fn.Name == "ToPtr" {
							add(call.Args[0])
						}
					}
				}
			}
		case *ast.CallExpr:
			if fn, ok := v.Fun.(*ast.Ident); ok && fn.Name == "notify" && len(v.Args) == 2 {
				add(v.Args[1])
			}
		}

		return true
	})
}

// templateCall finds the calls of the template functions T and TV of the mail
// templates: the context and the text are two quoted literals.
var templateCall = regexp.MustCompile(`\{\{-?\s*TV?\s+("(?:[^"\\]|\\.)*")\s+("(?:[^"\\]|\\.)*")`)

// templates adds the fixed texts of the mail templates.
func (c *collector) templates(root string) error {
	files, err := filepath.Glob(filepath.Join(root, "pkg", "templates", "files", "mail", "*.tmpl"))

	if err != nil {
		return err
	}

	for _, path := range files {
		raw, err := os.ReadFile(path)

		if err != nil {
			return err
		}

		for _, m := range templateCall.FindAllStringSubmatch(string(raw), -1) {
			ctx, err1 := strconv.Unquote(m[1])
			id, err2 := strconv.Unquote(m[2])

			if err1 != nil || err2 != nil {
				c.errs = append(c.errs, rel(root, path)+": a message of a template is not a valid string literal")

				continue
			}

			c.add(ctx, id, "", rel(root, path), nil, flagsOf(id))
		}
	}

	return nil
}
