package egress

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeBaseURL(t *testing.T) {
	valid := map[string]string{
		"https://api.exemplo.com/v1":    "https://api.exemplo.com/v1",
		"https://api.exemplo.com/v1/":   "https://api.exemplo.com/v1",
		"https://api.exemplo.com/v1///": "https://api.exemplo.com/v1",
		"http://localhost:11434/api/":   "http://localhost:11434/api",
	}
	for in, want := range valid {
		got, err := NormalizeBaseURL(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got)
	}

	invalid := []string{
		"",
		"not-a-url",
		"ftp://api.exemplo.com/v1",
		"https://user:pass@api.exemplo.com/v1",
		"https://api.exemplo.com/v1?trace=1",
		"https://api.exemplo.com/v1#frag",
		"https://api.exemplo.com/v1/../v2",
	}
	for _, in := range invalid {
		_, err := NormalizeBaseURL(in)
		assert.Error(t, err, "base_url %q should be rejected", in)
	}
}

func TestBuildEndpointJoinsPath(t *testing.T) {
	got, err := BuildEndpoint("https://api.exemplo.com/v1/", "/models")
	require.NoError(t, err)
	assert.Equal(t, "https://api.exemplo.com/v1/models", got)

	got, err = BuildEndpoint("https://api.exemplo.com/", "chat/completions")
	require.NoError(t, err)
	assert.Equal(t, "https://api.exemplo.com/chat/completions", got)

	// %2F in the base must survive the join and the suffix must be escaped.
	got, err = BuildEndpoint("https://api.exemplo.com/a%2Fb", "/model name")
	require.NoError(t, err)
	assert.Equal(t, "https://api.exemplo.com/a%2Fb/model%20name", got)
}

func TestIsBlockedIP(t *testing.T) {
	local := []string{"127.0.0.1", "::1", "10.1.2.3", "172.16.0.9", "192.168.0.50"}
	nonPublic := []string{
		"100.64.0.1", "100.127.255.254", // RFC 6598 shared address space
		"192.0.0.1", "192.0.2.10", "192.88.99.1",
		"198.18.0.1", "198.51.100.7", "203.0.113.5",
		"240.0.0.1", "255.255.255.255",
		"100::1", "2001:db8::1", "fec0::1", "64:ff9b:1::1",
	}
	alwaysBlocked := []string{"169.254.169.254", "fe80::1", "224.0.0.251", "239.255.255.250", "0.0.0.0", "::"}
	// Transition prefixes embed IPv4 and can map to loopback/private IPv4.
	transition := []string{
		"64:ff9b::7f00:0001", // well-known NAT64 (RFC 6052) embedding 127.0.0.1
		"2002:7f00:0001::",   // 6to4 (RFC 3056) embedding 127.0.0.1
		"2001::1",            // Teredo (RFC 4380)
	}

	for _, addr := range local {
		ip := net.ParseIP(addr)
		require.NotNil(t, ip, addr)
		assert.True(t, isBlockedIP(ip, false), "default policy must block %s", addr)
		assert.False(t, isBlockedIP(ip, true), "AllowLocal must release %s", addr)
	}
	for _, addr := range nonPublic {
		ip := net.ParseIP(addr)
		require.NotNil(t, ip, addr)
		assert.True(t, isBlockedIP(ip, false), "default policy must block non-public %s", addr)
	}
	for _, addr := range transition {
		ip := net.ParseIP(addr)
		require.NotNil(t, ip, addr)
		assert.True(t, isBlockedIP(ip, false), "default policy must block transition %s", addr)
		assert.False(t, isBlockedIP(ip, true), "AllowLocal must release %s", addr)
	}
	for _, addr := range alwaysBlocked {
		ip := net.ParseIP(addr)
		require.NotNil(t, ip, addr)
		assert.True(t, isBlockedIP(ip, true), "%s must stay blocked with AllowLocal", addr)
		assert.True(t, isBlockedIP(ip, false), "%s must stay blocked without AllowLocal", addr)
	}
	assert.True(t, isBlockedIP(nil, true), "nil IP must be blocked")
	assert.True(t, isBlockedIP(nil, false), "nil IP must be blocked")
}

func TestNewHTTPClient_BlocksLoopbackByDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	client := NewHTTPClient(Policy{}, 2*time.Second)
	_, err := client.Get(srv.URL)
	require.Error(t, err)
}

func TestNewHTTPClient_AllowsLocalWhenAuthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
	resp, err := client.Get(srv.URL)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.True(t, resp.Close, "disposable clients must not leave idle connections")
}

func TestNewHTTPClient_ValidatesRedirects(t *testing.T) {
	t.Run("rejects non-http redirect", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
		}))
		defer srv.Close()

		client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
		_, err := client.Get(srv.URL)
		require.Error(t, err)
	})

	t.Run("blocks link-local redirect", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		}))
		defer srv.Close()

		client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
		_, err := client.Get(srv.URL)
		require.Error(t, err)
	})

	t.Run("blocks POST replay outside the origin", func(t *testing.T) {
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Error("cross-origin target received the replayed request")
			w.WriteHeader(http.StatusOK)
		}))
		defer target.Close()
		for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "Bearer secret", r.Header.Get("Authorization"))
				http.Redirect(w, r, target.URL, status)
			}))
			client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
			req, err := http.NewRequest(http.MethodPost, source.URL, strings.NewReader(`{"prompt":"private"}`))
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer secret")
			_, err = client.Do(req)
			source.Close()
			require.ErrorContains(t, err, "redirect outside the original origin")
		}
	})

	t.Run("blocks HTTPS downgrade on the same authority", func(t *testing.T) {
		source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://"+r.Host+"/downgrade", http.StatusTemporaryRedirect)
		}))
		defer source.Close()
		client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
		client.Transport.(*http.Transport).TLSClientConfig = source.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		_, err := client.Post(source.URL, "application/json", strings.NewReader(`{"prompt":"private"}`))
		require.ErrorContains(t, err, "redirect outside the original origin")
	})

	t.Run("allows same-origin relative redirect", func(t *testing.T) {
		source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" {
				http.Redirect(w, r, "/models", http.StatusFound)
				return
			}
			assert.Equal(t, "/models", r.URL.Path)
			w.WriteHeader(http.StatusOK)
		}))
		defer source.Close()
		client := NewHTTPClient(Policy{AllowLocal: true}, 2*time.Second)
		resp, err := client.Get(source.URL)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})
}

type countingReader struct {
	reader io.Reader
	read   int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.read += n
	return n, err
}

func TestReadLimited(t *testing.T) {
	data, err := ReadLimited(strings.NewReader("12345"), 5)
	require.NoError(t, err)
	assert.Equal(t, "12345", string(data))

	// A bounded read must stop at limit+1 bytes, not drain the whole body.
	r := &countingReader{reader: strings.NewReader(strings.Repeat("x", 100))}
	_, err = ReadLimited(r, 5)
	assert.Error(t, err)
	assert.LessOrEqual(t, r.read, 6, "must consume at most limit+1 bytes")
}
