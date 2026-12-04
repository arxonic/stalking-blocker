package bot

import (
	"testing"

	"github.com/gotd/td/tg"
)

func TestSanitizeFileName(t *testing.T) {
	tests := map[string]string{
		"photo.jpg":              "photo.jpg",
		"../../etc/passwd":       "passwd",
		"..\\..\\windows\\x.exe": "x.exe",
		"/abs/path/file.txt":     "file.txt",
		".hidden":                "hidden",
		"..":                     "",
		"bad\x00name\n.txt":      "badname.txt",
		"голосовое.ogg":          "голосовое.ogg",
	}
	for in, want := range tests {
		if got := sanitizeFileName(in); got != want {
			t.Errorf("sanitizeFileName(%q) = %q, ожидалось %q", in, got, want)
		}
	}
}

func TestDocumentName(t *testing.T) {
	voice := &tg.Document{MimeType: "audio/ogg", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeAudio{Voice: true}}}
	if got := documentName(voice); got != "voice.ogg" {
		t.Errorf("голосовое: %q", got)
	}
	named := &tg.Document{MimeType: "application/zip", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "../x.zip"}}}
	if got := documentName(named); got != "x.zip" {
		t.Errorf("файл с именем: %q", got)
	}
	unknown := &tg.Document{MimeType: "application/x-unknown"}
	if got := documentName(unknown); got != "file.bin" {
		t.Errorf("неизвестный тип: %q", got)
	}
}

func TestLargestPhotoSize(t *testing.T) {
	typ, size := largestPhotoSize([]tg.PhotoSizeClass{
		&tg.PhotoStrippedSize{Type: "i"},
		&tg.PhotoSize{Type: "m", W: 320, H: 240, Size: 10_000},
		&tg.PhotoSizeProgressive{Type: "y", W: 1280, H: 960, Sizes: []int{20_000, 90_000}},
		&tg.PhotoSize{Type: "x", W: 800, H: 600, Size: 50_000},
	})
	if typ != "y" || size != 90_000 {
		t.Errorf("largestPhotoSize = %q, %d", typ, size)
	}
}
