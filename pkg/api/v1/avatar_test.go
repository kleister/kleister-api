package v1

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"testing"

	"github.com/stretchr/testify/require"
)

type memoryFile struct {
	*bytes.Reader
}

func (memoryFile) Close() error { return nil }

var _ multipart.File = memoryFile{}

func source(t *testing.T, encode func(*bytes.Buffer, image.Image) error) memoryFile {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, 200, 100))

	for x := 0; x < 200; x++ {
		for y := 0; y < 100; y++ {
			img.Set(x, y, color.RGBA{R: 200, G: 30, B: 30, A: 255})
		}
	}

	buf := &bytes.Buffer{}
	require.NoError(t, encode(buf, img))

	return memoryFile{bytes.NewReader(buf.Bytes())}
}

func TestResizeAvatar(t *testing.T) {
	api := &API{}

	tests := []struct {
		name    string
		mime    string
		encode  func(*bytes.Buffer, image.Image) error
		wantErr error
	}{
		{"png", "image/png", func(b *bytes.Buffer, i image.Image) error { return png.Encode(b, i) }, nil},
		{"jpeg", "image/jpeg", func(b *bytes.Buffer, i image.Image) error { return jpeg.Encode(b, i, nil) }, nil},
		{"unsupported", "image/gif", func(b *bytes.Buffer, i image.Image) error { return png.Encode(b, i) }, ErrUnsupportedImageFormat},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := &multipart.FileHeader{Header: map[string][]string{"Content-Type": {tt.mime}}}
			buf, err := api.resizeAvatar(source(t, tt.encode), meta)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)

			out, err := png.Decode(buf)
			require.NoError(t, err)
			require.Equal(t, image.Rect(0, 0, 64, 64), out.Bounds())

			r, g, _, _ := out.At(32, 32).RGBA()
			require.InDelta(t, 200, r>>8, 12)
			require.InDelta(t, 30, g>>8, 12)
		})
	}
}

func TestTransformAvatarRejectsGarbage(t *testing.T) {
	api := &API{}

	_, err := api.transformAvatar(memoryFile{bytes.NewReader([]byte("not an image"))})
	require.ErrorContains(t, err, "invalid file format")
}
