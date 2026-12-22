package openai

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
)

func TestNativeMultimodalWireTextOnly(t *testing.T) {
	cases := []struct {
		name string
		req  *service.CompletionRequest
		want *ChatCompletionRequest
	}{
		{
			name: "system_historico_max3_temperatura_custom",
			req: &service.CompletionRequest{
				Model:        ntvModel,
				SystemPrompt: "sys",
				Messages: []service.Message{
					{Role: "user", Content: "u1"},
					{Role: "assistant", Content: "a1"},
					{Role: "user", Content: "u2"},
				},
				MaxTokens:   3,
				Temperature: 0.25,
			},
			want: &ChatCompletionRequest{
				Model: ntvModel,
				Messages: []ChatMessage{
					{Role: "system", Content: "sys"},
					{Role: "user", Content: "u1"},
					{Role: "assistant", Content: "a1"},
					{Role: "user", Content: "u2"},
				},
				MaxTokens:   3,
				Temperature: 0.25,
			},
		},
		{
			name: "texto_vazio_defaults",
			req: &service.CompletionRequest{
				Model:    ntvModel,
				Messages: []service.Message{{Role: "user", Content: ""}},
			},
			want: &ChatCompletionRequest{
				Model:       ntvModel,
				Messages:    []ChatMessage{{Role: "user", Content: ""}},
				MaxTokens:   64000,
				Temperature: 0.7,
			},
		},
		{
			name: "caracteres_escapados",
			req: &service.CompletionRequest{
				Model:    ntvModel,
				Messages: []service.Message{{Role: "user", Content: "ele disse \"olá\" e \\ barra <tag> & 漢字 🎧\nlinha2\ttab"}},
			},
			want: &ChatCompletionRequest{
				Model:       ntvModel,
				Messages:    []ChatMessage{{Role: "user", Content: "ele disse \"olá\" e \\ barra <tag> & 漢字 🎧\nlinha2\ttab"}},
				MaxTokens:   64000,
				Temperature: 0.7,
			},
		},
		{
			name: "sem_mensagens",
			req:  &service.CompletionRequest{Model: ntvModel},
			want: &ChatCompletionRequest{
				Model:       ntvModel,
				Messages:    []ChatMessage{},
				MaxTokens:   64000,
				Temperature: 0.7,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
			p := ntvProvider(t, api.srv.URL, true)
			_, err := ntvComplete(t, p, tc.req)
			require.NoError(t, err)
			calls := api.allCalls()
			require.Len(t, calls, 1)
			assert.Equal(t, http.MethodPost, calls[0].method)
			assert.Equal(t, "/v1/chat/completions", calls[0].path)
			assert.Zero(t, api.getsTotal())
			assert.NotContains(t, calls[0].body, "data:")
			want, err := json.Marshal(tc.want)
			require.NoError(t, err)
			assert.Equal(t, string(want), calls[0].body, "texto-only idêntico byte a byte ao wire atual")
		})
	}
}

func TestNativeMultimodalWirePayload(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{
		"/foto.png":  ntvPNG,
		"/audio.wav": ntvWAV,
		"/clip.mp4":  ntvMP4,
		"/doc.pdf":   ntvPDF,
	})
	api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
	p := ntvProvider(t, api.srv.URL, true)
	req := &service.CompletionRequest{
		Model:     ntvModel,
		MessageID: ntvMessageID,
		Messages: []service.Message{{
			Role: "user", Content: "olha os anexos",
			Attachments: []service.MediaAttachment{
				{ID: ntvAttachID, Type: "image", MimeType: "image/png", Filename: "foto.png", URL: mediaSrv.url("/foto.png")},
				{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: mediaSrv.url("/audio.wav")},
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: mediaSrv.url("/clip.mp4")},
				{Type: "document", MimeType: "application/pdf", Filename: "rel/a'b.pdf", URL: mediaSrv.url("/doc.pdf")},
			},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	}
	resp, err := ntvComplete(t, p, req)
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, 4, mediaSrv.getsTotal(), "um GET por anexo")
	for path, n := range map[string]int{"/foto.png": 1, "/audio.wav": 1, "/clip.mp4": 1, "/doc.pdf": 1} {
		assert.Equal(t, n, mediaSrv.getsPath(path), "GET único por anexo: %s", path)
	}
	calls := api.allCalls()
	require.Len(t, calls, 1)
	body := calls[0].body
	for _, forbidden := range []string{ntvMessageID, ntvAttachID, mediaSrv.url("/foto.png"), "127.0.0.1", "unsupported_media", "tipo não suportado"} {
		assert.NotContains(t, body, forbidden)
	}
	parts := ntvChatParts(t, body)
	require.Len(t, parts, 5, "parte text + quatro mídias")
	assert.Equal(t, "text", parts[0].Type)
	assert.Equal(t, "olha os anexos", parts[0].Text)
	require.NotNil(t, parts[1].ImageURL)
	assert.Equal(t, "image_url", parts[1].Type)
	assert.Equal(t, ntvPNG, ntvDecodeDataURL(t, parts[1].ImageURL.URL, "data:image/png;base64,"))
	require.NotNil(t, parts[2].InputAudio)
	assert.Equal(t, "input_audio", parts[2].Type)
	assert.Equal(t, base64.StdEncoding.EncodeToString(ntvWAV), parts[2].InputAudio.Data)
	assert.NotContains(t, parts[2].InputAudio.Data, "data:", "input_audio.data é base64 puro")
	assert.Equal(t, "wav", parts[2].InputAudio.Format)
	require.NotNil(t, parts[3].File)
	assert.Equal(t, "file", parts[3].Type)
	assert.Equal(t, "clip.mp4", parts[3].File.Filename)
	assert.Equal(t, ntvMP4, ntvDecodeDataURL(t, parts[3].File.FileData, "data:video/mp4;base64,"))
	require.NotNil(t, parts[4].File)
	assert.Equal(t, "file", parts[4].Type)
	assert.Equal(t, "rel_a_b.pdf", parts[4].File.Filename, "filename sanitizado")
	assert.Equal(t, ntvPDF, ntvDecodeDataURL(t, parts[4].File.FileData, "data:application/pdf;base64,"))
}

func TestNativeMultimodalWireDegrade(t *testing.T) {
	cases := []struct {
		name         string
		atts         func(base string) []service.MediaAttachment
		wantGets     int
		wantPathGets map[string]int
		wantNote     string
		wantParts    int
	}{
		{
			name: "url_invalida_sem_get",
			atts: func(base string) []service.MediaAttachment {
				return []service.MediaAttachment{
					{Type: "image", MimeType: "image/png", Filename: "inv.png", URL: "ftp://example.invalid/inv.png"},
					ntvImageAtt(base + "/ok.png"),
				}
			},
			wantGets:     1,
			wantPathGets: map[string]int{"/ok.png": 1},
			wantNote:     "URL inválida",
			wantParts:    1,
		},
		{
			name: "size_bytes_acima_do_teto_sem_get",
			atts: func(base string) []service.MediaAttachment {
				return []service.MediaAttachment{
					{Type: "document", MimeType: "application/pdf", Filename: "grande.pdf", URL: base + "/ok.png", SizeBytes: media.MaxMediaBytes + 1},
					ntvImageAtt(base + "/ok.png"),
				}
			},
			wantGets:     1,
			wantPathGets: map[string]int{"/ok.png": 1},
			wantNote:     "tamanho acima do limite",
			wantParts:    1,
		},
		{
			name: "download_vazio",
			atts: func(base string) []service.MediaAttachment {
				return []service.MediaAttachment{
					{Type: "document", MimeType: "application/pdf", Filename: "vazio.bin", URL: base + "/empty.bin"},
					ntvImageAtt(base + "/ok.png"),
				}
			},
			wantGets:     2,
			wantPathGets: map[string]int{"/empty.bin": 1, "/ok.png": 1},
			wantNote:     "arquivo vazio",
			wantParts:    1,
		},
		{
			name: "fetch_failed_404",
			atts: func(base string) []service.MediaAttachment {
				return []service.MediaAttachment{
					{Type: "image", MimeType: "image/png", Filename: "sumiu.png", URL: base + "/sumiu.png"},
					ntvImageAtt(base + "/ok.png"),
				}
			},
			wantGets:     2,
			wantPathGets: map[string]int{"/sumiu.png": 1, "/ok.png": 1},
			wantNote:     "falha ao obter o arquivo",
			wantParts:    1,
		},
		{
			name: "saldo_excedido_pelo_debito_real",
			atts: func(base string) []service.MediaAttachment {
				return []service.MediaAttachment{
					{Type: "image", MimeType: "image/png", Filename: "primeiro.png", URL: base + "/ok.png", SizeBytes: media.MaxMediaBytes},
					{Type: "image", MimeType: "image/png", Filename: "depois.png", URL: base + "/ok.png", SizeBytes: media.MaxMediaBytes - 5},
				}
			},
			wantGets:     1,
			wantPathGets: map[string]int{"/ok.png": 1},
			wantNote:     "tamanho acima do limite",
			wantParts:    1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mediaSrv := newNtvServer(t, map[string][]byte{"/ok.png": ntvPNG, "/empty.bin": {}})
			api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
			p := ntvProvider(t, api.srv.URL, true)
			req := &service.CompletionRequest{
				Model:     ntvModel,
				MessageID: ntvMessageID,
				Messages: []service.Message{{
					Role: "user", Content: "olha",
					Attachments: tc.atts(mediaSrv.srv.URL),
				}},
				MaxTokens:   3,
				Temperature: 0.9,
			}
			_, err := ntvComplete(t, p, req)
			require.NoError(t, err)
			assert.Equal(t, tc.wantGets, mediaSrv.getsTotal())
			for path, n := range tc.wantPathGets {
				assert.Equal(t, n, mediaSrv.getsPath(path), "GET por path: %s", path)
			}
			calls := api.allCalls()
			require.Len(t, calls, 1)
			parts := ntvChatParts(t, calls[0].body)
			require.Len(t, parts, tc.wantParts+1, "parte text + mídias enviadas")
			assert.Equal(t, "text", parts[0].Type)
			assert.Contains(t, parts[0].Text, "olha")
			assert.Contains(t, parts[0].Text, tc.wantNote, "nota do motivo fechado no prompt")
			assert.NotContains(t, parts[0].Text, "tipo não suportado pelo provedor", "SupportsAll não emite unsupported_media")
			for _, forbidden := range []string{"https://", "127.0.0.1", ntvMessageID} {
				assert.NotContains(t, calls[0].body, forbidden)
			}
			if tc.name == "url_invalida_sem_get" {
				assert.NotContains(t, calls[0].body, "ftp://")
			}
		})
	}
}

func TestNativeMultimodalWireAllDegraded(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{"/ok.png": ntvPNG})
	api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
	p := ntvProvider(t, api.srv.URL, true)
	req := &service.CompletionRequest{
		Model: ntvModel,
		Messages: []service.Message{{
			Role: "user", Content: "olha",
			Attachments: []service.MediaAttachment{
				{Type: "document", MimeType: "application/pdf", Filename: "grande.pdf", URL: mediaSrv.url("/ok.png"), SizeBytes: media.MaxMediaBytes + 1},
				{Type: "image", MimeType: "image/png", Filename: "inv.png", URL: "ftp://example.invalid/inv.png"},
			},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	}
	_, err := ntvComplete(t, p, req)
	require.NoError(t, err)
	calls := api.allCalls()
	require.Len(t, calls, 1)
	assert.Zero(t, mediaSrv.getsTotal())
	text := ntvChatText(t, calls[0].body)
	assert.NotContains(t, calls[0].body, "data:")
	lines := strings.Split(text, "\n")
	require.Len(t, lines, 3, "texto + duas notas de degradação")
	assert.Equal(t, "olha", lines[0])
	assert.Contains(t, lines[1], "tamanho acima do limite")
	assert.Contains(t, lines[2], "URL inválida")
}

const ntvDegradeLogChild = "NTV_DEGRADE_LOG_CHILD"

func TestNativeMultimodalDegradeLog(t *testing.T) {
	if os.Getenv(ntvDegradeLogChild) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNativeMultimodalDegradeLog$")
		cmd.Env = append(os.Environ(), ntvDegradeLogChild+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)

		events := ntvLogEvents(t, text, "ai_attachment_degraded")
		require.Len(t, events, 4, "um evento por anexo degradado; nenhum unsupported_media")
		wantReasons := []string{
			mediamap.ReasonInvalidURL,
			mediamap.ReasonTooLarge,
			mediamap.ReasonEmptyDownload,
			mediamap.ReasonFetchFailed,
		}
		for i, wantReason := range wantReasons {
			assert.Equal(t, wantReason, events[i]["reason"], "motivo fechado do evento %d", i)
			assert.Equal(t, ntvMessageID, events[i]["message_id"], "message_id canônico no evento %d", i)
			assert.NotEmpty(t, events[i]["type"], "tipo seguro presente no evento %d", i)
		}
		for _, forbidden := range []string{
			ntvKey, ntvSecret, "127.0.0.1", "https://", "ftp://",
			ntvConvID, ntvAttachID, "conversation_id", "attachment_id",
			"foto.png", "grande.pdf", "vazio.bin", "sumiu.png", "image/png", "application/pdf",
			mediamap.ReasonUnsupportedMedia,
		} {
			assert.NotContains(t, text, forbidden)
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	mediaSrv := newNtvServer(t, map[string][]byte{"/ok.png": ntvPNG, "/empty.bin": {}})
	api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
	p := ntvProvider(t, api.srv.URL, true)
	req := &service.CompletionRequest{
		Model:          ntvModel,
		MessageID:      ntvMessageID,
		ConversationID: ntvConvID,
		Messages: []service.Message{{
			Role: "user", Content: "olha",
			Attachments: []service.MediaAttachment{
				{ID: ntvAttachID, Type: "image", MimeType: "image/png", Filename: "foto.png", URL: "ftp://example.invalid/foto.png"},
				{Type: "document", MimeType: "application/pdf", Filename: "grande.pdf", URL: mediaSrv.url("/ok.png"), SizeBytes: media.MaxMediaBytes + 1},
				{Type: "document", MimeType: "application/pdf", Filename: "vazio.bin", URL: mediaSrv.url("/empty.bin")},
				{Type: "image", MimeType: "image/png", Filename: "sumiu.png", URL: mediaSrv.url("/sumiu.png")},
				{Type: "image", MimeType: "image/png", Filename: "ok.png", URL: mediaSrv.url("/ok.png")},
			},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	}
	_, err := ntvComplete(t, p, req)
	require.NoError(t, err)
	assert.Equal(t, 1, mediaSrv.getsPath("/ok.png"), "só o anexo válido usa /ok.png; o acima do teto não faz GET")
	assert.Equal(t, 1, mediaSrv.getsPath("/sumiu.png"))
	assert.Equal(t, 1, mediaSrv.getsPath("/empty.bin"))
	assert.Equal(t, 3, mediaSrv.getsTotal(), "URL inválida e SizeBytes acima do teto não fazem GET")
	assert.Equal(t, 1, api.postsCount())
}
