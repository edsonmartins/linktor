//go:build integration

package main

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/adapters/teams"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	redisv9 "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// botKeys serves the Bot Framework OpenID configuration and JWKS through the
// HTTP transport so the real Teams JWT validator runs against a test key; the
// validator is never replaced by a constant success.
type botKeys string

func (k botKeys) RoundTrip(r *http.Request) (*http.Response, error) {
	var body string
	switch r.URL.String() {
	case "https://login.botframework.com/v1/.well-known/openidconfiguration":
		body = `{"jwks_uri":"https://keys.test/jwks"}`
	case "https://keys.test/jwks":
		body = fmt.Sprintf(`{"keys":[{"kid":"test","kty":"RSA","n":"%s","e":"AQAB"}]}`, k)
	default:
		return nil, fmt.Errorf("unexpected URL %s", r.URL)
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// TestTenantWebhookChain exercises the real router, Redis dedup, JWT auth and
// webhook handlers end to end: fresh/duplicate delivery for the Teams and
// generic webhooks, the shared Teams pre-validation (401 wrong issuer, 404
// unknown org), the 403 tenant-inactive guard on every webhook path and
// reactivation. The composition symbol registerWebhookRoutes arrives with a
// later task of this plan — until then this file is the RED contract.
func TestTenantWebhookChain(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	old := http.DefaultTransport
	http.DefaultTransport = botKeys(base64.RawURLEncoding.EncodeToString(key.N.Bytes()))
	t.Cleanup(func() { http.DefaultTransport = old })
	sign := func(issuer string) string {
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"aud": "bot", "iss": issuer, "exp": time.Now().Add(time.Hour).Unix()})
		tok.Header["kid"] = "test"
		s, e := tok.SignedString(key)
		require.NoError(t, e)
		return "Bearer " + s
	}
	valid, bad := sign("https://api.botframework.com"), sign("https://wrong.test")
	port := os.Getenv("TRACK_C_REDIS_PORT")
	require.NotEmpty(t, port)
	rd := redisv9.NewClient(&redisv9.Options{Addr: "127.0.0.1:" + port})
	defer rd.Close()
	require.NoError(t, rd.Ping(t.Context()).Err())
	tenants, channels, pub := testutil.NewMockTenantRepository(), testutil.NewMockChannelRepository(), testutil.NewMockProducer()
	tenant := &entity.Tenant{ID: "local", Status: "active"}
	tenants.Tenants[tenant.ID] = tenant
	channels.Channels["ch"] = &entity.Channel{ID: "ch", TenantID: "local", Type: teams.ChannelType,
		Credentials: map[string]string{teams.CredAppID: "bot", teams.CredTenantID: "org"}}
	channels.Channels["other"] = &entity.Channel{ID: "other", TenantID: "unrelated", Type: teams.ChannelType,
		Credentials: map[string]string{teams.CredAppID: "bot", teams.CredTenantID: "other"}}
	h := handlers.NewWebhookHandler(channels, pub, nil, false, nil)
	r := gin.New()
	registerWebhookRoutes(r.Group("/api/v1"), middleware.NewRateLimiter(rd, nil), rd, channels, tenants, h,
		handlers.NewPaymentsHandler(channels), handlers.NewCallingHandler(channels), handlers.NewCTWAHandler(channels))
	post := func(path, body, token string, code int, dedup string, n int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/webhooks/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, code, w.Code, path+" "+w.Body.String())
		require.Equal(t, dedup, w.Header().Get("X-Webhook-Dedup"), path)
		if code == 403 {
			require.JSONEq(t, `{"error":"tenant inactive"}`, w.Body.String())
		}
		require.Len(t, pub.InboundMessages, n)
		require.Empty(t, pub.StatusUpdates)
		t.Logf("%s %d dedup=%q inbound=%d", path, code, dedup, n)
	}
	for _, path := range []string{"teams", "generic/ch"} {
		n := len(pub.InboundMessages)
		body := func() string {
			id := uuid.NewString()
			if path == "teams" {
				return fmt.Sprintf(`{"type":"message","id":"%s","text":"oi","conversation":{"id":"c"},"channelData":{"tenant":{"id":"org"}}}`, id)
			}
			return fmt.Sprintf(`{"message_id":"%s","content_type":"text","content":"oi"}`, id)
		}
		a, b := body(), body()
		post(path, a, valid, 200, "fresh", n+1)
		require.Equal(t, "ch", pub.InboundMessages[n].ChannelID)
		post(path, a, valid, 200, "duplicate", n+1)
		tenant.Status = "suspended"
		if path == "teams" {
			post(path, a, bad, 401, "", n+1)
			post(path, strings.Replace(a, `"org"`, `"unknown"`, 1), valid, 404, "", n+1)
		}
		post(path, a, valid, 403, "", n+1)
		post(path, b, valid, 403, "", n+1)
		tenant.Status = "active"
		post(path, a, valid, 200, "duplicate", n+1)
		post(path, b, valid, 200, "fresh", n+2)
		post(path, b, valid, 200, "duplicate", n+2)
	}
	tenant.Status = "suspended"
	for _, p := range strings.Fields("whatsapp direto telegram teams slack twilio sms facebook messenger instagram rcs voice email generic status payments calls ctwa") {
		post(p+"/ch", "{}", valid, 403, "", 4)
	}
	for _, p := range strings.Fields("sendgrid mailgun ses postmark") {
		post("email/ch/"+p, "{}", valid, 403, "", 4)
	}
}
