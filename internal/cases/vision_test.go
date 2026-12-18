package cases

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestVisionFixtures(t *testing.T) {
	formats := []struct {
		format string
		media  string
		magic  func([]byte) bool
	}{
		{"png", "image/png", func(b []byte) bool { return bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G'}) }},
		{"jpeg", "image/jpeg", func(b []byte) bool { return bytes.HasPrefix(b, []byte{0xff, 0xd8}) }},
		{"gif", "image/gif", func(b []byte) bool { return bytes.HasPrefix(b, []byte("GIF8")) }},
		{"webp", "image/webp", func(b []byte) bool { return len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" }},
	}
	for _, tc := range formats {
		dataURL := VisionImageDataURL(tc.format)
		prefix := "data:" + tc.media + ";base64,"
		if !strings.HasPrefix(dataURL, prefix) {
			t.Fatalf("%s data URL = %q, want prefix %q", tc.format, dataURL[:min(len(dataURL), 40)], prefix)
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURL, prefix))
		if err != nil || len(data) == 0 {
			t.Fatalf("%s base64 decode: len=%d err=%v", tc.format, len(data), err)
		}
		if !tc.magic(data) {
			t.Errorf("%s bytes do not have expected magic", tc.format)
		}
		if got := VisionImageBase64(tc.format); got != strings.TrimPrefix(dataURL, prefix) {
			t.Errorf("%s VisionImageBase64 mismatch", tc.format)
		}
	}
	mismatch := VisionPNGDeclaredAsJPEGDataURL()
	if !strings.HasPrefix(mismatch, "data:image/jpeg;base64,") {
		t.Fatalf("mismatch data URL prefix = %q", mismatch[:min(len(mismatch), 30)])
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(mismatch, "data:image/jpeg;base64,"))
	if err != nil || !bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G'}) {
		t.Errorf("mismatch payload is not PNG bytes (len=%d err=%v)", len(data), err)
	}
	corrupt := VisionCorruptDataURL()
	if !strings.HasPrefix(corrupt, "data:image/png;base64,") {
		t.Errorf("corrupt data URL = %q", corrupt)
	}
	if _, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(corrupt, "data:image/png;base64,")); err == nil {
		t.Errorf("corrupt payload unexpectedly decodes as valid base64")
	}
}

func TestVisionAnswerOK(t *testing.T) {
	tests := []struct {
		content string
		want    int
		ok      bool
	}{
		{`{"red_squares": 3}`, 3, true},
		{"  {\"red_squares\": 3}  ", 3, true},
		{`{"red_squares": 6}`, 6, true},
		{`{"red_squares": 6}`, 3, false},
		{"Here:\n```json\n{\"red_squares\": 3}\n```", 3, true},
		{"3", 3, true},
		{"three", 3, false},
		{"", 3, false},
		{`{"count": 3}`, 3, false},
		{"not json", 3, false},
	}
	for _, tc := range tests {
		if got := VisionAnswerOK(tc.content, tc.want); got != tc.ok {
			t.Errorf("VisionAnswerOK(%q, %d) = %v, want %v", tc.content, tc.want, got, tc.ok)
		}
	}
}
