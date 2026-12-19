package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/msgfy/linktor/internal/adapters/ai/openai"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
)

func TestProbeAndClientResponsesParity(t *testing.T) {
	const apiKey = "sk-test-key"
	cases := []struct {
		name, body          string
		validWithKey        bool
		credentialSensitive bool
	}{
		{"valid partial", `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"par"}]}]}`, true, false},
		{"valid fallback", `{"status":"completed","output_text":"ok"}`, true, false},
		{"failed status", `{"status":"failed","output_text":"x"}`, false, false},
		{"in-band error", `{"error":{"message":"boom"}}`, false, false},
		{"missing output", `{}`, false, false},
		{"duplicate error key", `{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`, false, false},
		{"case-variant duplicate hiding error", `{"error":{"message":"boom"},"Error":null,"output_text":"ok"}`, false, false},
		{"long s duplicate hiding failed status", `{"status":"failed","\u017ftatus":"completed","output_text":"ok"}`, false, false},
		{"Kelvin sign duplicate", `{"status":"completed","output_text":"ok","key":"a","\u212aey":"b"}`, false, false},
		{"Greek final sigma duplicate", `{"output_text":"ok","\u03a3":"a","\u03c2":"b"}`, false, false},
		{"distinct dotted capital I", `{"output_text":"ok","i":"a","\u0130":"b"}`, true, false},
		{"duplicate output_text", `{"output_text":"a","output_text":"b"}`, false, false},
		{"split token", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`, false, true},
		{"reflected token", `{"output_text":"sk-test-key"}`, false, true},
	}
	modes := []struct{ name, apiKey string }{
		{"with key", apiKey},
		{"tokenless", ""},
	}
	for _, mode := range modes {
		for _, tc := range cases {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()

				valid := tc.validWithKey || (mode.apiKey == "" && tc.credentialSensitive)
				probeErr := probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL, mode.apiKey, entity.CustomAPIStyleResponses, "modelo-1")
				client := openai.NewClient(&openai.ClientConfig{
					APIKey: mode.apiKey, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
				})
				resp, clientErr := client.CreateResponse(context.Background(), &openai.ResponsesRequest{Model: "modelo-1"})
				if valid {
					assert.NoError(t, probeErr, "probe must accept valid body")
					assert.NoError(t, clientErr, "inference must accept valid body")
					return
				}
				assert.Error(t, probeErr, "probe must reject invalid body")
				assert.Error(t, clientErr, "inference must reject invalid body")
				assert.Nil(t, resp)
			})
		}
	}
}
