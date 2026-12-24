package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/adapters/ai/upstreamerr"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupCustomModelsTest(t *testing.T) (*BotHandler, *mockBotRepository) {
	t.Helper()
	handler, botRepo, _ := setupBotTest(t)
	handler.egressPolicy = egress.Policy{AllowLocal: true}
	return handler, botRepo
}

func decodeCustomModels(t *testing.T, body []byte) []customModel {
	t.Helper()
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Models []customModel `json:"models"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &resp))
	require.True(t, resp.Success)
	return resp.Data.Models
}

func TestBotHandler_CustomModels_Success(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"},{"id":"modelo-2"}]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  "sk-test-key",
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "/models", gotPath)
	assert.Equal(t, "Bearer sk-test-key", gotAuth)
	models := decodeCustomModels(t, w.Body.Bytes())
	require.Len(t, models, 2)
	assert.Equal(t, "modelo-1", models[0].ID)
	assert.Equal(t, "modelo-2", models[1].ID)
}

func TestBotHandler_CustomModels_NoTokenSendsNoAuthHeader(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL + "/v1/",
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "/v1/models", gotPath)
	assert.Empty(t, gotAuth)
	models := decodeCustomModels(t, w.Body.Bytes())
	require.NotNil(t, models)
	assert.Empty(t, models)
}

func TestBotHandler_CustomModels_UpstreamErrorDoesNotReflectToken(t *testing.T) {
	const secret = "sk-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"bad key ` + secret + `"}}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	assert.Equal(t, http.StatusBadGateway, w.Code)
	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(t, "custom endpoint returned HTTP 401: bad key [redacted]", resp.Error.Message)
	assert.NotContains(t, w.Body.String(), secret)
}

func TestBotHandler_CustomModels_ErrorDetail(t *testing.T) {
	const secret = "sk-secret-token"
	overLimitBody := `{"reason":"\u0073k-secret-token","padding":"` + strings.Repeat("x", upstreamerr.MaxErrorBodyBytes) + `"}`
	atLimitBody := `{"reason":"` + strings.Repeat("x", upstreamerr.MaxErrorBodyBytes-len(`{"reason":""}`)) + `"}`
	cases := []struct {
		name        string
		status      int
		body        string
		wantMessage string
		notContains []string
	}{
		{
			name:        "upstream invalid API key message",
			status:      http.StatusUnauthorized,
			body:        `{"error":{"message":"Invalid API key provided.","type":"invalid_request_error","param":null,"code":"invalid_api_key"}}`,
			wantMessage: "custom endpoint returned HTTP 401: Invalid API key provided.",
		},
		{
			name:        "trims trailing token prefix only once",
			status:      http.StatusUnauthorized,
			body:        `{"error":{"message":"Access"}}`,
			wantMessage: "custom endpoint returned HTTP 401: Acces",
		},
		{
			name:        "error string",
			status:      http.StatusBadRequest,
			body:        `{"error":"model not found"}`,
			wantMessage: "custom endpoint returned HTTP 400: model not found",
		},
		{
			name:        "top-level message",
			status:      http.StatusNotFound,
			body:        `{"message":"no such endpoint"}`,
			wantMessage: "custom endpoint returned HTTP 404: no such endpoint",
		},
		{
			name:        "top-level detail",
			status:      http.StatusForbidden,
			body:        `{"detail":"forbidden"}`,
			wantMessage: "custom endpoint returned HTTP 403: forbidden",
		},
		{
			name:        "incompatible sibling field does not discard error message",
			status:      http.StatusUnauthorized,
			body:        `{"error":{"message":"Unauthorized"},"detail":[]}`,
			wantMessage: "custom endpoint returned HTTP 401: Unauthorized",
		},
		{
			name:        "json without message fields uses raw body",
			status:      http.StatusServiceUnavailable,
			body:        `{"status":"down"}`,
			wantMessage: `custom endpoint returned HTTP 503: {"status":"down"}`,
		},
		{
			name:        "empty body shows only status",
			status:      http.StatusInternalServerError,
			body:        "",
			wantMessage: "custom endpoint returned HTTP 500",
		},
		{
			name:        "blank body shows only status",
			status:      http.StatusBadGateway,
			body:        " \n\t ",
			wantMessage: "custom endpoint returned HTTP 502",
		},
		{
			name:        "non-JSON body is redacted and truncated",
			status:      http.StatusInternalServerError,
			body:        "token " + secret + " " + strings.Repeat("x", 600),
			wantMessage: "custom endpoint returned HTTP 500: token [redacted] " + strings.Repeat("x", 495),
		},
		{
			name:        "URL-encoded token in message omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"error":{"message":"bad key %73k-secret-token"}}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, "%73k-secret-token"},
		},
		{
			name:        "URL-encoded token after truncation point omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"error":{"message":"` + strings.Repeat("x", 496) + `%73k-secret-token"}}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, "%73k-secret-toke"},
		},
		{
			name:        "percent-u encoded token omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"error":{"message":"bad %u0073k-secret-token"}}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, "%u0073k-secret-token"},
		},
		{
			name:        "HTML entity encoded token omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"error":{"message":"bad &#115;k-secret-token"}}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, "&#115;k-secret-token"},
		},
		{
			name:        "URL-encoded JSON unicode escape omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"%5Cu0073k-secret-token"}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, "%5Cu0073k-secret-token"},
		},
		{
			name:        "double URL-encoded JSON unicode escape omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"%255Cu0073k-secret-token"}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, "%255Cu0073k-secret-token", "%5Cu0073k-secret-token"},
		},
		{
			name:        "invalid percent sign with URL-encoded JSON unicode escape omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"100% %5Cu0073k-secret-token"}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, "%5Cu0073k-secret-token"},
		},
		{
			name:        "escaped token in complete JSON fallback omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"\u0073k-secret-token"}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, `\u0073k-secret-token`},
		},
		{
			name:        "escaped token in invalid JSON fallback omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"\u0073k-secret-token"`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, `\u0073k-secret-token`},
		},
		{
			name:        "invalid high surrogate before escaped token omits detail",
			status:      http.StatusUnauthorized,
			body:        `{"reason":"\uD800\u0073k-secret-token"}`,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, `\u0073k-secret-token`},
		},
		{
			name:        "body over 8 KiB with escaped token omits detail",
			status:      http.StatusUnauthorized,
			body:        overLimitBody,
			wantMessage: "custom endpoint returned HTTP 401",
			notContains: []string{secret, `\u0073k-secret-token`},
		},
		{
			name:        "body over 8 KiB without token omits detail",
			status:      http.StatusInternalServerError,
			body:        `{"padding":"` + strings.Repeat("x", upstreamerr.MaxErrorBodyBytes) + `"}`,
			wantMessage: "custom endpoint returned HTTP 500",
		},
		{
			name:        "body exactly 8 KiB without token omits detail",
			status:      http.StatusInternalServerError,
			body:        atLimitBody,
			wantMessage: "custom endpoint returned HTTP 500",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			handler, _ := setupCustomModelsTest(t)
			w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
				BaseURL: srv.URL,
				APIKey:  secret,
			})
			c.Set("tenant_id", "tenant-1")

			handler.CustomModels(c)

			assert.Equal(t, http.StatusBadGateway, w.Code)
			var resp struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.Equal(t, tc.wantMessage, resp.Error.Message)
			assert.NotContains(t, w.Body.String(), secret)
			for _, forbidden := range tc.notContains {
				assert.NotContains(t, w.Body.String(), forbidden)
			}
		})
	}
}

func TestBotHandler_CustomModels_ErrorDetailTokenAfterTruncation(t *testing.T) {
	body := strings.Repeat("x", 12) + " sk-\x80-token " + strings.Repeat("y", 500)
	assertInvalidUTF8TokenWithheld(t, body)
}

func TestBotHandler_CustomModels_ErrorDetailInvalidUTF8WithoutTruncation(t *testing.T) {
	assertInvalidUTF8TokenWithheld(t, "bad sk-\x80-token")
}

func assertInvalidUTF8TokenWithheld(t *testing.T, body string) {
	t.Helper()
	const apiKey = "sk-\uFFFD-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  apiKey,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	require.Equal(t, http.StatusBadGateway, w.Code)
	require.True(t, utf8.Valid(w.Body.Bytes()))
	assert.NotContains(t, w.Body.String(), apiKey)
	assert.NotContains(t, w.Body.String(), "sk-\x80-token")
	assert.NotContains(t, w.Body.String(), `sk-\ufffd-token`)
	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Equal(t, "custom endpoint returned HTTP 401", resp.Error.Message)
}

func TestLenientPercentDecode_UnicodeEscapes(t *testing.T) {
	cases := map[string]string{
		"%73k":             "sk",
		"%u0073k":          "sk",
		"%U0073k":          "sk",
		"sk-%uD83D%uDE00x": "sk-😀x",
		"bad %u00zz %73":   "bad %u00zz s",
		"lone %uD83D %73":  "lone %uD83D s",
	}
	for input, want := range cases {
		assert.Equal(t, want, lenientPercentDecode(input), input)
	}
}

func TestBotHandler_CustomModels_ErrorDetailSurrogatePair(t *testing.T) {
	// "sk-😀" is 7 bytes and would be rejected by ValidateCustomAPIKeyInput
	// (minimum 8 bytes) before reaching upstream; "sk-😀x" keeps the UTF-16
	// surrogate pair while using the APIKey path.
	const secret = "sk-😀x"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"reason":"sk-\uD83D\uDE00x"}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	assert.Equal(t, http.StatusBadGateway, w.Code)
	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "custom endpoint returned HTTP 401", resp.Error.Message)
	assert.NotContains(t, w.Body.String(), secret)
	assert.NotContains(t, w.Body.String(), `\uD83D\uDE00`)
}

func TestBotHandler_CustomModels_ErrorDetailPartiallyEscapedSlash(t *testing.T) {
	const secret = "sk-ab/cd/ef"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"reason":"sk-ab\/cd/ef"}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	assert.Equal(t, http.StatusBadGateway, w.Code)
	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "custom endpoint returned HTTP 401", resp.Error.Message)
	assert.NotContains(t, w.Body.String(), secret)
	assert.NotContains(t, w.Body.String(), `sk-ab\/cd/ef`)
}

func TestBotHandler_CustomModels_FiltersTokenFromModelIDs(t *testing.T) {
	const secret = "sk-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"` + secret + `-model"},{"id":"modelo-1"}]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret,
	})
	c.Set("tenant_id", "tenant-1")

	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), secret)
	models := decodeCustomModels(t, w.Body.Bytes())
	require.Len(t, models, 1)
	assert.Equal(t, "modelo-1", models[0].ID)
}

func TestBotHandler_CustomModels_TrimsTrailingAPIKeyWhitespace(t *testing.T) {
	const secret = "sk-trailing-secret"
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		reflected := strings.TrimPrefix(gotAuth, "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"id": reflected + "-model"}, {"id": "modelo-1"}},
		})
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  secret + " \t",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "Bearer "+secret, gotAuth)
	assert.NotContains(t, w.Body.String(), secret)
	models := decodeCustomModels(t, w.Body.Bytes())
	require.Len(t, models, 1)
	assert.Equal(t, "modelo-1", models[0].ID)
}

func TestBotHandler_CustomModels_FiltersIDsOverModelColumnLimit(t *testing.T) {
	okID := strings.Repeat("a", entity.MaxBotModelLength)
	longID := strings.Repeat("b", entity.MaxBotModelLength+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"id": okID}, {"id": longID}},
		})
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{BaseURL: srv.URL})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)

	require.Equal(t, http.StatusOK, w.Code)
	models := decodeCustomModels(t, w.Body.Bytes())
	require.Len(t, models, 1)
	assert.Equal(t, okID, models[0].ID)
}

func TestBotHandler_CustomModels_UnavailableStoredCredentialRejected(t *testing.T) {
	var hits atomic.Int32
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()

	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID:       "bot-1",
		TenantID: "tenant-1",
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL:           srv.URL + "/v1",
			CustomAPIKeyUnavailable: true,
		},
	}

	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL + "/v1",
		BotID:   "bot-1",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Zero(t, hits.Load(), "unavailable stored credential must not trigger an unauthenticated call")
	assert.Contains(t, w.Body.String(), "unavailable")

	// Supplying a new key still allows discovery explicitly.
	w, c = newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL + "/v1",
		BotID:   "bot-1",
		APIKey:  "sk-new-key",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, int32(1), hits.Load())
	assert.Equal(t, "Bearer sk-new-key", gotAuth)
}

func TestBotHandler_CustomModels_InvalidURL(t *testing.T) {
	handler, _ := setupCustomModelsTest(t)
	invalid := []string{
		"not-a-url",
		"ftp://api.exemplo.com",
		"",
		"https://user:pass@api.exemplo.com/v1",
		"https://api.exemplo.com/v1?x=1",
		"https://api.exemplo.com/v1#frag",
	}
	for _, baseURL := range invalid {
		w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{BaseURL: baseURL})
		c.Set("tenant_id", "tenant-1")
		handler.CustomModels(c)
		assert.Equal(t, http.StatusBadRequest, w.Code, "base_url %q should be rejected", baseURL)
	}
}

func TestBotHandler_CustomModels_BotIDUsesStoredTokenOnlyForSameDestination(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()

	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID:       "bot-1",
		TenantID: "tenant-1",
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL + "/v1",
			CustomAPIKey:  "sk-stored",
		},
	}

	// Same destination after normalization (trailing slash) uses the stored key.
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL + "/v1/",
		BotID:   "bot-1",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "Bearer sk-stored", gotAuth)

	// A different destination without new credential is rejected without any call.
	var altHits atomic.Int32
	alt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		altHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer alt.Close()
	w, c = newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: alt.URL + "/v1",
		BotID:   "bot-1",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.NotContains(t, w.Body.String(), "sk-stored")
	assert.Zero(t, altHits.Load())

	// Explicit tokenless on another destination sends no Authorization header.
	var otherAuth string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m2"}]}`))
	}))
	defer other.Close()
	w, c = newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL:   other.URL + "/v1",
		BotID:     "bot-1",
		Tokenless: true,
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, otherAuth)
}

func TestBotHandler_CustomModels_BotIDRequiresBotsScope(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()

	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID:       "bot-1",
		TenantID: "tenant-1",
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL,
			CustomAPIKey:  "sk-stored",
		},
	}

	t.Run("ai:use alone is refused", func(t *testing.T) {
		w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
			BaseURL: srv.URL,
			BotID:   "bot-1",
		})
		c.Set("tenant_id", "tenant-1")
		c.Set(middleware.ScopesKey, []string{middleware.ScopeAiUse})
		handler.CustomModels(c)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Zero(t, hits)
	})

	t.Run("bots:read allows stored token", func(t *testing.T) {
		w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
			BaseURL: srv.URL,
			BotID:   "bot-1",
		})
		c.Set("tenant_id", "tenant-1")
		c.Set(middleware.ScopesKey, []string{middleware.ScopeAiUse, middleware.ScopeBotsRead})
		handler.CustomModels(c)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, 1, hits)
	})
}

func TestBotHandler_CustomModels_TokenlessAndAPIKeyConflict(t *testing.T) {
	handler, _ := setupCustomModelsTest(t)
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL:   "https://api.exemplo.com/v1",
		APIKey:    "sk-test-key",
		Tokenless: true,
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestBotHandler_Create_CustomRedactsToken(t *testing.T) {
	handler, botRepo, _ := setupBotTest(t)

	body := CreateBotRequest{
		Name:          "Custom Bot",
		Type:          "ai",
		Provider:      "custom",
		Model:         "modelo-1",
		CustomBaseURL: "https://api.exemplo.com/v1/",
		CustomAPIKey:  "sk-super-secret",
	}

	w, c := newTestContext(http.MethodPost, "/bots", body)
	c.Set("tenant_id", "tenant-1")

	handler.Create(c)

	require.Equal(t, http.StatusCreated, w.Code)
	assert.NotContains(t, w.Body.String(), "sk-super-secret")
	assert.Contains(t, w.Body.String(), entity.RedactedSecret)

	// The stored bot keeps the real token (redaction happens at serialization)
	// and the base URL is normalized.
	var stored *entity.Bot
	for _, b := range botRepo.Bots {
		stored = b
	}
	require.NotNil(t, stored)
	assert.Equal(t, "sk-super-secret", stored.Config.CustomAPIKey)
	assert.Equal(t, "https://api.exemplo.com/v1", stored.Config.CustomBaseURL)
}

func TestBotHandler_ModelOverColumnLimitRejectedWith400(t *testing.T) {
	longModel := strings.Repeat("m", entity.MaxBotModelLength+1)

	t.Run("create", func(t *testing.T) {
		handler, botRepo, _ := setupBotTest(t)
		w, c := newTestContext(http.MethodPost, "/bots", CreateBotRequest{
			Name: "Bot", Type: "ai", Provider: "openai", Model: longModel,
		})
		c.Set("tenant_id", "tenant-1")
		handler.Create(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Empty(t, botRepo.Bots)
	})

	t.Run("update", func(t *testing.T) {
		handler, botRepo, _ := setupBotTest(t)
		bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		botRepo.Bots["bot-1"] = bot
		model := longModel
		w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{Model: &model})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.Update(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, "gpt-4", botRepo.Bots["bot-1"].Model)
	})

	t.Run("update config", func(t *testing.T) {
		handler, botRepo, _ := setupBotTest(t)
		bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		botRepo.Bots["bot-1"] = bot
		model := longModel
		w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{Model: &model})
		c.Set("tenant_id", "tenant-1")
		c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
		handler.UpdateConfig(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, "gpt-4", botRepo.Bots["bot-1"].Model)
	})
}

func TestBotHandler_CustomModels_RejectsBlankAPIKey(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()

	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID:       "bot-1",
		TenantID: "tenant-1",
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL:           srv.URL + "/v1",
			CustomAPIKeyUnavailable: true,
		},
	}

	cases := []struct {
		name string
		req  CustomModelsRequest
	}{
		{name: "direct", req: CustomModelsRequest{BaseURL: srv.URL + "/v1", APIKey: " \t"}},
		{name: "bot unavailable", req: CustomModelsRequest{BaseURL: srv.URL + "/v1", BotID: "bot-1", APIKey: "\t"}},
		{name: "bot unavailable destination change", req: CustomModelsRequest{BaseURL: srv.URL + "/v2", BotID: "bot-1", APIKey: " "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, c := newTestContext(http.MethodPost, "/ai/custom-models", tc.req)
			c.Set("tenant_id", "tenant-1")
			handler.CustomModels(c)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Zero(t, hits.Load(), "blank api_key must not trigger an HTTP call")
		})
	}

	t.Run("legacy stored whitespace key rejected", func(t *testing.T) {
		legacy := *botRepo.Bots["bot-1"]
		legacy.Config.CustomAPIKey = " \t"
		legacy.Config.CustomAPIKeyUnavailable = false
		botRepo.Bots["bot-1"] = &legacy

		w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
			BaseURL: srv.URL + "/v1",
			BotID:   "bot-1",
		})
		c.Set("tenant_id", "tenant-1")
		handler.CustomModels(c)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Zero(t, hits.Load(), "blank stored key must not trigger an unauthenticated call")
	})
}

func TestBotHandler_CustomModels_RejectsShortExplicitAPIKey(t *testing.T) {
	var hits atomic.Int32
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
	}))
	defer srv.Close()

	handler, _ := setupCustomModelsTest(t)
	shortKeys := []string{"sk-1", "1234567", "sk-1234 \t"} // below 8 bytes after normalization
	for _, key := range shortKeys {
		t.Run(fmt.Sprintf("%q", key), func(t *testing.T) {
			w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
				BaseURL: srv.URL,
				APIKey:  key,
			})
			c.Set("tenant_id", "tenant-1")
			handler.CustomModels(c)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.NotContains(t, w.Body.String(), key)
			assert.Zero(t, hits.Load(), "short api_key must not trigger an HTTP call")
		})
	}

	// Exactly 8 bytes after trimming trailing whitespace is accepted and sent
	// normalized (trimmed), the same credential the save path accepts.
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL,
		APIKey:  "sk-12345 \t",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, int32(1), hits.Load())
	assert.Equal(t, "Bearer sk-12345", gotAuth)
}

func TestBotHandler_CustomModels_BotIDDoesNotRevalidateLegacyShortToken(t *testing.T) {
	const legacyToken = "sk-old" // 6 bytes: shorter than the save minimum
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
	}))
	defer srv.Close()

	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID:       "bot-1",
		TenantID: "tenant-1",
		Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL + "/v1",
			CustomAPIKey:  legacyToken,
		},
	}

	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{
		BaseURL: srv.URL + "/v1/",
		BotID:   "bot-1",
	})
	c.Set("tenant_id", "tenant-1")
	handler.CustomModels(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "Bearer "+legacyToken, gotAuth)
	models := decodeCustomModels(t, w.Body.Bytes())
	require.Len(t, models, 1)
	assert.Equal(t, "modelo-1", models[0].ID)
}
