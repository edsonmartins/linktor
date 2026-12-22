package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const validChatProbeResponse = `{"choices":[{"message":{"role":"assistant","content":""}}]}`
const validResponsesProbeResponse = `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":""}]}]}`

func styleJSON(s string) json.RawMessage {
	raw, _ := json.Marshal(s)
	return raw
}

func TestValidate_CustomProbesChosenAPI(t *testing.T) {
	const apiKey = "sk-test-key"
	for _, tc := range []struct {
		style, wantPath, wantMaxKey, probeResponse string
		wantMax                                    int
	}{
		{entity.CustomAPIStyleChatCompletions, "/chat/completions", "max_tokens", validChatProbeResponse, 1},
		{entity.CustomAPIStyleResponses, "/responses", "max_output_tokens", validResponsesProbeResponse, 16},
	} {
		t.Run(tc.style, func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			var probeBody map[string]any
			var probeAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/models" {
					mu.Lock()
					paths = append(paths, r.URL.Path)
					mu.Unlock()
					_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"},{"id":"modelo-2"}]}`))
					return
				}
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				mu.Lock()
				paths = append(paths, r.URL.Path)
				probeBody = body
				probeAuth = r.Header.Get("Authorization")
				mu.Unlock()
				_, _ = w.Write([]byte(tc.probeResponse))
			}))
			defer srv.Close()

			h, _, _, _, _ := newValidateTest(t)
			w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
				BaseURL: srv.URL, APIKey: apiKey, APIStyle: styleJSON(tc.style),
			})
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, []string{"/models", tc.wantPath}, paths)
			assert.Equal(t, "Bearer "+apiKey, probeAuth)
			assert.Equal(t, "modelo-1", probeBody["model"])
			assert.Equal(t, float64(tc.wantMax), probeBody[tc.wantMaxKey])
			if tc.style == entity.CustomAPIStyleResponses {
				store, present := probeBody["store"]
				require.True(t, present, "store must be sent explicitly")
				assert.Equal(t, false, store, "responses probe must send store:false")
			}
		})
	}
}

func TestValidate_CustomRejectsRedactedMarkerAPIKey(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()

	h, _, _, _, _ := newValidateTest(t)
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
		BaseURL: srv.URL, APIKey: entity.RedactedSecret, APIStyle: styleJSON(entity.CustomAPIStyleResponses),
	})
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "custom_api_key must not be the reserved redaction marker")
	assert.Zero(t, hits.Load(), "the reserved marker must not reach the upstream endpoint")
}

func TestValidate_CustomStyleDefaultsFromBotOrChatCompletions(t *testing.T) {
	t.Run("saved custom bot style and credential come from the same bot read", func(t *testing.T) {
		var mu sync.Mutex
		var paths []string
		var getAuth, probeAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/models" {
				mu.Lock()
				paths = append(paths, r.URL.Path)
				getAuth = r.Header.Get("Authorization")
				mu.Unlock()
				_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
				return
			}
			mu.Lock()
			paths = append(paths, r.URL.Path)
			probeAuth = r.Header.Get("Authorization")
			mu.Unlock()
			_, _ = w.Write([]byte(validResponsesProbeResponse))
		}))
		defer srv.Close()

		h, _, _, _, bots := newValidateTest(t)
		bots.Bots["bot-1"] = &entity.Bot{
			ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom,
			Config: entity.BotConfig{
				CustomBaseURL: srv.URL, CustomAPIKey: "sk-stored-custom-key",
				CustomAPIStyle: entity.CustomAPIStyleResponses,
			},
		}
		w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL, BotID: "bot-1"})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, []string{"/models", "/responses"}, paths)
		assert.Equal(t, "Bearer sk-stored-custom-key", getAuth)
		assert.Equal(t, "Bearer sk-stored-custom-key", probeAuth)
	})

	t.Run("no bot defaults to chat_completions", func(t *testing.T) {
		var mu sync.Mutex
		var probePath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/models" {
				_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
				return
			}
			mu.Lock()
			probePath = r.URL.Path
			mu.Unlock()
			_, _ = w.Write([]byte(validChatProbeResponse))
		}))
		defer srv.Close()
		h, _, _, _, _ := newValidateTest(t)
		w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, "/chat/completions", probePath)
	})
}

func TestValidate_CustomStyleNotInheritedFromOtherProvider(t *testing.T) {
	var mu sync.Mutex
	var probePath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
			return
		}
		mu.Lock()
		probePath = r.URL.Path
		mu.Unlock()
		_, _ = w.Write([]byte(validChatProbeResponse))
	}))
	defer srv.Close()
	h, _, _, _, bots := newValidateTest(t)
	bots.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderOpenAI,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL, CustomAPIKey: "sk-dormant-style",
			CustomAPIStyle: entity.CustomAPIStyleResponses,
		},
	}
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL, BotID: "bot-1"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "/chat/completions", probePath, "style from a non-custom bot must not be inherited")
}

func TestValidate_CustomAPIStyleValidation(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()
	h, _, _, _, _ := newValidateTest(t)

	for _, raw := range []json.RawMessage{styleJSON("bogus"), styleJSON(""), json.RawMessage("null"), json.RawMessage("42")} {
		w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL, APIKey: "sk-test-key", APIStyle: raw})
		assert.Equal(t, http.StatusBadRequest, w.Code, "api_style=%s", raw)
		assert.Contains(t, w.Body.String(), "invalid api_style: must be chat_completions or responses")
	}
	for _, raw := range []json.RawMessage{styleJSON(entity.CustomAPIStyleResponses), styleJSON(""), json.RawMessage("null")} {
		w := callValidate(t, h, "openai", ValidateProviderModelsRequest{APIStyle: raw})
		assert.Equal(t, http.StatusBadRequest, w.Code, "api_style=%s", raw)
		assert.Contains(t, w.Body.String(), "api_style is only supported by the custom provider")
	}
	assert.Zero(t, hits.Load(), "invalid api_style must not reach upstream")
}

func TestValidate_CustomProbeFailureIs502(t *testing.T) {
	const secret = "sk-probe-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"` + secret + `"}}`))
	}))
	defer srv.Close()
	h, _, _, _, _ := newValidateTest(t)
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
		BaseURL: srv.URL, APIKey: secret, APIStyle: styleJSON(entity.CustomAPIStyleResponses),
	})
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.Contains(t, w.Body.String(), "custom endpoint returned an unexpected response")
	assert.NotContains(t, w.Body.String(), secret)
}

func TestValidate_CustomProbeInvalidBodyIs502(t *testing.T) {
	const secret = "sk-test-key"
	cases := []struct {
		name, style, probeBody, wantMessage string
	}{
		{"chat empty object", entity.CustomAPIStyleChatCompletions, `{}`, "custom endpoint returned an invalid response"},
		{"chat numeric content", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":{"content":42}}]}`, "custom endpoint returned an invalid response"},
		{"responses empty object", entity.CustomAPIStyleResponses, `{}`, "custom endpoint returned an invalid response"},
		{"responses failed in 200", entity.CustomAPIStyleResponses, `{"status":"failed","output_text":"x"}`, "custom endpoint returned an unexpected response"},
		{"responses error in 200", entity.CustomAPIStyleResponses, `{"error":{"message":"boom"}}`, "custom endpoint returned an unexpected response"},
		{"responses duplicate error key", entity.CustomAPIStyleResponses, `{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`, "custom endpoint returned an invalid response"},
		{"responses case-variant duplicate error key", entity.CustomAPIStyleResponses, `{"error":{"message":"boom"},"Error":null,"output_text":"ok"}`, "custom endpoint returned an invalid response"},
		{"responses output_text missing text", entity.CustomAPIStyleResponses, `{"output":[{"type":"message","content":[{"type":"output_text"}]}]}`, "custom endpoint returned an invalid response"},
		{"responses output_text null text", entity.CustomAPIStyleResponses, `{"output":[{"type":"message","content":[{"type":"output_text","text":null}]}]}`, "custom endpoint returned an invalid response"},
		{"responses null output_text", entity.CustomAPIStyleResponses, `{"output_text":null}`, "custom endpoint returned an invalid response"},
		{"responses split token", entity.CustomAPIStyleResponses, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`, "custom endpoint returned an invalid response"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/models" {
					_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
					return
				}
				_, _ = w.Write([]byte(tc.probeBody))
			}))
			defer srv.Close()
			h, _, _, _, _ := newValidateTest(t)
			w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
				BaseURL: srv.URL, APIKey: secret, APIStyle: styleJSON(tc.style),
			})
			assert.Equal(t, http.StatusBadGateway, w.Code)
			assert.Contains(t, w.Body.String(), tc.wantMessage)
			assert.NotContains(t, w.Body.String(), secret)
		})
	}
}

func TestValidate_CustomEmptyModelsUsesSavedBotModel(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	var probeBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/models" {
			mu.Lock()
			paths = append(paths, r.URL.Path)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		var body map[string]any
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		mu.Lock()
		paths = append(paths, r.URL.Path)
		probeBody = body
		mu.Unlock()
		_, _ = w.Write([]byte(validChatProbeResponse))
	}))
	defer srv.Close()

	h, _, _, _, bots := newValidateTest(t)
	bots.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom, Model: "modelo-salvo",
		Config: entity.BotConfig{CustomBaseURL: srv.URL, CustomAPIKey: "sk-stored-custom-key"},
	}
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL, BotID: "bot-1"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"/models", "/chat/completions"}, paths)
	assert.Equal(t, "modelo-salvo", probeBody["model"], "empty model list falls back to the authorized custom bot's saved model")
	assert.Contains(t, w.Body.String(), `"models":[]`)
}

func TestValidate_CustomEmptyModelsWithoutModelIs502(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	h, _, _, _, bots := newValidateTest(t)
	// A non-custom bot's saved model must not be borrowed to probe custom.
	bots.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderOpenAI, Model: "gpt-4",
		Config: entity.BotConfig{CustomBaseURL: srv.URL, CustomAPIKey: "sk-stored-custom-key"},
	}
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL, BotID: "bot-1"})
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.Contains(t, w.Body.String(), "no model available to validate the custom endpoint")
	assert.Equal(t, int32(1), hits.Load(), "no probe request without a model to probe")
}

func TestValidate_CustomEmptyModelsFallbackWithExplicitKeyAndTokenless(t *testing.T) {
	const apiKey = "sk-test-key"
	for _, tc := range []struct {
		name            string
		apiKey          string
		tokenless       bool
		wantAuth        string
		wantAuthPresent bool
	}{
		{"typed key", apiKey, false, "Bearer " + apiKey, true},
		{"tokenless", "", true, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			var probeBody map[string]any
			var probeAuth string
			var authPresent bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/models" {
					mu.Lock()
					paths = append(paths, r.URL.Path)
					mu.Unlock()
					_, _ = w.Write([]byte(`{"data":[]}`))
					return
				}
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				_, present := r.Header["Authorization"]
				mu.Lock()
				paths = append(paths, r.URL.Path)
				probeBody = body
				probeAuth = r.Header.Get("Authorization")
				authPresent = present
				mu.Unlock()
				_, _ = w.Write([]byte(validResponsesProbeResponse))
			}))
			defer srv.Close()

			h, _, _, _, bots := newValidateTest(t)
			bots.Bots["bot-1"] = &entity.Bot{
				ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom, Model: "modelo-salvo",
				Config: entity.BotConfig{
					CustomBaseURL: srv.URL, CustomAPIKey: "sk-stored-custom-key",
					CustomAPIStyle: entity.CustomAPIStyleResponses,
				},
			}
			w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
				BaseURL: srv.URL, APIKey: tc.apiKey, Tokenless: tc.tokenless, BotID: "bot-1",
			})
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			mu.Lock()
			defer mu.Unlock()
			// The authorized bot still supplies the saved model and style; the
			// credential choice is independent (explicit key wins, tokenless
			// sends no Authorization).
			assert.Equal(t, []string{"/models", "/responses"}, paths)
			assert.Equal(t, "modelo-salvo", probeBody["model"])
			assert.Equal(t, tc.wantAuthPresent, authPresent)
			assert.Equal(t, tc.wantAuth, probeAuth)
		})
	}
}

type validateBotLookupRepo struct {
	*mockBotRepository
	find func(context.Context, string) (*entity.Bot, error)
}

func (r *validateBotLookupRepo) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	return r.find(ctx, id)
}

func TestValidate_CustomDeadlineExhaustionIs502(t *testing.T) {
	oldTimeout := customValidationTimeout
	customValidationTimeout = time.Second
	t.Cleanup(func() { customValidationTimeout = oldTimeout })

	// Each stage would finish in its own timeout. Lookup + GET fit within
	// the shared timeout, but all three together do not (350 + 350 + 500 ms).
	const stageDelay = 350 * time.Millisecond
	var modelsResponded, probeStarted, probeResponded atomic.Bool
	probeCanceled := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			time.Sleep(stageDelay)
			w.Header().Set("Content-Type", "application/json")
			_, err := w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
			modelsResponded.Store(err == nil)
		case r.Method == http.MethodPost && r.URL.Path == "/chat/completions":
			// Drain the request so net/http can observe the peer disconnect.
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				return
			}
			probeStarted.Store(true)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, validChatProbeResponse[:1])
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				probeCanceled <- struct{}{}
			case <-time.After(500 * time.Millisecond):
				probeResponded.Store(true)
				_, _ = io.WriteString(w, validChatProbeResponse[1:])
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	h, _, _, _, bots := newValidateTest(t)
	bots.Bots["bot-1"] = &entity.Bot{ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom}
	repo := &validateBotLookupRepo{mockBotRepository: bots, find: func(ctx context.Context, id string) (*entity.Bot, error) {
		time.Sleep(stageDelay)
		return bots.FindByID(ctx, id)
	}}
	h.botService = service.NewBotService(repo, nil, nil, nil, nil, nil)

	start := time.Now()
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
		BaseURL: srv.URL, APIKey: "sk-test-key", BotID: "bot-1", APIStyle: styleJSON(entity.CustomAPIStyleChatCompletions),
	})
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "custom validation timed out or was canceled")
	assert.Less(t, time.Since(start), 3*time.Second, "the 10s probe timeout must not fire")
	assert.True(t, modelsResponded.Load(), "GET /models must return the model list")
	assert.True(t, probeStarted.Load(), "the probe must start before the shared deadline")
	select {
	case <-probeCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("the upstream probe did not observe request cancellation")
	}
	assert.False(t, probeResponded.Load(), "the probe must be canceled before completing its body")
}

func TestValidate_CustomModelsDeadlineStopsBeforeProbe(t *testing.T) {
	oldTimeout := customValidationTimeout
	customValidationTimeout = 500 * time.Millisecond
	t.Cleanup(func() { customValidationTimeout = oldTimeout })

	var modelsHits, probeHits atomic.Int32
	modelsCanceled := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			modelsHits.Add(1)
			select {
			case <-r.Context().Done():
				modelsCanceled <- struct{}{}
			case <-time.After(2 * time.Second):
				// Unblock even if GET used the original context. In that
				// case it would get a valid list, but miss the assertion
				// below that the GET itself observed cancellation.
				_, _ = io.WriteString(w, `{"data":[{"id":"modelo-1"}]}`)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/chat/completions":
			probeHits.Add(1)
			_, _ = io.WriteString(w, validChatProbeResponse)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	h, _, _, _, _ := newValidateTest(t)
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
		BaseURL: srv.URL, APIKey: "sk-test-key", APIStyle: styleJSON(entity.CustomAPIStyleChatCompletions),
	})
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "custom validation timed out or was canceled")
	assert.Equal(t, int32(1), modelsHits.Load(), "GET /models must start")
	select {
	case <-modelsCanceled:
	case <-time.After(2 * time.Second):
		t.Error("GET /models did not observe the shared deadline")
	}
	assert.Zero(t, probeHits.Load(), "the server must not receive a probe after the GET exhausts the deadline")
}

func TestValidate_CustomResolverContextErrorIs502(t *testing.T) {
	oldTimeout := customValidationTimeout
	customValidationTimeout = 100 * time.Millisecond
	t.Cleanup(func() { customValidationTimeout = oldTimeout })

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"deadline", context.DeadlineExceeded},
		{"canceled", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var upstreamHits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamHits.Add(1)
				http.NotFound(w, r)
			}))
			defer srv.Close()

			h, _, _, _, bots := newValidateTest(t)
			repo := &validateBotLookupRepo{mockBotRepository: bots, find: func(ctx context.Context, _ string) (*entity.Bot, error) {
				cause := tc.err
				if cause == context.DeadlineExceeded {
					select {
					case <-ctx.Done():
						require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
						cause = ctx.Err()
					case <-time.After(2 * time.Second):
						t.Fatal("the bot lookup did not receive the validation deadline")
					}
				}
				// Match BotRepository.FindByID wrapping a database error.
				return nil, errors.Wrap(cause, errors.ErrCodeInternal, "failed to find bot")
			}}
			h.botService = service.NewBotService(repo, nil, nil, nil, nil, nil)

			w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
				BaseURL: srv.URL, APIKey: "sk-test-key", BotID: "bot-1",
			})
			assert.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "custom validation timed out or was canceled")
			assert.NotContains(t, w.Body.String(), "failed to find bot")
			assert.Zero(t, upstreamHits.Load(), "a failed lookup must stop before GET /models")
		})
	}
}

func TestValidate_CustomLateCancellationAfterValidProbeIs502(t *testing.T) {
	// The wall-clock window between a fully-read valid probe and the
	// post-read checks is CPU-only, so wall-clock cannot land the deadline
	// there deterministically. The probe mock closes probeServed BEFORE
	// writing the full valid response, and the validationCtxExpired override
	// reports expiry only after that signal: every I/O succeeds (the probe
	// body is read completely), the checks after the probe read observe the
	// expired state, and the pre-200 guard must turn it into a sanitized 502.
	// Without the post-probe/pre-200 guard the handler would return 200.
	probeServed := make(chan struct{})
	var probeServedOnce sync.Once
	oldExpired := validationCtxExpired
	validationCtxExpired = func(context.Context) error {
		select {
		case <-probeServed:
			return context.DeadlineExceeded
		default:
			return nil
		}
	}
	t.Cleanup(func() { validationCtxExpired = oldExpired })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"modelo-1"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/chat/completions":
			probeServedOnce.Do(func() { close(probeServed) })
			_, _ = io.WriteString(w, validChatProbeResponse)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	h, _, _, _, _ := newValidateTest(t)
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
		BaseURL: srv.URL, APIKey: "sk-test-key", APIStyle: styleJSON(entity.CustomAPIStyleChatCompletions),
	})
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "custom validation timed out or was canceled")
}
