package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// v6riServer serves one fixed status/body for any GET and counts arrivals, so
// a test can prove a URL was never fetched or was fetched exactly once.
type v6riServer struct {
	mu     sync.Mutex
	gets   int
	status int
	body   []byte
	srv    *httptest.Server
}

func newV6RIServer(status int, body []byte) *v6riServer {
	s := &v6riServer{status: status, body: body}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		s.gets++
		s.mu.Unlock()
		if s.status != http.StatusOK {
			w.WriteHeader(s.status)
		}
		_, _ = w.Write(s.body)
	}))
	return s
}

func (s *v6riServer) close() { s.srv.Close() }

func (s *v6riServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

func v6riProvider(baseURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              "sk-v6ri-credential",
		BaseURL:             baseURL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
	})
}

func v6riCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// v6riPayload returns n deterministic bytes.
func v6riPayload(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('a' + i%26)
	}
	return b
}

func v6riAtt(kind, mime, filename, url string, sizeBytes int64) service.MediaAttachment {
	return service.MediaAttachment{
		ID:        "v6ri_id_local",
		Type:      kind,
		MimeType:  mime,
		Filename:  filename,
		URL:       url,
		SizeBytes: sizeBytes,
	}
}

// v6riPartObject marshals the mapped part and decodes it as a JSON object:
// the contract is the wire JSON, never the concrete Go type (R2). Exact-map
// comparison also pins that inapplicable fields and local ids are omitted.
func v6riPartObject(t *testing.T, part any) map[string]any {
	t.Helper()
	require.NotNil(t, part, "deve haver parte")
	raw, err := json.Marshal(part)
	require.NoError(t, err, "parte deve serializar")
	var obj map[string]any
	require.NoError(t, json.Unmarshal(raw, &obj), "parte deve ser objeto JSON: %s", raw)
	return obj
}

// TestV6ResponsesInput pins the Responses input matrix (R4 → A1): image and
// document go as validated URLs without a GET — document with a safe filename,
// including non-PDF; audio is downloaded and inlined as a data URL within
// media.ResponsesAudioMaxBytes encoded (prefix included), with the canonical
// format.type object; video, unaccepted audio MIME and empty download produce
// no part and do not debit balance.
func TestV6ResponsesInput(t *testing.T) {
	req := &service.CompletionRequest{
		Model: "v6ri-modelo",
		Messages: []service.Message{{
			Role:    "user",
			Content: "descreva o anexo",
		}},
	}

	t.Run("imagem_url_sem_get", func(t *testing.T) {
		srv := newV6RIServer(http.StatusOK, v6riPayload(64))
		defer srv.close()
		p := v6riProvider(srv.srv.URL + "/v1/")

		for _, sizeBytes := range []int64{0, 4096} {
			att := v6riAtt("image", "image/png", "foto.png", srv.srv.URL+"/foto.png", sizeBytes)
			part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
			require.Empty(t, reason)
			assert.Zero(t, accepted, "parte por URL não debita saldo")
			assert.Equal(t, map[string]any{
				"type":      "input_image",
				"image_url": att.URL,
			}, v6riPartObject(t, part), "SizeBytes=%d", sizeBytes)
		}
		assert.Zero(t, srv.count(), "imagem em Responses nunca é baixada")
	})

	t.Run("documento_url_sem_get", func(t *testing.T) {
		srv := newV6RIServer(http.StatusOK, v6riPayload(64))
		defer srv.close()
		p := v6riProvider(srv.srv.URL + "/v1/")

		cases := []struct{ name, mime, filename, wantFilename string }{
			{"pdf", "application/pdf", "relatório final.pdf", "relatório final.pdf"},
			{"nao_pdf", "application/zip", "arquivo.zip", "arquivo.zip"},
			{"nome_insonegro", "application/pdf", "../a b;.pdf", media.SafeFilename("../a b;.pdf")},
		}
		for _, tc := range cases {
			att := v6riAtt("document", tc.mime, tc.filename, srv.srv.URL+"/"+tc.name+".dat", 0)
			part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
			require.Empty(t, reason, tc.name)
			assert.Zero(t, accepted, tc.name)
			assert.Equal(t, map[string]any{
				"type":     "input_file",
				"file_url": att.URL,
				"filename": tc.wantFilename,
			}, v6riPartObject(t, part), tc.name)
		}

		// Sem nome declarável o documento ainda ganha filename seguro por
		// extensão F0; a extensão é a única forma do fallback que o plano fixa.
		att := v6riAtt("document", "application/pdf", "", srv.srv.URL+"/fallback.dat", 0)
		part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
		require.Empty(t, reason, "fallback")
		assert.Zero(t, accepted, "fallback")
		obj := v6riPartObject(t, part)
		assert.Equal(t, "input_file", obj["type"], "fallback")
		assert.Equal(t, att.URL, obj["file_url"], "fallback")
		filename, ok := obj["filename"].(string)
		require.True(t, ok, "fallback: filename deve ser string")
		assert.NotEmpty(t, filename, "fallback: filename não pode ser vazio")
		assert.True(t, strings.HasSuffix(filename, ".pdf"), "fallback usa a extensão F0: %q", filename)

		assert.Zero(t, srv.count(), "documento em Responses nunca é baixado")
	})

	t.Run("audio_matriz", func(t *testing.T) {
		payload := v6riPayload(62) // 62 bytes exercita o padding do base64 padrão
		cases := []struct{ declared, canonical string }{
			{"audio/wav", "audio/wav"},
			{"audio/x-wav", "audio/wav"},
			{"audio/mpeg", "audio/mpeg"},
			{"audio/mp3", "audio/mpeg"},
			{"audio/mp4", "audio/mp4"},
			{"audio/webm", "audio/webm"},
			{"audio/ogg", "audio/ogg"},
			{"Audio/Wav; codecs=PCM", "audio/wav"},
			{"audio/ogg; codecs=opus", "audio/ogg"},
			{"AUDIO/MPEG", "audio/mpeg"},
		}
		for _, tc := range cases {
			t.Run(tc.declared, func(t *testing.T) {
				srv := newV6RIServer(http.StatusOK, payload)
				defer srv.close()
				p := v6riProvider(srv.srv.URL + "/v1/")

				att := v6riAtt("audio", tc.declared, "audio.dat", srv.srv.URL+"/audio.dat", 0)
				part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
				require.Empty(t, reason)
				assert.Equal(t, len(payload), accepted, "áudio inline debita os bytes reais do GET")

				prefix := "data:" + tc.canonical + ";base64,"
				obj := v6riPartObject(t, part)
				audioURL, ok := obj["audio_url"].(string)
				require.True(t, ok, "audio_url deve ser string")
				assert.True(t, strings.HasPrefix(audioURL, prefix), "prefixo data URL canônico: %q", audioURL)
				decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(audioURL, prefix))
				require.NoError(t, err, "audio_url deve ser base64 padrão")
				assert.Equal(t, payload, decoded, "audio_url decodifica para os bytes do GET")

				assert.Equal(t, map[string]any{
					"type":      "input_audio",
					"audio_url": prefix + base64.StdEncoding.EncodeToString(payload),
					"format":    map[string]any{"type": tc.canonical},
				}, obj)
				assert.Equal(t, 1, srv.count(), "um GET por áudio")
			})
		}
	})

	t.Run("audio_limite_50mib", func(t *testing.T) {
		const prefix = "data:audio/wav;base64,"
		maxRaw := 3 * ((media.ResponsesAudioMaxBytes - len(prefix)) / 4)

		// O teto vale sobre o URL codificado, prefixo incluso: maxRaw é o
		// maior bruto que cabe; +1 byte excede.
		require.LessOrEqual(t, len(prefix)+base64.StdEncoding.EncodedLen(maxRaw), media.ResponsesAudioMaxBytes)
		require.Greater(t, len(prefix)+base64.StdEncoding.EncodedLen(maxRaw+1), media.ResponsesAudioMaxBytes)
		assert.Equal(t, media.ResponsesAudioMaxBytes-2, len(prefix)+base64.StdEncoding.EncodedLen(maxRaw),
			"maxRaw é o maior tamanho bruto que cabe")

		big := v6riPayload(maxRaw)
		srvFits := newV6RIServer(http.StatusOK, big)
		defer srvFits.close()
		srvOver := newV6RIServer(http.StatusOK, v6riPayload(maxRaw+1))
		defer srvOver.close()
		p := v6riProvider(srvFits.srv.URL + "/v1/")

		// Tamanho desconhecido (SizeBytes=0): o veredito vem do comprimento
		// real depois do GET.
		att := v6riAtt("audio", "audio/wav", "audio.wav", srvFits.srv.URL+"/audio.wav", 0)
		part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
		require.Empty(t, reason)
		assert.Equal(t, maxRaw, accepted)
		assert.Equal(t, 1, srvFits.count())
		obj := v6riPartObject(t, part)
		assert.Equal(t, "input_audio", obj["type"])
		audioURL, ok := obj["audio_url"].(string)
		require.True(t, ok)
		assert.True(t, strings.HasPrefix(audioURL, prefix))
		assert.LessOrEqual(t, len(audioURL), media.ResponsesAudioMaxBytes, "audio_url codificado cabe em 50 MiB")
		decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(audioURL, prefix))
		require.NoError(t, err)
		assert.Equal(t, big, decoded, "audio_url decodifica para os bytes do GET")

		part, accepted, reason = p.mapResponsesAttachment(v6riCtx(t), req,
			v6riAtt("audio", "audio/wav", "audio.wav", srvOver.srv.URL+"/audio.wav", 0), media.MaxMediaBytes)
		assert.Nil(t, part, "+1 byte não produz parte")
		assert.Zero(t, accepted, "excesso não consome saldo")
		assert.Equal(t, "too_large", reason)
		assert.Equal(t, 1, srvOver.count(), "tamanho desconhecido exige o GET antes do veredito")

		// Tamanho declarado conhecido: dentro do limite bruto de 64 MiB, mas o
		// codificado (prefixo incluso) já excede 50 MiB — recusado antes do GET.
		for _, declared := range []int64{int64(maxRaw + 1), 40 << 20, int64(1) << 62} {
			srvDeclared := newV6RIServer(http.StatusOK, big)
			attDeclared := v6riAtt("audio", "audio/wav", "audio.wav", srvDeclared.srv.URL+"/audio.wav", declared)
			part, accepted, reason = p.mapResponsesAttachment(v6riCtx(t), req, attDeclared, media.MaxMediaBytes)
			assert.Nil(t, part, "SizeBytes=%d não produz parte", declared)
			assert.Zero(t, accepted, "SizeBytes=%d não consome saldo", declared)
			assert.Equal(t, "too_large", reason, "SizeBytes=%d", declared)
			assert.Zero(t, srvDeclared.count(), "SizeBytes=%d é recusado antes do GET", declared)
			srvDeclared.close()
		}
	})

	t.Run("video_sem_debito", func(t *testing.T) {
		srv := newV6RIServer(http.StatusOK, v6riPayload(64))
		defer srv.close()
		p := v6riProvider(srv.srv.URL + "/v1/")

		att := v6riAtt("video", "video/mp4", "clip.mp4", srv.srv.URL+"/clip.mp4", 0)
		part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
		assert.Nil(t, part)
		assert.Zero(t, accepted, "vídeo não debita saldo")
		assert.Equal(t, "unsupported_type", reason)
		assert.Zero(t, srv.count(), "vídeo é recusado antes do GET")
	})

	t.Run("mime_audio_nao_aceito", func(t *testing.T) {
		srv := newV6RIServer(http.StatusOK, v6riPayload(64))
		defer srv.close()
		p := v6riProvider(srv.srv.URL + "/v1/")

		att := v6riAtt("audio", "audio/opus", "voz.opus", srv.srv.URL+"/voz.opus", 0)
		part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
		assert.Nil(t, part)
		assert.Zero(t, accepted, "MIME não aceito não debita saldo")
		assert.Equal(t, "unsupported_mime", reason)
		assert.Zero(t, srv.count(), "MIME não aceito é recusado antes do GET")
	})

	t.Run("download_vazio", func(t *testing.T) {
		srv := newV6RIServer(http.StatusOK, nil)
		defer srv.close()
		p := v6riProvider(srv.srv.URL + "/v1/")

		att := v6riAtt("audio", "audio/wav", "audio.wav", srv.srv.URL+"/audio.wav", 0)
		part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
		assert.Nil(t, part)
		assert.Zero(t, accepted, "download vazio não debita saldo")
		assert.Equal(t, "empty_download", reason)
		assert.Equal(t, 1, srv.count())
	})
}
