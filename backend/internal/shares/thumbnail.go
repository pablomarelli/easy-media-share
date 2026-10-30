package shares

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"time"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Bound both encoded input and decoded pixels before allocating image buffers.
// Thumbnails are re-encoded, never an active or full-resolution uploaded file.
func imageThumbnail(stored *os.File) ([]byte, error) {
	const maxBytes = 64 << 20
	const maxPixels = 24_000_000
	const maxSide = 192
	config, _, err := image.DecodeConfig(io.LimitReader(stored, maxBytes))
	if err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 || int64(config.Width) > maxPixels/int64(config.Height) {
		return nil, errors.New("image exceeds thumbnail pixel limit")
	}
	if _, err := stored.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	source, _, err := image.Decode(io.LimitReader(stored, maxBytes))
	if err != nil {
		return nil, err
	}
	width, height := config.Width, config.Height
	if width > maxSide || height > maxSide {
		if width >= height {
			height = max(1, height*maxSide/width)
			width = maxSide
		} else {
			width = max(1, width*maxSide/height)
			height = maxSide
		}
	}
	thumbnail := image.NewNRGBA(image.Rect(0, 0, width, height))
	draw.ApproxBiLinear.Scale(thumbnail, thumbnail.Bounds(), source, source.Bounds(), draw.Src, nil)
	var output bytes.Buffer
	if err := png.Encode(&output, thumbnail); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func (handler *Handler) thumbnail(response http.ResponseWriter, request *http.Request, stored *os.File) {
	// Per-client download limits also apply, but decoded images need a global
	// memory bound even when many different clients request thumbnails.
	select {
	case handler.thumbnailSlots <- struct{}{}:
		defer func() { <-handler.thumbnailSlots }()
	case <-request.Context().Done():
		return
	}
	content, err := imageThumbnail(stored)
	if err != nil {
		writeError(response, http.StatusUnsupportedMediaType, "thumbnail unavailable")
		return
	}
	response.Header().Set("Content-Type", "image/png")
	response.Header().Set("Content-Disposition", "inline; filename=thumbnail.png")
	response.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	http.ServeContent(publicResponseWriter{ResponseWriter: response}, request, "thumbnail.png", time.Time{}, bytes.NewReader(content))
}
