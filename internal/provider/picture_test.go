package provider

import (
	"encoding/base64"
	"testing"
)

func TestPictureMediaTypeDetectsPNGJPEGGIFAndWebP(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{"png", []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13}, "image/png"},
		{"jpeg", []byte{0xff, 0xd8, 0xff, 0xe0, 0, 16, 'J', 'F', 'I', 'F', 0, 1}, "image/jpeg"},
		{"gif", []byte("GIF89a\x01\x00\x01\x00\x00\x00"), "image/gif"},
		{"webp", []byte("RIFF\x12\x00\x00\x00WEBP"), "image/webp"},
		{"fallback", []byte("not an image"), "image/png"},
	}
	for _, item := range cases {
		encoded := base64.StdEncoding.EncodeToString(item.raw)
		if got := pictureMediaType(encoded); got != item.want {
			t.Errorf("%s: pictureMediaType = %q, want %q", item.name, got, item.want)
		}
	}
}
