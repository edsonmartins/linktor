package mediamap

import (
	"context"
	"net/url"
	"strings"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
)

// validMediaURL reports whether raw is syntactically fetchable as media: no
// surrounding whitespace, http/https scheme, hostname present, no embedded
// credentials and no fragment. Network policy (loopback, redirects) belongs to
// the egress layer, not to this syntactic gate.
func validMediaURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && raw == strings.TrimSpace(raw) &&
		(u.Scheme == "http" || u.Scheme == "https") &&
		u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

// FetchWithBudget downloads one input attachment through policy. The second
// return value is the closed degradation reason, empty on success. The
// declared SizeBytes is checked against the media cap and the remaining
// budget before any GET; the real size is checked after the download.
func FetchWithBudget(ctx context.Context, att service.MediaAttachment, remaining int, policy egress.Policy) ([]byte, string) {
	if !validMediaURL(att.URL) {
		return nil, ReasonInvalidURL
	}
	if att.SizeBytes > 0 && (att.SizeBytes > media.MaxMediaBytes || att.SizeBytes > int64(remaining)) {
		return nil, ReasonTooLarge
	}
	data, _, err := media.FetchMediaWithPolicy(ctx, att.URL, att.Filename, policy)
	if err != nil {
		return nil, media.ErrorReason(err)
	}
	if len(data) == 0 {
		return nil, ReasonEmptyDownload
	}
	if len(data) > remaining {
		return nil, ReasonTooLarge
	}
	return data, ""
}
