# Plano de Implementação — P1 OpenAI nativo: inferência multimodal (issue #46)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** No caminho nativo do provedor OpenAI (`CustomEndpoint == false`), anexos da mensagem atual viram partes inline no wire Chat Completions (`image_url` data URL, `input_audio`, `file`), com admissão de mídia antes do primeiro GET, um único retry texto-only em 4xx com anexos enviados, erros tipados sem corpo upstream e POST sem redirect externo; texto-only permanece byte-idêntico.

**Architecture:** O arquivo novo `internal/adapters/ai/openai/input_native.go` mapeia `service.CompletionRequest` nos dois conjuntos de `[]ChatMessage` de uma completion nativa (primeira tentativa e reconstrução texto-only), delegando o contrato de preparação ao pacote F0 `mediamap` (`PrepareChatMessage` + `SupportsAll` + `ChatContentParts`). O `provider.go` ganha apenas o fio do caminho nativo: aquisição de `mediamap.DefaultAdmission` antes do primeiro GET (defer), POST via `Client.CreateChatCompletion` (erro tipado `*APIStatusError`), retry único decidido por `mediamap.RetryEligible` + `mediamap.LogRetryTextOnly`, e `RestrictRedirects: !config.CustomEndpoint` em `NewProvider` (ativa `egress.SameOriginRedirect` já existente em `client.go`). Nenhum arquivo de propriedade da F0 é alterado.

**Tech Stack:** Go 1.26 (`module github.com/msgfy/linktor`), `testing` + `github.com/stretchr/testify`, `net/http/httptest`, `encoding/json`, `encoding/base64`, `go.uber.org/zap`, `internal/adapters/ai/mediamap` (F0), `internal/application/service`, `internal/media`, `internal/egress`, `pkg/logger`, `golangci-lint` (`.golangci.yml`).

## Global Constraints

- Admissão: `mediamap.DefaultAdmission.Acquire(ctx)` **antes do primeiro GET**, mantida até o fim do retry, `release` via `defer`; texto-only **nunca** adquire; `AdmissionLimit = 2`; `Acquire` é cancelável via ctx e o `release` é vinculado à aquisição (`sync.Once`).
- Egress de mídia nativo: `egress.Policy{AllowLocal: p.client.allowLocal}` (default restritivo; `AllowLocalEndpoints` já existe em `ProviderConfig` e é repassado ao `Client`); os seis builders em `cmd/server/main.go` são da G.
- Vazamento: erros tipados sem texto upstream (`*APIStatusError` só com status; `CreateChatCompletion` nativo não lê o corpo non-200); POST sem redirect externo; escalonamento sem URL/credencial/mídia (inclusive retry falho).
- Limites preservados: 64 MiB por mídia e agregado por mensagem (bytes brutos, `media.MaxMediaBytes`, `mediamap.NewBudget()`); filename sempre sanitizado (`media.SafeFilename` via `mediamap.InlineFilename`); logs só com `message_id` UUID canônico minúsculo, nunca URL, credencial, bytes, MIME cru, `conversation_id` ou `attachment_id`.
- Motivos de degradação (vocabulário fechado): `invalid_url`, `too_large`, `empty_download`, `fetch_failed`, `provider_rejected`, `unsupported_media`. Neste adapter **nunca** se emite `unsupported_media` (`SupportsAll`; todos os tipos são enviados e um `file` rejeitado pelo provider segue o retry).
- Texto-only preserva a representação original byte-idêntica: content **string**; sem anexos não há GET, nota, log, admissão nem retry.
- Commits somente pelo controller, um arquivo por task, com code graph atualizado antes de cada commit; o implementador deixa o arquivo da task não commitado.
- Propriedade de arquivos da P1 (nada fora desta lista pode ser criado/alterado):
  - `internal/adapters/ai/openai/provider.go` (caminho nativo e `NewProvider`);
  - `internal/adapters/ai/openai/input_native*.go` (novos: implementação + testes);
  - `internal/adapters/ai/openai/custom_wire_test.go` (helper `:98–130`, call sites e fixture `:384–410` — m3).

## Escopo

**Dentro:**
- `internal/adapters/ai/openai/input_native.go` (novo): mapeamento de entrada nativa (`nativeCurrentAttachments`, `nativeMessages`).
- `internal/adapters/ai/openai/provider.go`: caminho nativo de `Complete` (`provider.go:162–217`) e `RestrictRedirects` em `NewProvider` (`provider.go:44–54`).
- Testes novos `input_native_test.go`, `input_native_multimodal_test.go`, `input_native_retry_test.go`, `input_native_admission_test.go`, `input_native_redirect_test.go`.
- Fixture m3 em `custom_wire_test.go` (`:384`), com a separação `AllowLocalEndpoints`/`custom` no helper (`:117`).

**Fora (consome, não altera):**
- Caminho custom (`completeCustomMultimodal`, `postWithRetry`, slot, `customContent`/envelope, `request_body.go`, `custom_types.go`, `complete_chat.go`, `complete_responses.go`, `complete_dispatch.go`, `retry.go`, `completion_slot.go`).
- Todos os arquivos de propriedade da F0: `client.go`, `client_test.go`, `request_body.go`, `custom_types.go`, `input_responses.go`, `chat_contract_test.go`, `provider_test.go`, `custom_provider_test.go`, `custom_retry_test.go`, golden files; `internal/adapters/ai/mediamap/**`; `internal/egress/**`; `internal/media/**`.
- `internal/api/handlers/bot.go`, use case/wiring, `cmd/server/main.go`, openrouter/anthropic/ollama/opencode, `ai_attachment_not_forwarded_non_custom` (da G).
- Testes existentes fora da P1 não são editados; o subteste `v6prNativeNoRetry` (`custom_retry_test.go:755`, `native 400 with attachments never repeats`) continua verde sem mudança (com `AllowLocalEndpoints=false` o GET de loopback é bloqueado → `fetch_failed` → `sent=0` → sem retry, 0 GETs no servidor, corpo sem URL/ID).

## Decisões de design (código real pós-F0 vs. esboço da spec)

O esboço da spec é pré-implementação; o plano usa a API real mergeada em `internal/adapters/ai/mediamap/` e `internal/adapters/ai/openai/`:

1. **Contrato de preparação (não o esboço de `input_chat.go`/`BuildChatAttachment`)**: a revisão pós-execução da F0 removeu `mediamap.BuildChatAttachment` e os shims `input_chat.go`/`input_media.go`/`inline_media.go`. A P1 usa `mediamap.PrepareChatMessage(ctx, req, atts, mediamap.NewBudget(), policy, mediamap.SupportsAll)` + `mediamap.ChatContentParts(text, notes, parts)`; a decisão **string vs array** é `len(prepared.Sent) == 0` (não `len(Parts)`).
2. **`SupportsAll`** é o predicado OpenAI (sempre `true`); não existe `Supports` booleano por tipo nem `unsupported_media` neste adapter.
3. **Admissão real**: `mediamap.DefaultAdmission.Acquire(ctx) (release func(), err error)` (não um `Release` método), `release` protegido por `sync.Once`; a P1 vive no `Provider` nativo, não usa o slot custom (`acquireCustomCompletionSlot`) nem altera `complete_dispatch.go`.
4. **Retry no provider, não no `Client`**: `openai/retry.go` (`postWithRetry`) é do caminho custom (usa `postCompletion`/envelope custom) e está fora da propriedade da P1. O caminho nativo usa `Client.CreateChatCompletion` (erro non-200 = `*APIStatusError` sem leitura de corpo, F0) e a política F0 `mediamap.RetryEligible(err, sent)` + `mediamap.LogRetryTextOnly(req, status, sent)`, extraindo o status por `errors.As(err, &statusErr)` sobre `mediamap.StatusError` (`*APIStatusError.HTTPStatus()`). Guarda adicional `ctx.Err() == nil` antes de reconstruir (equivale à guarda de `postWithRetry`) para que cancelamento nunca repita mesmo quando um 4xx chega em corrida com o cancelamento.
5. **Redirect**: `provider.go` passa `RestrictRedirects: !config.CustomEndpoint` em `ClientConfig`; `client.go:87–90` (F0) já liga isso a `egress.SameOriginRedirect` (rejeita scheme/host diferente do endpoint original, credenciais na URL e cadeia >5). Consequência conhecida: em erro de transporte o caminho nativo passa a devolver `upstreamerr.Transport` (`transport error`, sanitizado, causa preservada para `errors.Is`/`errors.As`) em vez de `"execute request: <url.Error>"`; alinhado ao critério de não vazamento, e nenhum teste existente fixa o texto antigo do caminho nativo (os testes de `client_test.go` usam `NewClient` direto com `RestrictRedirects=false`). O caminho custom não muda (`egress.NewHTTPClient` já tem seu `CheckRedirect`).
6. **Política de egress**: reutiliza `p.client.allowLocal` (já preenchido por `ProviderConfig.AllowLocalEndpoints -> ClientConfig.AllowLocalEndpoints -> Client.allowLocal`); nenhum campo novo de configuração.
7. **Somente a mensagem atual (última) mapeia anexos**, espelhando `mapMessages` do custom e o fora-de-escopo do orquestrador ("anexos do histórico (somente a mensagem atual)"). Anexos de mensagens anteriores são ignorados: sem GET, nota, log ou admissão. Uma request cuja última mensagem não tem anexos é "texto-only" para admissão e retry.
8. **Reconstrução do retry em memória**: `nativeMessages` devolve `first` e `retry` (`[]ChatMessage`) na mesma passada, a partir da mesma preparação (sem novo download, sem nova nota/log); `retry` só é usado quando `sent > 0`.
9. **m3**: o helper `v6wComplete` (`custom_wire_test.go:98–130`) passa a receber `allowLocal` separado de `custom` (a spec cita `custom_wire_test.go:117`); os 4 call sites custom passam `allowLocal=true` (como antes); a fixture nativa vira dois subtests: positiva com egress local e negativa com política restritiva.
10. **Sem `ChatResponseMessage` no caminho nativo**: `Complete` nativo já usa `resp.Choices[0].Message` (`ChatResponseMessage.Content` string, F0) — nada muda na resposta.
11. **Sem alteração em `provider_test.go`/`custom_provider_test.go`/`custom_retry_test.go`**: os fixtures atuais continuam verdes (texto-only idêntico; anexo nativo com política restritiva degrada e não repete).
12. **Erros de decode do 200 sanitizados no provider**: `client.go:456–460` (F0) só usa `upstreamerr.InvalidResponse` quando `DecodeChoiceErrors` está ligado (gateways); no caminho nativo (`decodeChoiceErrors=false`) o erro de `json.Unmarshal` é `fmt.Errorf("unmarshal response: %w", cause)` e o texto de `*json.UnmarshalTypeError` embute valores upstream (ex.: `cannot unmarshal number 99999999999999999999999 into Go struct field ChatCompletionResponse.created of type int64`), que chegariam ao escalonamento (`generate_ai_response.go:244`). `client.go` é da F0 e não é alterado: `provider.go` sanitiza o erro final do caminho nativo com `nativeResponseError` → `upstreamerr.InvalidResponse(err)` (pacote consumido, não alterado — propriedade da P2), para `*json.UnmarshalTypeError`/`*json.SyntaxError`; o wrap final cobre a primeira tentativa e o retry. Efeito: erro de decode passa a `OpenAI completion failed: invalid response from gateway` (causa preservada via `Unwrap`), nenhum teste existente do provider fixa o texto legado (os testes de `client_test.go` chamam `NewClient` direto).
13. **BaseURL dos fixtures nativos**: `client.go:276` concatena `baseURL+"/chat/completions"` sem normalização; `ntvProvider` usa `serverURL + "/v1"` (sem barra final) para o caminho ser exatamente `/v1/chat/completions` (o helper custom de `custom_wire_test.go` mantém `/v1/` porque `egress.BuildEndpoint` normaliza).

## Arquivos tocados (lista completa e definitiva)

| Arquivo | Operação | Task |
|---|---|---|
| `internal/adapters/ai/openai/input_native_test.go` | criar (helpers + testes do mapeamento) | 1 |
| `internal/adapters/ai/openai/input_native.go` | criar (mapeamento nativo) | 2 |
| `internal/adapters/ai/openai/input_native_multimodal_test.go` | criar (wire/degradação/log) | 3 |
| `internal/adapters/ai/openai/input_native_retry_test.go` | criar (matriz de retry/log) | 4 |
| `internal/adapters/ai/openai/input_native_admission_test.go` | criar (admissão) | 5 |
| `internal/adapters/ai/openai/input_native_redirect_test.go` | criar (redirect) | 6 |
| `internal/adapters/ai/openai/custom_wire_test.go` | alterar (`:98–130` helper, 4 call sites custom, `:384–410` m3) | 7 |
| `internal/adapters/ai/openai/provider.go` | alterar (`NewProvider` e caminho nativo de `Complete`) | 8 |

Todos os arquivos criados satisfazem `input_native*.go`; nenhum outro arquivo é criado ou alterado.

## Contratos de `input_native.go` (assinaturas exatas)

```go
// input_native.go (package openai)
func nativeCurrentAttachments(req *service.CompletionRequest) []service.MediaAttachment
func (p *Provider) nativeMessages(ctx context.Context, req *service.CompletionRequest) (first, retry []ChatMessage, sent int, err error)
```

Comportamento de `nativeMessages`:
- `first`/`retry` começam com `make([]ChatMessage, 0, len(req.Messages)+1)` (não-nil mesmo vazios).
- `req.SystemPrompt != ""` → mensagem `system` com content string em ambos.
- Para cada `msg` de `req.Messages`: conteúdo inicial string `msg.Content` em ambos; somente se `i == len(req.Messages)-1 && len(msg.Attachments) > 0` chama `mediamap.PrepareChatMessage(ctx, req, msg.Attachments, mediamap.NewBudget(), egress.Policy{AllowLocal: p.client.allowLocal}, mediamap.SupportsAll)`:
  - erro → devolve `nil, nil, 0, err` (ctx cancelado antes/depois do GET aborta sem partes/notas);
  - `sent = len(prepared.Sent)`;
  - `sent == 0` → `first[i].Content = retry[i].Content = mediamap.CombineTextNotes(msg.Content, prepared.Notes)` (string; igual a `msg.Content` quando não há notas);
  - `sent > 0` → `first[i].Content = mediamap.ChatContentParts(msg.Content, prepared.Notes, prepared.Parts)` (`[]mediamap.ChatPart`); `retry[i].Content = mediamap.CombineTextNotes(msg.Content, notas+RetryAttachmentNote(att) para cada att em prepared.Sent)`.
- Mensagens não-últimas (inclusive com anexos) e último sem anexos preservam `Content` string original (sem GET/nota/log).

## Rastreabilidade requisitos da spec → tasks

| Requisito da spec P1 | Tasks |
|---|---|
| 1. Admissão (`Acquire` antes do 1º GET, defer até o fim do retry, texto-only não adquire) | 5 (testes), 8 (fio em `provider.go`); primitiva F0 coberta em `mediamap/admission_test.go` |
| 2. Mapeamento (image → `image_url` data URL; audio → `input_audio`; demais → `file`; `SupportsAll`; sem anexos string byte-idêntica) | 1, 2, 3 (wire), 8 |
| 3. Degradação (vocabulário fechado, nota no prompt + log, sem `unsupported_media`) | 2, 3, 8 (via `PrepareChatMessage`) |
| 4. Retry (4xx com anexos enviados → 1 reconstrução texto-only sem re-download + log; 4xx sem anexos/5xx/timeout propagam; cancelamento não repete) | 1 (reconstrução), 4 (matriz/log), 8 |
| 5. Erros tipados (status, sem corpo upstream; nada de mídia no escalonamento; decode de 200 sanitizado) | 4 (negativos hostis + overflow de `created` na 1ª tentativa e no retry), 8 (`*APIStatusError` + `RetryEligible` + `nativeResponseError`/`upstreamerr.InvalidResponse`) |
| 6. Redirect de POST (`CheckRedirect` rejeita host diferente do endpoint) | 6, 8 (`RestrictRedirects: !CustomEndpoint`) |
| 7. Fixture `custom_wire_test.go:384` (m3: positiva com egress local + negativa restritiva) | 7 |
| Critérios de aceite (comando focado `^TestNative(Multimodal\|Retry\|Admission\|Redirect)`, suíte do pacote, lint, texto-only byte-idêntico) | 1–7 (testes), 8 (gate) |

## Riscos e pontos de atenção

- **Pacote único**: todas as tasks editam o pacote `openai`; `go test ./internal/adapters/ai/openai` compila o pacote inteiro (inclusive `_test.go`). Por isso a cadeia de `Depends on:` é serial (mesma política do plano F0): dois subagentes nunca testam/compilam o pacote ao mesmo tempo.
- **Helpers de teste compartilhados**: `input_native_test.go` (Task 1) define os helpers `ntv*` que as Tasks 3–6 usam. Antes da Task 8 alguns helpers ainda não são referenciados por nenhum teste; o gate de lint é o final (Task 8), quando todos estão em uso. Não rodar lint como gate intermediário.
- **Estado global `mediamap.DefaultAdmission`**: os testes de admissão seguram permissões via `ntvHoldDefaultPermits` (release registrado em `t.Cleanup`, idempotente) e fecham gates com `sync.OnceFunc` cujo `t.Cleanup(releaseGate)` é registrado **depois** dos `newNtvServer` (LIFO: libera o handler bloqueado antes de qualquer `srv.Close()`, então falha de asserção não pendura o Close); nenhum teste novo usa `t.Parallel()`; testes existentes não tocam `DefaultAdmission`. Ordem sequencial garante que um `require` falho não vaza permissão.
- **`RestrictRedirects` muda o texto de erro de transporte nativo** para `"transport error"` (`upstreamerr.Transport`); `errors.Is(err, context.DeadlineExceeded/Canceled)` continua verdadeiro pelo `Unwrap`. Checado: nenhum teste existente do caminho nativo fixa o texto antigo.
- **Decode de 200 sanitizado no provider**: `nativeResponseError` converte `*json.UnmarshalTypeError`/`*json.SyntaxError` em `upstreamerr.InvalidResponse` (`"invalid response from gateway"`), preservando a causa via `Unwrap`; `client.go` (F0) não é tocado e os testes de decode legados de `client_test.go` chamam `NewClient` direto (não passam pelo provider). A sanitização cobre o erro final das duas tentativas (primeira e retry).
- **`custom_wire_test.go` (Task 7)**: a fixture positiva nativa fica vermelha entre a Task 7 e a Task 8 (o nativo ainda não mapeia anexos); os demais subtests de `TestV6Wire` e `TestV6InlineSize` continuam verdes. O subteste `nativo 400 with attachments never repeats` de `custom_retry_test.go` permanece verde porque a política restritiva degrada antes do GET (`sent == 0`, sem retry, `srv.downloads() == 0` no servidor).
- **Fixtures de loopback**: o POST nativo usa o `http.Client` padrão (sem política de egress; `Transport` continua `nil` — `TestNewClient_GlobalProviderUsesDefaultTransport` segue verde), então o API server em loopback responde independentemente de `AllowLocalEndpoints`. `AllowLocalEndpoints` governa apenas o GET de mídia (`egress.Policy`).
- **Testes de log em subprocesso**: seguem o padrão do pacote (`os.Args[0]` + `-test.run=^Teste$` + env var); `logger.Init` só roda no processo filho, sem afetar o logger global dos outros testes.
- **Timing**: esperas de admissão usam canais de chegada (`arrived`) e, para provar bloqueio, apenas `context.WithTimeout` curto (150 ms) com `require.ErrorIs(context.DeadlineExceeded)`; sem sleeps em asserções (o único `Sleep(30ms)` serve para cancelar uma espera já bloqueada).
- **`input_native_test.go` Task 1 é vermelha por build** (`nativeMessages`/`nativeCurrentAttachments` indefinidos); é a entrega da task e fecha na Task 2. As Tasks 3–7 são vermelhas por asserção (compilam sem símbolos novos).
- **`golangci-lint`**: atenção a `unused` (nenhum helper `ntv*` pode sobrar sem uso na Task 8), `goimports` com `local-prefixes` (ordem: std, terceiros, `github.com/msgfy/linktor/...`), `prealloc`, `gofmt`.
- **Fora da P1**: `ai_attachment_not_forwarded_non_custom` (usecase/service) só é removido na G; este plano não altera esses arquivos.

---

## Phase 1: Núcleo do mapeamento nativo

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 1: Testes do mapeamento de entrada nativa (`input_native_test.go`, helpers compartilhados)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/input_native_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestNativeMultimodalMapping' -count=1` — expected to FAIL to build with `p.nativeMessages undefined` and `undefined: nativeCurrentAttachments`. The red test is this task's deliverable.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nothing (usa apenas API existente: `NewProvider`, `ProviderConfig`, `service.*`, `mediamap.ChatPart`, `media.MaxMediaBytes`, `httptest`).
- Produces (helpers `ntv*` reutilizados pelas Tasks 3–6): `ntvKey`, `ntvModel`, `ntvSecret`, `ntvMessageID`, `ntvConvID`, `ntvAttachID`, `ntvChatOK`, `ntvFailBody`, `ntvPNG`, `ntvWAV`, `ntvMP4`, `ntvPDF`, tipos `ntvCall`/`ntvReply`/`ntvServer`/`ntvWireMessage`, `newNtvServer`, `(*ntvServer).url/postsCount/getsTotal/getsPath/allCalls/setGetGate`, `ntvProvider`, `ntvComplete`, `ntvImageAtt`, `ntvImageRequest`, `ntvWireMessages`, `ntvLastContent`, `ntvChatParts`, `ntvChatText`, `ntvDecodeDataURL`, `ntvLogEvents`, `ntvHoldDefaultPermits`, `ntvAcquireAllNow`; contrato dos testes `TestNativeMultimodalMapping*` (Tasks 1–2).

- [ ] **Step 1: Write the test file**

```go
package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

const (
	ntvKey       = "sk-ntv-key"
	ntvModel     = "ntv-model"
	ntvSecret    = "ntv-corpo-segredo"
	ntvMessageID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	ntvConvID    = "6ba7b811-9dad-11d1-80b4-00c04fd430c8"
	ntvAttachID  = "6ba7b812-9dad-11d1-80b4-00c04fd430c8"

	ntvChatOK   = `{"id":"chatcmpl-ntv","object":"chat.completion","created":1,"model":"ntv-model","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	ntvFailBody = `{"error":{"message":"` + ntvSecret + `"}}`
)

var (
	ntvPNG = []byte("\x89PNG\r\n\x1a\nntv-png")
	ntvWAV = []byte("RIFF\x18\x00\x00\x00WAVEntv")
	ntvMP4 = []byte("\x00\x00\x00\x18ftypmp42ntv-mp4")
	ntvPDF = []byte("%PDF-1.4\nntv-pdf\n")
)

// ntvCall records one POST that reached the test API server.
type ntvCall struct {
	method string
	path   string
	body   string
}

// ntvReply is one scripted API reply; the last reply repeats. gate/arrived
// hold a reply in flight for the admission tests.
type ntvReply struct {
	status  int
	body    string
	gate    <-chan struct{}
	arrived chan<- struct{}
}

// ntvServer serves attachment GETs from media (404 when absent; an empty
// payload is served as 200 with zero bytes) and scripted POST replies,
// counting GETs per path and recording every POST.
type ntvServer struct {
	mu         sync.Mutex
	calls      []ntvCall
	gets       map[string]int
	posts      int
	replies    []ntvReply
	media      map[string][]byte
	getGate    <-chan struct{}
	getArrived chan<- struct{}
	srv        *httptest.Server
}

func newNtvServer(t *testing.T, media map[string][]byte, replies ...ntvReply) *ntvServer {
	t.Helper()
	if replies == nil {
		replies = []ntvReply{{status: http.StatusOK, body: ntvChatOK}}
	}
	s := &ntvServer{media: media, replies: replies, gets: map[string]int{}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.mu.Lock()
			s.gets[r.URL.Path]++
			gate, arrived := s.getGate, s.getArrived
			s.mu.Unlock()
			if arrived != nil {
				select {
				case arrived <- struct{}{}:
				default:
				}
			}
			if gate != nil {
				<-gate
			}
			payload, ok := s.media[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(payload)
			return
		}
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.calls = append(s.calls, ntvCall{method: r.Method, path: r.URL.Path, body: string(body)})
		s.posts++
		index := s.posts - 1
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
		w.WriteHeader(reply.status)
		_, _ = io.WriteString(w, reply.body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *ntvServer) url(path string) string { return s.srv.URL + path }

func (s *ntvServer) setGetGate(gate <-chan struct{}, arrived chan<- struct{}) {
	s.mu.Lock()
	s.getGate, s.getArrived = gate, arrived
	s.mu.Unlock()
}

func (s *ntvServer) postsCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.posts
}

func (s *ntvServer) getsTotal() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.gets {
		total += n
	}
	return total
}

func (s *ntvServer) getsPath(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets[path]
}

func (s *ntvServer) allCalls() []ntvCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ntvCall(nil), s.calls...)
}

func ntvProvider(t *testing.T, serverURL string, allowLocal bool) *Provider {
	t.Helper()
	// Native CreateChatCompletion concatenates baseURL+"/chat/completions"
	// without path normalization (client.go:276): no trailing slash here, or
	// the path becomes /v1//chat/completions.
	return NewProvider(&ProviderConfig{
		APIKey:              ntvKey,
		BaseURL:             serverURL + "/v1",
		RateLimit:           100000,
		Timeout:             30 * time.Second,
		AllowLocalEndpoints: allowLocal,
	})
}

func ntvComplete(t *testing.T, p *Provider, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return p.Complete(ctx, req)
}

func ntvImageAtt(url string) service.MediaAttachment {
	return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: url}
}

func ntvImageRequest(url string) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:     ntvModel,
		MessageID: ntvMessageID,
		Messages: []service.Message{{
			Role: "user", Content: "olha",
			Attachments: []service.MediaAttachment{ntvImageAtt(url)},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	}
}

type ntvWireMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func ntvWireMessages(t *testing.T, body string) []ntvWireMessage {
	t.Helper()
	var wire struct {
		Messages []ntvWireMessage `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &wire), body)
	return wire.Messages
}

func ntvLastContent(t *testing.T, body string) json.RawMessage {
	t.Helper()
	msgs := ntvWireMessages(t, body)
	require.NotEmpty(t, msgs, "corpo sem mensagens: %s", body)
	return msgs[len(msgs)-1].Content
}

func ntvChatParts(t *testing.T, body string) []mediamap.ChatPart {
	t.Helper()
	raw := ntvLastContent(t, body)
	require.NotEmpty(t, raw)
	require.Equal(t, byte('['), raw[0], "com anexos enviados o content é array: %s", raw)
	var parts []mediamap.ChatPart
	require.NoError(t, json.Unmarshal(raw, &parts), string(raw))
	return parts
}

func ntvChatText(t *testing.T, body string) string {
	t.Helper()
	raw := ntvLastContent(t, body)
	require.NotEmpty(t, raw)
	require.Equal(t, byte('"'), raw[0], "texto-only/retry mantém content string: %s", raw)
	var text string
	require.NoError(t, json.Unmarshal(raw, &text), string(raw))
	return text
}

func ntvDecodeDataURL(t *testing.T, dataURL, prefix string) []byte {
	t.Helper()
	require.True(t, strings.HasPrefix(dataURL, prefix), "prefixo do data URL %q: %q", prefix, dataURL)
	require.NotContains(t, dataURL, "\n", "data URL não pode ter quebras de linha")
	require.NotContains(t, dataURL, "\r", "data URL não pode ter quebras de linha")
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(dataURL, prefix))
	require.NoError(t, err, "data URL deve ser base64 padrão")
	return decoded
}

func ntvLogEvents(t *testing.T, output, msg string) []map[string]any {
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

// ntvHoldDefaultPermits takes n permits from the shared DefaultAdmission and
// returns their aggregate release; each release is idempotent and also runs in
// t.Cleanup so a failed assertion never leaks a permit to another test.
func ntvHoldDefaultPermits(t *testing.T, n int) func() {
	t.Helper()
	releases := make([]func(), 0, n)
	for i := 0; i < n; i++ {
		rel, err := mediamap.DefaultAdmission.Acquire(context.Background())
		require.NoError(t, err)
		releases = append(releases, rel)
		t.Cleanup(rel)
	}
	return func() {
		for _, rel := range releases {
			rel()
		}
	}
}

// ntvAcquireAllNow proves that n permits are free: it takes all of them with a
// short timeout and releases them.
func ntvAcquireAllNow(t *testing.T, n int) {
	t.Helper()
	releases := make([]func(), 0, n)
	for i := 0; i < n; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		rel, err := mediamap.DefaultAdmission.Acquire(ctx)
		cancel()
		require.NoError(t, err, "permissão %d deveria estar livre (vazamento de release?)", i)
		releases = append(releases, rel)
		t.Cleanup(rel)
	}
	for _, rel := range releases {
		rel()
	}
}

func TestNativeMultimodalMappingTextOnly(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	p := ntvProvider(t, mediaSrv.srv.URL, true)

	t.Run("sem_anexos_mensagens_intactas", func(t *testing.T) {
		req := &service.CompletionRequest{
			SystemPrompt: "sys",
			Messages: []service.Message{
				{Role: "user", Content: "u1"},
				{Role: "assistant", Content: "a1"},
				{Role: "user", Content: "u2"},
			},
		}
		first, retry, sent, err := p.nativeMessages(context.Background(), req)
		require.NoError(t, err)
		assert.Zero(t, sent)
		want := []ChatMessage{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "u1"},
			{Role: "assistant", Content: "a1"},
			{Role: "user", Content: "u2"},
		}
		assert.Equal(t, want, first, "content string idêntico ao atual")
		assert.Equal(t, want, retry)
		assert.Zero(t, mediaSrv.getsTotal())
		assert.Nil(t, nativeCurrentAttachments(req))
	})

	t.Run("sem_mensagens_listas_vazias", func(t *testing.T) {
		req := &service.CompletionRequest{}
		first, retry, sent, err := p.nativeMessages(context.Background(), req)
		require.NoError(t, err)
		assert.Zero(t, sent)
		assert.NotNil(t, first)
		assert.NotNil(t, retry)
		assert.Empty(t, first)
		assert.Empty(t, retry)
		assert.Nil(t, nativeCurrentAttachments(req))
	})

	t.Run("anexos_do_historico_ignorados", func(t *testing.T) {
		req := &service.CompletionRequest{Messages: []service.Message{
			{Role: "user", Content: "antiga", Attachments: []service.MediaAttachment{ntvImageAtt(mediaSrv.url("/foto.png"))}},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "atual"},
		}}
		first, retry, sent, err := p.nativeMessages(context.Background(), req)
		require.NoError(t, err)
		assert.Zero(t, sent, "somente a mensagem atual mapeia anexos")
		assert.Zero(t, mediaSrv.getsTotal(), "anexo do histórico não é buscado")
		assert.Nil(t, nativeCurrentAttachments(req))
		want := []ChatMessage{
			{Role: "user", Content: "antiga"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "atual"},
		}
		assert.Equal(t, want, first)
		assert.Equal(t, want, retry)
	})
}

func TestNativeMultimodalMappingParts(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{
		"/foto.png":  ntvPNG,
		"/audio.wav": ntvWAV,
		"/clip.mp4":  ntvMP4,
		"/doc.pdf":   ntvPDF,
		"/fig.png":   ntvPNG,
	})
	p := ntvProvider(t, mediaSrv.srv.URL, true)

	t.Run("imagem_audio_video_arquivo_em_ordem", func(t *testing.T) {
		req := &service.CompletionRequest{Messages: []service.Message{{
			Role: "user", Content: "olha",
			Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: mediaSrv.url("/foto.png")},
				{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: mediaSrv.url("/audio.wav")},
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: mediaSrv.url("/clip.mp4")},
				{Type: "document", MimeType: "application/pdf", Filename: "rel/a'b.pdf", URL: mediaSrv.url("/doc.pdf")},
				{Type: "sticker", MimeType: "image/png", Filename: "fig.png", URL: mediaSrv.url("/fig.png")},
			},
		}}}
		before := mediaSrv.getsTotal()
		first, _, sent, err := p.nativeMessages(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, 5, sent)
		assert.Equal(t, before+5, mediaSrv.getsTotal(), "um GET por anexo")
		require.Len(t, first, 1)
		parts, ok := first[0].Content.([]mediamap.ChatPart)
		require.True(t, ok, "com partes enviadas o content é []mediamap.ChatPart: %T", first[0].Content)
		require.Len(t, parts, 6, "parte texto + cinco mídias na ordem dos anexos")
		assert.Equal(t, mediamap.ChatPart{Type: "text", Text: "olha"}, parts[0])
		require.NotNil(t, parts[1].ImageURL)
		assert.Equal(t, "image_url", parts[1].Type)
		assert.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(ntvPNG), parts[1].ImageURL.URL)
		require.NotNil(t, parts[2].InputAudio)
		assert.Equal(t, "input_audio", parts[2].Type)
		assert.Equal(t, base64.StdEncoding.EncodeToString(ntvWAV), parts[2].InputAudio.Data, "input_audio leva base64 puro")
		assert.Equal(t, "wav", parts[2].InputAudio.Format)
		require.NotNil(t, parts[3].File)
		assert.Equal(t, "file", parts[3].Type)
		assert.Equal(t, "data:video/mp4;base64,"+base64.StdEncoding.EncodeToString(ntvMP4), parts[3].File.FileData)
		assert.Equal(t, "clip.mp4", parts[3].File.Filename)
		require.NotNil(t, parts[4].File)
		assert.Equal(t, "file", parts[4].Type)
		assert.Equal(t, "data:application/pdf;base64,"+base64.StdEncoding.EncodeToString(ntvPDF), parts[4].File.FileData)
		assert.Equal(t, "rel_a_b.pdf", parts[4].File.Filename, "filename sanitizado")
		require.NotNil(t, parts[5].File)
		assert.Equal(t, "file", parts[5].Type, "tipo desconhecido também é enviado como file (SupportsAll)")
		assert.Equal(t, "fig.png", parts[5].File.Filename)
		assert.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(ntvPNG), parts[5].File.FileData)
	})

	t.Run("sem_texto_nao_emite_parte_text", func(t *testing.T) {
		req := &service.CompletionRequest{Messages: []service.Message{{
			Role:        "user",
			Attachments: []service.MediaAttachment{ntvImageAtt(mediaSrv.url("/foto.png"))},
		}}}
		first, retry, sent, err := p.nativeMessages(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, 1, sent)
		parts, ok := first[0].Content.([]mediamap.ChatPart)
		require.True(t, ok)
		require.Len(t, parts, 1, "sem texto/notas não há parte text")
		assert.Equal(t, "image_url", parts[0].Type)
		retryText, ok := retry[0].Content.(string)
		require.True(t, ok, "retry é string")
		assert.Equal(t, `[Anexo image "foto.png" retirado nesta tentativa somente texto.]`, retryText)
	})
}

func TestNativeMultimodalMappingDegradation(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{
		"/ok.png":    ntvPNG,
		"/empty.bin": {},
		"/first.png": ntvPNG,
	})
	p := ntvProvider(t, mediaSrv.srv.URL, true)
	req := &service.CompletionRequest{Messages: []service.Message{{
		Role: "user", Content: "olha",
		Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "inv.png", URL: "ftp://example.invalid/inv.png"},
			{Type: "document", MimeType: "application/pdf", Filename: "grande.pdf", URL: mediaSrv.url("/ok.png"), SizeBytes: media.MaxMediaBytes + 1},
			{Type: "image", MimeType: "image/png", Filename: "sumiu.png", URL: mediaSrv.url("/sumiu.png")},
			{Type: "document", MimeType: "application/octet-stream", Filename: "vazio.bin", URL: mediaSrv.url("/empty.bin")},
			{Type: "image", MimeType: "image/png", Filename: "primeira.png", URL: mediaSrv.url("/first.png"), SizeBytes: media.MaxMediaBytes},
			{Type: "image", MimeType: "image/png", Filename: "depois.png", URL: mediaSrv.url("/ok.png"), SizeBytes: media.MaxMediaBytes - 5},
		},
	}}}
	first, retry, sent, err := p.nativeMessages(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, 1, sent, "só a primeira imagem dentro do saldo é enviada")
	assert.Equal(t, 3, mediaSrv.getsTotal(), "GETs: /sumiu.png (404), /empty.bin (vazio) e /first.png")
	assert.Equal(t, 1, mediaSrv.getsPath("/sumiu.png"))
	assert.Equal(t, 1, mediaSrv.getsPath("/empty.bin"))
	assert.Equal(t, 1, mediaSrv.getsPath("/first.png"))
	assert.Zero(t, mediaSrv.getsPath("/ok.png"), "URL inválida e acima do teto/saldo não fazem GET")

	require.Len(t, first, 1)
	parts, ok := first[0].Content.([]mediamap.ChatPart)
	require.True(t, ok, "com uma parte enviada o content é array")
	require.Len(t, parts, 2, "parte texto com notas + imagem enviada")
	assert.Equal(t, "text", parts[0].Type)
	lines := strings.Split(parts[0].Text, "\n")
	require.Len(t, lines, 6, "texto + cinco notas de degradação")
	assert.Equal(t, "olha", lines[0])
	assert.Contains(t, lines[1], "URL inválida")
	assert.Contains(t, lines[2], "tamanho acima do limite")
	assert.Contains(t, lines[2], "grande.pdf")
	assert.Contains(t, lines[3], "falha ao obter o arquivo")
	assert.Contains(t, lines[4], "arquivo vazio")
	assert.Contains(t, lines[5], "tamanho acima do limite")
	assert.Contains(t, lines[5], "depois.png")
	assert.NotContains(t, parts[0].Text, "tipo não suportado pelo provedor", "SupportsAll não emite unsupported_media")
	assert.Equal(t, "image_url", parts[1].Type)

	retryText, ok := retry[0].Content.(string)
	require.True(t, ok, "retry é content string: %T", retry[0].Content)
	retryLines := strings.Split(retryText, "\n")
	require.Len(t, retryLines, 7, "texto + cinco notas de degradação + nota de retirada")
	assert.Equal(t, "olha", retryLines[0])
	assert.Equal(t, `[Anexo image "primeira.png" retirado nesta tentativa somente texto.]`, retryLines[6])
}

func TestNativeMultimodalMappingPolicy(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	p := ntvProvider(t, mediaSrv.srv.URL, false) // política restritiva: loopback bloqueado
	req := &service.CompletionRequest{Messages: []service.Message{{
		Role:        "user",
		Content:     "olha",
		Attachments: []service.MediaAttachment{ntvImageAtt(mediaSrv.url("/foto.png"))},
	}}}
	first, retry, sent, err := p.nativeMessages(context.Background(), req)
	require.NoError(t, err)
	assert.Zero(t, sent, "política restritiva degrada antes de enviar")
	assert.Zero(t, mediaSrv.getsTotal(), "o GET de loopback é bloqueado no dial")
	text, ok := first[0].Content.(string)
	require.True(t, ok, "tudo degradado mantém content string")
	assert.Contains(t, text, "falha ao obter o arquivo")
	assert.Equal(t, first, retry, "sem parte enviada, retry não muda o conteúdo")
}

func TestNativeMultimodalMappingCancel(t *testing.T) {
	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	p := ntvProvider(t, mediaSrv.srv.URL, true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := &service.CompletionRequest{Messages: []service.Message{{
		Role:        "user",
		Content:     "olha",
		Attachments: []service.MediaAttachment{ntvImageAtt(mediaSrv.url("/foto.png"))},
	}}}
	first, retry, sent, err := p.nativeMessages(ctx, req)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, first)
	assert.Nil(t, retry)
	assert.Zero(t, sent)
	assert.Zero(t, mediaSrv.getsTotal())
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai -run '^TestNativeMultimodalMapping' -count=1`
Expected: FAIL to build — `p.nativeMessages undefined` e `undefined: nativeCurrentAttachments`. The red test is this task's deliverable.

---

## Phase 2: Mapeamento nativo

> **Execution:** non-blocking — level 2 of the dependency graph. 1 task, one subagent, dispatched as soon as it is available.

### Task 2: Implementar `input_native.go`

**Depends on:** [1]

**Files:**
- Create: `internal/adapters/ai/openai/input_native.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestNativeMultimodalMapping' -count=1` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: tests da Task 1 (`nativeMessages`, `nativeCurrentAttachments`); `mediamap.PrepareChatMessage`, `mediamap.NewBudget`, `mediamap.SupportsAll`, `mediamap.ChatContentParts`, `mediamap.CombineTextNotes`, `mediamap.RetryAttachmentNote`, `mediamap.Prepared`, `mediamap.ChatPart`, `egress.Policy`, `service.CompletionRequest/Message/MediaAttachment`, `Provider.client.allowLocal`.
- Produces: `nativeCurrentAttachments(req *service.CompletionRequest) []service.MediaAttachment`; `(*Provider).nativeMessages(ctx context.Context, req *service.CompletionRequest) (first, retry []ChatMessage, sent int, err error)` (consumidos pela Task 8).

- [ ] **Step 1: Write `input_native.go`**

```go
package openai

import (
	"context"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
)

// nativeCurrentAttachments returns the attachments of the current message (the
// last of req.Messages), the only ones the native path maps: history keeps its
// text untouched, mirroring the custom path. It never allocates.
func nativeCurrentAttachments(req *service.CompletionRequest) []service.MediaAttachment {
	if len(req.Messages) == 0 {
		return nil
	}
	return req.Messages[len(req.Messages)-1].Attachments
}

// nativeMessages maps the service request onto the two message lists of one
// native Chat Completions completion: first is the multimodal attempt and
// retry is its text-only rebuild, both built from the same preparation (no new
// download on the retry). System prompt and history are text-only string
// contents, byte-identical to the previous representation. The current (last)
// message maps its attachments through mediamap.PrepareChatMessage with
// SupportsAll and the egress policy derived from AllowLocalEndpoints: with no
// really sent part it keeps string content (text plus degradation notes;
// identical to the original text when there are no notes); with sent parts it
// carries mediamap.ChatContentParts (text part first, media parts in order)
// and its retry content is the string text plus the degradation notes and one
// RetryAttachmentNote per sent attachment. sent is the number of attachments
// really sent (the retry gate). A canceled context aborts with its error and
// no message list.
func (p *Provider) nativeMessages(ctx context.Context, req *service.CompletionRequest) (first, retry []ChatMessage, sent int, err error) {
	first = make([]ChatMessage, 0, len(req.Messages)+1)
	retry = make([]ChatMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		system := ChatMessage{Role: "system", Content: req.SystemPrompt}
		first = append(first, system)
		retry = append(retry, system)
	}
	last := len(req.Messages) - 1
	for i, msg := range req.Messages {
		current := ChatMessage{Role: msg.Role, Content: msg.Content}
		rebuild := ChatMessage{Role: msg.Role, Content: msg.Content}
		if i == last && len(msg.Attachments) > 0 {
			prepared, prepErr := mediamap.PrepareChatMessage(ctx, req, msg.Attachments,
				mediamap.NewBudget(), egress.Policy{AllowLocal: p.client.allowLocal}, mediamap.SupportsAll)
			if prepErr != nil {
				return nil, nil, 0, prepErr
			}
			sent = len(prepared.Sent)
			textOnly := mediamap.CombineTextNotes(msg.Content, prepared.Notes)
			if sent == 0 {
				current.Content = textOnly
				rebuild.Content = textOnly
			} else {
				current.Content = mediamap.ChatContentParts(msg.Content, prepared.Notes, prepared.Parts)
				notes := make([]string, 0, len(prepared.Notes)+len(prepared.Sent))
				notes = append(notes, prepared.Notes...)
				for _, att := range prepared.Sent {
					notes = append(notes, mediamap.RetryAttachmentNote(att))
				}
				rebuild.Content = mediamap.CombineTextNotes(msg.Content, notes)
			}
		}
		first = append(first, current)
		retry = append(retry, rebuild)
	}
	return first, retry, sent, nil
}
```

- [ ] **Step 2: Run the mapping tests**

Run: `go test ./internal/adapters/ai/openai -run '^TestNativeMultimodalMapping' -count=1`
Expected: PASS (os cinco `TestNativeMultimodalMapping*`).

---

## Phase 3: Wire multimodal nativo (payload, degradação e log)

> **Execution:** non-blocking — level 3 of the dependency graph. 1 task, one subagent, dispatched as soon as it is available.

### Task 3: Testes black-box do wire multimodal (`input_native_multimodal_test.go`)

**Depends on:** [1, 2]

**Files:**
- Create: `internal/adapters/ai/openai/input_native_multimodal_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestNativeMultimodal(Wire|Degrade)' -count=1` — expected to FAIL on assertions (o caminho nativo ainda descarta anexos: sem GET, corpo string, sem notas). Red é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers `ntv*` e constantes de `input_native_test.go` (Task 1: `ntvServer`, `newNtvServer`, `ntvReply`, `ntvProvider`, `ntvComplete`, `ntvImageAtt`, `ntvImageRequest`, `ntvChatParts`, `ntvChatText`, `ntvDecodeDataURL`, `ntvLogEvents`, `ntvPNG/WAV/MP4/PDF`, `ntvKey/Model/Secret/MessageID/ConvID/AttachID/FailBody/ChatOK`); `Provider.Complete`, `ChatCompletionRequest`, `ChatMessage`, `service.*`, `media.MaxMediaBytes`, `mediamap.Reason*`, `logger.Init`.
- Produces: contrato dos testes `TestNativeMultimodalWireTextOnly`, `TestNativeMultimodalWirePayload`, `TestNativeMultimodalWireDegrade`, `TestNativeMultimodalWireAllDegraded`, `TestNativeMultimodalDegradeLog` (verdes na Task 8).

- [ ] **Step 1: Write the test file**

```go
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
```

- [ ] **Step 2: Run the tests and record the result**

Run: `go test ./internal/adapters/ai/openai -run '^TestNativeMultimodal(Wire|Degrade)' -count=1`
Expected: FAIL on assertions (o nativo atual ignora anexos; `TestNativeMultimodalWireTextOnly` passa desde já — é o lock de regressão byte-a-byte).

---

## Phase 4: Retry texto-only nativo

> **Execution:** non-blocking — level 4 of the dependency graph. 1 task, one subagent, dispatched as soon as it is available.

### Task 4: Testes do retry e do log (`input_native_retry_test.go`)

**Depends on:** [1, 3]

**Files:**
- Create: `internal/adapters/ai/openai/input_native_retry_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestNativeRetry' -count=1` — expected to FAIL on assertions (o nativo atual não repete 4xx, não registra `ai_multimodal_retry_text_only` e expõe o valor upstream no erro de decode de 200 com `created` overflow). Red é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers `ntv*` de `input_native_test.go` (Task 1: `ntvServer`, `newNtvServer`, `ntvReply`, `ntvProvider`, `ntvComplete`, `ntvImageRequest`, `ntvChatParts`, `ntvChatText`, `ntvWireMessages`, `ntvLogEvents`, `ntvPNG/MP4`, `ntvKey/Model/Secret/MessageID/ConvID/AttachID/ChatOK/FailBody`); `Provider.Complete`, `APIStatusError`, `service.*`, `media.MaxMediaBytes`, `logger.Init`.
- Produces: contrato dos testes `TestNativeRetry` (matriz de retry, respostas hostis 4xx e respostas hostis de decode 200 com overflow de `created`, na primeira tentativa e no retry) e `TestNativeRetryLog` (verdes na Task 8).

- [ ] **Step 1: Write the test file**

```go
package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
)

type ntvCancelAfter400RoundTripper struct {
	cancel context.CancelFunc
	calls  atomic.Int32
}

func (rt *ntvCancelAfter400RoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.calls.Add(1)
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
	rt.cancel()
	return &http.Response{
		StatusCode: http.StatusBadRequest,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(ntvFailBody)),
		Request:    req,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
	}, nil
}

func (rt *ntvCancelAfter400RoundTripper) count() int { return int(rt.calls.Load()) }

func TestNativeRetry(t *testing.T) {
	t.Run("400_para_200_retry_texto_only_unico", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{
			"/clip.mp4":  ntvMP4,
			"/foto1.png": ntvPNG,
			"/foto2.png": []byte("\x89PNG\r\n\x1a\nntv-png-2"),
		})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusBadRequest, body: ntvFailBody},
			ntvReply{status: http.StatusOK, body: ntvChatOK},
		)
		p := ntvProvider(t, api.srv.URL, true)
		req := &service.CompletionRequest{
			Model:          ntvModel,
			MessageID:      ntvMessageID,
			ConversationID: ntvConvID,
			SystemPrompt:   "sys",
			Messages: []service.Message{
				{Role: "user", Content: "antes"},
				{Role: "assistant", Content: "resposta"},
				{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{
					{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: mediaSrv.url("/clip.mp4")},
					{ID: ntvAttachID, Type: "image", MimeType: "image/png", Filename: "foto1.png", URL: mediaSrv.url("/foto1.png")},
					{Type: "image", MimeType: "image/png", Filename: "foto2.png", URL: mediaSrv.url("/foto2.png")},
				}},
			},
			MaxTokens:   3,
			Temperature: 0.9,
		}
		resp, err := ntvComplete(t, p, req)
		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.Equal(t, "ok", resp.Content)

		calls := api.allCalls()
		require.Len(t, calls, 2, "4xx com anexos enviados: exatamente um retry")
		assert.Equal(t, 3, mediaSrv.getsTotal(), "três GETs, um por anexo")
		for path, n := range map[string]int{"/clip.mp4": 1, "/foto1.png": 1, "/foto2.png": 1} {
			assert.Equal(t, n, mediaSrv.getsPath(path), "GET não se repete no retry: %s", path)
		}

		firstParts := ntvChatParts(t, calls[0].body)
		require.Len(t, firstParts, 4, "texto + vídeo + duas imagens")
		assert.Equal(t, "text", firstParts[0].Type)
		assert.Equal(t, "olha", firstParts[0].Text)
		require.NotNil(t, firstParts[1].File)
		assert.Equal(t, "file", firstParts[1].Type)
		assert.Equal(t, "clip.mp4", firstParts[1].File.Filename)
		assert.Equal(t, "image_url", firstParts[2].Type)
		assert.Equal(t, "image_url", firstParts[3].Type)
		for _, url := range []string{mediaSrv.url("/clip.mp4"), mediaSrv.url("/foto1.png"), mediaSrv.url("/foto2.png")} {
			assert.NotContains(t, calls[0].body, url, "URL do anexo nunca vai ao wire")
		}

		second := calls[1].body
		for _, forbidden := range []string{
			"data:", "image_url", "input_audio", "file_data", "file_url",
			mediaSrv.url("/clip.mp4"), mediaSrv.url("/foto1.png"), mediaSrv.url("/foto2.png"),
			ntvAttachID, ntvMessageID, ntvConvID, "127.0.0.1",
		} {
			assert.NotContains(t, second, forbidden, "retry texto-only sem mídia, URL ou IDs")
		}
		retryText := ntvChatText(t, second)
		lines := strings.Split(retryText, "\n")
		require.Len(t, lines, 4, "texto + três notas de retirada")
		assert.Equal(t, "olha", lines[0])
		for i, line := range lines[1:] {
			assert.Contains(t, line, "retirado nesta tentativa somente texto", "nota %d", i)
		}
		assert.NotEqual(t, lines[1], lines[2])
		assert.NotEqual(t, lines[1], lines[3])
		assert.NotEqual(t, lines[2], lines[3])

		firstMsgs := ntvWireMessages(t, calls[0].body)
		secondMsgs := ntvWireMessages(t, second)
		require.Len(t, secondMsgs, 4, "system + histórico + atual")
		for i := 0; i < 3; i++ {
			assert.Equal(t, firstMsgs[i].Role, secondMsgs[i].Role)
			assert.Equal(t, string(firstMsgs[i].Content), string(secondMsgs[i].Content), "histórico idêntico no retry: %d", i)
		}
		assert.Equal(t, "user", secondMsgs[3].Role)

		var firstWire, secondWire map[string]json.RawMessage
		require.NoError(t, json.Unmarshal([]byte(calls[0].body), &firstWire))
		require.NoError(t, json.Unmarshal([]byte(second), &secondWire))
		for _, key := range []string{"model", "max_tokens", "temperature"} {
			assert.Equal(t, string(firstWire[key]), string(secondWire[key]), "opção %s idêntica no retry", key)
		}
	})

	t.Run("somente_midia_retry_nao_vazio", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto1.png": ntvPNG})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusBadRequest, body: ntvFailBody},
			ntvReply{status: http.StatusOK, body: ntvChatOK},
		)
		p := ntvProvider(t, api.srv.URL, true)
		req := &service.CompletionRequest{
			Model: ntvModel,
			Messages: []service.Message{{
				Role: "user",
				Attachments: []service.MediaAttachment{
					{Type: "image", MimeType: "image/png", Filename: "foto1.png", URL: mediaSrv.url("/foto1.png")},
					{Type: "image", MimeType: "image/png", Filename: "foto2.png", URL: mediaSrv.url("/foto1.png")},
				},
			}},
			MaxTokens:   3,
			Temperature: 0.9,
		}
		resp, err := ntvComplete(t, p, req)
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Content)
		calls := api.allCalls()
		require.Len(t, calls, 2, "apenas mídia também gera o retry único")
		firstParts := ntvChatParts(t, calls[0].body)
		require.Len(t, firstParts, 2, "sem texto/notas: só as duas partes de imagem")
		assert.NotEqual(t, "text", firstParts[0].Type)
		retryText := ntvChatText(t, calls[1].body)
		assert.NotEmpty(t, retryText, "apenas mídia gera retry texto-only não vazio")
		assert.Contains(t, retryText, "retirado nesta tentativa somente texto")
		assert.NotContains(t, calls[1].body, "data:")
		assert.Equal(t, 2, mediaSrv.getsTotal())
	})

	t.Run("429_para_401_erro_final_do_segundo_status", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusTooManyRequests, body: ntvFailBody},
			ntvReply{status: http.StatusUnauthorized, body: ntvFailBody},
		)
		p := ntvProvider(t, api.srv.URL, true)
		resp, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (401)")
		assert.Equal(t, 2, api.postsCount())
		assert.Equal(t, 1, mediaSrv.getsTotal())
		for _, forbidden := range []string{ntvSecret, ntvKey, "429", "127.0.0.1"} {
			assert.NotContains(t, err.Error(), forbidden)
		}
	})

	t.Run("4xx_sem_anexos_nao_repete", func(t *testing.T) {
		api := newNtvServer(t, nil, ntvReply{status: http.StatusBadRequest, body: ntvFailBody})
		p := ntvProvider(t, api.srv.URL, true)
		_, err := ntvComplete(t, p, &service.CompletionRequest{
			Model:    ntvModel,
			Messages: []service.Message{{Role: "user", Content: "ola"}},
		})
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (400)")
		assert.Equal(t, 1, api.postsCount(), "4xx texto-only não refaz")
		assert.Zero(t, api.getsTotal())
		assert.NotContains(t, err.Error(), ntvSecret)
	})

	t.Run("4xx_tudo_degradado_nao_repete", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil, ntvReply{status: http.StatusBadRequest, body: ntvFailBody})
		p := ntvProvider(t, api.srv.URL, true)
		_, err := ntvComplete(t, p, &service.CompletionRequest{
			Model: ntvModel,
			Messages: []service.Message{{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "inv.png", URL: "ftp://example.invalid/inv.png"},
				{Type: "document", MimeType: "application/pdf", Filename: "grande.pdf", URL: mediaSrv.url("/foto.png"), SizeBytes: media.MaxMediaBytes + 1},
			}}},
			MaxTokens:   3,
			Temperature: 0.9,
		})
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (400)")
		calls := api.allCalls()
		require.Len(t, calls, 1, "sem anexo efetivamente enviado não há retry")
		assert.Zero(t, mediaSrv.getsTotal())
		text := ntvChatText(t, calls[0].body)
		assert.Contains(t, text, "URL inválida")
		assert.Contains(t, text, "tamanho acima do limite")
		assert.NotContains(t, calls[0].body, "data:")
	})

	t.Run("5xx_com_anexos_nao_repete", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil, ntvReply{status: http.StatusInternalServerError, body: ntvFailBody})
		p := ntvProvider(t, api.srv.URL, true)
		_, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (500)")
		assert.Equal(t, 1, api.postsCount())
		assert.Equal(t, 1, mediaSrv.getsTotal())
		assert.NotContains(t, err.Error(), ntvSecret)
	})

	t.Run("ctx_cancelado_antes_nao_repete", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
		p := ntvProvider(t, api.srv.URL, true)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := p.Complete(ctx, ntvImageRequest(mediaSrv.url("/foto.png")))
		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, mediaSrv.getsTotal(), "cancelado antes do primeiro GET não busca mídia")
		assert.Zero(t, api.postsCount())
	})

	t.Run("ctx_cancelado_apos_4xx_nao_repete", func(t *testing.T) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		p := ntvProvider(t, "http://127.0.0.1:1", true)
		ctx, cancel := context.WithCancel(context.Background())
		rt := &ntvCancelAfter400RoundTripper{cancel: cancel}
		p.client.httpClient.Transport = rt
		_, err := p.Complete(ctx, ntvImageRequest(mediaSrv.url("/foto.png")))
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (400)")
		assert.Equal(t, 1, rt.count(), "cancelamento após o 4xx não repete")
		assert.Equal(t, 1, mediaSrv.getsTotal())
	})

	t.Run("resposta_hostil_nao_vaza_midia_no_erro_nem_no_retry", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString(ntvPNG)
		hostileEcho := "echo data:image/png;base64," + encoded + " " + ntvSecret
		hostileBody := `{"error":{"message":"` + hostileEcho + `"}}`
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusBadRequest, body: hostileBody},
			ntvReply{status: http.StatusUnauthorized, body: hostileBody},
		)
		p := ntvProvider(t, api.srv.URL, true)
		resp, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: API error (401)")
		for _, forbidden := range []string{ntvSecret, encoded, "data:", "127.0.0.1"} {
			assert.NotContains(t, err.Error(), forbidden, "erro não carrega o corpo upstream")
		}
		calls := api.allCalls()
		require.Len(t, calls, 2)
		for _, forbidden := range []string{ntvSecret, encoded, "data:image"} {
			assert.NotContains(t, calls[1].body, forbidden, "retry não carrega eco do corpo upstream")
		}
	})

	t.Run("200_decode_hostil_created_overflow_sanitizado", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString(ntvPNG)
		hostileBody := `{"id":"chatcmpl-ntv","object":"chat.completion","created":99999999999999999999999999,"model":"` + ntvSecret + `","choices":[{"index":0,"message":{"role":"assistant","content":"data:image/png;base64,` + encoded + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
		api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: hostileBody})
		p := ntvProvider(t, api.srv.URL, true)
		resp, err := ntvComplete(t, p, &service.CompletionRequest{
			Model:    ntvModel,
			Messages: []service.Message{{Role: "user", Content: "ola"}},
		})
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: invalid response from gateway")
		assert.Equal(t, 1, api.postsCount())
		for _, forbidden := range []string{"99999999999999999999999999", ntvSecret, encoded, "data:", "unmarshal", "ChatCompletionResponse", "created"} {
			assert.NotContains(t, err.Error(), forbidden, "erro de decode não expõe valores do corpo upstream")
		}
	})

	t.Run("retry_200_decode_hostil_created_overflow_sanitizado", func(t *testing.T) {
		encoded := base64.StdEncoding.EncodeToString(ntvPNG)
		hostileBody := `{"id":"chatcmpl-ntv","object":"chat.completion","created":99999999999999999999999999,"model":"` + ntvSecret + `","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusBadRequest, body: ntvFailBody},
			ntvReply{status: http.StatusOK, body: hostileBody},
		)
		p := ntvProvider(t, api.srv.URL, true)
		resp, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.EqualError(t, err, "OpenAI completion failed: invalid response from gateway")
		assert.Equal(t, 2, api.postsCount(), "400 com anexos enviados autoriza o retry único")
		assert.Equal(t, 1, mediaSrv.getsTotal(), "o retry não refaz o GET")
		for _, forbidden := range []string{"99999999999999999999999999", ntvSecret, encoded, "unmarshal", "created", ntvKey, "127.0.0.1"} {
			assert.NotContains(t, err.Error(), forbidden, "erro do retry também sanitizado")
		}
	})
}

const ntvRetryLogChild = "NTV_RETRY_LOG_CHILD"

func TestNativeRetryLog(t *testing.T) {
	if os.Getenv(ntvRetryLogChild) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNativeRetryLog$")
		cmd.Env = append(os.Environ(), ntvRetryLogChild+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)

		events := ntvLogEvents(t, text, "ai_multimodal_retry_text_only")
		require.Len(t, events, 2, "controle + message_id não canônico")
		assert.Equal(t, ntvMessageID, events[0]["message_id"])
		assert.EqualValues(t, http.StatusBadRequest, events[0]["status"])
		assert.EqualValues(t, 1, events[0]["attachment_count"])
		for _, event := range events {
			_, hasConv := event["conversation_id"]
			assert.False(t, hasConv, "conversation_id nunca entra no log")
			_, hasAtt := event["attachment_id"]
			assert.False(t, hasAtt, "attachment_id nunca entra no log")
			assert.EqualValues(t, http.StatusBadRequest, event["status"])
			assert.EqualValues(t, 1, event["attachment_count"])
		}
		_, hasID := events[1]["message_id"]
		assert.False(t, hasID, "message_id não canônico é omitido")
		for _, forbidden := range []string{
			ntvKey, ntvSecret, "127.0.0.1", "https://", "cdn.ntv.example", "ntv_msg_sig",
			"foto.png", "image/png", ntvConvID, ntvAttachID,
			base64.StdEncoding.EncodeToString(ntvPNG),
		} {
			assert.NotContains(t, text, forbidden)
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	run := func(messageID string) {
		mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
		api := newNtvServer(t, nil,
			ntvReply{status: http.StatusBadRequest, body: ntvFailBody},
			ntvReply{status: http.StatusOK, body: ntvChatOK},
		)
		p := ntvProvider(t, api.srv.URL, true)
		req := ntvImageRequest(mediaSrv.url("/foto.png"))
		req.MessageID = messageID
		req.ConversationID = ntvConvID
		req.Messages[0].Attachments[0].ID = ntvAttachID
		_, err := ntvComplete(t, p, req)
		require.NoError(t, err)
		require.Equal(t, 2, api.postsCount())
	}
	run(ntvMessageID)
	run("https://cdn.ntv.example/msg?sig=ntv_msg_sig")
}
```

- [ ] **Step 2: Run the tests and record the result**

Run: `go test ./internal/adapters/ai/openai -run '^TestNativeRetry' -count=1`
Expected: FAIL on assertions (sem retry/log; os negativos já verdes; e os dois subtests de decode hostil exibem o número `99999999999999999999999999` no erro em vez de `invalid response from gateway`). O red é o deliverable desta task.

---

## Phase 5: Admissão de mídia no caminho nativo

> **Execution:** non-blocking — level 5 of the dependency graph. 1 task, one subagent, dispatched as soon as it is available.

### Task 5: Testes de admissão (`input_native_admission_test.go`)

**Depends on:** [1, 4]

**Files:**
- Create: `internal/adapters/ai/openai/input_native_admission_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestNativeAdmission' -count=1` — expected to FAIL on assertions (`TestNativeAdmissionBeyondLimitBlocks` e `TestNativeAdmissionTwoConversationsCompete` não bloqueiam porque o nativo atual não adquire; `TestNativeAdmissionHeldThroughRetry` termina sem retry). Red é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers `ntv*` de `input_native_test.go` (Task 1: `ntvServer`, `newNtvServer`, `ntvReply`, `ntvProvider`, `ntvComplete`, `ntvImageRequest`, `ntvHoldDefaultPermits`, `ntvAcquireAllNow`, `ntvPNG`, `ntvChatOK`); `mediamap.DefaultAdmission`, `mediamap.AdmissionLimit`, `service.CompletionRequest/Message`.
- Produces: contrato dos testes `TestNativeAdmissionBeyondLimitBlocks`, `TestNativeAdmissionTextOnlyNeverAcquires`, `TestNativeAdmissionCancelWhileWaiting`, `TestNativeAdmissionTwoConversationsCompete`, `TestNativeAdmissionHeldThroughRetry` (verdes na Task 8).

- [ ] **Step 1: Write the test file**

```go
package openai

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
)

func TestNativeAdmissionBeyondLimitBlocks(t *testing.T) {
	ntvHoldDefaultPermits(t, mediamap.AdmissionLimit)
	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
	p := ntvProvider(t, api.srv.URL, true)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	resp, err := p.Complete(ctx, ntvImageRequest(mediaSrv.url("/foto.png")))
	assert.Nil(t, resp)
	require.ErrorIs(t, err, context.DeadlineExceeded, "além do limite a admissão bloqueia até o ctx")
	assert.Zero(t, mediaSrv.getsTotal(), "nenhum GET sem permissão de admissão")
	assert.Zero(t, api.postsCount(), "nenhum POST sem permissão de admissão")
}

func TestNativeAdmissionTextOnlyNeverAcquires(t *testing.T) {
	ntvHoldDefaultPermits(t, mediamap.AdmissionLimit)
	api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
	p := ntvProvider(t, api.srv.URL, true)

	t.Run("texto_only", func(t *testing.T) {
		resp, err := ntvComplete(t, p, &service.CompletionRequest{
			Model:    ntvModel,
			Messages: []service.Message{{Role: "user", Content: "ola"}},
		})
		require.NoError(t, err, "texto-only não adquire a admissão")
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, 1, api.postsCount())
		assert.Zero(t, api.getsTotal())
	})

	t.Run("anexo_somente_no_historico", func(t *testing.T) {
		resp, err := ntvComplete(t, p, &service.CompletionRequest{
			Model: ntvModel,
			Messages: []service.Message{
				{Role: "user", Content: "antiga", Attachments: []service.MediaAttachment{ntvImageAtt(api.url("/foto.png"))}},
				{Role: "assistant", Content: "ok"},
				{Role: "user", Content: "atual"},
			},
		})
		require.NoError(t, err, "anexo do histórico não é enviado nem adquire admissão")
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, 2, api.postsCount())
		assert.Zero(t, api.getsTotal())
	})
}

func TestNativeAdmissionCancelWhileWaiting(t *testing.T) {
	ntvHoldDefaultPermits(t, mediamap.AdmissionLimit)
	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
	p := ntvProvider(t, api.srv.URL, true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(ctx, ntvImageRequest(mediaSrv.url("/foto.png")))
		done <- err
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled, "ctx cancela a espera na admissão")
	case <-time.After(5 * time.Second):
		t.Fatal("Complete não retornou após cancelar o ctx")
	}
	assert.Zero(t, mediaSrv.getsTotal())
	assert.Zero(t, api.postsCount())
}

func TestNativeAdmissionTwoConversationsCompete(t *testing.T) {
	releaseHeld := ntvHoldDefaultPermits(t, 1) // deixa 1 das 2 vagas livres
	gate := make(chan struct{})
	arrived := make(chan struct{}, 1)
	releaseGate := sync.OnceFunc(func() { close(gate) })

	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	mediaSrv.setGetGate(gate, arrived)
	api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
	p := ntvProvider(t, api.srv.URL, true)
	// Cleanup registrado depois dos servidores: em LIFO a liberação do gate roda
	// antes de qualquer srv.Close(), então uma falha de asserção não deixa o
	// Close pendurado no handler bloqueado no GET.
	t.Cleanup(releaseGate)

	// Três conversas distintas (MessageID/ConversationID diferentes) competindo
	// pela mesma admissão processo-wide.
	reqA := ntvImageRequest(mediaSrv.url("/foto.png"))
	reqA.MessageID, reqA.ConversationID = "6ba7b810-9dad-11d1-80b4-00c04fd430a1", "6ba7b811-9dad-11d1-80b4-00c04fd430b1"
	reqB := ntvImageRequest(mediaSrv.url("/foto.png"))
	reqB.MessageID, reqB.ConversationID = "6ba7b810-9dad-11d1-80b4-00c04fd430a2", "6ba7b811-9dad-11d1-80b4-00c04fd430b2"
	reqC := ntvImageRequest(mediaSrv.url("/foto.png"))
	reqC.MessageID, reqC.ConversationID = "6ba7b810-9dad-11d1-80b4-00c04fd430a3", "6ba7b811-9dad-11d1-80b4-00c04fd430b3"

	type outcome struct {
		resp *service.CompletionResponse
		err  error
	}
	doneA := make(chan outcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := p.Complete(ctx, reqA)
		doneA <- outcome{resp: resp, err: err}
	}()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("a primeira conversa não chegou ao GET")
	}

	ctxB, cancelB := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancelB()
	_, errB := p.Complete(ctxB, reqB)
	require.ErrorIs(t, errB, context.DeadlineExceeded, "segunda conversa espera a vaga")
	assert.Equal(t, 1, mediaSrv.getsTotal(), "segunda conversa não fez GET")
	assert.Zero(t, api.postsCount(), "primeira ainda está no GET")

	releaseGate()
	select {
	case out := <-doneA:
		require.NoError(t, out.err)
		require.NotNil(t, out.resp)
		assert.Equal(t, "ok", out.resp.Content)
	case <-time.After(5 * time.Second):
		t.Fatal("a primeira conversa não concluiu")
	}

	// A vaga voltou: uma terceira conversa completa sem deadlock.
	respC, errC := ntvComplete(t, p, reqC)
	require.NoError(t, errC, "vaga liberada pelo defer permite a próxima conversa")
	assert.Equal(t, "ok", respC.Content)
	assert.Equal(t, 2, mediaSrv.getsTotal())
	assert.Equal(t, 2, api.postsCount())

	releaseHeld()
	ntvAcquireAllNow(t, mediamap.AdmissionLimit)
}

func TestNativeAdmissionHeldThroughRetry(t *testing.T) {
	releaseHeld := ntvHoldDefaultPermits(t, 1) // 1 vaga livre
	gate := make(chan struct{})
	arrived := make(chan struct{}, 1)
	releaseGate := sync.OnceFunc(func() { close(gate) })

	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	api := newNtvServer(t, nil,
		ntvReply{status: http.StatusBadRequest, body: ntvFailBody},
		ntvReply{status: http.StatusOK, body: ntvChatOK, gate: gate, arrived: arrived},
	)
	p := ntvProvider(t, api.srv.URL, true)
	// Cleanup registrado depois dos servidores: em LIFO a liberação do gate roda
	// antes de qualquer srv.Close(), mesmo em falha de asserção.
	t.Cleanup(releaseGate)

	// Duas conversas distintas competindo pela admissão durante o retry.
	reqA := ntvImageRequest(mediaSrv.url("/foto.png"))
	reqA.MessageID, reqA.ConversationID = "6ba7b810-9dad-11d1-80b4-00c04fd430a4", "6ba7b811-9dad-11d1-80b4-00c04fd430b4"
	reqB := ntvImageRequest(mediaSrv.url("/foto.png"))
	reqB.MessageID, reqB.ConversationID = "6ba7b810-9dad-11d1-80b4-00c04fd430a5", "6ba7b811-9dad-11d1-80b4-00c04fd430b5"

	type outcome struct {
		resp *service.CompletionResponse
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := p.Complete(ctx, reqA)
		done <- outcome{resp: resp, err: err}
	}()
	select {
	case <-arrived:
	case out := <-done:
		t.Fatalf("a completion terminou antes do retry: %v", out.err)
	case <-time.After(5 * time.Second):
		t.Fatal("o POST de retry não chegou ao servidor")
	}
	assert.Equal(t, 2, api.postsCount(), "primeiro POST 400 + retry em voo")

	ctxB, cancelB := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancelB()
	_, errB := p.Complete(ctxB, reqB)
	require.ErrorIs(t, errB, context.DeadlineExceeded, "a admissão segue presa durante o retry")
	assert.Equal(t, 1, mediaSrv.getsTotal(), "concorrente não busca mídia")
	assert.Equal(t, 2, api.postsCount(), "concorrente não POSTa")

	releaseGate()
	select {
	case out := <-done:
		require.NoError(t, out.err)
		require.NotNil(t, out.resp)
		assert.Equal(t, "ok", out.resp.Content)
	case <-time.After(5 * time.Second):
		t.Fatal("a completion com retry não concluiu")
	}
	releaseHeld()
	ntvAcquireAllNow(t, mediamap.AdmissionLimit)
}
```

- [ ] **Step 2: Run the tests and record the result**

Run: `go test ./internal/adapters/ai/openai -run '^TestNativeAdmission' -count=1`
Expected: FAIL on assertions (o nativo atual não chama `DefaultAdmission`; `TestNativeAdmissionTextOnlyNeverAcquires` passa desde já — lock de regressão).

---

## Phase 6: Redirect de POST nativo

> **Execution:** non-blocking — level 6 of the dependency graph. 1 task, one subagent, dispatched as soon as it is available.

### Task 6: Testes de redirect externo (`input_native_redirect_test.go`)

**Depends on:** [1, 5]

**Files:**
- Create: `internal/adapters/ai/openai/input_native_redirect_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestNativeRedirect' -count=1` — expected to FAIL (o caminho nativo atual segue o 307/308 para outro host nos três cenários cross-host e ainda não envia mídia inline em `TestNativeRedirectAllowsSameOrigin`). Red é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers `ntv*` de `input_native_test.go` (Task 1: `ntvServer`, `newNtvServer`, `ntvReply`, `ntvProvider`, `ntvComplete`, `ntvImageRequest`, `ntvPNG`, `ntvChatOK`, `ntvKey`); `Provider.Complete`, `service.*`, `httptest`.
- Produces: contrato dos testes `TestNativeRedirectRejectsCrossHost`, `TestNativeRedirectAllowsSameOrigin` (verdes na Task 8).

- [ ] **Step 1: Write the test file**

```go
package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
)

func TestNativeRedirectRejectsCrossHost(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"307", http.StatusTemporaryRedirect},
		{"308", http.StatusPermanentRedirect},
	} {
		t.Run("post_"+tc.name+"_host_externo", func(t *testing.T) {
			var targetHits, originHits atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetHits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, ntvChatOK)
			}))
			t.Cleanup(target.Close)
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				originHits.Add(1)
				http.Redirect(w, r, target.URL+r.URL.Path, tc.status)
			}))
			t.Cleanup(origin.Close)

			mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
			p := ntvProvider(t, origin.URL, true)
			resp, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
			assert.Nil(t, resp)
			require.Error(t, err)
			assert.Zero(t, targetHits.Load(), "o POST não pode seguir para outro host")
			assert.Equal(t, int32(1), originHits.Load(), "redirect externo não dispara retry")
			assert.Equal(t, 1, mediaSrv.getsTotal(), "o anexo é buscado uma vez antes do POST")
			assert.EqualError(t, err, "OpenAI completion failed: transport error")
			for _, forbidden := range []string{target.URL, origin.URL, "127.0.0.1", ntvKey, "Location"} {
				assert.NotContains(t, err.Error(), forbidden)
			}
		})
	}

	t.Run("texto_only_host_externo", func(t *testing.T) {
		var targetHits atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, ntvChatOK)
		}))
		t.Cleanup(target.Close)
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
		}))
		t.Cleanup(origin.Close)

		p := ntvProvider(t, origin.URL, true)
		_, err := ntvComplete(t, p, &service.CompletionRequest{
			Model:    ntvModel,
			Messages: []service.Message{{Role: "user", Content: "ola"}},
		})
		require.Error(t, err)
		assert.Zero(t, targetHits.Load())
		assert.EqualError(t, err, "OpenAI completion failed: transport error")
	})
}

func TestNativeRedirectAllowsSameOrigin(t *testing.T) {
	var mu sync.Mutex
	var paths, bodies []string
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		paths = append(paths, r.URL.Path)
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if r.URL.Path == "/v1/chat/completions" {
			http.Redirect(w, r, "/v1/alt", http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, ntvChatOK)
	}))
	t.Cleanup(origin.Close)

	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	p := ntvProvider(t, origin.URL, true)
	resp, err := ntvComplete(t, p, ntvImageRequest(mediaSrv.url("/foto.png")))
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, 1, mediaSrv.getsTotal())
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{"/v1/chat/completions", "/v1/alt"}, paths)
	require.Len(t, bodies, 2)
	assert.Contains(t, bodies[1], "data:image/png;base64,", "307 same-origin reenvia o corpo")
}
```

- [ ] **Step 2: Run the tests and record the result**

Run: `go test ./internal/adapters/ai/openai -run '^TestNativeRedirect' -count=1`
Expected (baseline pré-Task 8, quando o nativo ainda descarta anexos e não restringe redirect): FAIL em `post_307_host_externo`, `post_308_host_externo` e `texto_only_host_externo` (o redirect é seguido: `targetHits` > 0 e não há `transport error`; nos cross-host com anexo também falta o GET único, `mediaSrv.getsTotal() == 0`) e também em `TestNativeRedirectAllowsSameOrigin` (`mediaSrv.getsTotal() == 0` em vez de 1 e corpo do POST redirecionado sem `data:image/png;base64,`). Todos ficam verdes na Task 8 (com o mapeamento nativo + `RestrictRedirects`).

---

## Phase 7: Fixture m3 (`custom_wire_test.go`)

> **Execution:** non-blocking — level 7 of the dependency graph. 1 task, one subagent, dispatched as soon as it is available.

### Task 7: Atualizar fixture `custom_wire_test.go:384` (m3)

**Depends on:** [6]

**Files:**
- Modify: `internal/adapters/ai/openai/custom_wire_test.go:98-130` (helper `v6wComplete`), call sites `:294`, `:343`, `:367`, `:466`, e subteste `:384-410`.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6Wire$' -count=1` — expected to FAIL only nos dois subtests nativos novos (`nativo_estilo_responses_com_anexo_e_egress_local` e `nativo_com_anexo_politica_restritiva_degrada_sem_get`; os demais subtests de `TestV6Wire` passam). Red é o deliverable desta task; fecha na Task 8.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `Provider.Complete`, `service.*`, `entity.CustomAPIStyleResponses`, helpers `v6w*` do próprio arquivo.
- Produces: fixture m3 atualizada — positiva (egress local habilitado: nativo mapeia a imagem inline e permanece no Chat) + negativa (política restritiva: GET bloqueado, degradação local com nota, content string).

- [ ] **Step 1: Alterar o helper `v6wComplete` para separar `allowLocal` de `custom`**

Substituir a assinatura e o campo `AllowLocalEndpoints` (`custom_wire_test.go:98`, `:117`):

```go
// v6wComplete executa um p.Complete contra um servidor de captura com a
// fixture comum (BaseURL terminado em /v1/, taxa alta, contexto com prazo) e
// devolve a requisição capturada. custom=false monta o provedor nativo;
// allowLocal controla o egress de loopback do GET de mídia (m3).
func v6wComplete(t *testing.T, custom, allowLocal bool, style string, req *service.CompletionRequest) v6wRequest {
```

(e no literal `ProviderConfig`, trocar `AllowLocalEndpoints: custom,` por `AllowLocalEndpoints: allowLocal,`).

- [ ] **Step 2: Atualizar os call sites custom (mesmo arquivo)**

Trocar:
- `:294` `got := v6wComplete(t, true, "", tc.req)` → `got := v6wComplete(t, true, true, "", tc.req)`
- `:343` `got := v6wComplete(t, true, entity.CustomAPIStyleResponses, tc.req)` → `got := v6wComplete(t, true, true, entity.CustomAPIStyleResponses, tc.req)`
- `:367` `got := v6wComplete(t, true, "", req)` → `got := v6wComplete(t, true, true, "", req)`
- `:466` `got := v6wComplete(t, true, tc.style, req)` → `got := v6wComplete(t, true, true, tc.style, req)`

- [ ] **Step 3: Substituir o subteste nativo `:384-410` por dois subtests (positiva e negativa)**

Remover o subteste `nativo_estilo_responses_com_anexo_mantem_chat_textual` (linhas 384–410) e inserir no mesmo lugar:

```go
	t.Run("nativo_estilo_responses_com_anexo_e_egress_local", func(t *testing.T) {
		attURL, downloads := v6wDownloadServer(t, v6wFixturePNG)
		req := &service.CompletionRequest{
			Model:     "modelo-1",
			MessageID: "v6w-msg-id-sentinel",
			Messages: []service.Message{{
				Role:    "user",
				Content: "olha",
				Attachments: []service.MediaAttachment{{
					ID: "v6w-att-id-sentinel", Type: "image",
					MimeType: "image/png", Filename: "foto.png", URL: attURL,
				}},
			}},
		}
		got := v6wComplete(t, false, true, entity.CustomAPIStyleResponses, req)
		assert.Equal(t, http.MethodPost, got.method)
		assert.True(t, strings.HasSuffix(got.path, "/chat/completions"),
			"nativo permanece no Chat, nunca em /responses: %s", got.path)
		assert.Equal(t, 1, downloads(), "a imagem inline é baixada uma vez")
		for _, sentinel := range []string{"v6w-msg-id-sentinel", "v6w-att-id-sentinel", attURL, "127.0.0.1"} {
			assert.NotContains(t, string(got.body), sentinel)
		}
		parts := v6wParts(t, v6wLastContent(t, got.body))
		part := v6wFindPart(t, parts, "image_url")
		var imageURL struct {
			URL string `json:"url"`
		}
		require.NoError(t, json.Unmarshal(v6wField(t, part, "image_url"), &imageURL))
		v6wAssertInlineDataURL(t, imageURL.URL, "data:image/png;base64,", v6wFixturePNG)
		var text string
		require.NoError(t, json.Unmarshal(v6wField(t, v6wFindPart(t, parts, "text"), "text"), &text))
		assert.Equal(t, "olha", text, "parte texto com o conteúdo original")
	})

	t.Run("nativo_com_anexo_politica_restritiva_degrada_sem_get", func(t *testing.T) {
		attURL, downloads := v6wDownloadServer(t, v6wFixturePNG)
		req := &service.CompletionRequest{
			Model:     "modelo-1",
			MessageID: "v6w-msg-id-sentinel",
			Messages: []service.Message{{
				Role:    "user",
				Content: "olha",
				Attachments: []service.MediaAttachment{{
					ID: "v6w-att-id-sentinel", Type: "image",
					MimeType: "image/png", Filename: "foto.png", URL: attURL,
				}},
			}},
		}
		got := v6wComplete(t, false, false, entity.CustomAPIStyleResponses, req)
		assert.Equal(t, http.MethodPost, got.method)
		assert.True(t, strings.HasSuffix(got.path, "/chat/completions"),
			"nativo permanece no Chat com política restritiva: %s", got.path)
		assert.Zero(t, downloads(), "política restritiva bloqueia o GET de loopback")
		body := string(got.body)
		assert.Empty(t, v6wParts(t, v6wLastContent(t, got.body)), "sem parte de mídia: content string")
		assert.NotContains(t, body, "data:", "degradado não leva mídia inline")
		for _, sentinel := range []string{"v6w-msg-id-sentinel", "v6w-att-id-sentinel", attURL, "127.0.0.1"} {
			assert.NotContains(t, body, sentinel)
		}
		content := v6wLastContent(t, got.body)
		require.NotEmpty(t, content)
		require.Equal(t, byte('"'), content[0], "tudo degradado mantém content string")
		var text string
		require.NoError(t, json.Unmarshal(content, &text))
		assert.Contains(t, text, "olha", "texto original preservado")
		assert.Contains(t, text, "falha ao obter o arquivo", "nota do motivo fechado fetch_failed")
	})
```

- [ ] **Step 4: Run the fixture tests and record the result**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6Wire$' -count=1`
Expected: FAIL apenas nos dois subtests nativos novos (positivo: `v6wPartes` vazio/`v6wFindPart` fatal; negativo: falta a nota `falha ao obter o arquivo`). Os demais subtests (`chat_bytes_congelados`, `responses_store_false_minimo16_sem_temperatura`, `sem_ids_locais`) PASS.

---

## Phase 8: Fio do caminho nativo no `provider.go`

> **Execution:** non-blocking — level 8 of the dependency graph. 1 task, one subagent, dispatched as soon as it is available.

### Task 8: Implementar o caminho nativo e o redirect em `provider.go`

**Depends on:** [2, 3, 4, 5, 6, 7]

**Files:**
- Modify: `internal/adapters/ai/openai/provider.go:44-54` (`NewProvider`) e `:162-199` (caminho nativo de `Complete`).

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestNative(Multimodal|Retry|Admission|Redirect)' -count=1` (expected PASS) e `go test ./internal/adapters/ai/openai -count=1` (expected PASS, inclui `TestV6Wire`/m3 e a suíte existente) e `golangci-lint run ./internal/adapters/ai/openai/...` (expected limpo).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `nativeCurrentAttachments`, `(*Provider).nativeMessages` (Task 2); `mediamap.DefaultAdmission`, `mediamap.RetryEligible`, `mediamap.LogRetryTextOnly`, `mediamap.StatusError` (F0); `*APIStatusError.HTTPStatus()` (F0); `ClientConfig.RestrictRedirects` (F0, `client.go:62-65,87-90`); `egress.SameOriginRedirect` (F0); `upstreamerr.InvalidResponse` (F0, já importado em `provider.go`; empacotado por `openai/client.go:456-460` só para `DecodeChoiceErrors`); `encoding/json.UnmarshalTypeError`/`SyntaxError`; testes das Tasks 1, 3, 4, 5, 6, 7.
- Produces: caminho nativo completo de `Complete` (admissão, mapeamento, POST, retry único, erro tipado, erros de decode sanitizados por `nativeResponseError`) e proteção de redirect do POST nativo; `Provider.Complete` verde para todas as tasks anteriores.

- [ ] **Step 1: Record the failing baseline**

Run: `go test ./internal/adapters/ai/openai -run '^TestNative(Multimodal|Retry|Admission|Redirect)' -count=1`
Expected: FAIL (assertions das Tasks 1, 3, 4, 5, 6 — inclui `TestNativeRetry/200_decode_hostil_created_overflow_sanitizado` e `.../retry_200_decode_hostil_created_overflow_sanitizado`, que hoje expõem o número overflow no texto do erro) e `TestNativeMultimodalWireTextOnly`/`TestNativeMultimodalMapping*` PASS. Anotar o baseline.

- [ ] **Step 2: Alterar `NewProvider` (`provider.go:44-54`)**

Substituir o literal `clientConfig`:

```go
	clientConfig := &ClientConfig{
		APIKey:              config.APIKey,
		OrgID:               config.OrgID,
		BaseURL:             config.BaseURL,
		Timeout:             config.Timeout,
		RateLimit:           config.RateLimit,
		CustomEndpoint:      config.CustomEndpoint,
		AllowLocalEndpoints: config.AllowLocalEndpoints,
		// Native POSTs refuse redirects that leave the configured endpoint
		// origin (F0 maps RestrictRedirects to egress.SameOriginRedirect); the
		// custom path keeps egress.NewHTTPClient's own core policy.
		RestrictRedirects: !config.CustomEndpoint,
	}
```

- [ ] **Step 3: Alterar o caminho nativo de `Complete` (`provider.go:162-199`)**

Trocar o bloco atual:

```go
	// Every custom endpoint goes through the multimodal dispatch, which owns
	// the single completion slot and wraps every failure once.
	if p.client.customEndpoint {
		return p.completeCustomMultimodal(ctx, req, model, maxTokens, temperature, startTime)
	}

	// Build messages for OpenAI
	messages := make([]ChatMessage, 0, len(req.Messages)+1)

	// Add system prompt if provided
	if req.SystemPrompt != "" {
		messages = append(messages, ChatMessage{
			Role:    "system",
			Content: req.SystemPrompt,
		})
	}

	// Convert messages
	for _, msg := range req.Messages {
		messages = append(messages, ChatMessage{
			Role:    msg.Role,
			Content: msg.Content,
		})
	}

	// Build request
	chatReq := &ChatCompletionRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	}

	// Call OpenAI API
	resp, err := p.client.CreateChatCompletion(ctx, chatReq)
	if err != nil {
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}
```

por:

```go
	// Every custom endpoint goes through the multimodal dispatch, which owns
	// the single completion slot and wraps every failure once.
	if p.client.customEndpoint {
		return p.completeCustomMultimodal(ctx, req, model, maxTokens, temperature, startTime)
	}

	// Native path: a request whose current message carries attachments takes a
	// media admission permit before the first GET and keeps it until the whole
	// completion (including the single text-only retry) ends; text-only never
	// acquires. The permit is released on every exit.
	if len(nativeCurrentAttachments(req)) > 0 {
		release, err := mediamap.DefaultAdmission.Acquire(ctx)
		if err != nil {
			return nil, fmt.Errorf("OpenAI completion failed: %w", err)
		}
		defer release()
	}

	messages, retryMessages, sent, err := p.nativeMessages(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("OpenAI completion failed: %w", err)
	}

	// Call OpenAI API
	resp, err := p.client.CreateChatCompletion(ctx, &ChatCompletionRequest{
		Model:       model,
		Messages:    messages,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	})
	// Single text-only retry: only when attachments were really sent, the
	// failure carries a 4xx status and the context is still alive. The rebuild
	// comes from the same in-memory preparation (no new download).
	if mediamap.RetryEligible(err, sent) && ctx.Err() == nil {
		var statusErr mediamap.StatusError
		if errors.As(err, &statusErr) {
			mediamap.LogRetryTextOnly(req, statusErr.HTTPStatus(), sent)
		}
		resp, err = p.client.CreateChatCompletion(ctx, &ChatCompletionRequest{
			Model:       model,
			Messages:    retryMessages,
			MaxTokens:   maxTokens,
			Temperature: temperature,
		})
	}
	if err != nil {
		return nil, fmt.Errorf("OpenAI completion failed: %w", nativeResponseError(err))
	}
```

E acrescentar, logo após `Complete` (no próprio `provider.go`), o sanitizador dos erros de decodificação do caminho nativo:

```go
// nativeResponseError sanitizes an encoding/json decode failure of the native
// Chat completion: its text can embed upstream values (e.g. "cannot unmarshal
// number <value> into Go struct field ..."), which must not reach the
// escalation. Status and transport errors already carry only local
// diagnostics; other failures pass through unchanged. It covers both attempts
// (first POST and text-only retry), since the final wrap applies to whichever
// error survived.
func nativeResponseError(err error) error {
	var typeErr *json.UnmarshalTypeError
	var syntaxErr *json.SyntaxError
	if errors.As(err, &typeErr) || errors.As(err, &syntaxErr) {
		return upstreamerr.InvalidResponse(err)
	}
	return err
}
```

Adicionar aos imports de `provider.go` (ordem `goimports`, local-prefix `github.com/msgfy/linktor`): `"errors"` no bloco std e `"github.com/msgfy/linktor/internal/adapters/ai/mediamap"` antes de `internal/adapters/ai/upstreamerr` (`encoding/json` e `internal/adapters/ai/upstreamerr` já estão importados em `provider.go`; não remover).

- [ ] **Step 4: Run the focused tests**

Run: `go test ./internal/adapters/ai/openai -run '^TestNative(Multimodal|Retry|Admission|Redirect)' -count=1`
Expected: PASS.

- [ ] **Step 5: Run the full package suite and lint**

Run: `go test ./internal/adapters/ai/openai -count=1`
Expected: PASS (inclui `TestNativeMultimodalMapping*`, `TestV6Wire`/m3, `TestV6InlineSize`, `TestV6PublicRetry`, `TestV6Dispatch`, `TestV6HTTP`, `TestWireGolden`, `provider_test.go`, `custom_provider_test.go`).

Run: `golangci-lint run ./internal/adapters/ai/openai/...`
Expected: sem achados.

- [ ] **Step 6: Report the verification results and leave the file uncommitted**

Reportar saída dos três comandos ao controller (commit apenas de `internal/adapters/ai/openai/provider.go`).

---

## Gate final (critérios de aceite da spec)

Executar após a Task 8 aprovada e commitada:

1. `go test ./internal/adapters/ai/openai -run '^TestNative(Multimodal|Retry|Admission|Redirect)' -count=1` → PASS.
2. `go test ./internal/adapters/ai/openai -count=1` → PASS (inclui texto-only byte-idêntico em `TestNativeMultimodalWireTextOnly`, m3 em `TestV6Wire` e a suíte existente).
3. `golangci-lint run ./internal/adapters/ai/openai/...` → limpo nos arquivos da spec.
4. Conferir que `git diff --name-only` contra a base da branch contém exatamente os 8 arquivos de "Arquivos tocados" + o arquivo deste plano (nenhum arquivo de F0/G fora da propriedade da P1).
5. Conferir que nenhum teste fora da P1 precisou de edição (`custom_retry_test.go`, `provider_test.go`, `custom_provider_test.go`, `client_test.go`, golden files intactos).
