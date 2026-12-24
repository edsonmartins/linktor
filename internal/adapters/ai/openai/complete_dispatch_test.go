package openai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	v6cdKey   = "sk-v14-key"
	v6cdModel = "v14-modelo"

	// v6cdRespModel é o modelo devolvido nos corpos 200: diferente do pedido,
	// para conferir que a execução propaga o modelo retornado.
	v6cdRespModel = "v14-modelo-resposta"

	// v6cdProbeTimeout é o prazo curto do outro provider enquanto o slot está
	// ocupado.
	v6cdProbeTimeout = 150 * time.Millisecond

	// v6cdSafety limita qualquer espera por canal: um teste travado falha,
	// nunca pendura (prazo de segurança, nunca sleep).
	v6cdSafety = 20 * time.Second
)

const (
	// v6cdOKChatBody é o 200 Chat válido: content string e usage 1/1/2.
	v6cdOKChatBody = `{"id":"chatcmpl-v14","object":"chat.completion","created":1,"model":"` + v6cdRespModel + `","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

	// v6cdOKResponsesBody é o 200 Responses válido: completed com output_text.
	v6cdOKResponsesBody = `{"model":"` + v6cdRespModel + `","status":"completed","usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2},"output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`

	// v6cd415Body é o corpo do 415 que autoriza o retry texto-only: o status
	// é que importa, o corpo nunca é ecoado.
	v6cd415Body = `{"error":{"message":"v14 upstream rejected"}}`

	// v6cd500Body é o corpo do 5xx.
	v6cd500Body = `{"error":{"message":"v14 upstream"}}`

	// v6cdTruncatedBody é um 200 com JSON truncado: erro de validação que um
	// 200 inválido nunca refaz.
	v6cdTruncatedBody = `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"}`
)

// v6cdWAVPayload é o áudio baixável no GET do primeiro cenário: o mapeamento
// de entrada nunca inspeciona bytes, só o comprimento e o base64 importam.
var v6cdWAVPayload = []byte("RIFF\x18\x00\x00\x00WAVEv6cd-wav")

// v6cdPNGPayload é o payload PNG servido no GET do anexo de imagem inline.
var v6cdPNGPayload = []byte("\x89PNG\r\n\x1a\nv6cd-png")

// v6cdCall registra uma requisição que chegou ao servidor.
type v6cdCall struct {
	method string
	path   string
	body   string
}

// v6cdReply é uma resposta roteirizada por índice de chegada. gate (quando
// não nil) faz o handler bloquear antes de responder e arrived (quando não
// nil) recebe o sinal de chegada: é assim que o teste sabe o instante exato
// em que a primeira completion segura o slot.
type v6cdReply struct {
	status  int
	body    string
	gate    <-chan struct{}
	arrived chan<- struct{}
}

// v6cdAIServer responde cada requisição com a próxima resposta da lista (a
// última repete; mínimo uma) e registra método/path/body de todas.
type v6cdAIServer struct {
	mu      sync.Mutex
	calls   []v6cdCall
	replies []v6cdReply
	srv     *httptest.Server
}

func newV6CDAIServer(t *testing.T, replies ...v6cdReply) *v6cdAIServer {
	t.Helper()
	s := &v6cdAIServer{replies: replies}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		s.mu.Lock()
		index := len(s.calls)
		s.calls = append(s.calls, v6cdCall{method: r.Method, path: r.URL.Path, body: string(body)})
		s.mu.Unlock()

		reply := s.replies[len(s.replies)-1]
		if index < len(s.replies) {
			reply = s.replies[index]
		}
		if reply.arrived != nil {
			select {
			case reply.arrived <- struct{}{}:
			default:
			}
		}
		if reply.gate != nil {
			<-reply.gate
		}
		w.Header().Set("Content-Type", "application/json")
		if reply.status != http.StatusOK {
			w.WriteHeader(reply.status)
		}
		_, _ = io.WriteString(w, reply.body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *v6cdAIServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *v6cdAIServer) all() []v6cdCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]v6cdCall(nil), s.calls...)
}

// v6cdMediaServer serve um payload fixo e conta todo GET; gate bloqueia o
// handler antes de responder e arrived recebe o sinal de chegada do GET.
type v6cdMediaServer struct {
	mu      sync.Mutex
	gets    int
	payload []byte
	gate    <-chan struct{}
	arrived chan<- struct{}
	srv     *httptest.Server
}

func newV6cdMediaServer(t *testing.T, payload []byte, arrived chan<- struct{}, gate <-chan struct{}) *v6cdMediaServer {
	t.Helper()
	s := &v6cdMediaServer{payload: payload, gate: gate, arrived: arrived}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.gets++
		s.mu.Unlock()
		if s.arrived != nil {
			select {
			case s.arrived <- struct{}{}:
			default:
			}
		}
		if s.gate != nil {
			<-s.gate
		}
		_, _ = w.Write(s.payload)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *v6cdMediaServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

func v6cdCustomProvider(serverURL, style string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              v6cdKey,
		BaseURL:             serverURL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		Timeout:             30 * time.Second,
		CustomAPIStyle:      style,
	})
}

// v6cdNativeProvider é o OpenAI nativo (CustomEndpoint false): nunca toca o
// slot de completion custom e precisa continuar durante o bloqueio.
func v6cdNativeProvider(serverURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:    v6cdKey,
		BaseURL:   serverURL + "/v1/",
		RateLimit: 100000,
		Timeout:   30 * time.Second,
	})
}

func v6cdCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// v6cdTextReq é a entrada textual (sem anexos): mesmo assim precisa passar
// pelo slot — o dispatch não depende de anexos.
func v6cdTextReq() *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:    v6cdModel,
		Messages: []service.Message{{Role: "user", Content: "ola"}},
	}
}

// v6cdImageReq é a entrada com anexo imagem servido pelo servidor de teste: a
// primeira tentativa baixa e envia a imagem inline em data URL, e um 4xx no
// primeiro POST autoriza o único retry texto-only.
func v6cdImageReq(imageURL string) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model: v6cdModel,
		Messages: []service.Message{{
			Role:    "user",
			Content: "ola",
			Attachments: []service.MediaAttachment{{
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

// v6cdAudioReq é a entrada com anexo áudio por URL: baixado via GET antes do
// POST, ponto onde o teste bloqueia a primeira completion.
func v6cdAudioReq(mediaURL string) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model: v6cdModel,
		Messages: []service.Message{{
			Role:    "user",
			Content: "ola",
			Attachments: []service.MediaAttachment{{
				Type:     "audio",
				MimeType: "audio/wav",
				Filename: "audio.wav",
				URL:      mediaURL,
			}},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	}
}

// v6cdOutcome é o resultado de uma execução em goroutine.
type v6cdOutcome struct {
	resp *service.CompletionResponse
	err  error
}

// v6cdRun executa a completion em goroutine e devolve o canal amortecido com
// o resultado: o goroutine do teste nunca trava enquanto o slot está preso.
func v6cdRun(p *Provider, ctx context.Context, req *service.CompletionRequest) <-chan v6cdOutcome {
	done := make(chan v6cdOutcome, 1)
	go func() {
		resp, err := p.completeCustomMultimodal(ctx, req, v6cdModel, 3, 0.9, time.Now())
		done <- v6cdOutcome{resp: resp, err: err}
	}()
	return done
}

// v6cdAwait espera o resultado com prazo de segurança: nunca pendura.
func v6cdAwait(t *testing.T, done <-chan v6cdOutcome, what string) v6cdOutcome {
	t.Helper()
	select {
	case outcome := <-done:
		return outcome
	case <-time.After(v6cdSafety):
		t.Fatalf("timeout %s aguardando %s", v6cdSafety, what)
		return v6cdOutcome{}
	}
}

// v6cdWaitArrival espera o sinal de chegada ao ponto de bloqueio.
func v6cdWaitArrival(t *testing.T, arrived <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-arrived:
	case <-time.After(v6cdSafety):
		t.Fatalf("timeout %s aguardando %s", v6cdSafety, what)
	}
}

// v6cdProbeExpired: outro provider (Responses, sem anexos) com prazo curto,
// enquanto o slot está ocupado, precisa expirar com o erro de contexto e não
// emite GET/POST algum (R1/R7 → A4; o dispatch não depende de anexos).
func v6cdProbeExpired(t *testing.T, p *Provider, srv *v6cdAIServer) {
	t.Helper()
	probeCtx, probeCancel := context.WithTimeout(context.Background(), v6cdProbeTimeout)
	defer probeCancel()
	_, err := p.completeCustomMultimodal(probeCtx, v6cdTextReq(), v6cdModel, 3, 0.9, time.Now())
	require.Error(t, err, "com o slot ocupado o probe deve expirar")
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, 0, srv.count(), "probe sem GET/POST com o slot ocupado")
}

// TestV6Dispatch fixa a exclusão entre providers (R1/R7 → A4): o slot global
// cobre a call inteira da completion custom — GET de entrada, POST e retry
// único — enquanto o OpenAI nativo via Complete continua durante o bloqueio.
// A aquisição seguinte é obtida com sucesso após sucesso, cancelamento durante
// HTTP, 5xx, erro de validação e falha no segundo POST; os estilos vazio/
// chat_completions e responses são exercitados inclusive sem anexos.
// Assinatura pinada: p.completeCustomMultimodal (assinatura C).
// GREEN: task 29 (repetido na 30).
func TestV6Dispatch(t *testing.T) {
	t.Run("bloqueio_no_get_exclui_provider_e_preserva_nativo", func(t *testing.T) {
		mediaGate := make(chan struct{})
		mediaArrived := make(chan struct{}, 1)
		mediaSrv := newV6cdMediaServer(t, v6cdWAVPayload, mediaArrived, mediaGate)
		releaseMedia := sync.OnceFunc(func() { close(mediaGate) })
		defer releaseMedia() // falha aberta em qualquer assert: libera o GET

		srv := newV6CDAIServer(t, v6cdReply{status: http.StatusOK, body: v6cdOKChatBody})
		srvB := newV6CDAIServer(t, v6cdReply{status: http.StatusOK, body: v6cdOKResponsesBody})
		nativeSrv := newV6CDAIServer(t, v6cdReply{status: http.StatusOK, body: v6cdOKChatBody})

		// Estilo vazio: segue para Chat.
		p := v6cdCustomProvider(srv.srv.URL, "")
		pB := v6cdCustomProvider(srvB.srv.URL, entity.CustomAPIStyleResponses)
		pN := v6cdNativeProvider(nativeSrv.srv.URL)

		done := v6cdRun(p, v6cdCtx(t), v6cdAudioReq(mediaSrv.srv.URL+"/audio.wav"))

		// A primeira completion está dentro do GET de entrada: o slot já está
		// preso (aquisição acontece antes de qualquer preparação).
		v6cdWaitArrival(t, mediaArrived, "GET do áudio da primeira completion")

		// Outro provider Responses, sem anexos, com prazo curto expira sem
		// chegar ao próprio servidor; a primeira ainda não fez POST.
		v6cdProbeExpired(t, pB, srvB)
		assert.Equal(t, 0, srv.count(), "primeira completion ainda sem POST")

		// Nativo via Complete continua durante o bloqueio.
		nativeCtx, nativeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer nativeCancel()
		nativeResp, nativeErr := pN.Complete(nativeCtx, v6cdTextReq())
		require.NoError(t, nativeErr, "nativo não espera o slot custom")
		assert.Equal(t, "ok", nativeResp.Content)
		assert.Equal(t, 1, nativeSrv.count())

		// Libera o GET: a primeira completion POSTa uma vez e é bem-sucedida.
		releaseMedia()
		outcome := v6cdAwait(t, done, "primeira completion")
		require.NoError(t, outcome.err)
		assert.Equal(t, "ok", outcome.resp.Content)
		assert.Equal(t, v6cdRespModel, outcome.resp.Model)
		assert.Equal(t, 1, mediaSrv.count(), "um único GET de entrada")
		assert.Equal(t, 1, srv.count())

		// A aquisição seguinte é obtida com sucesso após sucesso.
		nextResp, nextErr := p.completeCustomMultimodal(v6cdCtx(t), v6cdTextReq(), v6cdModel, 3, 0.9, time.Now())
		require.NoError(t, nextErr)
		assert.Equal(t, "ok", nextResp.Content)
		assert.Equal(t, 2, srv.count())
	})

	t.Run("bloqueio_no_post_de_retry_exclui_provider", func(t *testing.T) {
		retryGate := make(chan struct{})
		retryArrived := make(chan struct{}, 1)
		srv := newV6CDAIServer(t,
			v6cdReply{status: http.StatusUnsupportedMediaType, body: v6cd415Body},
			v6cdReply{status: http.StatusOK, body: v6cdOKChatBody, gate: retryGate, arrived: retryArrived},
		)
		srvB := newV6CDAIServer(t, v6cdReply{status: http.StatusOK, body: v6cdOKResponsesBody})
		nativeSrv := newV6CDAIServer(t, v6cdReply{status: http.StatusOK, body: v6cdOKChatBody})
		releaseRetry := sync.OnceFunc(func() { close(retryGate) })
		defer releaseRetry()
		mediaSrv := newV6cdMediaServer(t, v6cdPNGPayload, nil, nil)
		mediaURL := mediaSrv.srv.URL + "/foto.png?sig=v14_signed_query"

		p := v6cdCustomProvider(srv.srv.URL, entity.CustomAPIStyleChatCompletions)
		pB := v6cdCustomProvider(srvB.srv.URL, entity.CustomAPIStyleResponses)
		pN := v6cdNativeProvider(nativeSrv.srv.URL)

		done := v6cdRun(p, v6cdCtx(t), v6cdImageReq(mediaURL))

		// A primeira completion está no POST de retry (texto-only após 415):
		// o slot continua preso até a call inteira terminar.
		v6cdWaitArrival(t, retryArrived, "POST de retry da primeira completion")
		assert.Equal(t, 2, srv.count(), "primeiro POST com 415 e retry em curso")

		v6cdProbeExpired(t, pB, srvB)

		// Nativo continua durante este bloqueio também.
		nativeCtx, nativeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer nativeCancel()
		nativeResp, nativeErr := pN.Complete(nativeCtx, v6cdTextReq())
		require.NoError(t, nativeErr, "nativo não espera o slot custom")
		assert.Equal(t, "ok", nativeResp.Content)

		// Libera o retry: 200 e a completion é bem-sucedida com dois POSTs.
		releaseRetry()
		outcome := v6cdAwait(t, done, "completion com retry")
		require.NoError(t, outcome.err)

		calls := srv.all()
		require.Len(t, calls, 2, "um único retry: dois POSTs no total")
		for _, call := range calls {
			assert.Equal(t, http.MethodPost, call.method)
			assert.Equal(t, "/v1/chat/completions", call.path)
		}
		assert.Contains(t, calls[0].body, "data:image/png;base64,", "primeiro POST leva a imagem inline")
		assert.NotContains(t, calls[1].body, mediaURL, "segundo POST é o retry texto-only")
		assert.NotContains(t, calls[1].body, "data:", "retry texto-only não leva mídia inline")
		assert.Equal(t, 1, mediaSrv.count(), "a imagem inline é baixada uma vez, não no retry")
	})

	t.Run("aquisicao_seguinte_apos_cancelamento_durante_http", func(t *testing.T) {
		blockGate := make(chan struct{})
		blockArrived := make(chan struct{}, 1)
		srv := newV6CDAIServer(t,
			v6cdReply{status: http.StatusOK, body: v6cdOKChatBody, gate: blockGate, arrived: blockArrived},
			v6cdReply{status: http.StatusOK, body: v6cdOKChatBody},
		)
		releaseBlock := sync.OnceFunc(func() { close(blockGate) })
		defer releaseBlock()

		p := v6cdCustomProvider(srv.srv.URL, entity.CustomAPIStyleChatCompletions)

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		done := v6cdRun(p, ctx, v6cdTextReq())

		v6cdWaitArrival(t, blockArrived, "primeiro POST")
		cancel() // cancelamento durante o HTTP em voo
		outcome := v6cdAwait(t, done, "completion cancelada")
		require.Error(t, outcome.err, "cancelamento durante o POST encerra com erro")

		// O slot foi liberado em toda saída: a aquisição seguinte é obtida com sucesso.
		resp, err := p.completeCustomMultimodal(v6cdCtx(t), v6cdTextReq(), v6cdModel, 3, 0.9, time.Now())
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, 2, srv.count())
	})

	t.Run("aquisicao_seguinte_apos_5xx", func(t *testing.T) {
		srv := newV6CDAIServer(t,
			v6cdReply{status: http.StatusInternalServerError, body: v6cd500Body},
			v6cdReply{status: http.StatusOK, body: v6cdOKChatBody},
		)
		p := v6cdCustomProvider(srv.srv.URL, entity.CustomAPIStyleChatCompletions)

		_, err := p.completeCustomMultimodal(v6cdCtx(t), v6cdTextReq(), v6cdModel, 3, 0.9, time.Now())
		require.Error(t, err)
		assert.Equal(t, 1, srv.count(), "5xx não dispara retry")

		resp, err := p.completeCustomMultimodal(v6cdCtx(t), v6cdTextReq(), v6cdModel, 3, 0.9, time.Now())
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, 2, srv.count())
	})

	t.Run("aquisicao_seguinte_apos_erro_de_validacao", func(t *testing.T) {
		srv := newV6CDAIServer(t,
			v6cdReply{status: http.StatusOK, body: v6cdTruncatedBody},
			v6cdReply{status: http.StatusOK, body: v6cdOKChatBody},
		)
		p := v6cdCustomProvider(srv.srv.URL, entity.CustomAPIStyleChatCompletions)

		_, err := p.completeCustomMultimodal(v6cdCtx(t), v6cdTextReq(), v6cdModel, 3, 0.9, time.Now())
		require.Error(t, err)
		assert.Equal(t, 1, srv.count(), "200 inválido nunca é refeito")

		resp, err := p.completeCustomMultimodal(v6cdCtx(t), v6cdTextReq(), v6cdModel, 3, 0.9, time.Now())
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, 2, srv.count())
	})

	t.Run("aquisicao_seguinte_apos_falha_no_segundo_post", func(t *testing.T) {
		srv := newV6CDAIServer(t,
			v6cdReply{status: http.StatusUnsupportedMediaType, body: v6cd415Body},
			v6cdReply{status: http.StatusInternalServerError, body: v6cd500Body},
			v6cdReply{status: http.StatusOK, body: v6cdOKChatBody},
		)
		p := v6cdCustomProvider(srv.srv.URL, entity.CustomAPIStyleChatCompletions)
		mediaSrv := newV6cdMediaServer(t, v6cdPNGPayload, nil, nil)

		_, err := p.completeCustomMultimodal(v6cdCtx(t),
			v6cdImageReq(mediaSrv.srv.URL+"/foto.png?sig=v14_signed_query"), v6cdModel, 3, 0.9, time.Now())
		require.Error(t, err)
		assert.Equal(t, 2, srv.count(), "falha no segundo POST encerra sem terceiro")
		assert.Equal(t, 1, mediaSrv.count(), "a imagem inline é baixada uma vez")

		resp, err := p.completeCustomMultimodal(v6cdCtx(t), v6cdTextReq(), v6cdModel, 3, 0.9, time.Now())
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, 3, srv.count())
	})

	t.Run("estilos_sem_anexos", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			style string
			path  string
			body  string
		}{
			{name: "vazio", style: "", path: "/v1/chat/completions", body: v6cdOKChatBody},
			{name: entity.CustomAPIStyleChatCompletions, style: entity.CustomAPIStyleChatCompletions, path: "/v1/chat/completions", body: v6cdOKChatBody},
			{name: entity.CustomAPIStyleResponses, style: entity.CustomAPIStyleResponses, path: "/v1/responses", body: v6cdOKResponsesBody},
		} {
			t.Run(tc.name, func(t *testing.T) {
				srv := newV6CDAIServer(t, v6cdReply{status: http.StatusOK, body: tc.body})
				p := v6cdCustomProvider(srv.srv.URL, tc.style)

				resp, err := p.completeCustomMultimodal(v6cdCtx(t), v6cdTextReq(), v6cdModel, 3, 0.9, time.Now())
				require.NoError(t, err, "estilo %q sem anexos completa", tc.style)
				assert.Equal(t, "ok", resp.Content)

				calls := srv.all()
				require.Len(t, calls, 1)
				assert.Equal(t, http.MethodPost, calls[0].method)
				assert.Equal(t, tc.path, calls[0].path, "estilo %q roteia o endpoint", tc.style)
			})
		}
	})
}
