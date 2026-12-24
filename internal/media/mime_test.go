package media

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMIMEHelpers(t *testing.T) {
	assert.Equal(t, ".png", ExtensionForMIME("image/png"))
	assert.Equal(t, ".jpg", ExtensionForMIME("IMAGE/JPEG"))
	assert.Equal(t, ".wav", ExtensionForMIME("audio/x-wav"))
	assert.Equal(t, ".webm", ExtensionForMIME("video/webm"))
	assert.Equal(t, "audio/mpeg", NormalizeMIME("audio/mp3"))
	assert.Equal(t, "audio/mpeg", NormalizeMIME("Audio/MP3; charset=binary"))
	assert.Equal(t, "image/jpeg", NormalizeMIME("image/jpg"))
	assert.Equal(t, ".bin", ExtensionForMIME("application/x-unknown"))

	_, ok := DetectMIME(make([]byte, 32))
	require.False(t, ok, "zeros have no detectable MIME")
	m, ok := DetectMIME([]byte("\x89PNG\r\n\x1a\npngdata"))
	require.True(t, ok)
	assert.Equal(t, "image/png", m)

	declared, ok := ResolveInlineMIME("image/png", []byte("\x89PNG\r\n\x1a\npngdata"))
	require.True(t, ok)
	assert.Equal(t, "image/png", declared)
	detected, ok := ResolveInlineMIME("", []byte("\x89PNG\r\n\x1a\npngdata"))
	require.True(t, ok)
	assert.Equal(t, "image/png", detected)
	_, ok = ResolveInlineMIME("image/png", make([]byte, 32))
	require.False(t, ok)

	assert.Equal(t, "audio", TypeForMIME("audio/wav", ""))
	assert.Equal(t, "image", TypeForMIME("", "image"))
	assert.Equal(t, "video", TypeForMIME("", " Video "))
	assert.Equal(t, "document", TypeForMIME("application/pdf", ""))
	assert.Equal(t, "", TypeForMIME("", "unknown"))
	assert.Equal(t, "audio", CanonicalType("audio/x-wav"))
	assert.Equal(t, "image", CanonicalType("image"))
	assert.Equal(t, "document", CanonicalType("text/plain"))
}

func TestValidateOutputMedia(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	m, ok := ValidateOutputMedia("image/png", png)
	require.True(t, ok)
	assert.Equal(t, "image/png", m)

	_, ok = ValidateOutputMedia("image/jpeg", png)
	require.False(t, ok, "declared/detected mismatch")
	_, ok = ValidateOutputMedia("image/png", []byte("<html><script>alert(1)</script></html>"))
	require.False(t, ok, "active content")
	_, ok = ValidateOutputMedia("text/html", []byte("<html><script>alert(1)</script></html>"))
	require.False(t, ok, "declared HTML rejected")
	_, ok = ValidateOutputMedia("image/png", make([]byte, 32))
	require.False(t, ok, "undetectable bytes")
	_, ok = ValidateOutputMedia("", make([]byte, 32))
	require.False(t, ok, "undetectable bytes without declaration")
	_, ok = ValidateOutputMedia("application/pdf", []byte("%PDF-1.4 fake"))
	require.False(t, ok, "active document type")
	_, ok = ValidateOutputMedia("image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	require.False(t, ok, "SVG is active content")
	m, ok = ValidateOutputMedia("text/plain", []byte("hello world"))
	require.True(t, ok)
	assert.Equal(t, "text/plain", m)
	m, ok = ValidateOutputMedia("application/octet-stream", png)
	require.True(t, ok, "generic declared MIME falls back to detected")
	assert.Equal(t, "image/png", m)
}

func TestDetectMIME_WebMAudioVsVideo(t *testing.T) {
	audio, err := os.ReadFile("testdata/webm-audio.webm")
	require.NoError(t, err)
	video, err := os.ReadFile("testdata/webm-video.webm")
	require.NoError(t, err)

	resolved, ok := ResolveInlineMIME("audio/webm", audio)
	require.True(t, ok)
	assert.Equal(t, "audio/webm", resolved)
	resolved, ok = ResolveInlineMIME("", audio)
	require.True(t, ok)
	assert.Equal(t, "audio/webm", resolved)

	got, ok := DetectMIME(audio)
	require.True(t, ok)
	assert.Equal(t, "audio/webm", got)
	got, ok = DetectMIME(video)
	require.True(t, ok)
	assert.Equal(t, "video/webm", got)

	m, ok := ValidateOutputMedia("audio/webm", audio)
	require.True(t, ok)
	assert.Equal(t, "audio/webm", m)
	m, ok = ValidateOutputMedia("", audio)
	require.True(t, ok)
	assert.Equal(t, "audio/webm", m)
	_, ok = ValidateOutputMedia("video/webm", audio)
	require.False(t, ok, "declared video MIME diverges from audio tracks")

	m, ok = ValidateOutputMedia("video/webm", video)
	require.True(t, ok)
	assert.Equal(t, "video/webm", m)
	m, ok = ValidateOutputMedia("", video)
	require.True(t, ok)
	assert.Equal(t, "video/webm", m)
	_, ok = ValidateOutputMedia("audio/webm", video)
	require.False(t, ok, "declared audio MIME diverges from video tracks")

	assert.Equal(t, "audio", TypeForMIME("audio/webm", ""))
	assert.Equal(t, "audio", CanonicalType("audio/webm"))
	assert.Equal(t, ".webm", ExtensionForMIME("audio/webm"))
}
