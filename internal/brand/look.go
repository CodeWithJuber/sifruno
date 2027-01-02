package brand

import (
	"bytes"
	"fmt"
	"image/png"
	"math"
	"regexp"
	"strconv"
)

// The largest logo, in bytes and in pixels on a side, and the smallest side.
// The panel draws it at most 40 pixels high. maxKept is the largest once the
// panel has written the picture anew: that can take more bytes than the file
// had, which another program packed in its own way.
const (
	MaxLogo     = 128 << 10
	maxKept     = 2 * MaxLogo
	MaxLogoSide = 1024
	minLogoSide = 16
)

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// checkLogo reads a PNG's header only: that it is one, and its size.
func checkLogo(raw []byte) error {
	no := func(why string) error { return &FieldError{"logo", why} }
	if !bytes.HasPrefix(raw, pngSignature) {
		return no("The logo is not a PNG picture. Choose a PNG or WebP file in the panel, which sends it as PNG.")
	}
	config, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return no("The logo's file is damaged, so it could not be read. Save the picture again, then choose it again.")
	}
	if config.Width > MaxLogoSide || config.Height > MaxLogoSide {
		return no(fmt.Sprintf("The logo is %d by %d pixels; each side can be at most %d. Save a smaller one.", config.Width, config.Height, MaxLogoSide))
	}
	if config.Width < minLogoSide || config.Height < minLogoSide {
		return no(fmt.Sprintf("The logo is %d by %d pixels; each side needs at least %d. Save a larger one.", config.Width, config.Height, minLogoSide))
	}
	return nil
}

// cleanLogo reads the whole picture and writes it anew, so what is kept and
// served is a picture and nothing else: no note, location or other file that
// came along in it. Its size is checked before it is unpacked. Only PNG: Go's
// library reads no WebP, so the panel's page turns one into PNG before it
// sends it (web/src/lib/brand.ts). An SVG can carry script and is never taken.
func cleanLogo(raw []byte) ([]byte, error) {
	if len(raw) > MaxLogo {
		return nil, &FieldError{"logo", fmt.Sprintf("The logo is larger than %d KB. Save a smaller one.", MaxLogo>>10)}
	}
	if err := checkLogo(raw); err != nil {
		return nil, err
	}
	picture, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, &FieldError{"logo", "The logo's file is damaged, so it could not be read. Save the picture again, then choose it again."}
	}
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, picture); err != nil {
		return nil, err
	}
	if out.Len() > maxKept {
		return nil, &FieldError{"logo", "The logo is too detailed. Choose a simpler picture."}
	}
	return out.Bytes(), nil
}

// surfaces are the panel's own, from assets/design-tokens.json: white, paper,
// the dark card and the dark page. The accent is only ever a line or a mark on
// one of them, never text, so it needs the 3:1 that WCAG 1.4.11 asks of those.
var surfaces = []string{"#ffffff", "#f4f8f7", "#1d3b41", "#142f35"}

const minContrast = 3

var hexColour = regexp.MustCompile(`^#[0-9a-f]{6}$`)

func validAccent(s string) error {
	if s == "" {
		return nil
	}
	if !hexColour.MatchString(s) {
		return &FieldError{"accent", "The accent colour must be # and six digits or letters a to f, such as #e8590c."}
	}
	for i, surface := range surfaces {
		if contrast(s, surface) < minContrast {
			if i < 2 {
				return &FieldError{"accent", "The accent colour is too light: it would be hard to see on the panel's light pages. Choose a darker shade."}
			}
			return &FieldError{"accent", "The accent colour is too dark: it would be hard to see in the panel's dark theme. Choose a lighter shade."}
		}
	}
	return nil
}

// contrast is the WCAG 2 contrast ratio of two #rrggbb colours.
func contrast(a, b string) float64 {
	x, y := luminance(a), luminance(b)
	return (math.Max(x, y) + 0.05) / (math.Min(x, y) + 0.05)
}

func luminance(hex string) float64 {
	n, _ := strconv.ParseUint(hex[1:], 16, 32)
	part := func(shift uint) float64 {
		v := float64(n>>shift&0xff) / 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*part(16) + 0.7152*part(8) + 0.0722*part(0)
}
