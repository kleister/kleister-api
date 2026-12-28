package dex

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
	"testing/fstest"

	dexweb "github.com/dexidp/dex/web"
)

// Name is the product name the login pages show. The look of the embedded
// Dex is fixed by the project and has no settings.
const Name = "Kleister"

// theme is the name of the theme directory that webFS adds to Dex's assets.
const theme = "kleister"

//go:embed brand/logo.svg brand/favicon.svg
var brand embed.FS

// webFS is the web assets of Dex with a theme of the project: the light theme
// of Dex with the logo and favicon of the project, served from the Dex mount
// at theme/logo.svg and theme/favicon.svg.
func webFS() (fs.FS, error) {
	files := fstest.MapFS{}
	base := dexweb.FS()

	err := fs.WalkDir(base, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}

		data, err := fs.ReadFile(base, path)

		if err != nil {
			return err
		}

		files[path] = &fstest.MapFile{Data: data}

		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed to read the assets of Dex: %w", err)
	}

	styles, ok := files["themes/light/styles.css"]

	if !ok {
		return nil, fmt.Errorf("the light theme of Dex has no styles")
	}

	files["themes/"+theme+"/styles.css"] = styles

	for _, name := range []string{"logo.svg", "favicon.svg"} {
		data, err := brand.ReadFile("brand/" + name)

		if err != nil {
			return nil, fmt.Errorf("failed to read the brand asset %s: %w", name, err)
		}

		files["themes/"+theme+"/"+name] = &fstest.MapFile{Data: data}
	}

	// The header of Dex links a PNG favicon, the project ships an SVG one.
	header, ok := files["templates/header.html"]

	if !ok || !strings.Contains(string(header.Data), "theme/favicon.png") {
		return nil, fmt.Errorf("the header template of Dex changed, adapt the favicon of the theme")
	}

	files["templates/header.html"] = &fstest.MapFile{
		Data: []byte(strings.Replace(string(header.Data), `"theme/favicon.png"`, `"theme/favicon.svg"`, 1)),
	}

	return files, nil
}
