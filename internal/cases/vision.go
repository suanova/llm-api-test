package cases

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Vision probe constants shared by all API formats.
const (
	VisionRedSquares     = 3
	VisionTwoImagesTotal = 6

	VisionSinglePrompt = `Count the red squares in the image. Return only JSON: {"red_squares": <count>}`
	VisionTwoPrompt    = `There are two images. Count the red squares across both images. Return only JSON: {"red_squares": <total>}`
)

var visionMediaTypes = map[string]string{
	"png":  "image/png",
	"jpeg": "image/jpeg",
	"gif":  "image/gif",
	"webp": "image/webp",
}

var visionBase64 = map[string]string{
	"png":  visionPNGBase64,
	"jpeg": visionJPEGBase64,
	"gif":  visionGIFBase64,
	"webp": visionWEBPBase64,
}

// VisionImageBase64 returns the raw base64 payload for the given format.
func VisionImageBase64(format string) string {
	return visionBase64[format]
}

// VisionImageDataURL returns a data URL for the given image format.
func VisionImageDataURL(format string) string {
	return "data:" + visionMediaTypes[format] + ";base64," + visionBase64[format]
}

// VisionPNGDeclaredAsJPEGDataURL returns PNG bytes declared as image/jpeg to
// exercise content-based format detection.
func VisionPNGDeclaredAsJPEGDataURL() string {
	return "data:image/jpeg;base64," + visionPNGBase64
}

// VisionCorruptDataURL returns an invalid base64 image payload.
func VisionCorruptDataURL() string {
	return "data:image/png;base64,not-valid-base64!!!"
}

// VisionAnswerOK reports whether content carries the expected red-square count,
// accepting a JSON object (possibly wrapped in prose) or a bare integer.
func VisionAnswerOK(content string, want int) bool {
	s := strings.TrimSpace(content)
	if s == "" {
		return false
	}
	type answer struct {
		RedSquares *int `json:"red_squares"`
	}
	matches := func(candidate string) bool {
		var a answer
		if json.Unmarshal([]byte(candidate), &a) != nil || a.RedSquares == nil {
			return false
		}
		return *a.RedSquares == want
	}
	if matches(s) {
		return true
	}
	if i, j := strings.Index(s, "{"), strings.LastIndex(s, "}"); i >= 0 && j > i && matches(s[i:j+1]) {
		return true
	}
	return s == strconv.Itoa(want)
}
