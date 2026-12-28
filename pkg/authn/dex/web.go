package dex

import (
	"embed"
	"fmt"
	"io/fs"
	"testing/fstest"

	dexweb "github.com/dexidp/dex/web"
)

// Name is the product name the login pages show. The look of the embedded
// Dex is fixed by the project and has no settings.
const Name = "Kleister"

// theme is the name of the theme directory that webFS adds to Dex's assets.
const theme = "kleister"

// brand holds the mark of the project, rendered from the icon of the web
// interface (frontend/public/favicon.ico), as logo and favicon.
//
//go:embed brand/logo.png brand/favicon.png
var brand embed.FS

// webFS is the web assets of Dex with a theme of the project: the light theme
// of Dex with the logo and favicon of the project, served from the Dex mount
// at theme/logo.png and theme/favicon.png.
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

	for _, name := range []string{"logo.png", "favicon.png"} {
		data, err := brand.ReadFile("brand/" + name)

		if err != nil {
			return nil, fmt.Errorf("failed to read the brand asset %s: %w", name, err)
		}

		files["themes/"+theme+"/"+name] = &fstest.MapFile{Data: data}
	}

	return files, nil
}
