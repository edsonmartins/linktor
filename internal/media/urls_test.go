package media

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProxyURL(t *testing.T) {
	assert.Equal(t, "https://api.test/api/v1/media/attachments/t/a.png", ProxyURL("https://api.test/", "attachments/t/a.png"))
	assert.Equal(t, "https://api.test/api/v1/media/attachments/t/a%20b.png", ProxyURL("https://api.test", "attachments/t/a b.png"))
}

func TestScopedInputURLLocalClient(t *testing.T) {
	ctx := context.Background()
	store := storage.NewLocalClient(t.TempDir(), "/uploads/media")
	key := "inbound/webchat/ch-1/a.png"
	raw, err := store.Upload(ctx, key, []byte("fixture"), "image/png")
	require.NoError(t, err)
	durable, ok := ScopedInputURL(raw, "https://api.test", "tenant-1", "webchat", "ch-1")
	require.True(t, ok)
	require.Equal(t, "https://api.test/api/v1/media/"+key, durable)
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	u, err := url.Parse(signer.SignURL(durable))
	require.NoError(t, err)
	gotKey, ok := storage.MediaKeyFromURL(u.String())
	require.True(t, ok)
	require.Equal(t, key, gotKey)
	require.NoError(t, signer.Verify(gotKey, u.Query().Get("exp"), u.Query().Get("sig")))
	_, ok = ScopedInputURL(raw, "https://api.test", "tenant-1", "webchat", "other")
	require.False(t, ok)
}

func TestScopedInputURLAttachmentsTenantAndCanonical(t *testing.T) {
	signed := "https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=1&sig=x"
	got, ok := ScopedInputURL(signed, "https://api.test", "tenant-1", "webchat", "ch-1")
	require.True(t, ok)
	assert.Equal(t, "https://api.test/api/v1/media/attachments/tenant-1/a.png", got)

	got, ok = ScopedInputURL("/api/v1/media/attachments/tenant-1/a.png", "https://api.test/", "tenant-1", "webchat", "ch-1")
	require.True(t, ok)
	assert.Equal(t, "https://api.test/api/v1/media/attachments/tenant-1/a.png", got)
}

func TestScopedInputURLRejectsOutsideScope(t *testing.T) {
	base := "https://api.test"
	for _, raw := range []string{
		"https://other.test/api/v1/media/attachments/tenant-1/a.png",
		"https://api.test/api/v1/media/attachments/other/a.png",
		"https://api.test/api/v1/media/attachments/tenant-1/../x.png",
		"//api.test/api/v1/media/attachments/tenant-1/a.png",
		"https://user@api.test/api/v1/media/attachments/tenant-1/a.png",
		"https://api.test/api/v1/media/inbound/webchat/other/a.png",
		"https://api.test/api/v1/media/other/tenant-1/a.png",
		"ftp://api.test/api/v1/media/attachments/tenant-1/a.png",
	} {
		_, ok := ScopedInputURL(raw, base, "tenant-1", "webchat", "ch-1")
		assert.False(t, ok, raw)
	}
	_, ok := ScopedInputURL("https://api.test/api/v1/media/attachments/tenant-1/a.png", "https://api.test/base", "tenant-1", "webchat", "ch-1")
	assert.False(t, ok, "base with path rejected")
}

func TestScopedInputURLRejectsFragmentAndEmptyScope(t *testing.T) {
	base := "https://api.test"
	_, ok := ScopedInputURL("https://api.test/api/v1/media/attachments/tenant-1/a.png#frag", base, "tenant-1", "webchat", "ch-1")
	assert.False(t, ok, "fragment rejected")
	_, ok = ScopedInputURL("https://api.test/api/v1/media/attachments/tenant-1/a.png", base, "", "webchat", "ch-1")
	assert.False(t, ok, "empty tenant rejected")
	_, ok = ScopedInputURL("https://api.test/api/v1/media/inbound/webchat/ch-1/a.png", base, "tenant-1", "webchat", "")
	assert.False(t, ok, "empty channel rejected")
}

func TestIsSignedProxyURL(t *testing.T) {
	signed := "https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=1700000000&sig=deadbeef"
	assert.True(t, IsSignedProxyURL(signed))
	assert.True(t, IsSignedProxyURL("/api/v1/media/attachments/tenant-1/a.png?exp=1&sig=x"), "path-only signed URL")
	for _, raw := range []string{
		"",
		"https://api.test/api/v1/media/attachments/tenant-1/a.png",
		"https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=1700000000",
		"https://api.test/api/v1/media/attachments/tenant-1/a.png?sig=deadbeef",
		"https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=&sig=deadbeef",
		"https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=1700000000&sig=",
		"https://api.test/api/v1/media/../etc/passwd?exp=1&sig=deadbeef",
		"https://cdn.example/a.png?exp=1&sig=deadbeef",
		"data:image/png;base64,AAAA",
	} {
		assert.False(t, IsSignedProxyURL(raw), raw)
	}
}
