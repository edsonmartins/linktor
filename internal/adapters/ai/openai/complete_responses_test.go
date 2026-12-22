package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
)

const (
	v6crKey       = "sk-v13-key"
	v6crModel     = "v13-modelo"
	v6crRespModel = "v13-modelo-resposta"

	v6crDocURL     = "https://cdn.v13.example/relatorio.pdf"
	v6crVideoURL   = "https://cdn.v13.example/clip.mp4"
	v6crOKImageURL = "https://cdn.v13.example/valida.png"

	// v6crPNG/v6crWAV são payloads base64 já comprovados detectáveis nos
	// testes do validador custombody (R6 exige MIME detectável em bytes).
	v6crPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	v6crWAV = "UklGRiQAAABXQVZFZm10IGRhdGE="

	v6crLogChild = "V6_COMPLETE_RESPONSES_LOG_CHILD"
	v6crSkipLog  = "ai_output_attachment_skipped"

	// v6crMixedBody é a resposta incompleta rica do subteste de retry:
	// output_text com annotations, output_file, video_url objeto, mídia
	// inválida, image_generation_call completed com PNG e output_audio. A
	// mídia inválida é o candidato 3 entre os candidatos de mídia, logo o
	// descarte é {3, invalid_media} e as gerações ignoradas não consomem
	// índice nem issue.
	v6crMixedBody = `{"id":"resp_v13","model":"v13-modelo-resposta","status":"incomplete","usage":{"input_tokens":3,"output_tokens":2},"output":[` +
		`{"type":"message","content":[` +
		`{"type":"output_text","text":"ola","annotations":[{"type":"url_citation","url":"https://cdn.v13.example/doc?sig=v13_citation_sig"}]},` +
		`{"type":"output_file","file_url":"https://cdn.v13.example/relatorio.pdf","filename":"../evil rel.pdf","mime_type":"application/pdf"},` +
		`{"type":"video_url","video_url":{"url":"https://cdn.v13.example/clip.mp4"}},` +
		`{"type":"output_image","image_url":"ftp://cdn.v13.example/bad.png"}` +
		`]},` +
		`{"type":"image_generation_call","status":"completed","result":"` + v6crPNG + `"}` +
		`,` +
		`{"type":"message","content":[` +
		`{"type":"output_audio","audio_url":"data:audio/wav;base64,` + v6crWAV + `"}` +
		`]}]}`

	// v6crNoTextBody não tem texto nem mídia válida: o validador inteiro
	// falha entregando o descarte, que a execução loga antes do erro.
	v6crNoTextBody = `{"model":"v13-modelo-resposta","status":"completed","output":[{"type":"message","content":[{"type":"output_image","image_url":"ftp://cdn.v13.example/bad.png","mime_type":"image/png"}]}]}`
)

// v6crCall registra uma requisição que chegou ao servidor.
type v6crCall struct {
	method string
	path   string
	body   string
}

// v6crReply é uma resposta roteirizada por índice de chegada.
type v6crReply struct {
	status int
	body   string
}

// v6crServer responde cada requisição com a próxima resposta da lista (a
// última repete) e registra todas, para o teste contar tentativas e comparar
// os corpos enviados.
type v6crServer struct {
	mu      sync.Mutex
	calls   []v6crCall
	replies []v6crReply
	srv     *httptest.Server
}

func newV6CRServer(replies ...v6crReply) *v6crServer {
	s := &v6crServer{replies: replies}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		s.mu.Lock()
		index := len(s.calls)
		s.calls = append(s.calls, v6crCall{method: r.Method, path: r.URL.Path, body: string(body)})
		s.mu.Unlock()

		reply := s.replies[len(s.replies)-1]
		if index < len(s.replies) {
			reply = s.replies[index]
		}
		w.Header().Set("Content-Type", "application/json")
		if reply.status != http.StatusOK {
			w.WriteHeader(reply.status)
		}
		_, _ = io.WriteString(w, reply.body)
	}))
	return s
}

func (s *v6crServer) close() { s.srv.Close() }

func (s *v6crServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *v6crServer) all() []v6crCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]v6crCall(nil), s.calls...)
}

func v6crProvider(serverURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              v6crKey,
		BaseURL:             serverURL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		Timeout:             30 * time.Second,
		CustomAPIStyle:      entity.CustomAPIStyleResponses,
	})
}

func v6crCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// v6crTextReq é a entrada textual dos cenários de resposta: sem anexos não
// há parte enviada, logo nenhum retry é possível.
func v6crTextReq() *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:    v6crModel,
		Messages: []service.Message{{Role: "user", Content: "ola"}},
	}
}

// v6crImageReq é a entrada com um anexo imagem servido pelo servidor de teste:
// a primeira tentativa baixa e envia a imagem inline em data URL e o 422
// autoriza o único retry texto-only.
func v6crImageReq(imageURL string) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model: v6crModel,
		Messages: []service.Message{{
			Role:    "user",
			Content: "ola",
			Attachments: []service.MediaAttachment{{
				ID:       "v6cr_att_local",
				Type:     "image",
				MimeType: "image/png",
				Filename: "foto.png",
				URL:      imageURL,
			}},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	}
}

// v6crWire decodifica o corpo capturado como mapa cru: store, clamp e
// temperatura são conferidos como bytes originais, sem reserializar.
func v6crWire(t *testing.T, body string) map[string]json.RawMessage {
	t.Helper()
	var wire map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(body), &wire), body)
	return wire
}

func v6crDecodeB64(t *testing.T, s string) []byte {
	t.Helper()
	data, err := base64.StdEncoding.Strict().DecodeString(s)
	require.NoError(t, err, "fixture base64 válida")
	return data
}

// v6crFail200 conduz uma chamada textual contra um único 200 e exige o erro
// exato e um POST único: corpo 200 inválido nunca é refeito.
func v6crFail200(t *testing.T, body, wantErr string) {
	t.Helper()
	srv := newV6CRServer(v6crReply{http.StatusOK, body})
	defer srv.close()
	p := v6crProvider(srv.srv.URL)

	_, err := p.completeCustomResponses(v6crCtx(t), v6crTextReq(), v6crModel, 16, 0, time.Now())
	require.EqualError(t, err, wantErr)
	assert.Equal(t, 1, srv.count(), "falha em 200 nunca refaz")
}

// v6crLogEvents retorna as entradas JSON cujo msg casa, na ordem de saída.
func v6crLogEvents(t *testing.T, output, msg string) []map[string]any {
	t.Helper()
	var events []map[string]any
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry), line)
		if entry["msg"] == msg {
			events = append(events, entry)
		}
	}
	return events
}

// TestV6CompleteResponses fixa a execução da completion custom Responses
// (R3–R6/R9 → A1–A3): POST /v1/responses com store:false, clamp 3→16 e sem
// temperatura; um único retry texto-only com nota em 4xx com parte enviada;
// extração V3 única com ordem, índice de descarte 1-based, nome seguro,
// length/modelo/total fallback; falhas de 200 sem retry. GREEN: task 28.
func TestV6CompleteResponses(t *testing.T) {
	t.Run("fixtures_detectaveis", func(t *testing.T) {
		png := v6crDecodeB64(t, v6crPNG)
		mime, ok := media.DetectMIME(png)
		require.True(t, ok, "PNG da fixture é detectável")
		assert.Equal(t, "image/png", mime)

		wav := v6crDecodeB64(t, v6crWAV)
		mime, ok = media.DetectMIME(wav)
		require.True(t, ok, "WAV da fixture é detectável")
		assert.Equal(t, "audio/wav", mime)
	})

	t.Run("retry_422_para_200", func(t *testing.T) {
		srv := newV6CRServer(
			v6crReply{http.StatusUnprocessableEntity, `{"error":{"message":"v13 upstream rejected"}}`},
			v6crReply{http.StatusOK, v6crMixedBody},
		)
		defer srv.close()
		p := v6crProvider(srv.srv.URL)

		png := v6crDecodeB64(t, v6crPNG)
		mediaSrv := newV6RIServer(http.StatusOK, png)
		defer mediaSrv.close()
		attURL := mediaSrv.srv.URL + "/foto.png?sig=v13_signed_query"

		start := time.Now()
		resp, err := p.completeCustomResponses(v6crCtx(t), v6crImageReq(attURL), v6crModel, 3, 0.9, start)
		require.NoError(t, err)
		assert.Equal(t, 1, mediaSrv.count(), "imagem inline é baixada uma vez, não no retry")

		calls := srv.all()
		require.Len(t, calls, 2, "422 com parte enviada permite um retry; depois 200")
		for _, call := range calls {
			assert.Equal(t, http.MethodPost, call.method)
			assert.Equal(t, "/v1/responses", call.path)
		}

		// Corpo 1: multimodal. store:false explícito, clamp 3→16, nenhuma
		// temperatura e parte de imagem com data URL inline.
		wire1 := v6crWire(t, calls[0].body)
		assert.Equal(t, `"v13-modelo"`, string(wire1["model"]))
		assert.Equal(t, "false", string(wire1["store"]), "store:false vai explícito")
		assert.Equal(t, "16", string(wire1["max_output_tokens"]), "clamp 3→16")
		_, hasTemp := wire1["temperature"]
		assert.False(t, hasTemp, "Responses nunca envia temperatura")

		var env1 struct {
			Input []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"input"`
		}
		require.NoError(t, json.Unmarshal([]byte(calls[0].body), &env1))
		require.Len(t, env1.Input, 1)
		assert.Equal(t, "user", env1.Input[0].Role)
		content := env1.Input[0].Content
		require.NotEmpty(t, content)
		require.Equal(t, byte('['), content[0], "primeira tentativa envia array de partes")
		var parts []map[string]any
		require.NoError(t, json.Unmarshal(content, &parts))
		var imageURL string
		textFound := false
		for _, part := range parts {
			switch part["type"] {
			case "input_text":
				assert.Equal(t, "ola", part["text"])
				textFound = true
			case "input_image":
				imageURL, _ = part["image_url"].(string)
			}
		}
		assert.True(t, textFound, "texto presente antes das partes")
		imagePrefix := "data:image/png;base64,"
		assert.Equal(t, imagePrefix+v6crPNG, imageURL, "imagem vai inline em data URL")
		decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(imageURL, imagePrefix))
		require.NoError(t, err, "image_url deve ser base64 padrão")
		assert.Equal(t, png, decoded, "image_url decodifica para o payload da fixture")
		assert.False(t, strings.Contains(calls[0].body, attURL), "primeiro POST não leva URL do anexo")
		assert.False(t, strings.Contains(calls[0].body, "v13_signed_query"), "primeiro POST não leva query assinada")
		assert.False(t, strings.Contains(calls[0].body, "file_url"), "wire de entrada nunca emite file_url")

		// Corpo 2: retry texto-only com nota por parte retirada, história
		// preservada e sem URL/mídia do anexo.
		wire2 := v6crWire(t, calls[1].body)
		assert.Equal(t, "false", string(wire2["store"]))
		assert.Equal(t, "16", string(wire2["max_output_tokens"]))
		_, hasTemp = wire2["temperature"]
		assert.False(t, hasTemp, "retry também sem temperatura")
		var retry ResponsesRequest
		require.NoError(t, json.Unmarshal([]byte(calls[1].body), &retry))
		require.Len(t, retry.Input, 1)
		retryText := retry.Input[0].Content
		assert.Contains(t, retryText, "ola", "história preservada no retry")
		assert.NotEqual(t, "ola", retryText, "nota por parte retirada")
		assert.False(t, strings.Contains(calls[1].body, attURL), "retry não leva URL do anexo")
		assert.False(t, strings.Contains(calls[1].body, "v13_signed_query"), "retry não leva query assinada")
		assert.False(t, strings.Contains(calls[1].body, "data:"), "retry texto-only não leva mídia inline")

		// Mapeamento da resposta incompleta.
		assert.Equal(t, "ola", resp.Content)
		assert.Equal(t, v6crRespModel, resp.Model, "modelo retornado")
		assert.Equal(t, "length", resp.FinishReason, "incomplete vira length")
		assert.Equal(t, 3, resp.PromptTokens)
		assert.Equal(t, 2, resp.CompTokens)
		assert.Equal(t, 5, resp.TokensUsed, "total ausente cai na soma 3+2")
		assert.GreaterOrEqual(t, resp.LatencyMs, int64(0))

		wav := v6crDecodeB64(t, v6crWAV)
		require.Len(t, resp.Attachments, 4, "ordem: documento, vídeo, imagem, áudio")
		assert.Equal(t, "document", resp.Attachments[0].Type)
		assert.Equal(t, "application/pdf", resp.Attachments[0].MimeType)
		assert.Equal(t, v6crDocURL, resp.Attachments[0].URL)
		assert.Equal(t, media.SafeFilename("../evil rel.pdf"), resp.Attachments[0].Filename, "nome seguro (R6)")
		assert.Equal(t, "video", resp.Attachments[1].Type)
		assert.Equal(t, v6crVideoURL, resp.Attachments[1].URL)
		assert.Equal(t, "image", resp.Attachments[2].Type)
		assert.Equal(t, "image/png", resp.Attachments[2].MimeType)
		assert.Equal(t, png, resp.Attachments[2].Data)
		assert.Equal(t, "audio", resp.Attachments[3].Type)
		assert.Equal(t, "audio/wav", resp.Attachments[3].MimeType)
		assert.Equal(t, wav, resp.Attachments[3].Data)
		assert.Equal(t,
			[]service.OutputAttachmentIssue{{Index: 3, Reason: "invalid_media"}},
			resp.AttachmentIssues,
			"descarte 1-based entre candidatos; annotations e gerações ignoradas não entram")
	})

	t.Run("geracao_failed_in_progress_sem_issue", func(t *testing.T) {
		srv := newV6CRServer(v6crReply{http.StatusOK, `{"model":"v13-modelo-resposta","status":"completed","usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2},"output":[` +
			`{"type":"image_generation_call","status":"failed","result":"` + v6crPNG + `"},` +
			`{"type":"image_generation_call","status":"in_progress"},` +
			`{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`})
		defer srv.close()
		p := v6crProvider(srv.srv.URL)

		resp, err := p.completeCustomResponses(v6crCtx(t), v6crTextReq(), v6crModel, 16, 0, time.Now())
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, "stop", resp.FinishReason, "completed vira stop")
		assert.Equal(t, 2, resp.TokensUsed, "total informado vence a soma")
		assert.Empty(t, resp.Attachments, "geração não concluída não gera anexo")
		assert.Empty(t, resp.AttachmentIssues, "geração não concluída não cria issue")
	})

	t.Run("resposta_so_midia", func(t *testing.T) {
		srv := newV6CRServer(v6crReply{http.StatusOK, `{"model":"v13-modelo-resposta","status":"completed","output":[{"type":"message","content":[{"type":"output_image","image_url":"https://cdn.v13.example/so-midia.png"}]}]}`})
		defer srv.close()
		p := v6crProvider(srv.srv.URL)

		resp, err := p.completeCustomResponses(v6crCtx(t), v6crTextReq(), v6crModel, 16, 0, time.Now())
		require.NoError(t, err)
		assert.Empty(t, resp.Content, "sem texto o conteúdo é vazio")
		assert.Equal(t, "stop", resp.FinishReason)
		require.Len(t, resp.Attachments, 1, "mídia sozinha é resposta válida")
		assert.Equal(t, "image", resp.Attachments[0].Type)
		assert.Equal(t, "https://cdn.v13.example/so-midia.png", resp.Attachments[0].URL)
		assert.Empty(t, resp.AttachmentIssues)
	})

	t.Run("alternativa_valida_apos_invalida", func(t *testing.T) {
		srv := newV6CRServer(v6crReply{http.StatusOK, `{"model":"v13-modelo-resposta","status":"completed","output":[{"type":"message","content":[` +
			`{"type":"output_text","text":"ola"},` +
			`{"type":"output_image","image_url":"ftp://cdn.v13.example/bad.png","url":"https://cdn.v13.example/valida.png"}` +
			`]}]}`})
		defer srv.close()
		p := v6crProvider(srv.srv.URL)

		resp, err := p.completeCustomResponses(v6crCtx(t), v6crTextReq(), v6crModel, 16, 0, time.Now())
		require.NoError(t, err)
		assert.Equal(t, "ola", resp.Content)
		require.Len(t, resp.Attachments, 1, "a alternativa válida passa, a inválida não vira issue sozinha")
		assert.Equal(t, "image", resp.Attachments[0].Type)
		assert.Equal(t, v6crOKImageURL, resp.Attachments[0].URL)
		assert.Empty(t, resp.AttachmentIssues)
	})

	t.Run("tipo_errado_entre_validos", func(t *testing.T) {
		srv := newV6CRServer(v6crReply{http.StatusOK, `{"model":"v13-modelo-resposta","status":"completed","output":[{"type":"message","content":[` +
			`{"type":"output_text","text":"ola"},` +
			`{"type":"video","url":"https://cdn.v13.example/tipo-errado.mp4"},` +
			`{"type":"output_image","image_url":"` + v6crOKImageURL + `"}` +
			`]}]}`})
		defer srv.close()
		p := v6crProvider(srv.srv.URL)

		resp, err := p.completeCustomResponses(v6crCtx(t), v6crTextReq(), v6crModel, 16, 0, time.Now())
		require.NoError(t, err)
		assert.Equal(t, "ola", resp.Content)
		require.Len(t, resp.Attachments, 1, "tipo desconhecido é ignorado, válidos sobrevivem")
		assert.Equal(t, "image", resp.Attachments[0].Type)
		assert.Equal(t, v6crOKImageURL, resp.Attachments[0].URL)
		assert.Empty(t, resp.AttachmentIssues)
	})

	t.Run("sem_texto_nem_midia_erro_com_log", func(t *testing.T) {
		// Subprocesso do próprio teste: o logger JSON só é observável em
		// processo isolado (logger.Init é global).
		if os.Getenv(v6crLogChild) != "1" {
			cmd := exec.Command(os.Args[0], "-test.run=^TestV6CompleteResponses$/^sem_texto_nem_midia_erro_com_log$")
			cmd.Env = append(os.Environ(), v6crLogChild+"=1")
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", out)
			text := string(out)

			events := v6crLogEvents(t, text, v6crSkipLog)
			require.Len(t, events, 1, "um evento por descarte")
			assert.EqualValues(t, 1, events[0]["attachment_index"], "índice 1-based do candidato descartado")
			assert.Equal(t, "invalid_media", events[0]["reason"])
			for _, forbidden := range []string{
				"ftp://", "cdn.v13.example", "127.0.0.1",
				"image/png", v6crKey,
			} {
				assert.NotContains(t, text, forbidden, "log sem URL, MIME bruto ou credencial (R9)")
			}
			return
		}

		require.NoError(t, logger.Init("warn", "json"))
		srv := newV6CRServer(v6crReply{http.StatusOK, v6crNoTextBody})
		defer srv.close()
		p := v6crProvider(srv.srv.URL)

		_, err := p.completeCustomResponses(v6crCtx(t), v6crTextReq(), v6crModel, 16, 0, time.Now())
		require.Error(t, err)
		assert.Equal(t, 1, srv.count())
	})

	t.Run("output_text_text_ausente_sem_retry", func(t *testing.T) {
		v6crFail200(t,
			`{"model":"v13-modelo-resposta","status":"completed","output":[{"type":"message","content":[{"type":"output_text"}]}]}`,
			"OpenAI completion failed: invalid custom OpenAI response")
	})

	t.Run("output_text_text_null_sem_retry", func(t *testing.T) {
		v6crFail200(t,
			`{"model":"v13-modelo-resposta","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":null}]}]}`,
			"OpenAI completion failed: invalid custom OpenAI response")
	})

	t.Run("output_text_text_numero_sem_retry", func(t *testing.T) {
		v6crFail200(t,
			`{"model":"v13-modelo-resposta","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":42}]}]}`,
			"OpenAI completion failed: invalid custom OpenAI response")
	})

	t.Run("status_global_failed_sem_retry", func(t *testing.T) {
		v6crFail200(t,
			`{"model":"v13-modelo-resposta","status":"failed","output":[{"type":"message","content":[{"type":"output_text","text":"x"}]}]}`,
			"OpenAI completion failed: custom OpenAI response failed")
	})

	t.Run("error_em_200_sem_retry", func(t *testing.T) {
		v6crFail200(t,
			`{"model":"v13-modelo-resposta","status":"completed","error":{"message":"boom"},"output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`,
			"OpenAI completion failed: custom OpenAI response failed")
	})

	t.Run("segredo_concatenado_sem_retry", func(t *testing.T) {
		v6crFail200(t,
			`{"model":"v13-modelo-resposta","status":"completed","output":[{"type":"message","content":[`+
				`{"type":"output_text","text":"resposta "},`+
				`{"type":"output_text","text":"sk-v13-"},`+
				`{"type":"output_text","text":"key"}]}]}`,
			"OpenAI completion failed: custom OpenAI response contains a credential")
	})

	t.Run("string_vazia_explicita_passa", func(t *testing.T) {
		srv := newV6CRServer(v6crReply{http.StatusOK, `{"model":"v13-modelo-resposta","status":"completed","usage":{"input_tokens":1,"output_tokens":2,"total_tokens":9},"output":[{"type":"message","content":[{"type":"output_text","text":""}]}]}`})
		defer srv.close()
		p := v6crProvider(srv.srv.URL)

		resp, err := p.completeCustomResponses(v6crCtx(t), v6crTextReq(), v6crModel, 16, 0, time.Now())
		require.NoError(t, err, "string vazia explícita é texto válido (R3/R6)")
		assert.Empty(t, resp.Content)
		assert.Equal(t, "stop", resp.FinishReason)
		assert.Equal(t, 1, resp.PromptTokens)
		assert.Equal(t, 2, resp.CompTokens)
		assert.Equal(t, 9, resp.TokensUsed)
		assert.Empty(t, resp.Attachments)
		assert.Empty(t, resp.AttachmentIssues)
	})
}
