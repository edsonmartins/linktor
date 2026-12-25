package media

import (
	"net/url"
	"strings"

	"github.com/msgfy/linktor/internal/infrastructure/storage"
)

// ProxyURL builds the durable media-proxy URL for a stored key.
func ProxyURL(base, key string) string {
	return strings.TrimRight(base, "/") + (&url.URL{Path: storage.MediaProxyPath + key}).EscapedPath()
}

// ScopedInputURL trusts only the configured API origin or a root-relative
// stored path. LocalClient's default path maps to the identical proxy key.
func ScopedInputURL(raw, base, tenant, channelType, channelID string) (string, bool) {
	u, err := url.Parse(raw)
	origin, baseErr := url.Parse(base)
	if err != nil || baseErr != nil || origin.User != nil ||
		(origin.Scheme != "https" && origin.Scheme != "http") || origin.Hostname() == "" ||
		(origin.Path != "" && origin.Path != "/") || origin.RawQuery != "" || origin.Fragment != "" ||
		u.User != nil || u.Fragment != "" || u.Opaque != "" || strings.HasPrefix(raw, "//") {
		return "", false
	}
	if u.IsAbs() && (!strings.EqualFold(u.Scheme, origin.Scheme) || !strings.EqualFold(u.Host, origin.Host)) {
		return "", false
	}
	if !u.IsAbs() && u.Host != "" {
		return "", false
	}
	proxyPath := u.Path
	if localKey, ok := strings.CutPrefix(proxyPath, "/uploads/media/"); ok {
		proxyPath = storage.MediaProxyPath + localKey
	}
	if !strings.HasPrefix(proxyPath, storage.MediaProxyPath) {
		return "", false
	}
	key, ok := storage.MediaKeyFromURL((&url.URL{Path: proxyPath}).String())
	if !ok || strings.Contains(key, "\\") {
		return "", false
	}
	segments := strings.Split(key, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return "", false
		}
	}
	if tenant != "" && len(segments) > 2 && segments[0] == "attachments" && segments[1] == tenant ||
		channelID != "" && len(segments) > 3 && segments[0] == "inbound" && segments[1] == channelType && segments[2] == channelID {
		return ProxyURL(base, key), true
	}
	return "", false
}

// IsSignedProxyURL reports whether raw is a media-proxy URL carrying a signed
// query (non-empty exp and sig). Unsigned durable URLs, foreign URLs, data
// URLs and partial-query URLs are rejected.
func IsSignedProxyURL(raw string) bool {
	if _, ok := storage.MediaKeyFromURL(raw); !ok {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	q := u.Query()
	return q.Get("exp") != "" && q.Get("sig") != ""
}
