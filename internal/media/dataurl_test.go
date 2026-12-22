package media

import (
	"encoding/base64"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMediaLimits(t *testing.T) {
	require.Equal(t, 64<<20, MaxMediaBytes)
	require.Equal(t, 50<<20, ResponsesAudioMaxBytes)
}

func TestFitsBase64(t *testing.T) {
	require.True(t, FitsBase64("AAAA", 3))
	require.False(t, FitsBase64("AAAA", 2))
	require.False(t, FitsBase64("AAA", 3))
	require.False(t, FitsBase64("AA\r\nAA", 3))
	require.False(t, FitsBase64("", 3))
	require.False(t, FitsBase64("AA==", 0))
	require.True(t, FitsBase64("AA==", 1))
	require.True(t, FitsBase64("AAA=", 2))
	require.False(t, FitsBase64("AAA=", 1))
}

func TestDecodeBase64(t *testing.T) {
	data, ok := DecodeBase64("QUJD", 3)
	require.True(t, ok)
	require.Equal(t, []byte("ABC"), data)

	data, ok = DecodeBase64("QQ==", 1)
	require.True(t, ok)
	require.Equal(t, []byte("A"), data)

	_, ok = DecodeBase64("QUJD", 2)
	require.False(t, ok)
	_, ok = DecodeBase64("", 4)
	require.False(t, ok)
	_, ok = DecodeBase64("QU JD", 4)
	require.False(t, ok)
	_, ok = DecodeBase64("QUJ", 4)
	require.False(t, ok)
	_, ok = DecodeBase64("QR==", 1)
	require.False(t, ok)
}

func TestParseBase64DataURL(t *testing.T) {
	payload := base64.StdEncoding.EncodeToString([]byte("RIFF\x24\x00\x00\x00WAVEfmt data"))
	declared, data, ok := ParseBase64DataURL("data:audio/wav;codecs=1;base64,"+payload, 64)
	require.True(t, ok)
	require.Equal(t, "audio/wav", declared)
	require.Equal(t, []byte("RIFF\x24\x00\x00\x00WAVEfmt data"), data)

	declared, data, ok = ParseBase64DataURL("data:;base64,QUJD", 3)
	require.True(t, ok)
	require.Equal(t, "", declared)
	require.Equal(t, []byte("ABC"), data)

	_, _, ok = ParseBase64DataURL("data:audio/wav,raw", 64)
	require.False(t, ok)
	_, _, ok = ParseBase64DataURL("data:audio/wav;base64,!!", 64)
	require.False(t, ok)
	_, _, ok = ParseBase64DataURL("data:audio/wav;base64,"+payload, 4)
	require.False(t, ok)
	_, _, ok = ParseBase64DataURL("audio/wav;base64,"+payload, 64)
	require.False(t, ok)
	_, _, ok = ParseBase64DataURL("data:audio/wav;base64", 64)
	require.False(t, ok)
}

func TestParseBase64DataURL_LimitBeforeDecode(t *testing.T) {
	payload := base64.StdEncoding.EncodeToString(make([]byte, 8<<20))
	raw := "data:image/png;base64," + payload
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, _, ok := ParseBase64DataURL(raw, 4)
	runtime.ReadMemStats(&after)
	require.False(t, ok)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(512<<10))
}

func TestParseBase64DataURL_ManySeparatorsNoProportionalAlloc(t *testing.T) {
	payload := base64.StdEncoding.EncodeToString([]byte("RIFF\x24\x00\x00\x00WAVEfmt data"))
	raw := "data:audio/wav" + strings.Repeat(";x", 1<<20) + ";base64," + payload
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	declared, data, ok := ParseBase64DataURL(raw, 64)
	runtime.ReadMemStats(&after)
	require.True(t, ok)
	require.Equal(t, "audio/wav", declared)
	require.Equal(t, []byte("RIFF\x24\x00\x00\x00WAVEfmt data"), data)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<20))
}