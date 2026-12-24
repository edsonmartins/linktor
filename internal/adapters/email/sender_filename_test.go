package email

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/outbound"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildOutboundEmail_SanitizesProviderFilenameHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("%PDF-1.4 fake"))
	}))
	defer srv.Close()

	malicious := "dir/evil\r\nBcc: injected@example.com\"\r\nX-Injected: 1; x.png"
	for _, tc := range []struct {
		name     string
		url      string
		filename string
	}{
		{"explicit_malicious_name", srv.URL + "/a.pdf", malicious},
		{"url_derived_percent_encoded_name", srv.URL + "/a%5Cevil%0d%0aBcc:%20injected@example.com%22%3Bx.png", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := &outbound.Message{
				To:      "customer@example.com",
				Content: outbound.Media{URL: tc.url, Filename: tc.filename, Caption: "see"},
			}

			em := buildOutboundEmail(context.Background(), msg)

			require.Len(t, em.Attachments, 1)
			name := em.Attachments[0].Filename
			for _, forbidden := range []string{"\r", "\n", `"`, "/", `\`, ";"} {
				assert.NotContains(t, name, forbidden)
			}
			assert.NotEmpty(t, name)

			p, err := NewSESProvider(&Config{Provider: ProviderSES, FromEmail: "from@example.com", SESRegion: "us-east-1"})
			require.NoError(t, err)
			raw := p.buildRawMessage(em)
			for _, line := range strings.Split(raw, "\r\n") {
				assert.False(t, strings.HasPrefix(line, "Bcc:"), "injected Bcc header: %q", line)
				assert.False(t, strings.HasPrefix(line, "X-Injected:"), "injected header: %q", line)
			}
			assert.NotContains(t, raw, "\r\nBcc:")
			assert.NotContains(t, raw, "\r\nX-Injected:")
			assert.Contains(t, raw, "filename=\""+name+"\"")
		})
	}

	for _, tc := range []struct {
		name     string
		url      string
		filename string
	}{
		{"explicit_name_empty_after_sanitize_falls_back_to_file", srv.URL + "/a.pdf", " .. "},
		{"url_derived_name_empty_after_sanitize_falls_back_to_file", srv.URL + "/%20", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := &outbound.Message{
				To:      "customer@example.com",
				Content: outbound.Media{URL: tc.url, Filename: tc.filename, Caption: "see"},
			}

			em := buildOutboundEmail(context.Background(), msg)

			require.Len(t, em.Attachments, 1)
			assert.Equal(t, "file", em.Attachments[0].Filename)
		})
	}
}

func TestBuildOutboundEmail_LongFilenameKeepsExtensionAndContentType(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nfake"))
	}))
	defer srv.Close()

	msg := &outbound.Message{
		To:      "customer@example.com",
		Content: outbound.Media{URL: srv.URL + "/media", Filename: strings.Repeat("a", 130) + ".png", Caption: "see"},
	}

	em := buildOutboundEmail(context.Background(), msg)

	require.Len(t, em.Attachments, 1)
	att := em.Attachments[0]
	assert.True(t, strings.HasSuffix(att.Filename, ".png"), "filename = %q", att.Filename)
	assert.LessOrEqual(t, len([]rune(att.Filename)), 120, "filename = %q", att.Filename)
	assert.Equal(t, "image/png", att.ContentType)

	p, err := NewSESProvider(&Config{Provider: ProviderSES, FromEmail: "from@example.com", SESRegion: "us-east-1"})
	require.NoError(t, err)
	raw := p.buildRawMessage(em)
	assert.Contains(t, raw, "Content-Type: image/png; name=\""+att.Filename+"\"")
	assert.NotContains(t, raw, "application/octet-stream")
}

func TestBuildOutboundEmail_LongFilenameKeepsWebmanifestExtension(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"name":"test"}`))
	}))
	defer srv.Close()

	msg := &outbound.Message{
		To:      "customer@example.com",
		Content: outbound.Media{URL: srv.URL + "/media", Filename: strings.Repeat("a", 130) + ".webmanifest", Caption: "see"},
	}

	em := buildOutboundEmail(context.Background(), msg)

	require.Len(t, em.Attachments, 1)
	name := em.Attachments[0].Filename
	assert.True(t, strings.HasSuffix(name, ".webmanifest"), "filename = %q", name)
	assert.LessOrEqual(t, len([]rune(name)), 120, "filename = %q", name)
}

func TestSanitizarNomeAnexo_ExtensionBudget(t *testing.T) {
	base := strings.Repeat("a", 130)
	maxExt := "." + strings.Repeat("é", 117) + ";"

	assert.Equal(t, "a."+strings.Repeat("é", 117)+"_", sanitizarNomeAnexo(base+maxExt))
	assert.Equal(t, base[:120], sanitizarNomeAnexo(base+maxExt+"x"))
}
