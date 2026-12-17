package egress

import (
	"fmt"
	"net/http"
	"strings"
)

// SameOriginRedirect confines redirects to the original scheme and host,
// rejects URL credentials, and limits redirect chains.
func SameOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return fmt.Errorf("too many redirects")
	}
	if len(via) == 0 {
		return nil
	}
	original := via[0].URL
	if !strings.EqualFold(req.URL.Scheme, original.Scheme) ||
		!strings.EqualFold(req.URL.Host, original.Host) {
		return fmt.Errorf("redirect outside the original origin")
	}
	if req.URL.User != nil {
		return fmt.Errorf("redirect URL must not include credentials")
	}
	return nil
}
