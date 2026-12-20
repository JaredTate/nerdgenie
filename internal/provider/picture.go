package provider

import (
	"bytes"
	"encoding/base64"
)

// pictureMediaType detects the MIME image type from the leading magic bytes of
// a base64-encoded picture, defaulting to image/png when unknown.
func pictureMediaType(encoded string) string {
	sample := encoded
	if len(sample) > 32 {
		sample = sample[:32]
	}
	raw, err := base64.StdEncoding.DecodeString(sample)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(sample)
		if err != nil {
			return "image/png"
		}
	}
	switch {
	case len(raw) >= 3 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff:
		return "image/jpeg"
	case len(raw) >= 6 && (bytes.HasPrefix(raw, []byte("GIF87a")) || bytes.HasPrefix(raw, []byte("GIF89a"))):
		return "image/gif"
	case len(raw) >= 12 && bytes.HasPrefix(raw, []byte("RIFF")) && bytes.Equal(raw[8:12], []byte("WEBP")):
		return "image/webp"
	default:
		return "image/png"
	}
}
