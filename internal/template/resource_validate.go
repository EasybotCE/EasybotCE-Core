package template

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path"
	"regexp"
	"strings"
)

const (
	// MaxFontBytes bounds a single embedded font. Templates may ship a few fonts,
	// but the archive-wide limits still apply.
	MaxFontBytes int64 = 8 << 20
	// MaxImageBytes bounds a single embedded image.
	MaxImageBytes int64 = 8 << 20
	// MaxImageDimension bounds decoded image width and height, matching the
	// renderer's viewport ceiling.
	MaxImageDimension = 8192
)

// unsupportedMediaExt lists media formats a template must not ship. Browser
// rendering cannot display them consistently, and silently accepting them would
// produce a template that looks fine on disk but renders broken.
var unsupportedMediaExt = map[string]bool{
	".bmp": true, ".tif": true, ".tiff": true, ".ico": true,
	".mp4": true, ".webm": true, ".mp3": true, ".wav": true, ".ogg": true,
	".psd": true, ".ai": true, ".eps": true,
}

// svgScriptPattern catches active content inside an SVG. Templates may embed SVG
// images, but an SVG must stay inert.
var svgScriptPattern = regexp.MustCompile(`(?is)<(script|foreignObject|iframe|object|embed)\b|javascript:|on[a-z]+\s*=`)

// validateResources checks embedded fonts, images and SVGs against the
// documented limits. Unknown extensions are left alone because templates also
// contain HTML, CSS, JS and JSON, which the renderer consumes directly.
func validateResources(files map[string][]byte) error {
	for name, data := range files {
		ext := strings.ToLower(path.Ext(name))
		if unsupportedMediaExt[ext] {
			return fmt.Errorf("unsupported media format %q in %q", ext, name)
		}
		switch ext {
		case ".ttf", ".otf", ".woff", ".woff2":
			if int64(len(data)) > MaxFontBytes {
				return fmt.Errorf("font %q exceeds the size limit", name)
			}
			if !validFontMagic(ext, data) {
				return fmt.Errorf("font %q does not match its %s extension", name, ext)
			}
		case ".png", ".jpg", ".jpeg", ".gif":
			if int64(len(data)) > MaxImageBytes {
				return fmt.Errorf("image %q exceeds the size limit", name)
			}
			config, format, err := image.DecodeConfig(bytes.NewReader(data))
			if err != nil {
				return fmt.Errorf("image %q is not decodable: %w", name, err)
			}
			if !imageFormatMatches(ext, format) {
				return fmt.Errorf("image %q content does not match its %s extension", name, ext)
			}
			if config.Width <= 0 || config.Height <= 0 || config.Width > MaxImageDimension || config.Height > MaxImageDimension {
				return fmt.Errorf("image %q dimensions %dx%d are outside the allowed range", name, config.Width, config.Height)
			}
		case ".webp":
			if int64(len(data)) > MaxImageBytes {
				return fmt.Errorf("image %q exceeds the size limit", name)
			}
			width, height, ok := webpDimensions(data)
			if !ok || width <= 0 || height <= 0 || width > MaxImageDimension || height > MaxImageDimension {
				return fmt.Errorf("image %q is not a valid WebP file", name)
			}
		case ".svg":
			if int64(len(data)) > MaxImageBytes {
				return fmt.Errorf("image %q exceeds the size limit", name)
			}
			if svgScriptPattern.Match(data) {
				return fmt.Errorf("SVG %q contains active content", name)
			}
		}
	}
	return nil
}

func webpDimensions(data []byte) (int, int, bool) {
	if len(data) < 30 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return 0, 0, false
	}
	switch string(data[12:16]) {
	case "VP8X":
		if len(data) < 30 {
			return 0, 0, false
		}
		width := 1 + (int(data[24]) | int(data[25])<<8 | int(data[26])<<16)
		height := 1 + (int(data[27]) | int(data[28])<<8 | int(data[29])<<16)
		return width, height, true
	case "VP8 ":
		if len(data) < 30 || data[23] != 0x9d || data[24] != 0x01 || data[25] != 0x2a {
			return 0, 0, false
		}
		return int(data[26]) | int(data[27])<<8, int(data[28]) | int(data[29])<<8, true
	case "VP8L":
		if len(data) < 25 || data[20] != 0x2f {
			return 0, 0, false
		}
		bits := uint32(data[21]) | uint32(data[22])<<8 | uint32(data[23])<<16 | uint32(data[24])<<24
		return int(bits&0x3fff) + 1, int((bits>>14)&0x3fff) + 1, true
	default:
		return 0, 0, false
	}
}

func validFontMagic(ext string, data []byte) bool {
	switch ext {
	case ".ttf":
		return len(data) >= 4 && (string(data[0:4]) == "\x00\x01\x00\x00" || string(data[0:4]) == "true")
	case ".otf":
		return len(data) >= 4 && string(data[0:4]) == "OTTO"
	case ".woff":
		return len(data) >= 4 && string(data[0:4]) == "wOFF"
	case ".woff2":
		return len(data) >= 4 && string(data[0:4]) == "wOF2"
	}
	return false
}

func imageFormatMatches(ext, format string) bool {
	switch ext {
	case ".png":
		return format == "png"
	case ".jpg", ".jpeg":
		return format == "jpeg"
	case ".gif":
		return format == "gif"
	}
	return false
}
