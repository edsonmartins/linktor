# Use case V4 — Orquestração multimodal (entrada, saída, slot/prazo, auditoria e HTTP) — Plano de implementação (reescrito em subtasks)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.
> **Execução:** um subagente por task, despachado pelo controller assim que as tasks em `Depends on:` estiverem aprovadas e commitadas e o arquivo da task estiver livre. O implementador nunca commita: o controller commita somente o arquivo listado em `Files:`.

**Goal:** Tornar o `GenerateAIResponseUseCase` multimodal: carregar anexos da mensagem atual (entrada), processar/persistir/auditar anexos de saída, controlar slot e prazo total da geração custom, e expor a projeção HTTP assinada (`HTTPOutput`) no handler de geração, corrigindo os achados 4 (arquivo parcial em timeout), 2 (prazo HTTP vs `WriteTimeout` de 15 s, incluindo leitura lenta do corpo antes da margem), 1 (teste na rota real publicada) e a contenção de panic/janela HTTP.

**Architecture:** Todo o trabalho fica em `internal/application/usecase` (arquivos novos `multimodal_input.go`, `multimodal_slot.go`, `output_candidates.go`, `output_upload.go`, `http_output.go` + edições pontuais em `generate_ai_response.go` e `send_message.go`) e em `internal/api/handlers` (novo `ai_http_budget.go` + edições pontuais em `ai.go` + testes). O `Execute` orquestra entrada → geração → saída → auditoria → publicação; o wrapper HTTP `WithAIGenerateWriteBudget` inicia o orçamento e limita a leitura do corpo antes do Gin, e o handler executa o use case com espera limitada e `recover` local. **A V4 não edita `cmd/server/main.go`**: a instalação do wrapper no `http.Server` e a validação da rota pelo router são atribuídas à V7 (seção "Handoff para V7"). Cada task escreve exatamente um arquivo; testes vêm antes da implementação que os fecha (red baseline documentado em cada task).

**Tech Stack:** Go 1.26 (`go.mod`), `github.com/gin-gonic/gin` v1.9.1 (`ResponseWriter.Unwrap`), `github.com/stretchr/testify`, `internal/media` (F0: `ScopedInputURL`, `ProxyURL`, `SafeFilename`, `ValidateOutputMedia`, `FetchMediaWithPolicy`, `MaxMediaBytes`, `CanonicalType`, `ExtensionForMIME`, `NormalizeMIME`, `TypeForMIME`), `internal/application/service` (`MediaAttachment`, `CompletionRequest/Response`, `OutputAttachmentIssue`, `AIProviderFactory`, `ConversationContextService`, `GlobalCredentialStore`), `internal/infrastructure/storage` (`Client`, `LocalClient`, `MediaSigner`, `MediaKeyFromURL`), `internal/egress`, `pkg/plugin` (`DeliveryCapabilitiesFor`, `ValidateAttachment`, `DeliveryBodyBytes`, `ChannelDisplayName`), `pkg/errors`, `pkg/logger`, `pkg/testutil`.

## Restrições globais (Global Constraints)

- **Escopo da V4:** `internal/application/usecase/*` e `internal/api/handlers/*`. **Extensão proposta para T20–T22:** incluir exclusivamente `internal/infrastructure/database/message_link_test.go` e `internal/infrastructure/database/message_repo.go` (Tasks 48–49). A spec V4:33–34 ainda não inclui `database`: exigir autorização explícita dessa extensão na spec antes de executar o plano. Sem autorização, bloquear execução e ativação multimodal. Nenhuma mudança em `repository.MessageRepository`, `cmd/server` (V7), adapter (V6), `bot.go` (V1) ou `ai_provider.go`.
- **Somente bots `Provider == "custom"` encaminham anexos;** demais provedores logam `ai_attachment_not_forwarded_non_custom` e seguem texto-only. Saída (processamento/persistência/auditoria/exposição) também é restrita a `custom`.
- **Payload texto-only byte a byte idêntico** nos dois estilos custom e provedores nativos — esta fatia não altera request/mapeamento do adapter.
- **Tetos:** 64 MiB binários por mídia e agregado por direção (a V4 respeita `media.MaxMediaBytes` no agregado de saída e via `media.FetchMediaWithPolicy`); 50 MiB de data URL de áudio em Responses e 88 MiB de corpo JSON são do adapter (V6/V3). Go 1.26 (`go.mod`).
- **Segurança:** `filename` do provedor sanitizado por `media.SafeFilename` antes de persistir/auditar/encaminhar; URL externa devolvida pela IA é buscada com `egress.Policy` da IA (`uc.egressPolicy`); logs nunca incluem credenciais, bytes binários nem URLs (somente metadados normalizados e motivo).
- **Um arquivo por task** (um `Create` ou um `Modify` por task); commits somente pelo controller, apenas com o arquivo da task. Antes de **cada commit** o controller atualiza o code graph index (`code-review-graph update`; se o grafo foi construído em outro branch, `build`), conforme `AGENTS.md`.
- **Verificação Windows:** cada task testa seu pacote (`usecase`, `handlers` ou `database`) com `-run` ancorado quando há testes vermelhos de outras tasks. O checkpoint global mantém `-skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory'` (3 testes pré-existentes de ambiente) e rerun do flake conhecido `internal/adapters/webchat` `TestHandleClientMessage_SameSessionKeepsOneConversation` se falhar sob carga.
- **Spec V4 é a fonte primária;** o monólito `docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/plano-ai-multimodal-attachments.md` está **superado** e serve só como detalhe de T15–T35, ajustado pelas decisões abaixo.

## Contratos consumidos (conferidos no HEAD `b81591a`)

```go
// internal/application/service/ai_provider.go
type MediaAttachment struct {
	ID        string `json:"id,omitempty"`
	Type      string `json:"type"`
	MimeType  string `json:"mime_type,omitempty"`
	Filename  string `json:"filename,omitempty"`
	URL       string `json:"url,omitempty"`
	Data      []byte `json:"-"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}
type OutputAttachmentIssue struct{ Index int; Reason string }
type Message struct { Role, Content string; Attachments []MediaAttachment `json:"attachments,omitempty"` }
type CompletionRequest struct { Messages []Message; Model string; MaxTokens int; Temperature float64; SystemPrompt string; Tools []*entity.Tool; ToolChoice string; MessageID string `json:"-"`; ConversationID string }
type CompletionResponse struct { Content, Model string; TokensUsed, PromptTokens, CompTokens int; FinishReason string; Confidence float64; LatencyMs int64; ToolCalls []*entity.ToolCall; Attachments []MediaAttachment; AttachmentIssues []OutputAttachmentIssue `json:"-"` }
func SetCustomProviderBuilder(builder func(bot *entity.Bot) AIProvider)
type GlobalCredential struct { Provider entity.AIProviderType; Token string; Unavailable, HasStored bool; UpdatedBy string }
type GlobalCredentialStore interface {
	GetGlobalCredential(ctx context.Context, provider entity.AIProviderType) (GlobalCredential, error)
	SetGlobalCredential(ctx context.Context, provider entity.AIProviderType, token, updatedBy string) error
	DeleteGlobalCredential(ctx context.Context, provider entity.AIProviderType) error
}
func (*AIProviderFactory) SetCredentialStore(store GlobalCredentialStore)
func (*AIProviderFactory) RegisterBuilder(provider entity.AIProviderType, builder ProviderBuilder)

// internal/media
func ScopedInputURL(raw, base, tenant, channelType, channelID string) (string, bool)
func ProxyURL(base, key string) string
func SafeFilename(name string) string
func ValidateOutputMedia(declared string, data []byte) (string, bool)
func FetchMediaWithPolicy(ctx context.Context, mediaURL, fallbackName string, policy egress.Policy) ([]byte, string, error)
func CanonicalType(mimeType string) string
func ExtensionForMIME(mimeType string) string
func NormalizeMIME(m string) string
func TypeForMIME(mime, hint string) string
const MaxMediaBytes = 64 << 20

// internal/infrastructure/storage
type Client interface {
	Upload(ctx context.Context, key string, data []byte, contentType string) (string, error)
	Delete(ctx context.Context, key string) error
	GetURL(ctx context.Context, key string) (string, error)
	Open(ctx context.Context, key string) (io.ReadCloser, string, int64, error)
}
func (*MediaSigner) SignURL(raw string) string // nil-safe
func MediaKeyFromURL(raw string) (string, bool)
const MediaProxyPath = "/api/v1/media/"
func NewLocalClient(uploadDir, baseURL string) *LocalClient

// pkg/plugin
func DeliveryCapabilitiesFor(channelType string) *ChannelCapabilities
func ValidateAttachment(caps *ChannelCapabilities, channelType string, att AttachmentInput) error
func DeliveryBodyBytes(channelType, text, html string) int64
func ChannelDisplayName(channelType string) string
type AttachmentInput struct { URL, Type, MimeType, Filename string; SizeBytes, BodyBytes int64 }

// internal/api/handlers
func NewAIHandler(aiFactory *service.AIProviderFactory, intentService *service.IntentService,
	generateResponseUC *usecase.GenerateAIResponseUseCase, analyzeMessageUC *usecase.AnalyzeMessageUseCase,
	escalateUC *usecase.EscalateConversationUseCase, botService *service.BotServiceImpl,
	egressPolicy egress.Policy) *AIHandler // GenerateResponse; POST /generate-response
func NewMediaHandler(store storage.Client, access MediaAccess) *MediaHandler
type MediaAccess struct { Signer *storage.MediaSigner; UnsignedUntil time.Time; Revocations MediaRevocationStore; Channels repository.ChannelRepository }
type Response struct { Success bool; Data interface{}; Error *ErrorResponse; Meta *MetaResponse }
```

- `internal/application/usecase/send_message.go:30-37`: `AttachmentInput{Type, URL, Filename, MimeType, SizeBytes, ThumbnailURL string/int64}` (sem tags JSON hoje).
- Rota publicada real (`cmd/server/main.go`): `router.Group("/api/v1")` (linha 1248) → `protected.Group("/ai")` (1545) → `ai.POST("/generate-response", aiHandler.GenerateResponse)` (1556) ⇒ **`POST /api/v1/ai/generate-response`**. `http.Server.WriteTimeout: 15 * time.Second` (linha 1834); `ReadTimeout: 15 * time.Second` (linha 1833). **A V4 não toca esse arquivo** (ver Handoff V7).
- `middleware.TenantIDKey = "tenant_id"`; `middleware.MustGetTenantID(c)` devolve 401 e aborta quando ausente.
- `net/http`: `ReadTimeout` cobre headers **e** corpo a partir do início da leitura do request (`server.go:1033-1042,1099`); `WriteTimeout` é armado ao terminar a leitura dos headers (`server.go:1038-1042`). `http.ResponseController(w).SetReadDeadline(t)` chama `(*response).SetReadDeadline` (suportado em HTTP/1; um deadline futuro sobrescreveria/estenderia o deadline corrente do `ReadTimeout`), por isso o corte do corpo usa um timer que aplica `time.Now()` ao vencer. `context.WithDeadline` **não** interrompe leitura síncrona do corpo (`ShouldBindJSON`).
- `gin v1.9.1`: `(*responseWriter).Unwrap() http.ResponseWriter` existe, então `http.NewResponseController(c.Writer)` alcança o `ResponseWriter` do `net/http`.
- `media.ValidateOutputMedia`: detecta MIME dos bytes, exige MIME declarado compatível quando concreto e allowlist limitada (PNG/JPEG/GIF/WebP, WAV/MP3/MP4/OGG/WebM áudio, MP4/WebM/QuickTime vídeo, `text/plain`); rejeita HTML/SVG/PDF/desconhecido.

## Decisões e divergências (monólito × spec V4 × rodadas de revisão)

1. **Achado 4 — limpeza tardia mesmo com erro de `Upload`:** o T31 do monólito só agendava remoção tardia quando `Upload` retornava `nil`, e o caminho de erro com `ctx.Err() != nil` não enfileirava remoção. Correção na Task 33 (`output_upload.go`): `uploadBounded` devolve `(err, cleanupScheduled)`; qualquer upload que conclua **ou** seja abandonado com `ctx.Err() != nil` dispara limpeza destacada com `context.WithTimeout(context.WithoutCancel(cleanupParent), 3*time.Second)`, **independente do resultado de `Upload` (sucesso ou erro)** — o `LocalClient` usa `os.WriteFile` e pode deixar arquivo parcial ao falhar. Upload que falha com o contexto de geração ainda vivo continua indo para `discarded`. Teste dedicado na Task 26 (escrita parcial + erro após o prazo e antes do prazo).
2. **Ajuste de teste do monólito decorrente do achado 4:** em `late_timeout_and_slow_cleanup_leave_budget_for_survivor_audit` (Task 24), o upload bloqueado que retorna erro no deadline agora também tem remoção destacada; portanto `deleteLive` esperado passa de `1` para `2` (limpeza compartilhada do upload falho anterior + limpeza destacada do upload expirado) e `deleteAttempts` tem 2 entradas. O harness (Task 4) tem `mmStore.deleteAttempts` e `snap()` com lock para leituras `-race` seguras com goroutines destacadas.
3. **Achado 2 (r2/r3) — janela HTTP, leitura do corpo, ReadTimeout e contenção de panic:** no servidor HTTP/1, `WriteTimeout` é armado após os headers e antes de `ServeHTTP`; `ReadTimeout` cobre headers **e** corpo a partir do início da leitura do request (`server.go:1033-1042,1099`). A V4 entrega o wrapper `WithAIGenerateWriteBudget(http.Handler) http.Handler` em `internal/api/handlers/ai_http_budget.go` (Task 39, testes na Task 38), aplicado em volta do router fora de `cmd/server` nos testes. O wrapper captura `start := time.Now()` na entrada de `ServeHTTP` (antes de Gin/autenticação/bind) e calcula `reserve := min(3s, WriteTimeout/5)`, `budget := min(12s, WriteTimeout - reserve)`, `deadline := start.Add(budget)` (produção: 15 s → 12 s de orçamento + 3 s de margem). Ele deriva `context.WithDeadline(r.Context(), deadline)` **e** chama `armAIReadCutoff(w, deadline)` antes de `next.ServeHTTP`: um `time.AfterFunc` que, ao vencer, aplica `SetReadDeadline(time.Now())` (prazo passado) — **nunca** aplica um deadline futuro que estenderia o `ReadTimeout` do servidor; o deadline de leitura do servidor permanece armado e o corte efetivo é o menor entre o orçamento do wrapper e o `ReadTimeout` restante (cabeçalhos lentos consomem parte do `ReadTimeout`; se restarem 5 s de 15 s, o corpo recebe no máximo 5 s). O deadline de contexto sozinho não interrompe `ShouldBindJSON`; com o corte, um corpo lento é abortado no fim da janela e a margem (3 s / 200 ms) permanece para escrever a resposta. **Handler (Tasks 45–47):** `GenerateResponse` deriva o fallback `context.WithTimeout(c.Request.Context(), httpGenerateResponseTimeout)` antes do bind (com o wrapper o deadline anterior prevalece, então autenticação/bind descontam do orçamento), arma `armAIReadCutoff(c.Writer, deadline)` (fallback quando montado sem wrapper, mesmo preservando o menor prazo), responde `502 BAD_GATEWAY` sanitizado (`"AI generation timed out or was canceled"`) quando o bind falha ou termina com o prazo expirado (`aiHTTPDeadlineExpired`), e executa `Execute` em goroutine com `done` bufferizado (1), `recover` local devolvendo `500 INTERNAL_ERROR` sanitizado (`"An unexpected error occurred"`, sem valor/stack no envelope; `gin.Recovery()` não alcança a goroutine) e `select` entre `done` e `ctx.Done()`: ao expirar o cap sem resultado, responde o 502 sanitizado e descarta o resultado tardio. Cobre a resolução de credenciais nativa que usa `context.Background()` (`internal/application/service/ai_provider.go:265`), o bind que ultrapassa a janela e headers lentos com `ReadTimeout` ativo. **Trabalho pendente limitado (achado 3 r3):** `acquireAIGeneratePending` limita a 8 execuções pendentes por processo (`httpGeneratePending`); ao exceder, o handler responde `429 RATE_LIMITED` sanitizado (`"AI generation is busy"`) sem iniciar `Execute`; o slot é liberado no `defer` da goroutine quando `Execute` retorna (inclusive panic), então resoluções nativas presas no pool de banco deixam de acumular goroutines sem limite após o 502. **Sem reduzir o orçamento NATS:** o callback de 50 s (V7) chama `Execute` diretamente (sem o wrapper) e as constantes `customGenerationTimeout = 45 s` / `postGenerationReserve = 5 s` não mudam. **Escopo:** a V4 mantém o wrapper e seus testes (servidor real `http.Server`/`httptest`); **não edita `cmd/server/main.go`** — a instalação e a validação pelo router são handoff da V7.
4. **Achado 1 — rota real no teste HTTP:** o T34 do monólito usava `/api/v1/ai/generate`; a rota publicada é `/api/v1/ai/generate-response` (verificado em `cmd/server/main.go:1248,1545,1556`). A Task 41 registra e chama a rota real em `httptest.NewServer`. A validação no router real fica com a V7.
5. **Auditoria em qualquer provider:** o T32 do monólito logava `ai_response_audit_failed` só quando `custom`; o requisito 4 da spec V4 não restringe, então `saveAudit` (Task 35) loga o aviso sanitizado (`message_id`, `conversation_id`, `channel_type`, `reason=audit_write_failed`; nunca o erro bruto) em qualquer falha de `saveAIResponse`. A ordem do caminho custom (auditoria primeiro, sob contexto de finalize, depois `AddAssistantMessage`, depois publish) e a ordem do não-custom permanecem as do monólito.
6. **Contrato de `HTTPOutput`:** `func (uc *GenerateAIResponseUseCase) HTTPOutput(result *GenerateAIResponseOutput) *GenerateAIResponseOutput` (Task 37) retorna cópia rasa com `Attachments` copiados e `URL = mediaSigner.SignURL(copy.URL)` (nil-safe); `nil`/sem anexos devolve o próprio resultado; nunca muta o resultado usado para entrega/auditoria. `POST /ai/generate` devolve essa cópia (Task 45); request inalterado.
7. **`AttachmentInput` real do repositório:** só tem `Type`, `URL`, `Filename`, `MimeType`, `SizeBytes`, `ThumbnailURL` (sem `ID`; o ID de entrada vive em `service.MediaAttachment.ID`). Tags da Task 7 seguem esse conjunto.
8. **Ordem test-first, um arquivo por task:** harness separado (Tasks 4/5/6: store, fakes, setup); testes de entrada/saída/auditoria (Tasks 8–12, 18–31); ligação do `Execute` (14 entrada, 17 slot, 34 processamento de saída, 35 finalize/auditoria, 36 `output_attachments`); testes HTTP (38, 41–44) e implementação em `ai.go` (45 projeção `HTTPOutput`, 46 prazo/leitura/bind, 47 espera limitada + recover). Falhas iniciais de compilação previstas: 1 → 2 (`usecase`), 38 → 39 (`handlers`) e 48 → 49 (`database`). As Tasks 48–49 preservam a numeração anterior e são independentes das implementações do use case e do handler.
9. **Saída restrita a `custom`:** `processOutputAttachments` roda somente quando `!output.ShouldEscalate && bot.Provider == entity.AIProviderCustom` (Task 34); provedores não-custom que devolvam `Attachments`/`AttachmentIssues` não processam, não persistem, não referenciam na auditoria nem expõem anexos. Coberto na Task 28 (`TestGenerateAIResponse_OutputNonCustomIgnored`, teste-guarda que passa antes da Task 34 e protege o gate) e na Task 10 (não-custom sem anexos no request).
10. **Harness extras vs monólito:** arquivos separados `store_helpers` (Task 4: `mmStore`/`mmSnapshot`/`snap`/`newMMStore`), `fakes` (Task 5: `mmMessageRepo`, `mmChannelRepo`, `mmConversationRepo`, `mmResponseRepo` com `failErr`/`last`, `mmContextRepo` com histórico não vazio, `mmProvider`, `mmBot`, `mmInput`) e `setup` (Task 6: `mmSetup`/`mmSetupPolicy`). `mmSetupPolicy` permite `egress.Policy` explícita para o teste de download bloqueado/permitido.
11. **Achado 1 (r1) — custom texto-only sem setter:** `cmd/server/main.go:487–496` não chama `SetMultimodalDeps`, mas HTTP e NATS passam `MessageID`. Em vez do fail-closed do monólito (`Execute` falhava com `multimodal message repository is not configured`), `prepareInputMessages` (Task 13) loga `ai_attachment_message_repo_unconfigured` e segue texto-only (sem `FindByID`/anexos) quando `uc.messageRepo == nil` em bot custom com `MessageID`. `SetMultimodalDeps(nil, ...)` continua inválido (erro testado na Task 1). A configuração obrigatória em produção fica para a V7. Teste na Task 12.
12. **Achado 3 (r1) — tentativa limitada por chave descartada:** a limpeza compartilhada da Task 33 lança todas as exclusões de `discarded` em goroutines concorrentes sob o mesmo `cleanupCtx` limitado (`context.WithTimeout(cleanupParent, 3*time.Second)`) e espera no máximo até `cleanupCtx.Done()`; se a janela expirar, loga `cleanup_failed` para as chaves pendentes e retorna sem bloquear a finalização. Cada chave recebe sua tentativa mesmo que outra exclusão seja lenta. Teste `cleanup_uses_bounded_context` na Task 23 (duas chaves, 300 ms, `Eventually` para `deleteAttempts == 2` e `deleteLive == 2`).
13. **Achado 4 (r1) — motivos em conjunto fechado e saída só `custom`:** `OutputAttachmentIssue.Reason` é `string` livre no contrato real; `output_candidates.go` (Task 32) normaliza via `outputIssueReason` para o conjunto fechado `invalid_media | undetectable_mime | invalid_part` (qualquer outro valor vira `invalid_media`), usado no log `ai_output_attachment_skipped`; a nota é sempre o texto fixo `"mídia inválida"`. Entrada desconhecida/hostil nunca chega a log/nota/resposta (testes nas Tasks 19 e 21). Saída restrita a `custom` (item 9).
14. **Achado 5/B (r1/r2) — nota de vínculo inválido sem revelar anexos:** ao rejeitar `msg.ConversationID != conversation.ID`, registrar `ai_attachment_message_unlinked` e, só para `custom`, acrescentar a nota fixa `[Anexo não enviado ao modelo: mensagem não pertence à conversa atual.]`, sem sequer consultar `msg.Attachments`. Não-custom mantém o prompt anterior, sem nota. A Task 9 compara a requisição completa ao provider com e sem anexos alheios para ambos os tipos e, para não-custom, também com a mensagem vinculada ausente; mantém o teste child-process dos logs distintos (Task 11) e o de histórico não vazio sem anexos (Task 8).
15. **Achado 6 (r1) — sincronização de testes:** na Task 15 a liberação do primeiro provider é registrada com `sync.OnceFunc` + `defer` e as asserções de erro usam `assert` (não fatais) antes de `releaseOnce()`/`<-done`, evitando goroutine bloqueada no red baseline. Nas Tasks 23, 24, 25 e 26, as observações de exclusões destacadas/concorrentes usam `require.Eventually` sobre `snap()` (não apenas leitura imediata).
16. **Achado 7 (r1) — cobertura adicional de saída/auditoria:** Task 30 verifica que anexo válido é preservado (persistido e em `out.Attachments`) quando a auditoria falha; Task 31 verifica o log `ai_response_audit_failed` sanitizado em custom **e** não-custom (2 ocorrências, sem o texto do erro do repositório). Task 20 cobre download válido (servidor local, `AllowLocal: true`) e bloqueado (mesmo URL com `AllowLocal: false`, sem hit no servidor, nota `"falha ao obter o arquivo"`); Task 22 cobre o teto agregado de 64 MiB (33 MiB + 32 MiB → segundo descartado com nota `"tamanho acima do limite"` no canal `teams`).
17. **Achado A (r3) — leitura do corpo limitada à janela anterior à margem:** `ShouldBindJSON` lê o corpo sincronamente; o deadline de contexto não a interrompe. O wrapper (Task 39) chama `armAIReadCutoff(w, deadline)` **antes** de `next.ServeHTTP`: agenda um timer que, ao vencer, aplica `SetReadDeadline(time.Now())` (prazo passado), **sem estender** o `ReadTimeout` do servidor — o corte efetivo é o menor entre o orçamento e o `ReadTimeout` restante (cabeçalhos lentos descontam do `ReadTimeout`). O handler (Task 46) chama `armAIReadCutoff(c.Writer, deadline)` como fallback sem wrapper e, se o bind falhar ou terminar com `aiHTTPDeadlineExpired(ctx)`, responde 502 sanitizado. Testes com servidor real: `TestWithAIGenerateWriteBudget_BoundsBodyReadToPreMarginWindow` e `TestWithAIGenerateWriteBudget_PreservesServerReadTimeoutWithSlowHeaders` (Task 38, `ReadTimeout: 1s` ativo + 700 ms de headers + `WriteTimeout: 2s` → corpo cortado pelo restante do `ReadTimeout`, não pelo orçamento de 1,6 s do wrapper) e `TestGenerateResponse_HTTPDeadlineBoundsSlowBodyRead` (Task 43, corpo parcial em TCP que ultrapassa o limite de 800 ms e recebe 502 antes do `WriteTimeout` de 1 s); preserva `recover` local com 500 sanitizado (Tasks 44/47), prazo contado antes do Gin descontando autenticação/bind (Tasks 38/46), teste nativo bloqueante (Task 42) e orçamento NATS intacto.
18. **Divisão de escopo V4 × V7 (r3):** a V4 **não modifica `cmd/server/main.go`**. A Task 39 entrega `handlers.WithAIGenerateWriteBudget` e a Task 47 entrega o handler final; a instalação `Handler: handlers.WithAIGenerateWriteBudget(router)` no `http.Server` (`cmd/server/main.go:1830`), a preservação de `WriteTimeout`/`ReadTimeout` e a validação da rota no router real são atribuídas à V7 (seção "Handoff para V7"). Os testes da V4 montam rota + wrapper + handler em servidor real (`httptest`/`net.Listen`).
19. **Vínculo antes dos anexos (r3c):** `FindByID` já consulta anexos (`message_repo.go:151–175`). As Tasks 48–49 fornecem a leitura isolada de `conversation_id` no repositório concreto. A Task 2 exige `messageLinkReader` antes de configurar qualquer dependência. A Task 13 só chama `FindByID` após confirmar o vínculo e confere novamente a mensagem retornada. Ausência → `ai_attachment_message_missing`; divergência → `ai_attachment_message_unlinked` e nota fixa só custom; falha operacional em qualquer leitura → `ai_attachment_message_lookup_failed`, erro propagado e nenhum provider. Tasks 8–11 verificam ordem e logs. Sem setter, preservar a guarda texto-only da Task 12.
20. **Limite de execuções pendentes (r3c):** a resolução nativa usa `context.Background()` (`ai_provider.go:265`). A Task 39 limita a oito execuções por processo; a Task 47 devolve o slot só no retorno de `Execute`, inclusive panic. A Task 42 exige duas rajadas de oito execuções simultaneamente bloqueadas, cada uma seguida de uma nona requisição rejeitada com 429 enquanto as oito anteriores ainda ocupam os slots após o 502. Orçamento NATS inalterado.
   **HTTP/1:** manter o prazo vencido durante a finalização do corpo. Após EOF, o timer pode atingir a leitura em segundo plano do `net/http` e cancelar o contexto da conexão (`server.go:727–775,809–813`). Nas respostas de timeout, sinalizar `Connection: close` antes de escrever o 502 para impedir que a próxima requisição herde esse cancelamento. Não enviar esse cabeçalho em HTTP/2.
21. **Achado 4 (r3) — guarda texto-only separada da propagação de `MessageID`:** a Task 12 (sem `SetMultimodalDeps`) verifica apenas que `Execute` sucede com `Response="ok"` e sem anexos no request (verde no baseline, sem `MessageID`); a propagação de `MessageID` é verificada na Task 8 (fecha com o wiring da Task 14), removendo o baseline vermelho indevido da Task 12 e mantendo deps coerentes.

## Cobertura obrigatória × tasks

| Requisito da spec V4 | Tasks |
|---|---|
| T15/T16 `SetMultimodalDeps` + `GenerateAIResponseOutput.Attachments` | 1 (teste), 2 (impl) |
| T17 harness `mm*` (store, fakes, setup) | 4, 5, 6 |
| T18/T19 tags JSON de `AttachmentInput` | 3 (teste), 7 (impl) |
| T20–T22 entrada (vínculo antes de `FindByID`, escopo, assinatura, auditoria durável, não-custom, notas, `MessageID`) | 1–2 (setter), 8–12 (testes), 13 (`multimodal_input.go`), 14 (`Execute`), 48–49 (consulta PostgreSQL, sujeita à autorização de escopo) |
| T23–T25 slot/prazo custom (45 s + reserva `min(5s, restante/2)`, `callCtx`, liberação) | 15 (teste), 16 (`multimodal_slot.go`), 17 (wire) |
| T26–T29 testes de saída (segurança/MIME/filename, orçamento/limpeza, ciclo de vida/escalonamento, URL assinada, egresso, teto agregado, motivos, auditoria) | 18–31 (um arquivo/task) |
| T30/T31 `output_candidates.go` / `output_upload.go` | 32, 33 |
| T32 ligar saída (somente `custom`), finalize/auditoria e `output_attachments` no `Execute` | 34 (processamento), 35 (reserva/auditoria), 36 (`saveAIResponse`) |
| T33 `http_output.go` | 37 |
| T34/T35 (achado 1: rota real) + achado 2/achado A (prazo/leitura/panic HTTP) | wrapper: 38 (teste), 39 (`ai_http_budget.go`); helper/testes: 40–44; handler: 45 (`HTTPOutput`), 46 (deadline/bind), 47 (espera/recover) |
| Achado 4 (teste escrita parcial + erro após prazo) | 26 (teste), 33 (impl) |

## Handoff para a V7 (wiring/instalação no servidor)

A V4 **não edita `cmd/server/main.go`** (reservado à V7 na spec V4 e nas restrições globais). O planejador/implementador da V7 deve incorporar:

1. **Wrapper HTTP no `http.Server`:** em `cmd/server/main.go:1830`, trocar `Handler: router` por `Handler: handlers.WithAIGenerateWriteBudget(router)` (mantendo `WriteTimeout: 15 * time.Second` e `ReadTimeout: 15 * time.Second`). O wrapper precisa ficar **fora do Gin** (antes de autenticação/bind) para contar o prazo desde a entrada de `ServeHTTP` e limitar a leitura do corpo à janela anterior à margem; não mover a captura para middleware do grupo `/ai`.
2. **Rota real:** manter `POST /api/v1/ai/generate-response` (`protected.Group("/ai")` + `/generate-response`, `cmd/server/main.go:1248,1545,1556`) e validar no router/servidor real que a rota+a wrapper respondem conforme os testes das Tasks 38, 41–44.
3. **Dependências multimodais:** chamar `generateAIResponseUC.SetMultimodalDeps(messageRepo, mediaStore, mediaSigner, aiEgressPolicy, mediaPublicBaseURL())` no boot (falha fatal em erro) — já previsto no wiring da V7.
4. **Orçamento NATS intacto:** o callback de `SubscribeBotResponse` (50 s < `AckWait` 60 s) continua chamando `Execute` diretamente com o próprio `context.WithTimeout`, **sem** o wrapper HTTP; as constantes `customGenerationTimeout = 45 s` / `postGenerationReserve = 5 s` (Task 16) não são alteradas pela V4.
5. **Verificação no boot:** usar o repositório concreto entregue pela Task 49. Se `SetMultimodalDeps` rejeitar a ausência de `FindMessageConversationID`, abortar antes de aceitar tráfego HTTP/NATS. A V7 não implementa métodos de persistência.
6. **Wrapper HTTP e `ReadTimeout`:** a instalação deve preservar `WriteTimeout: 15 * time.Second` e `ReadTimeout: 15 * time.Second`; o wrapper usa `armAIReadCutoff` (timer que força prazo passado ao vencer) em vez de `SetReadDeadline` futuro, então não estende o `ReadTimeout` do servidor — o corte efetivo da leitura do corpo é o menor entre o orçamento do wrapper e o `ReadTimeout` restante. Validar com os testes das Tasks 38, 41–44.

## Baseline verificado neste worktree (`b81591a`, branch `feat/ai-multimodal-v4-use-case`)

```text
go version go1.27.4 windows/amd64 (go.mod: go 1.26)
go test ./internal/application/usecase/... ./internal/api/handlers/... -count=1
ok  github.com/msgfy/linktor/internal/application/usecase  1.774s
ok  github.com/msgfy/linktor/internal/api/handlers         7.710s
```

Arquivos existentes em `internal/application/usecase/`: `analyze_message.go`, `escalate_conversation.go`, `generate_ai_response.go`, `receive_message.go`, `send_message.go` + testes. Nenhum arquivo `multimodal_*.go`, `output_*.go`, `http_output.go`, `ai_http_budget.go` existe ainda.

---

---

## Phase 1: Nível 1 do grafo

> **Execution:** non-blocking — level 1 of the dependency graph. 3 tasks, one subagent each, dispatched as they become available.

### Task 48: Testar a leitura isolada do vínculo em PostgreSQL

**Depends on:** []

**Files:**
- Create: `internal/infrastructure/database/message_link_test.go`

**Verify:** `go test ./internal/infrastructure/database -run '^TestFindMessageConversationID$' -count=1 -v` com `TEST_DATABASE_URL` apontando para PostgreSQL de teste. Sem essa variável, bloquear a validação, mesmo que o Go reporte SKIP.

**Commit (controller only):** deixar apenas o teste sem commit para o controller.

- [ ] Criar o teste. A conexão única mantém a tabela temporária entre consultas; a tabela só possui as duas colunas necessárias.

```go
package database

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestFindMessageConversationID(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires TEST_DATABASE_URL")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer pool.Close()
	_, err = pool.Exec(ctx, `CREATE TEMP TABLE messages (id text PRIMARY KEY, conversation_id text NOT NULL)`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO pg_temp.messages VALUES ('m','c')`)
	require.NoError(t, err)
	repo := NewMessageRepository(&PostgresDB{Pool: pool})
	id, err := repo.FindMessageConversationID(ctx, "m")
	require.NoError(t, err)
	require.Equal(t, "c", id)
	_, err = repo.FindMessageConversationID(ctx, "missing")
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrCodeMessageNotFound, appErr.Code)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = repo.FindMessageConversationID(canceled, "m")
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, apperrors.ErrCodeInternal, appErr.Code)
}
```

- [ ] Rodar **Verify**: falha de compilação por método ausente até a Task 49.

### Task 1: Teste do contrato de API multimodal do use case (`SetMultimodalDeps` + `Attachments`)

**Depends on:** []

**Files:**
- Create: `internal/application/usecase/generate_ai_response_multimodal_api_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestMultimodalAPI_SetterAndOutputField$' -count=1` — Expected: FAIL [build failed] — `uc.SetMultimodalDeps undefined` / `unknown field Attachments in struct literal`. Red baseline; Task 2 fecha.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `usecase.NewGenerateAIResponseUseCase` (8 args), `repository.MessageRepository`, `egress.Policy`.
- Produces: teste do setter (exige repositório com consulta de vínculo) e do campo `GenerateAIResponseOutput.Attachments` serializado como `attachments` (tags de `AttachmentInput` nas Tasks 3/7).

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_multimodal_api_test.go`:

```go
package usecase_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type apiMessageRepo struct{ repository.MessageRepository }
type apiLinkedRepo struct{ apiMessageRepo }

func (*apiLinkedRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return "conv-1", nil
}

func TestMultimodalAPI_SetterAndOutputField(t *testing.T) {
	uc := usecase.NewGenerateAIResponseUseCase(nil, nil, nil, nil, nil, nil, nil, nil)
	require.Error(t, uc.SetMultimodalDeps(nil, nil, nil, egress.Policy{}, ""))
	require.ErrorContains(t, uc.SetMultimodalDeps(&apiMessageRepo{}, nil, nil, egress.Policy{}, ""), "message link lookup is required")
	require.NoError(t, uc.SetMultimodalDeps(&apiLinkedRepo{}, nil, nil, egress.Policy{}, ""))

	b, err := json.Marshal(usecase.GenerateAIResponseOutput{Response: "ok"})
	require.NoError(t, err)
	assert.NotContains(t, string(b), "attachments")

	out := usecase.GenerateAIResponseOutput{Attachments: []*usecase.AttachmentInput{{Type: "image", URL: "https://api.test/x.png"}}}
	b, err = json.Marshal(out)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"attachments"`)
	assert.Contains(t, string(b), "https://api.test/x.png")
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestMultimodalAPI_SetterAndOutputField$' -count=1`
Expected: FAIL [build failed] — `uc.SetMultimodalDeps undefined` / `unknown field Attachments`.

---

### Task 38: Teste do wrapper de orçamento HTTP (`WithAIGenerateWriteBudget`)

**Depends on:** []

**Files:**
- Create: `internal/api/handlers/ai_http_budget_test.go`

**Verify:** `go test ./internal/api/handlers/... -run '^TestWithAIGenerateWriteBudget' -count=1` — Expected: FAIL [build failed] — `undefined: WithAIGenerateWriteBudget`. Red baseline (compile-red em `package handlers`; Task 39 fecha imediatamente; nenhuma outra task de `handlers` roda nessa janela).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `net/http`, `net/http/httptest`, `http.ResponseController`.
- Produces: testes do wrapper no pacote `handlers` (white-box): (a) corpo parcial em TCP com `WriteTimeout: 1s` → corte em `800ms` aborta a leitura, o handler seguinte responde `502` e o cliente lê a resposta antes do `WriteTimeout`; (b) rota alvo `POST /api/v1/ai/generate-response` recebe deadline no contexto e outras rotas passam inalteradas (sem deadline); (c) `ReadTimeout: 1s` ativo com headers lentos (700 ms) e `WriteTimeout: 2s` → o corpo é cortado pelo restante do `ReadTimeout` (~300 ms), não pelo orçamento do wrapper (1,6 s): o wrapper não estende o deadline de leitura do servidor e a resposta 502 chega em < 1,5 s desde o início.

- [ ] **Step 1: Write the failing test**

Criar `internal/api/handlers/ai_http_budget_test.go`:

```go
package handlers

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Test-only observation point for the external handlers_test package (Task 42).
func PendingAIGenerationsForTest() int { return len(httpGeneratePending) }

func TestWithAIGenerateWriteBudget_BoundsBodyReadToPreMarginWindow(t *testing.T) {
	readErr := make(chan error, 1)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		readErr <- err
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "body timeout")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewUnstartedServer(WithAIGenerateWriteBudget(next))
	srv.Config.WriteTimeout = time.Second
	srv.Start()
	t.Cleanup(srv.Close)

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	// Declare a longer body and send only its start: the wrapper's read
	// deadline (WriteTimeout 1s minus the 200ms reserve = 800ms) aborts the
	// read, leaving the reserve to write the reply.
	_, err = fmt.Fprintf(conn, "POST /api/v1/ai/generate-response HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"x\":")
	require.NoError(t, err)
	start := time.Now()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err, "slow body must be cut at the pre-margin deadline")
	defer resp.Body.Close()
	require.Equal(t, http.StatusBadGateway, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "body timeout", string(body))
	assert.Less(t, time.Since(start), time.Second, "the reserve margin must remain for the response")
	select {
	case err := <-readErr:
		assert.Error(t, err, "body read must fail on the read deadline")
	case <-time.After(time.Second):
		t.Fatal("next handler never finished reading the body")
	}
}

func TestWithAIGenerateWriteBudget_RouteDeadlineAndPassthrough(t *testing.T) {
	deadlineSeen := make(chan bool, 2)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, ok := r.Context().Deadline()
		deadlineSeen <- ok
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(WithAIGenerateWriteBudget(next))
	t.Cleanup(srv.Close)

	resp, err := srv.Client().Post(srv.URL+"/api/v1/ai/generate-response", "application/json", strings.NewReader(`{"content":"x"}`))
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.True(t, <-deadlineSeen, "target route must carry the HTTP budget deadline")

	resp, err = srv.Client().Get(srv.URL + "/api/v1/other")
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.False(t, <-deadlineSeen, "other routes must pass through unchanged")
}

func TestWithAIGenerateWriteBudget_PreservesServerReadTimeoutWithSlowHeaders(t *testing.T) {
	readErr := make(chan error, 1)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		readErr <- err
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewUnstartedServer(WithAIGenerateWriteBudget(next))
	srv.Config.ReadTimeout = time.Second
	srv.Config.WriteTimeout = 2 * time.Second
	srv.Start()
	t.Cleanup(srv.Close)

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	start := time.Now()
	// Headers consume 700ms of the server's 1s ReadTimeout; the remaining
	// ReadTimeout (~300ms) is earlier than the wrapper budget (1.6s) and must
	// remain the effective body-read cutoff (the wrapper must not extend it).
	_, err = fmt.Fprintf(conn, "POST /api/v1/ai/generate-response HTTP/1.1\r\n")
	require.NoError(t, err)
	time.Sleep(700 * time.Millisecond)
	_, err = fmt.Fprintf(conn, "Host: test\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"x\":")
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err, "server ReadTimeout must abort the body before the wrapper budget")
	defer resp.Body.Close()
	require.Equal(t, http.StatusBadGateway, resp.StatusCode)
	_, err = io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 1500*time.Millisecond, "body must be cut by the remaining ReadTimeout, not extended past it")
	select {
	case err := <-readErr:
		assert.Error(t, err, "body read must fail on the server ReadTimeout")
	case <-time.After(time.Second):
		t.Fatal("next handler never finished reading the body")
	}
}
```

- [ ] **Step 2: Run the tests and record the failing baseline**

Run: `go test ./internal/api/handlers/... -run '^TestWithAIGenerateWriteBudget' -count=1`
Expected: FAIL [build failed] — `undefined: WithAIGenerateWriteBudget`.

---

## Phase 2: Nível 2 do grafo

> **Execution:** non-blocking — level 2 of the dependency graph. 3 tasks, one subagent each, dispatched as they become available.

### Task 49: Consultar apenas a conversa da mensagem no repositório concreto

**Depends on:** [48]

**Files:**
- Modify: `internal/infrastructure/database/message_repo.go` — antes de `FindByID`.

**Verify:** `go test ./internal/infrastructure/database -run '^TestFindMessageConversationID$' -count=1 -v` com `TEST_DATABASE_URL` configurada. Exigir PASS do teste individual, sem SKIP.

**Commit (controller only):** deixar apenas a implementação sem commit para o controller.

- [ ] Confirmar a falha de compilação da Task 48 e inserir o método usando os imports já presentes:

```go
func (r *MessageRepository) FindMessageConversationID(ctx context.Context, messageID string) (string, error) {
	var id string
	err := r.db.Pool.QueryRow(ctx, `SELECT conversation_id FROM messages WHERE id = $1`, messageID).Scan(&id)
	if err == pgx.ErrNoRows {
		return "", errors.New(errors.ErrCodeMessageNotFound, "message not found")
	}
	if err != nil {
		return "", errors.Wrap(err, errors.ErrCodeInternal, "failed to find message conversation")
	}
	return id, nil
}
```

- [ ] Repetir **Verify**. Conferir que a única consulta lê `conversation_id` e que não há chamada a `FindByID` nem a `FindAttachmentsByMessage`.

### Task 2: Adicionar dependências, setter e campo `Attachments` em `generate_ai_response.go`

**Depends on:** [1]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go` — imports, campos multimodais, `SetMultimodalDeps`, campo `Attachments` no output. `Execute` inalterado nesta task.

**Verify:** `go test ./internal/application/usecase/... -run '^(TestMultimodalAPI_SetterAndOutputField|TestGenerateAIResponseUseCase|TestGenerateAIResponseOutput_Defaults|TestGenerateAIResponseRejectsOutOfScope)' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1; `repository.MessageRepository`, `storage.Client`, `*storage.MediaSigner`, `egress.Policy`.
- Produces: campos `messageRepo`, `mediaStore`, `mediaSigner`, `egressPolicy`, `mediaBase` em `GenerateAIResponseUseCase`; `func (uc *GenerateAIResponseUseCase) SetMultimodalDeps(messageRepo repository.MessageRepository, mediaStore storageLib.Client, mediaSigner *storageLib.MediaSigner, egressPolicy egress.Policy, mediaBase string) error` (erro `"multimodal message repository is required"` sem repo); `GenerateAIResponseOutput.Attachments []*AttachmentInput \`json:"attachments,omitempty"\``.

- [ ] **Step 1: Write minimal implementation**

Em `internal/application/usecase/generate_ai_response.go`, substituir o bloco de imports por:

```go
import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	storageLib "github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/errors"
)
```

Adicionar em `GenerateAIResponseOutput`, após `FlowEnded`:

```go
	Attachments    []*AttachmentInput  `json:"attachments,omitempty"`
```

Adicionar em `GenerateAIResponseUseCase`, após `conversationRepo`:

```go
	messageRepo      messageLinkReader
	mediaStore       storageLib.Client
	mediaSigner      *storageLib.MediaSigner
	egressPolicy     egress.Policy
	mediaBase        string
```

Após `NewGenerateAIResponseUseCase`, adicionar:

```go
// FindByID loads attachments, so ownership must be checked separately first.
type messageLinkReader interface {
	repository.MessageRepository
	FindMessageConversationID(ctx context.Context, messageID string) (string, error)
}

// SetMultimodalDeps configures production multimodal inference before work is
// accepted. The constructor signature stays unchanged for existing callers.
func (uc *GenerateAIResponseUseCase) SetMultimodalDeps(
	messageRepo repository.MessageRepository,
	mediaStore storageLib.Client,
	mediaSigner *storageLib.MediaSigner,
	egressPolicy egress.Policy,
	mediaBase string,
) error {
	if messageRepo == nil {
		return fmt.Errorf("multimodal message repository is required")
	}
	linked, ok := messageRepo.(messageLinkReader)
	if !ok {
		return fmt.Errorf("multimodal message link lookup is required")
	}
	uc.messageRepo = linked
	uc.mediaStore = mediaStore
	uc.mediaSigner = mediaSigner
	uc.egressPolicy = egressPolicy
	uc.mediaBase = mediaBase
	return nil
}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/application/usecase/... -run '^(TestMultimodalAPI_SetterAndOutputField|TestGenerateAIResponseUseCase|TestGenerateAIResponseOutput_Defaults|TestGenerateAIResponseRejectsOutOfScope)' -count=1`
Expected: PASS.

---

### Task 39: Implementar o wrapper de orçamento HTTP (`ai_http_budget.go`)

**Depends on:** [38]

**Files:**
- Create: `internal/api/handlers/ai_http_budget.go`

**Verify:** `go build ./...` e `go test ./internal/api/handlers/... -run '^TestWithAIGenerateWriteBudget' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 38 (teste), `http.ServerContextKey`, `http.ResponseController`.
- Produces: `httpGenerateResponseTimeout` (12 s), `httpGeneratePendingLimit` (8), canal `httpGeneratePending`, `acquireAIGeneratePending() (func(), bool)` não bloqueante, `WithAIGenerateWriteBudget`, `aiHTTPDeadlineExpired` e `armAIReadCutoff`. No wrapper e no handler (Task 46), `stopRead` apenas cancela o timer pendente ou aguarda o callback já iniciado. Nunca remover o prazo aplicado: `net/http` ainda pode drenar o corpo antes de enviar a resposta (`server.go:1456–1474,1718–1728`). O servidor controla os prazos da próxima requisição.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/api/handlers/ai_http_budget.go`:

```go
package handlers

import (
	"context"
	"net/http"
	"time"
)

// httpGenerateResponseTimeout caps one HTTP generation when the server has no
// smaller WriteTimeout budget; production wires WithAIGenerateWriteBudget so
// the budget starts before Gin/auth/body binding.
const httpGenerateResponseTimeout = 12 * time.Second

// httpGeneratePendingLimit bounds Execute calls still running after the HTTP
// handler returned (native provider credential resolution uses
// context.Background() in internal/application/service/ai_provider.go). Slots
// are held until Execute actually returns; excess requests get 429 sanitized.
const httpGeneratePendingLimit = 8

var httpGeneratePending = make(chan struct{}, httpGeneratePendingLimit)

func acquireAIGeneratePending() (func(), bool) {
	select {
	case httpGeneratePending <- struct{}{}:
		return func() { <-httpGeneratePending }, true
	default:
		return nil, false
	}
}

// armAIReadCutoff forces the connection's read deadline to expire at cutoff
// without ever extending the server's own ReadTimeout deadline: when the timer
// fires it sets the deadline to now (past). The server's ReadTimeout remains
// armed, so the effective body-read cutoff is the smaller of both.
func armAIReadCutoff(w http.ResponseWriter, cutoff time.Time) func() {
	rc := http.NewResponseController(w)
	wait := time.Until(cutoff)
	if wait <= 0 {
		_ = rc.SetReadDeadline(time.Now())
		return func() {}
	}
	fired := make(chan struct{})
	timer := time.AfterFunc(wait, func() {
		defer close(fired)
		_ = rc.SetReadDeadline(time.Now())
	})
	return func() {
		if timer.Stop() {
			return
		}
		// Keep the expired deadline through net/http's drain and flush.
		<-fired
	}
}

// WithAIGenerateWriteBudget starts the HTTP generation budget before routing,
// authentication, and body binding consume the server's write window, and
// bounds reading the request body to the pre-margin window so a slow body
// cannot consume the reserve kept for writing the response.
func WithAIGenerateWriteBudget(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/ai/generate-response" {
			next.ServeHTTP(w, r)
			return
		}
		budget := httpGenerateResponseTimeout
		if srv, ok := r.Context().Value(http.ServerContextKey).(*http.Server); ok && srv.WriteTimeout > 0 {
			reserve := min(3*time.Second, srv.WriteTimeout/5)
			budget = min(budget, srv.WriteTimeout-reserve)
		}
		deadline := start.Add(budget)
		ctx, cancel := context.WithDeadline(r.Context(), deadline)
		defer cancel()
		// A context deadline does not interrupt a synchronous body read
		// (ShouldBindJSON); arm a cutoff that never extends the server's
		// ReadTimeout (min of both deadlines applies).
		stopRead := armAIReadCutoff(w, deadline)
		defer stopRead()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// aiHTTPDeadlineExpired reports whether the HTTP budget is exhausted; it also
// checks the wall clock because a read timeout triggered by armAIReadCutoff
// can be observed a few microseconds before the context timer fires.
func aiHTTPDeadlineExpired(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	deadline, ok := ctx.Deadline()
	return ok && !time.Now().Before(deadline)
}
```

- [ ] **Step 2: Run the wrapper tests**

Run: `go build ./...` e `go test ./internal/api/handlers/... -run '^TestWithAIGenerateWriteBudget' -count=1`
Expected: PASS.

---

## Phase 3: Nível 3 do grafo

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 4 tasks, one subagent each, dispatched as they become available.

### Task 3: Teste das tags JSON de `AttachmentInput`

**Depends on:** [2]

**Files:**
- Create: `internal/application/usecase/send_message_attachment_input_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestAttachmentInput_JSONTags$' -count=1` — Expected: FAIL at runtime (`AttachmentInput` atual sem tags serializa `Type`/`URL`/… em vez de `type`/`url`/…). Red baseline; Task 7 fecha.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `usecase.AttachmentInput` (`send_message.go:30-37`); Task 2 (pacote `usecase_test` compila).
- Produces: contrato das tags `type`, `url`, `filename`, `mime_type`, `size_bytes`, `thumbnail_url` (opcionais com `omitempty`).

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/send_message_attachment_input_test.go`:

```go
package usecase_test

import (
	"encoding/json"
	"testing"

	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/stretchr/testify/require"
)

func TestAttachmentInput_JSONTags(t *testing.T) {
	b, err := json.Marshal(usecase.AttachmentInput{
		Type: "image", URL: "https://api.test/x.png", Filename: "x.png",
		MimeType: "image/png", SizeBytes: 10, ThumbnailURL: "https://api.test/t.png",
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"image","url":"https://api.test/x.png","filename":"x.png","mime_type":"image/png","size_bytes":10,"thumbnail_url":"https://api.test/t.png"}`, string(b))

	b, err = json.Marshal(usecase.AttachmentInput{Type: "image", URL: "https://api.test/x.png"})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"image","url":"https://api.test/x.png"}`, string(b))
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestAttachmentInput_JSONTags$' -count=1`
Expected: FAIL at runtime — JSON com chaves `Type`/`URL`/… .

---

### Task 4: Harness — fake de storage (`mmStore`, `snap`)

**Depends on:** [2]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_multimodal_store_helpers_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestMultimodalAPI_SetterAndOutputField$' -count=1` — Expected: PASS (harness compila; baseline verde).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `storage.Client`.
- Produces: `type mmStore struct` (campos `mu`, `objects`, `types`, `fail`, `failAt`, `waitUploadAt`, `uploads`, `waitDeleteCtx`, `deleteLive`, `deleteAttempts`, `deleted`), `newMMStore() *mmStore`, `type mmSnapshot struct`, `func (*mmStore) snap() mmSnapshot` (leitura com lock), métodos `Upload`/`Delete`/`GetURL`/`Open` de `storage.Client`.

- [ ] **Step 1: Write the harness file**

Criar `internal/application/usecase/generate_ai_response_multimodal_store_helpers_test.go`:

```go
package usecase_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
)

type mmStore struct {
	mu             sync.Mutex
	objects        map[string][]byte
	types          map[string]string
	fail           bool
	failAt         int
	waitUploadAt   int
	uploads        int
	waitDeleteCtx  bool
	deleteLive     int
	deleteAttempts []string
	deleted        []string
}

func newMMStore() *mmStore {
	return &mmStore{objects: map[string][]byte{}, types: map[string]string{}}
}

type mmSnapshot struct {
	uploads        int
	objects        map[string][]byte
	deleted        []string
	deleteAttempts []string
	deleteLive     int
}

// snap returns a locked copy so tests can assert while detached cleanup
// goroutines are still running (-race safe).
func (s *mmStore) snap() mmSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	objects := make(map[string][]byte, len(s.objects))
	for k, v := range s.objects {
		objects[k] = append([]byte(nil), v...)
	}
	return mmSnapshot{
		uploads:        s.uploads,
		objects:        objects,
		deleted:        append([]string(nil), s.deleted...),
		deleteAttempts: append([]string(nil), s.deleteAttempts...),
		deleteLive:     s.deleteLive,
	}
}

func (s *mmStore) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	s.mu.Lock()
	s.uploads++
	n := s.uploads
	failed := s.fail || (s.failAt > 0 && n == s.failAt)
	blocked := s.waitUploadAt > 0 && n == s.waitUploadAt
	if !failed && !blocked {
		s.objects[key] = append([]byte(nil), data...)
		s.types[key] = contentType
	}
	s.mu.Unlock()
	if blocked {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if failed {
		return "", errors.New("upload failed")
	}
	return "https://api.test/api/v1/media/" + key, nil
}

func (s *mmStore) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	s.deleteAttempts = append(s.deleteAttempts, key)
	s.mu.Unlock()
	if s.waitDeleteCtx {
		if ctx.Err() == nil {
			s.mu.Lock()
			s.deleteLive++
			s.mu.Unlock()
		}
		<-ctx.Done()
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	delete(s.types, key)
	s.deleted = append(s.deleted, key)
	return nil
}

func (s *mmStore) GetURL(_ context.Context, key string) (string, error) {
	return "https://api.test/api/v1/media/" + key, nil
}

func (s *mmStore) Open(_ context.Context, key string) (io.ReadCloser, string, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[key]
	if !ok {
		return nil, "", 0, errors.New("not found")
	}
	return io.NopCloser(bytes.NewReader(data)), s.types[key], int64(len(data)), nil
}
```

- [ ] **Step 2: Run the compile baseline**

Run: `go test ./internal/application/usecase/... -run '^TestMultimodalAPI_SetterAndOutputField$' -count=1`
Expected: PASS.

---

### Task 5: Harness — fakes de repositórios, provider e entidades (`mm*`)

**Depends on:** [2]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_multimodal_fakes_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestMultimodalAPI_SetterAndOutputField$' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `service.AIProvider`, `usecase.GenerateAIResponseInput`, `entity.*`, `repository.*`, `errors.AppError`/`ErrCodeMessageNotFound`.
- Produces: `mmMessageRepo` (`lookupErr`/`linkErr`/`order`/`msgs`, com `FindByID` e a checagem leve de vínculo `FindMessageConversationID(ctx, id) (string, error)`, ambas registrando a ordem em `order`), `mmChannelRepo`, `mmConversationRepo`, `mmResponseRepo` (`failErr`/`last`), `mmContextRepo` (histórico não vazio: `ContextWindow` com `"pergunta anterior"`), `mmProvider` (`name`, `lastReq`, `out`, `err`, `started`, `release`), `mmBot(provider)`, `mmInput()`.

- [ ] **Step 1: Write the harness file**

Criar `internal/application/usecase/generate_ai_response_multimodal_fakes_test.go`:

```go
package usecase_test

import (
	"context"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	apperrors "github.com/msgfy/linktor/pkg/errors"
)

type mmMessageRepo struct {
	lookupErr error
	linkErr   error
	order     []string
	repository.MessageRepository
	msgs map[string]*entity.Message
}

// FindMessageConversationID is the narrow ownership lookup used before
// FindByID (the database FindByID eagerly loads attachments).
func (r *mmMessageRepo) FindMessageConversationID(_ context.Context, id string) (string, error) {
	r.order = append(r.order, "link")
	if r.linkErr != nil {
		return "", r.linkErr
	}
	if m, ok := r.msgs[id]; ok {
		return m.ConversationID, nil
	}
	return "", apperrors.New(apperrors.ErrCodeMessageNotFound, "message not found")
}

func (r *mmMessageRepo) FindByID(_ context.Context, id string) (*entity.Message, error) {
	r.order = append(r.order, "message")
	if r.lookupErr != nil {
		return nil, r.lookupErr
	}
	if m, ok := r.msgs[id]; ok {
		return m, nil
	}
	return nil, apperrors.New(apperrors.ErrCodeMessageNotFound, "message not found")
}

type mmChannelRepo struct {
	repository.ChannelRepository
	channel *entity.Channel
}

func (r mmChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) {
	return r.channel, nil
}

type mmConversationRepo struct {
	repository.ConversationRepository
	conversation *entity.Conversation
}

func (r mmConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conversation, nil
}

type mmResponseRepo struct {
	repository.AIResponseRepository
	failErr error
	last    *entity.AIResponse
}

func (r *mmResponseRepo) Create(ctx context.Context, resp *entity.AIResponse) error {
	if r.failErr != nil {
		return r.failErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.last = resp
	return nil
}

type mmContextRepo struct {
	repository.ConversationContextRepository
}

func (r mmContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{
		ID: "ctx-1", ConversationID: "conv-1",
		ContextWindow: []entity.ContextMessage{{Role: "user", Content: "pergunta anterior", MessageID: "msg-0"}},
	}, nil
}

func (r mmContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type mmProvider struct {
	service.AIProvider
	name    entity.AIProviderType
	lastReq *service.CompletionRequest
	out     *service.CompletionResponse
	err     error
	started chan struct{}
	release chan struct{}
}

func (p *mmProvider) Name() entity.AIProviderType {
	if p.name != "" {
		return p.name
	}
	return entity.AIProviderCustom
}

func (p *mmProvider) IsAvailable() bool { return true }

func (p *mmProvider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	p.lastReq = req
	if p.started != nil {
		select {
		case p.started <- struct{}{}:
		default:
		}
	}
	if p.release != nil {
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if p.err != nil {
		return nil, p.err
	}
	return p.out, nil
}

func mmBot(provider entity.AIProviderType) *entity.Bot {
	return &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: provider,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1"},
	}
}

func mmInput() *usecase.GenerateAIResponseInput {
	return &usecase.GenerateAIResponseInput{
		MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", Content: "analise",
	}
}
```

- [ ] **Step 2: Run the compile baseline**

Run: `go test ./internal/application/usecase/... -run '^TestMultimodalAPI_SetterAndOutputField$' -count=1`
Expected: PASS.

---

### Task 40: Harness de testes HTTP (`handlers_test`) — fakes e servidor real

**Depends on:** [39, 2]

**Files:**
- Create: `internal/api/handlers/ai_generate_helpers_test.go`

**Verify:** `go test ./internal/api/handlers/... -run '^$' -count=1` — Expected: PASS (compila o harness; nenhum teste novo roda).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 39 (`handlers.WithAIGenerateWriteBudget`), `handlers.NewAIHandler`, `handlers.Response`, `middleware.TenantIDKey`, `service.*`, `usecase.*`, `storage.*`.
- Produces: fakes `hgaResponseRepo` (com `lastResponse()`), `hgaBotRepo`, `hgaMessageRepo`, `hgaChannelRepo`, `hgaConversationRepo`, `hgaContextRepo`, `hgaStore`, `hgaProvider`; helpers `dlProvider`, `dlSlowBody`, `dlServer(t, factory, kind, slowBind) *httptest.Server` (Gin com `gin.Recovery()`, rota real `/api/v1/ai/generate-response`, middleware de tenant e `slowBind` opcional; servidor real `httptest.NewUnstartedServer(handlers.WithAIGenerateWriteBudget(router))` com `WriteTimeout: 1s` e `Client().Timeout = 3s`), `dlPost(t, srv, content)`, `dlError(t, resp, status, code, message) string`, `dlBlockingCredentialStore` (bloqueia em `GetGlobalCredential` ignorando `ctx`).

- [ ] **Step 1: Write the harness file**

Criar `internal/api/handlers/ai_generate_helpers_test.go`:

```go
package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type hgaResponseRepo struct {
	repository.AIResponseRepository
	mu   sync.Mutex
	last *entity.AIResponse
}

func (r *hgaResponseRepo) Create(ctx context.Context, resp *entity.AIResponse) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	r.last = resp
	r.mu.Unlock()
	return nil
}

func (r *hgaResponseRepo) lastResponse() *entity.AIResponse {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

type hgaBotRepo struct {
	repository.BotRepository
	bot *entity.Bot
}

func (r hgaBotRepo) FindByChannel(context.Context, string) (*entity.Bot, error) { return r.bot, nil }

type hgaMessageRepo struct{ repository.MessageRepository }

func (hgaMessageRepo) FindMessageConversationID(context.Context, string) (string, error) {
	return "conv-1", nil
}

func (hgaMessageRepo) FindByID(context.Context, string) (*entity.Message, error) { return nil, nil }

type hgaChannelRepo struct {
	repository.ChannelRepository
	ch *entity.Channel
}

func (r hgaChannelRepo) FindByID(context.Context, string) (*entity.Channel, error) { return r.ch, nil }

type hgaConversationRepo struct {
	repository.ConversationRepository
	conv *entity.Conversation
}

func (r hgaConversationRepo) FindByID(context.Context, string) (*entity.Conversation, error) {
	return r.conv, nil
}

type hgaContextRepo struct{ repository.ConversationContextRepository }

func (hgaContextRepo) FindByConversation(context.Context, string) (*entity.ConversationContext, error) {
	return &entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1"}, nil
}

func (hgaContextRepo) Update(context.Context, *entity.ConversationContext) error { return nil }

type hgaStore struct {
	data []byte
	key  string
}

func (s *hgaStore) Upload(_ context.Context, key string, data []byte, _ string) (string, error) {
	s.key = key
	s.data = append([]byte(nil), data...)
	return "https://api.test/api/v1/media/" + key, nil
}
func (s *hgaStore) Delete(context.Context, string) error { return nil }
func (s *hgaStore) GetURL(_ context.Context, key string) (string, error) {
	return "https://api.test/api/v1/media/" + key, nil
}
func (s *hgaStore) Open(context.Context, string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, io.EOF
}

type hgaProvider struct{ service.AIProvider }

func (hgaProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (hgaProvider) IsAvailable() bool           { return true }
func (hgaProvider) Complete(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
	return &service.CompletionResponse{
		Content: "veja", Model: "m",
		Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Data: []byte("\x89PNG\r\n\x1a\npngdata"), SizeBytes: 14}},
	}, nil
}

type dlProvider struct {
	service.AIProvider
	complete func(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error)
}

func (dlProvider) Name() entity.AIProviderType { return entity.AIProviderCustom }
func (dlProvider) IsAvailable() bool           { return true }
func (p dlProvider) Complete(ctx context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
	return p.complete(ctx, req)
}

type dlSlowBody struct {
	io.ReadCloser
	delay func()
	once  sync.Once
}

func (b *dlSlowBody) Read(p []byte) (int, error) {
	b.once.Do(b.delay)
	return b.ReadCloser.Read(p)
}

func dlServer(t *testing.T, factory *service.AIProviderFactory, kind entity.AIProviderType, slowBind bool) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	bot := &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: kind,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1"},
	}
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, hgaBotRepo{bot: bot}, &hgaResponseRepo{},
		service.NewConversationContextService(hgaContextRepo{}, nil), nil, testutil.NewMockProducer(),
		hgaChannelRepo{ch: ch}, hgaConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(hgaMessageRepo{}, nil, nil, egress.Policy{AllowLocal: true}, "https://api.test"))
	h := handlers.NewAIHandler(nil, nil, uc, nil, nil, nil, egress.Policy{})

	router := gin.New()
	router.Use(gin.Recovery())
	api := router.Group("/api/v1")
	api.Use(func(c *gin.Context) {
		c.Set(middleware.TenantIDKey, "tenant-1")
		if slowBind {
			c.Request.Body = &dlSlowBody{ReadCloser: c.Request.Body, delay: func() {
				// Leave ~200 ms out of the initial 800 ms generation budget.
				time.Sleep(600 * time.Millisecond)
			}}
		}
	})
	api.POST("/ai/generate-response", h.GenerateResponse)
	srv := httptest.NewUnstartedServer(handlers.WithAIGenerateWriteBudget(router))
	srv.Config.WriteTimeout = time.Second
	srv.Start()
	srv.Client().Timeout = 3 * time.Second
	t.Cleanup(srv.Close)
	return srv
}

func dlPost(t *testing.T, srv *httptest.Server, content string) *http.Response {
	t.Helper()
	body, err := json.Marshal(map[string]string{
		"message_id": "msg-1", "conversation_id": "conv-1", "channel_id": "ch-1", "content": content,
	})
	require.NoError(t, err)
	resp, err := srv.Client().Post(srv.URL+"/api/v1/ai/generate-response", "application/json", bytes.NewReader(body))
	require.NoError(t, err, "the client must receive an HTTP response before WriteTimeout")
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func dlError(t *testing.T, resp *http.Response, status int, code, message string) string {
	t.Helper()
	require.Equal(t, status, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var envelope handlers.Response
	require.NoError(t, json.Unmarshal(body, &envelope))
	require.NotNil(t, envelope.Error)
	assert.False(t, envelope.Success)
	assert.Equal(t, code, envelope.Error.Code)
	assert.Equal(t, message, envelope.Error.Message)
	return string(body)
}

// dlBlockingCredentialStore mimics the DB-backed credential store: it blocks
// ignoring ctx, like the production resolution call that uses
// context.Background() in internal/application/service/ai_provider.go.
type dlBlockingCredentialStore struct {
	block   chan struct{}
	entered chan struct{}
}

func (s *dlBlockingCredentialStore) GetGlobalCredential(context.Context, entity.AIProviderType) (service.GlobalCredential, error) {
	select {
	case s.entered <- struct{}{}:
	case <-s.block:
		return service.GlobalCredential{}, errors.New("store unavailable")
	}
	<-s.block
	return service.GlobalCredential{}, errors.New("store unavailable")
}
func (s *dlBlockingCredentialStore) SetGlobalCredential(context.Context, entity.AIProviderType, string, string) error {
	return nil
}
func (s *dlBlockingCredentialStore) DeleteGlobalCredential(context.Context, entity.AIProviderType) error {
	return nil
}
```

- [ ] **Step 2: Verify the harness compiles**

Run: `go test ./internal/api/handlers/... -run '^$' -count=1`
Expected: PASS.

---

## Phase 4: Nível 4 do grafo

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 6 tasks, one subagent each, dispatched as they become available.

### Task 6: Harness — setup do use case (`mmSetup`, `mmSetupPolicy`)

**Depends on:** [5]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_multimodal_setup_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestMultimodalAPI_SetterAndOutputField$' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 5 (fakes `mmMessageRepo`, `mmProvider`, `mmResponseRepo`, `mmChannelRepo`, `mmConversationRepo`, `mmContextRepo`), Task 2 (`SetMultimodalDeps`), `service.AIProviderFactory`/`SetCustomProviderBuilder`/`NewConversationContextService`, `storage.Client`/`MediaSigner`, `testutil.NewMockProducer`.
- Produces: `mmSetup(t, channelType, repo, provider, store, signer) (*usecase.GenerateAIResponseUseCase, *mmResponseRepo)` (delega a `mmSetupPolicy` com `egress.Policy{AllowLocal: true}`) e `mmSetupPolicy(t, channelType, repo, provider, store, signer, policy egress.Policy) (*usecase.GenerateAIResponseUseCase, *mmResponseRepo)`.

- [ ] **Step 1: Write the harness file**

Criar `internal/application/usecase/generate_ai_response_multimodal_setup_test.go`:

```go
package usecase_test

import (
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/require"
)

func mmSetup(t *testing.T, channelType string, repo *mmMessageRepo, provider *mmProvider, store storage.Client, signer *storage.MediaSigner) (*usecase.GenerateAIResponseUseCase, *mmResponseRepo) {
	t.Helper()
	return mmSetupPolicy(t, channelType, repo, provider, store, signer, egress.Policy{AllowLocal: true})
}

func mmSetupPolicy(t *testing.T, channelType string, repo *mmMessageRepo, provider *mmProvider, store storage.Client, signer *storage.MediaSigner, policy egress.Policy) (*usecase.GenerateAIResponseUseCase, *mmResponseRepo) {
	t.Helper()
	factory := service.NewAIProviderFactory()
	if provider.Name() == entity.AIProviderCustom {
		service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return provider })
		t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	} else {
		factory.Register(provider)
	}
	channel := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelType(channelType), ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	respRepo := &mmResponseRepo{}
	uc := usecase.NewGenerateAIResponseUseCase(
		factory, nil, respRepo,
		service.NewConversationContextService(mmContextRepo{}, nil), nil, testutil.NewMockProducer(),
		mmChannelRepo{channel: channel}, mmConversationRepo{conversation: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(repo, store, signer, policy, "https://api.test"))
	return uc, respRepo
}
```

- [ ] **Step 2: Run the compile baseline**

Run: `go test ./internal/application/usecase/... -run '^TestMultimodalAPI_SetterAndOutputField$' -count=1`
Expected: PASS.

---

### Task 7: Adicionar tags JSON em `AttachmentInput`

**Depends on:** [3]

**Files:**
- Modify: `internal/application/usecase/send_message.go` — tags JSON em `AttachmentInput`.

**Verify:** `go test ./internal/application/usecase/... -run 'TestAttachmentInput_JSONTags|TestSendMessage' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 3 (teste).
- Produces: `usecase.AttachmentInput` com tags `type`, `url`, `filename,omitempty`, `mime_type,omitempty`, `size_bytes,omitempty`, `thumbnail_url,omitempty`.

- [ ] **Step 1: Modify the type**

Em `internal/application/usecase/send_message.go`, substituir:

```go
// AttachmentInput represents an attachment to be sent
type AttachmentInput struct {
	Type         string
	URL          string
	Filename     string
	MimeType     string
	SizeBytes    int64
	ThumbnailURL string
}
```

por:

```go
// AttachmentInput represents an attachment to be sent
type AttachmentInput struct {
	Type         string `json:"type"`
	URL          string `json:"url"`
	Filename     string `json:"filename,omitempty"`
	MimeType     string `json:"mime_type,omitempty"`
	SizeBytes    int64  `json:"size_bytes,omitempty"`
	ThumbnailURL string `json:"thumbnail_url,omitempty"`
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/application/usecase/... -run 'TestAttachmentInput_JSONTags|TestSendMessage' -count=1`
Expected: PASS.

---

### Task 12: Teste de entrada — custom sem `SetMultimodalDeps` segue texto-only

**Depends on:** [5]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_input_without_setter_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_MultimodalInput_WithoutSetterStaysTextOnly$' -count=1` — Expected: PASS (teste-guarda; passa antes e depois da Task 13, garantindo que o caminho custom texto-only não quebra até o wiring da V7).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 5 (`mmResponseRepo`, `mmContextRepo`, `mmChannelRepo`, `mmConversationRepo`, `mmProvider`, `mmBot`, `mmInput`), `usecase.NewGenerateAIResponseUseCase`, `testutil.NewMockProducer`.
- Produces: teste de execução custom com `MessageID` sem `SetMultimodalDeps`: `Execute` sucede e sem anexos no request (texto-only). A propagação de `MessageID` é verificada na Task 8 (após o wiring da Task 14); esta guarda fica verde no baseline.

- [ ] **Step 1: Write the guard test**

Criar `internal/application/usecase/generate_ai_response_input_without_setter_test.go`:

```go
package usecase_test

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalInput_WithoutSetterStaysTextOnly(t *testing.T) {
	provider := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return provider })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	channel := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), nil, &mmResponseRepo{},
		service.NewConversationContextService(mmContextRepo{}, nil), nil, testutil.NewMockProducer(),
		mmChannelRepo{channel: channel}, mmConversationRepo{conversation: conv},
	)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, "ok", out.Response)
	require.NotNil(t, provider.lastReq)
	for _, m := range provider.lastReq.Messages {
		assert.Empty(t, m.Attachments)
	}
}
```

- [ ] **Step 2: Run the guard baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_MultimodalInput_WithoutSetterStaysTextOnly$' -count=1`
Expected: PASS (teste-guarda).

---

### Task 42: Testes de prazo HTTP — custom cooperativo e resolução nativa bloqueante

**Depends on:** [40]

**Files:**
- Create: `internal/api/handlers/ai_generate_deadline_test.go`

**Verify:** `go test ./internal/api/handlers/... -run '^TestGenerateResponse_HTTPDeadline' -count=1` — Expected: FAIL at runtime (a resolução nativa bloqueia além do cap; o subteste custom cooperativo passa com o wrapper). Red baseline; Task 47 fecha.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 40 (`dlProvider`, `dlSlowBody`, `dlServer`, `dlBlockingCredentialStore`, `dlPost`, `dlError`), Task 39 (`WithAIGenerateWriteBudget`), `ai_provider.go:265` (resolução nativa com `context.Background()`).
- Produces: três testes em `handlers_test` com servidor real (`WriteTimeout: 1s`, wrapper, rota real): (a) custom retorna 200 com `should_escalate:true` e prazo `< 800ms`; (b) resolução nativa bloqueada retorna `502 BAD_GATEWAY` sanitizado com e sem 600 ms de bind; (c) duas rajadas independentes, cada uma com oito entradas bloqueadas simultaneamente e oito respostas 502 completas. Após os 502, a nona requisição ainda recebe 429 rápido. Só liberar o store após as asserções, e aguardar o contador da Task 38 zerar antes de repetir.

- [ ] **Step 1: Write the tests**

Criar `internal/api/handlers/ai_generate_deadline_test.go`:

```go
package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateResponse_HTTPDeadlineLeavesWriteMargin(t *testing.T) {
	deadlineCh := make(chan time.Duration, 1)
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
		return dlProvider{complete: func(ctx context.Context, _ *service.CompletionRequest) (*service.CompletionResponse, error) {
			if deadline, ok := ctx.Deadline(); ok {
				deadlineCh <- time.Until(deadline)
			}
			// Fail before the 800ms cap: blocking until ctx.Done() races the
			// handler's select, which may answer 502 before the fallback lands.
			time.Sleep(600 * time.Millisecond)
			return nil, errors.New("provider failed")
		}}
	})
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	srv := dlServer(t, service.NewAIProviderFactory(), entity.AIProviderCustom, false)
	resp := dlPost(t, srv, "analise")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var envelope struct {
		Data struct {
			Response       string `json:"response"`
			ShouldEscalate bool   `json:"should_escalate"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&envelope))
	assert.True(t, envelope.Data.ShouldEscalate)

	select {
	case remaining := <-deadlineCh:
		assert.Positive(t, remaining)
		assert.LessOrEqual(t, remaining, 800*time.Millisecond, "custom generation must leave both finalize and write margins")
	default:
		t.Fatal("provider did not receive a deadline")
	}
}

func TestGenerateResponse_HTTPDeadlineNativeResolutionIgnoringContext(t *testing.T) {
	for _, tc := range []struct {
		name     string
		slowBind bool
	}{{"native_resolution", false}, {"window_already_consumed_in_bind", true}} {
		t.Run(tc.name, func(t *testing.T) {
			block, entered := make(chan struct{}), make(chan struct{}, 1)
			defer close(block)
			factory := service.NewAIProviderFactory()
			factory.SetCredentialStore(&dlBlockingCredentialStore{block: block, entered: entered})
			factory.RegisterBuilder(entity.AIProviderOpenAI, func(service.ProviderBuildInput) service.AIProvider { return dlProvider{} })
			srv := dlServer(t, factory, entity.AIProviderOpenAI, tc.slowBind)

			// With a fresh 800 ms cap after the slow bind, the server's 1 s
			// socket deadline would cut the response (600 + 800 > 1000).
			resp := dlPost(t, srv, "analise")
			select {
			case <-entered:
			default:
				t.Fatal("native credential resolution was never reached")
			}
			dlError(t, resp, http.StatusBadGateway, "BAD_GATEWAY", "AI generation timed out or was canceled")
		})
	}
}

func TestGenerateResponse_HTTPDeadlineNativeResolutionPendingLimit(t *testing.T) {
	const limit = 8
	type result struct {
		resp *http.Response
		err  error
	}
	waitIdle := func() {
		require.Eventually(t, func() bool {
			return handlers.PendingAIGenerationsForTest() == 0
		}, 3*time.Second, 10*time.Millisecond)
	}
	waitIdle()
	for range 2 {
		block, entered := make(chan struct{}), make(chan struct{}, limit+1)
		unblock := sync.OnceFunc(func() { close(block) })
		defer unblock()
		factory := service.NewAIProviderFactory()
		factory.SetCredentialStore(&dlBlockingCredentialStore{block: block, entered: entered})
		factory.RegisterBuilder(entity.AIProviderOpenAI, func(service.ProviderBuildInput) service.AIProvider { return dlProvider{} })
		srv := dlServer(t, factory, entity.AIProviderOpenAI, false)
		body := []byte(`{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":"analise"}`)
		results := make(chan result, limit)
		for range limit {
			go func() {
				resp, err := srv.Client().Post(srv.URL+"/api/v1/ai/generate-response", "application/json", bytes.NewReader(body))
				results <- result{resp, err}
			}()
		}
		for range limit {
			res := <-results
			require.NoError(t, res.err)
			defer res.resp.Body.Close()
			dlError(t, res.resp, http.StatusBadGateway, "BAD_GATEWAY", "AI generation timed out or was canceled")
			require.True(t, res.resp.Close, "HTTP/1 timeout must prevent connection reuse")
		}
		// No execution can leave the store until unblock, even after the 502s.
		require.Len(t, entered, limit)
		require.Equal(t, limit, handlers.PendingAIGenerationsForTest())
		start := time.Now()
		limited := dlPost(t, srv, "analise")
		dlError(t, limited, http.StatusTooManyRequests, "RATE_LIMITED", "AI generation is busy")
		require.Less(t, time.Since(start), 500*time.Millisecond)
		require.Len(t, entered, limit)
		unblock()
		waitIdle()
	}
}
```

- [ ] **Step 2: Run the tests and record the failing baseline**

Run: `go test ./internal/api/handlers/... -run '^TestGenerateResponse_HTTPDeadline' -count=1`
Expected: FAIL at runtime — resolução nativa bloqueia além do cap; cliente não recebe resposta no prazo.

---

### Task 43: Teste do bind que ultrapassa a janela anterior à margem (achado A)

**Depends on:** [40]

**Files:**
- Create: `internal/api/handlers/ai_generate_slow_body_test.go`

**Verify:** `go test ./internal/api/handlers/... -run '^TestGenerateResponse_HTTPDeadlineBoundsSlowBodyRead$' -count=1` — Expected: FAIL at runtime (sem a checagem de prazo no bind, o handler responde 400 em vez de 502 sanitizado; sem o read deadline do wrapper, a leitura bloqueia além do `WriteTimeout`). Red baseline; Task 46 fecha.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 40 (`dlServer`, `dlProvider`, `dlError`), Task 39 (read deadline do wrapper), rota real `/api/v1/ai/generate-response`.
- Produces: teste com servidor real e TCP cru: envia headers + início do corpo declarado (`Content-Length: 200`), mantém a conexão aberta; o read deadline do wrapper corta a leitura em ~800 ms (`WriteTimeout 1s` menos reserva de 200 ms), o handler responde `502 BAD_GATEWAY` sanitizado (`"AI generation timed out or was canceled"`) e o cliente lê a resposta em `< 1 s` (margem preservada).

- [ ] **Step 1: Write the failing test**

Criar `internal/api/handlers/ai_generate_slow_body_test.go`:

```go
package handlers_test

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateResponse_HTTPDeadlineBoundsSlowBodyRead(t *testing.T) {
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
		return dlProvider{complete: func(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
			return &service.CompletionResponse{Content: "ok", Model: "m"}, nil
		}}
	})
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	srv := dlServer(t, service.NewAIProviderFactory(), entity.AIProviderCustom, false)

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	// Send headers and only the start of the declared body, then keep the
	// connection open: the wrapper must abort the body read at the pre-margin
	// deadline (budget 800ms for WriteTimeout 1s) and leave the reserve to
	// answer the request.
	_, err = fmt.Fprintf(conn, "POST /api/v1/ai/generate-response HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: 200\r\n\r\n{\"message_id\":\"msg-1\",")
	require.NoError(t, err)
	start := time.Now()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err, "the handler must answer before the server WriteTimeout")
	defer resp.Body.Close()
	_ = dlError(t, resp, http.StatusBadGateway, "BAD_GATEWAY", "AI generation timed out or was canceled")
	require.True(t, resp.Close)
	assert.Less(t, time.Since(start), time.Second)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/api/handlers/... -run '^TestGenerateResponse_HTTPDeadlineBoundsSlowBodyRead$' -count=1`
Expected: FAIL at runtime — resposta 400 em vez de 502 sanitizado (ou bloqueio além do `WriteTimeout` sem o read deadline).

---

### Task 44: Teste de contenção de panic em `Execute` (500 sanitizado + servidor segue)

**Depends on:** [40]

**Files:**
- Create: `internal/api/handlers/ai_generate_panic_test.go`

**Verify:** `go test ./internal/api/handlers/... -run '^TestGenerateResponse_HTTPDeadlineContainsExecutePanic$' -count=1` — Expected: FAIL at runtime (sem o `recover` local, o `gin.Recovery()` padrão aborta com 500 sem o envelope JSON sanitizado esperado). Red baseline; Task 47 fecha.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 40 (`dlProvider`, `dlServer`, `dlPost`, `dlError`).
- Produces: teste de panic com segredo no provider custom → `500 INTERNAL_ERROR` sanitizado (`"An unexpected error occurred"`), sem o segredo/`goroutine` no corpo, e o mesmo servidor atende o POST seguinte com 200.

- [ ] **Step 1: Write the failing test**

Criar `internal/api/handlers/ai_generate_panic_test.go`:

```go
package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateResponse_HTTPDeadlineContainsExecutePanic(t *testing.T) {
	const secret = "panic with private provider data"
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
		return dlProvider{complete: func(_ context.Context, req *service.CompletionRequest) (*service.CompletionResponse, error) {
			if req.Messages[len(req.Messages)-1].Content == "panic" {
				panic(secret)
			}
			return &service.CompletionResponse{Content: "ok", Model: "m"}, nil
		}}
	})
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	srv := dlServer(t, service.NewAIProviderFactory(), entity.AIProviderCustom, false)
	body := dlError(t, dlPost(t, srv, "panic"), http.StatusInternalServerError, "INTERNAL_ERROR", "An unexpected error occurred")
	assert.NotContains(t, body, secret)
	assert.NotContains(t, body, "goroutine")
	require.Equal(t, http.StatusOK, dlPost(t, srv, "next request").StatusCode)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/api/handlers/... -run '^TestGenerateResponse_HTTPDeadlineContainsExecutePanic$' -count=1`
Expected: FAIL at runtime — sem o `recover` local o panic cai no `gin.Recovery()` (500 sem envelope JSON); a Task 47 fecha.

---

## Phase 5: Nível 5 do grafo

> **Execution:** non-blocking — level 5 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 4 tasks, one subagent each, dispatched as they become available.

### Task 8: Teste de entrada — titularidade, assinatura e histórico

**Depends on:** [4, 6]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_input_ownership_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_MultimodalInput_OwnershipAndSigning$' -count=1` — Expected: FAIL at runtime (`Execute` ainda não carrega anexos). Red baseline; Tasks 13/14 fecham.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/5/6 (harness), Task 2.
- Produces: teste de anexo vinculado na última mensagem com URL assinada (`exp`/`sig`), histórico não vazio (`"pergunta anterior"`) sem anexos, URL durável sem query/assinatura na auditoria e `MessageID` propagado.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_input_ownership_test.go`:

```go
package usecase_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalInput_OwnershipAndSigning(t *testing.T) {
	own := &entity.Message{ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=1&sig=old"}}}
	repo2 := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": own}}
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	p2 := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	uc2, audit := mmSetup(t, "webchat", repo2, p2, newMMStore(), signer)
	in2 := mmInput()
	in2.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc2.Execute(context.Background(), in2)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(p2.lastReq.Messages), 2, "history message must be present to exercise text-only history")
	assert.Equal(t, "msg-1", p2.lastReq.MessageID)
	assert.Equal(t, []string{"link", "message"}, repo2.order, "ownership is checked before loading attachments")
	assert.Equal(t, "pergunta anterior", p2.lastReq.Messages[0].Content)
	last := p2.lastReq.Messages[len(p2.lastReq.Messages)-1]
	require.Len(t, last.Attachments, 1)
	assert.Equal(t, "att-1", last.Attachments[0].ID)
	assert.Contains(t, last.Attachments[0].URL, "exp=")
	assert.Contains(t, last.Attachments[0].URL, "sig=")
	for _, m := range p2.lastReq.Messages[:len(p2.lastReq.Messages)-1] {
		assert.Empty(t, m.Attachments)
	}
	require.NotNil(t, audit.last)
	promptJSON, err := json.Marshal(audit.last.Prompt["messages"])
	require.NoError(t, err)
	assert.NotContains(t, string(promptJSON), "exp=")
	assert.NotContains(t, string(promptJSON), "sig=")
	assert.Contains(t, string(promptJSON), "https://api.test/api/v1/media/attachments/tenant-1/a.png")
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_MultimodalInput_OwnershipAndSigning$' -count=1`
Expected: FAIL at runtime — `last.Attachments` vazio.

---

### Task 9: Teste de entrada — vínculo inválido sem revelar anexos (custom × não-custom)

**Depends on:** [4, 6]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_input_unlinked_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_MultimodalInput_UnlinkedDoesNotRevealAttachments$' -count=1` — Expected: FAIL at runtime (sem a nota fixa custom e com possível vazamento de anexos alheios). Red baseline; Tasks 13/14 fecham.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/5/6, Task 2.
- Produces: teste que compara a requisição completa ao provider com e sem anexos alheios (mensagem de outra conversa) para `custom` e `openai`: requisições idênticas, `custom` acrescenta a nota fixa `[Anexo não enviado ao modelo: mensagem não pertence à conversa atual.]` na última mensagem sem consultar/alterar metadados alheios e `MessageID` preservado; não-custom mantém o prompt texto-only inalterado (inclusive com a mensagem ausente).

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_input_unlinked_test.go`:

```go
package usecase_test

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalInput_UnlinkedDoesNotRevealAttachments(t *testing.T) {
	const note = "[Anexo não enviado ao modelo: mensagem não pertence à conversa atual.]"
	for _, provider := range []entity.AIProviderType{entity.AIProviderCustom, entity.AIProviderOpenAI} {
		t.Run(string(provider), func(t *testing.T) {
			repo := &mmMessageRepo{msgs: make(map[string]*entity.Message)}
			p := &mmProvider{name: provider, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
			uc, _ := mmSetup(t, "webchat", repo, p, newMMStore(), nil)
			in := mmInput()
			in.Bot = mmBot(provider)
			run := func() *service.CompletionRequest {
				t.Helper()
				_, err := uc.Execute(context.Background(), in)
				require.NoError(t, err)
				require.NotNil(t, p.lastReq)
				require.NotEmpty(t, p.lastReq.Messages)
				return p.lastReq
			}
			baseline := run()
			foreign := &entity.Message{ID: in.MessageID, ConversationID: "other-conv"}
			repo.msgs[in.MessageID] = foreign
			without := run()
			foreign.Attachments = []*entity.MessageAttachment{{ID: "att-foreign", Type: "image", MimeType: "image/png", Filename: "f.png", URL: "https://api.test/api/v1/media/attachments/tenant-1/f.png"}}
			with := run()
			require.Equal(t, without, with, "foreign attachment metadata must not affect the provider request")
			assert.NotContains(t, repo.order, "message", "invalid link must not trigger FindByID/attachment load")
			for _, m := range with.Messages {
				assert.Empty(t, m.Attachments)
			}
			assert.Equal(t, in.MessageID, with.MessageID)
			if provider == entity.AIProviderCustom {
				last := len(with.Messages) - 1
				assert.Equal(t, baseline.Messages[last].Content+"\n"+note, with.Messages[last].Content)
				assert.Equal(t, baseline.Messages[:last], with.Messages[:last])
			} else {
				assert.Equal(t, baseline, with, "non-custom keeps the original text-only prompt")
			}
		})
	}
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_MultimodalInput_UnlinkedDoesNotRevealAttachments$' -count=1`
Expected: FAIL at runtime — falta a nota fixa no custom / prompt não-custom inalterado.

---

### Task 10: Teste de entrada — erro de lookup, escopo e não-custom

**Depends on:** [4, 6]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_input_scope_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_MultimodalInput_LookupFailureScopeAndNonCustom$' -count=1` — Expected: FAIL at runtime (erro operacional não propaga; anexos não são filtrados). Red baseline; Tasks 13/14 fecham.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/5/6, Task 2.
- Produces: teste de erro operacional em cada consulta (`failed to load inference message`, sem provider; `linkErr` impede `FindByID`, `order == ["link"]`), três URLs fora do escopo (`attachments/other`, `inbound/webchat/other`, host estrangeiro) degradando com nota `"fora do escopo"` sem aparecer na auditoria, e não-custom sem anexos no request.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_input_scope_test.go`:

```go
package usecase_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalInput_LookupFailureScopeAndNonCustom(t *testing.T) {
	p := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	linkedForFailure := &mmMessageRepo{lookupErr: errors.New("db unavailable"), msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1"}}}
	uc, _ := mmSetup(t, "webchat", linkedForFailure, p, newMMStore(), nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc.Execute(context.Background(), in)
	require.ErrorContains(t, err, "failed to load inference message")
	require.Nil(t, p.lastReq)
	assert.Equal(t, []string{"link", "message"}, linkedForFailure.order)

	// An operational failure must stop before attachment loading or inference.
	linkFailing := &mmMessageRepo{linkErr: errors.New("db down"), msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", URL: "https://api.test/api/v1/media/attachments/tenant-1/a.png"}}}}}
	lp := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	lc, _ := mmSetup(t, "webchat", linkFailing, lp, newMMStore(), nil)
	li := mmInput()
	li.Bot = mmBot(entity.AIProviderCustom)
	_, err = lc.Execute(context.Background(), li)
	require.ErrorContains(t, err, "failed to load inference message")
	require.Nil(t, lp.lastReq)
	assert.Equal(t, []string{"link"}, linkFailing.order, "link lookup failure must not trigger FindByID/attachment load")

	for _, raw := range []string{
		"https://api.test/api/v1/media/attachments/other/x.png",
		"https://api.test/api/v1/media/inbound/webchat/other/x.png",
		"https://foreign.test/api/v1/media/attachments/tenant-1/x.png",
	} {
		repo := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "a", Type: "image", URL: raw}}}}}
		pp := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
		u, audit := mmSetup(t, "webchat", repo, pp, newMMStore(), storage.NewMediaSigner("secret", "https://api.test", time.Hour))
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		_, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		last := pp.lastReq.Messages[len(pp.lastReq.Messages)-1]
		require.Empty(t, last.Attachments)
		assert.Contains(t, last.Content, "fora do escopo")
		body, err := json.Marshal(audit.last.Prompt)
		require.NoError(t, err)
		assert.NotContains(t, string(body), raw)
	}

	nonCustom := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	repo := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/a.png"}}}}}
	unc, _ := mmSetup(t, "webchat", repo, nonCustom, newMMStore(), nil)
	inc := mmInput()
	inc.Bot = mmBot(entity.AIProviderOpenAI)
	_, err = unc.Execute(context.Background(), inc)
	require.NoError(t, err)
	require.NotEmpty(t, nonCustom.lastReq.Messages)
	for _, m := range nonCustom.lastReq.Messages {
		assert.Empty(t, m.Attachments)
	}
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_MultimodalInput_LookupFailureScopeAndNonCustom$' -count=1`
Expected: FAIL at runtime — erro de lookup não propaga / anexos não filtrados.

---

### Task 11: Teste de entrada — logs distintos em child-process

**Depends on:** [4, 6]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_input_logs_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_MultimodalInput_Logs$' -count=1` — Expected: FAIL at runtime (logs ausentes). Red baseline; Tasks 13/14 fecham.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/5/6, Task 2, `logger.Init("warn","json")`.
- Produces: teste child-process que verifica `ai_attachment_message_lookup_failed` nas duas leituras (`reason=link_lookup_failed` na primeira), `ai_attachment_message_missing`, `ai_attachment_message_unlinked`, `ai_attachment_degraded` (`reason=media_out_of_scope`), `ai_attachment_not_forwarded_non_custom` (`provider=openai`), sem erro bruto (`db-secret`/`db-link-secret`) nem URL fora do escopo.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_input_logs_test.go`:

```go
package usecase_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_MultimodalInput_Logs(t *testing.T) {
	if os.Getenv("AI_USECASE_INPUT_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateAIResponse_MultimodalInput_Logs$")
		cmd.Env = append(os.Environ(), "AI_USECASE_INPUT_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, want := range []string{
			`"msg":"ai_attachment_message_lookup_failed"`,
			`"msg":"ai_attachment_message_missing"`,
			`"msg":"ai_attachment_message_unlinked"`,
			`"msg":"ai_attachment_degraded"`,
			`"reason":"media_out_of_scope"`,
			`"reason":"link_lookup_failed"`,
			`"msg":"ai_attachment_not_forwarded_non_custom"`,
			`"provider":"openai"`,
		} {
			assert.Contains(t, string(b), want)
		}
		assert.NotContains(t, string(b), "db-secret")
		assert.NotContains(t, string(b), "db-link-secret")
		assert.NotContains(t, string(b), "https://api.test/api/v1/media/attachments/other/x.png")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))

	// Operational FindByID error after a valid link propagates and logs lookup_failed.
	p1 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	linkedFailure := &mmMessageRepo{lookupErr: errors.New("db-secret"), msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1"}}}
	uc1, _ := mmSetup(t, "webchat", linkedFailure, p1, newMMStore(), nil)
	in1 := mmInput()
	in1.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc1.Execute(context.Background(), in1)
	require.Error(t, err)
	require.Equal(t, []string{"link", "message"}, linkedFailure.order)

	// Absent message (MESSAGE_NOT_FOUND) degrades with its own log.
	p2 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	uc2, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p2, newMMStore(), nil)
	in2 := mmInput()
	in2.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc2.Execute(context.Background(), in2)
	require.NoError(t, err)

	// Message from another conversation: unlinked log + visible note.
	p3 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	foreign := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "other-conv", Attachments: []*entity.MessageAttachment{{ID: "att-1", Type: "image", URL: "https://api.test/api/v1/media/attachments/tenant-1/f.png"}}}}}
	uc3, _ := mmSetup(t, "webchat", foreign, p3, newMMStore(), nil)
	in3 := mmInput()
	in3.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc3.Execute(context.Background(), in3)
	require.NoError(t, err)

	// Out-of-scope media URL degrades with a sanitized log (no URL in logs).
	p4 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	outOfScope := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-2", Type: "image", URL: "https://api.test/api/v1/media/attachments/other/x.png"}}}}}
	uc4, _ := mmSetup(t, "webchat", outOfScope, p4, newMMStore(), storage.NewMediaSigner("secret", "https://api.test", time.Hour))
	in4 := mmInput()
	in4.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc4.Execute(context.Background(), in4)
	require.NoError(t, err)

	// Non-custom provider with attachments logs not_forwarded and stays text-only.
	p5 := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	nc := &mmMessageRepo{msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-3", Type: "image", MimeType: "image/png", Filename: "a.png", URL: "https://api.test/a.png"}}}}}
	uc5, _ := mmSetup(t, "webchat", nc, p5, newMMStore(), nil)
	in5 := mmInput()
	in5.Bot = mmBot(entity.AIProviderOpenAI)
	_, err = uc5.Execute(context.Background(), in5)
	require.NoError(t, err)

	// Link lookup failure propagates without loading attachments.
	p6 := &mmProvider{out: &service.CompletionResponse{Content: "ok"}}
	linkFail := &mmMessageRepo{linkErr: errors.New("db-link-secret"), msgs: map[string]*entity.Message{"msg-1": {ID: "msg-1", ConversationID: "conv-1", Attachments: []*entity.MessageAttachment{{ID: "att-4", Type: "image", URL: "https://api.test/api/v1/media/attachments/tenant-1/x.png"}}}}}
	uc6, _ := mmSetup(t, "webchat", linkFail, p6, newMMStore(), nil)
	in6 := mmInput()
	in6.Bot = mmBot(entity.AIProviderCustom)
	_, err = uc6.Execute(context.Background(), in6)
	require.ErrorContains(t, err, "failed to load inference message")
	require.Nil(t, p6.lastReq)
	require.Equal(t, []string{"link"}, linkFail.order)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_MultimodalInput_Logs$' -count=1`
Expected: FAIL at runtime — logs distintos ausentes.

---

## Phase 6: Nível 6 do grafo

> **Execution:** non-blocking — level 6 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 13: Implementar carga de anexos da mensagem atual (`multimodal_input.go`)

**Depends on:** [8, 9, 10, 11, 12]

**Files:**
- Create: `internal/application/usecase/multimodal_input.go`

**Verify:** `go build ./...` e `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope)' -count=1` — Expected: PASS (compila; os testes de entrada ficam verdes na Task 14 ao ligar no `Execute`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `service.MediaAttachment`/`service.Message`, `media.ScopedInputURL`, `errors.AppError`/`ErrCodeMessageNotFound`, `logger`, `zap`.
- Consumes: `messageLinkReader` da Task 2, exercitado pelo fake da Task 5. A implementação PostgreSQL (Task 49) é obrigatória para integrar a V4.
- Produces: `preparedInput`, `prepareInputMessages` e `appendResponseNotes`. Aplicar a decisão 19: ausência e divergência são casos distintos; erros operacionais das duas consultas interrompem a geração. Preservar `ai_attachment_degraded` para mídia fora do escopo, `ai_attachment_not_forwarded_non_custom` para não-custom e `ai_attachment_message_repo_unconfigured` para custom sem setter.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/application/usecase/multimodal_input.go`:

```go
package usecase

import (
	"context"
	stderrors "errors"
	"strings"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

type preparedInput struct {
	auditMessages   []service.Message
	requestMessages []service.Message
}

// prepareInputMessages loads only the triggering message's attachments, checks
// ownership and media scope, and builds the signed request copy while keeping
// the audit slice with durable unsigned URLs.
func (uc *GenerateAIResponseUseCase) prepareInputMessages(
	ctx context.Context,
	input *GenerateAIResponseInput,
	conversation *entity.Conversation,
	channel *entity.Channel,
	bot *entity.Bot,
	messages []service.Message,
) (preparedInput, error) {
	// Until the V7 wiring installs the multimodal dependencies, custom bots keep
	// the existing text-only path: no repository means no attachments loaded.
	if input.MessageID != "" && uc.messageRepo == nil && bot.Provider == entity.AIProviderCustom {
		logger.Warn("ai_attachment_message_repo_unconfigured",
			zap.String("message_id", input.MessageID),
			zap.String("conversation_id", conversation.ID))
	}
	var auditAttachments, requestAttachments []service.MediaAttachment
	var rejectedInputNotes []string
	if input.MessageID != "" && uc.messageRepo != nil {
		fields := []zap.Field{zap.String("message_id", input.MessageID), zap.String("conversation_id", conversation.ID)}
		var appErr *errors.AppError
		unlinked := func() {
			logger.Warn("ai_attachment_message_unlinked", fields...)
			if bot.Provider == entity.AIProviderCustom {
				rejectedInputNotes = append(rejectedInputNotes, "[Anexo não enviado ao modelo: mensagem não pertence à conversa atual.]")
			}
		}
		var msg *entity.Message
		convID, linkErr := uc.messageRepo.FindMessageConversationID(ctx, input.MessageID)
		switch {
		case linkErr != nil && stderrors.As(linkErr, &appErr) && appErr.Code == errors.ErrCodeMessageNotFound:
			logger.Warn("ai_attachment_message_missing", fields...)
		case linkErr != nil:
			logger.Error("ai_attachment_message_lookup_failed", append(fields, zap.String("reason", "link_lookup_failed"))...)
			return preparedInput{}, errors.Wrap(linkErr, errors.ErrCodeInternal, "failed to load inference message")
		case convID != conversation.ID:
			unlinked()
		default:
			var mErr error
			msg, mErr = uc.messageRepo.FindByID(ctx, input.MessageID)
			switch {
			case mErr != nil && (!stderrors.As(mErr, &appErr) || appErr.Code != errors.ErrCodeMessageNotFound):
				logger.Error("ai_attachment_message_lookup_failed", fields...)
				return preparedInput{}, errors.Wrap(mErr, errors.ErrCodeInternal, "failed to load inference message")
			case msg == nil || mErr != nil:
				logger.Warn("ai_attachment_message_missing", fields...)
				msg = nil
			case msg.ConversationID != conversation.ID:
				unlinked()
				msg = nil
			}
		}
		if msg != nil {
			if bot.Provider == entity.AIProviderCustom {
				for _, att := range msg.Attachments {
					if att == nil {
						continue
					}
					base := service.MediaAttachment{
						ID: att.ID, Type: att.Type, MimeType: att.MimeType, Filename: att.Filename,
						SizeBytes: att.SizeBytes,
					}
					durable, allowed := media.ScopedInputURL(att.URL, uc.mediaBase, input.TenantID, string(channel.Type), channel.ID)
					if !allowed {
						rejectedInputNotes = append(rejectedInputNotes, "[Anexo não enviado ao modelo: origem ou chave de mídia fora do escopo.]")
						logger.Warn("ai_attachment_degraded", append(fields,
							zap.String("reason", "media_out_of_scope"), zap.String("attachment_id", att.ID))...)
						continue
					}
					audit := base
					audit.URL = durable
					auditAttachments = append(auditAttachments, audit)
					signed := base
					signed.URL = uc.mediaSigner.SignURL(durable)
					requestAttachments = append(requestAttachments, signed)
				}
			} else if len(msg.Attachments) > 0 {
				logger.Warn("ai_attachment_not_forwarded_non_custom",
					zap.String("provider", string(bot.Provider)),
					zap.String("message_id", input.MessageID),
					zap.String("conversation_id", input.ConversationID),
					zap.Int("attachments", len(msg.Attachments)))
			}
		}
	}

	auditMessages := append([]service.Message(nil), messages...)
	if len(auditAttachments) > 0 && len(auditMessages) > 0 && auditMessages[len(auditMessages)-1].Role == "user" {
		auditMessages[len(auditMessages)-1].Attachments = auditAttachments
	}
	if len(rejectedInputNotes) > 0 && len(auditMessages) > 0 {
		last := &auditMessages[len(auditMessages)-1]
		last.Content = appendResponseNotes(last.Content, rejectedInputNotes)
	}
	requestMessages := append([]service.Message(nil), auditMessages...)
	if len(requestAttachments) > 0 && len(requestMessages) > 0 && requestMessages[len(requestMessages)-1].Role == "user" {
		requestMessages[len(requestMessages)-1].Attachments = requestAttachments
	}
	return preparedInput{auditMessages: auditMessages, requestMessages: requestMessages}, nil
}

func appendResponseNotes(base string, notes []string) string {
	if len(notes) == 0 {
		return base
	}
	joined := strings.Join(notes, "\n")
	if base == "" {
		return joined
	}
	return base + "\n" + joined
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./...` e `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope)' -count=1`
Expected: PASS.

---

## Phase 7: Nível 7 do grafo

> **Execution:** non-blocking — level 7 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 14: Ligar a carga de anexos no `Execute`

**Depends on:** [13]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go` — chamar `prepareInputMessages` após `BuildMessagesForAI`, usar `prepared.auditMessages` em `saveAIResponse` e `prepared.requestMessages`/`MessageID` em `CompletionRequest`.

**Verify:** `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponse_MultimodalInput|TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope)' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 8–12 (testes), Task 13 (`prepareInputMessages`/`preparedInput`).
- Produces: `Execute` propaga `MessageID` no `CompletionRequest` e usa anexos assinados só na requisição, mantendo `messages` de auditoria com URL durável.

- [ ] **Step 1: Wire the input preparation**

Em `internal/application/usecase/generate_ai_response.go`, após o bloco de erro de `BuildMessagesForAI`, inserir:

```go
	prepared, err := uc.prepareInputMessages(ctx, input, conversation, channel, bot, messages)
	if err != nil {
		return nil, err
	}
	messages = prepared.auditMessages
```

Substituir o literal de `completionReq` por:

```go
	completionReq := &service.CompletionRequest{
		Messages:       prepared.requestMessages,
		Model:          bot.Model,
		MaxTokens:      maxTokens,
		Temperature:    temperature,
		ConversationID: input.ConversationID,
		MessageID:      input.MessageID,
	}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponse_MultimodalInput|TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope)' -count=1`
Expected: PASS.

---

## Phase 8: Nível 8 do grafo

> **Execution:** non-blocking — level 8 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 15: Testes de cancelamento, prazo total e liberação do slot

**Depends on:** [14]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_cancel_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_CancelAndSlotRelease$' -count=1` — Expected: FAIL at runtime (sem slot, a segunda execução não espera nem é cancelada). Red baseline; Tasks 16 e 17 fecham.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/5/6 (harness com `started`/`release`), Task 14 (`Execute` com entrada ligada).
- Produces: testes do slot de geração custom: primeira execução bloqueada no provider segura o slot; segunda com `ctx` expirado (50 ms) retorna erro sem chamar provider; após liberar a primeira, a próxima adquire o slot; erro do provider (fallback/escalonamento) também libera o slot.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_cancel_test.go`:

```go
package usecase_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_CancelAndSlotRelease(t *testing.T) {
	t.Run("waiting_for_slot_respects_context_and_does_not_leak", func(t *testing.T) {
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		releaseOnce := sync.OnceFunc(func() { close(release) })
		defer releaseOnce()
		first := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}, started: started, release: release}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, first, newMMStore(), nil)
		in1 := mmInput()
		in1.Bot = mmBot(entity.AIProviderCustom)
		done := make(chan error, 1)
		go func() { _, err := uc.Execute(context.Background(), in1); done <- err }()
		<-started

		second := &mmProvider{out: &service.CompletionResponse{Content: "ok2", Model: "m"}}
		uc2, _ := mmSetup(t, "webchat", &mmMessageRepo{}, second, newMMStore(), nil)
		in2 := mmInput()
		in2.Bot = mmBot(entity.AIProviderCustom)
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, err := uc2.Execute(ctx, in2)
		assert.Error(t, err)
		assert.Nil(t, second.lastReq)

		releaseOnce()
		require.NoError(t, <-done)
		_, err = uc2.Execute(context.Background(), in2)
		require.NoError(t, err)
		require.NotNil(t, second.lastReq)
	})
	t.Run("provider_error_releases_slot", func(t *testing.T) {
		failing := &mmProvider{err: context.DeadlineExceeded}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, failing, newMMStore(), nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		assert.True(t, out.ShouldEscalate)

		ok := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
		ucOk, _ := mmSetup(t, "webchat", &mmMessageRepo{}, ok, newMMStore(), nil)
		_, err = ucOk.Execute(context.Background(), in)
		require.NoError(t, err)
		require.NotNil(t, ok.lastReq)
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_CancelAndSlotRelease$' -count=1`
Expected: FAIL at runtime — segunda execução não aguarda slot/cancelamento.

---

## Phase 9: Nível 9 do grafo

> **Execution:** non-blocking — level 9 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 16: Implementar slot de geração custom com prazo total (`multimodal_slot.go`)

**Depends on:** [15]

**Files:**
- Create: `internal/application/usecase/multimodal_slot.go`

**Verify:** `go build ./...` e `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope)' -count=1` — Expected: PASS (compila; slot passa a ser exercitado na Task 17).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 15 (testes).
- Produces: `const customGenerationTimeout = 45 * time.Second`; `const postGenerationReserve = 5 * time.Second`; `var customGenerationSlot = make(chan struct{}, 1)`; `func withCustomGenerationSlot(ctx context.Context) (context.Context, func(), error)` — teto de geração adicional sobre o deadline já preparado pelo chamador; aquisição cancelável e liberação mesmo se o contexto expirar durante a aquisição.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/application/usecase/multimodal_slot.go`:

```go
package usecase

import (
	"context"
	"time"
)

// customGenerationTimeout bounds the whole custom generation in this process:
// waiting for the slot, input downloads, provider call, output downloads
// and uploads. It does not include the post-generation reserve.
const customGenerationTimeout = 45 * time.Second

const postGenerationReserve = 5 * time.Second

var customGenerationSlot = make(chan struct{}, 1)

// withCustomGenerationSlot acquires the single custom-generation slot and
// returns a context bounded by customGenerationTimeout (or the caller's
// earlier deadline). The caller supplies the cutoff before post-generation
// work. The release function is safe to defer after a nil error.
func withCustomGenerationSlot(ctx context.Context) (context.Context, func(), error) {
	slotCtx, cancel := context.WithTimeout(ctx, customGenerationTimeout)
	if err := slotCtx.Err(); err != nil {
		cancel()
		return nil, nil, err
	}
	select {
	case customGenerationSlot <- struct{}{}:
		if err := slotCtx.Err(); err != nil {
			<-customGenerationSlot
			cancel()
			return nil, nil, err
		}
		return slotCtx, func() {
			<-customGenerationSlot
			cancel()
		}, nil
	case <-slotCtx.Done():
		cancel()
		return nil, nil, slotCtx.Err()
	}
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./...` e `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope)' -count=1`
Expected: PASS.

---

## Phase 10: Nível 10 do grafo

> **Execution:** non-blocking — level 10 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 17: Ligar slot e prazo total no `Execute` custom

**Depends on:** [16]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go` — após validação do bot ativo, adquirir `withCustomGenerationSlot` para bots custom e usar o contexto derivado no restante do `Execute`; manter `callCtx`/`callDeadline`/`reserve` para as Tasks 34–35.

**Verify:** `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponse_CancelAndSlotRelease|TestGenerateAIResponse_MultimodalInput|TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope)' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 15 (testes), Task 16 (`withCustomGenerationSlot`), Task 14.
- Produces: `Execute` limita custom a 45 s de geração e 50 s no total (ou deadline anterior do chamador); `reserve = min(postGenerationReserve, time.Until(callDeadline)/2)`; `callCtx` fica ativo até o prazo total; `ctx` derivado (`genCtx`) é usado pela geração; slot liberado por `defer` em toda saída (cancelamento/erro/retorno normal). As Tasks 34–35 reutilizam `callCtx`/`callDeadline`/`reserve` sem reiniciar prazos.

- [ ] **Step 1: Wire the slot**

Em `internal/application/usecase/generate_ai_response.go`, após o bloco:

```go
	if !bot.IsActive() {
		return nil, errors.New(errors.ErrCodeBadRequest, "bot is not active")
	}
```

inserir:

```go
	callCtx := ctx
	var callDeadline time.Time
	var reserve time.Duration
	if bot.Provider == entity.AIProviderCustom {
		var cancelCall context.CancelFunc
		callCtx, cancelCall = context.WithTimeout(ctx, customGenerationTimeout+postGenerationReserve)
		defer cancelCall()
		callDeadline, _ = callCtx.Deadline()
		reserve = min(postGenerationReserve, time.Until(callDeadline)/2)
		genParent, cancelGen := context.WithDeadline(callCtx, callDeadline.Add(-reserve))
		defer cancelGen()
		genCtx, release, slotErr := withCustomGenerationSlot(genParent)
		if slotErr != nil {
			return nil, slotErr
		}
		defer release()
		ctx = genCtx
	}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponse_CancelAndSlotRelease|TestGenerateAIResponse_MultimodalInput|TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope)' -count=1`
Expected: PASS.

---

## Phase 11: Nível 11 do grafo

> **Execution:** non-blocking — level 11 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 14 tasks, one subagent each, dispatched as they become available.

### Task 18: Teste de saída — segurança/MIME/filename/falhas

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_security_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputSecurityAndFilename$' -count=1` — Expected: FAIL at runtime (`Execute` ainda não processa `completion.Attachments`). Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6 (harness), Task 17.
- Produces: teste de HTML/SVG/declarado divergente rejeitados com notas `"conteúdo ativo não permitido"`/`"mídia inválida"`, filename do provedor sanitizado (sem CR/LF/aspas/barras, sufixo preservado), storage nil, falha de upload e URL inválida com notas distintas; somente válidos sobem.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_security_test.go`:

```go
package usecase_test

import (
	"context"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputSecurityAndFilename(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	p := &mmProvider{out: &service.CompletionResponse{
		Content: "veja", Model: "m",
		AttachmentIssues: []service.OutputAttachmentIssue{{Index: 1, Reason: "invalid_media"}},
		Attachments: []service.MediaAttachment{
			{MimeType: "image/png", Filename: "../../evil\r\nX-Injected: 1\".png", Data: []byte("<html><script>alert(1)</script></html>")},
			{MimeType: "image/svg+xml", Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)},
			{MimeType: "image/png", Filename: "../evil\r\nX-Injected: 1\".png", Data: png},
		},
	}}
	store := newMMStore()
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.Len(t, out.Attachments, 1)
	require.Len(t, store.snap().objects, 1)
	name := out.Attachments[0].Filename
	assert.NotContains(t, name, "\r")
	assert.NotContains(t, name, "\n")
	assert.NotContains(t, name, "\"")
	assert.NotContains(t, name, "/")
	assert.NotContains(t, name, "\\")
	assert.True(t, strings.HasSuffix(name, ".png"))
	assert.Contains(t, out.Response, "conteúdo ativo não permitido")
	assert.Contains(t, out.Response, "mídia inválida")

	t.Run("storage_nil", func(t *testing.T) {
		pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, nil, nil)
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		o, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		assert.Empty(t, o.Attachments)
		assert.Contains(t, o.Response, "armazenamento de mídia indisponível")
	})
	t.Run("upload_failure", func(t *testing.T) {
		st := newMMStore()
		st.fail = true
		pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, st, nil)
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		o, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		assert.Empty(t, o.Attachments)
		assert.Contains(t, o.Response, "falha ao salvar no armazenamento")
	})
	t.Run("invalid_output_url", func(t *testing.T) {
		pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", URL: "ftp://bad/x.png"}}}}
		u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, newMMStore(), nil)
		i := mmInput()
		i.Bot = mmBot(entity.AIProviderCustom)
		o, err := u.Execute(context.Background(), i)
		require.NoError(t, err)
		assert.Empty(t, o.Attachments)
		assert.Contains(t, o.Response, "URL inválida")
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputSecurityAndFilename$' -count=1`
Expected: FAIL at runtime — `out.Attachments` vazio / sem notas.

---

### Task 19: Teste de saída — motivo de issue em conjunto fechado

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_reason_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputIssueReasonClosedSet$' -count=1` — Expected: FAIL at runtime (sem nota `"mídia inválida"`). Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6, Task 17.
- Produces: teste de `OutputAttachmentIssue.Reason` hostil (`"hostile-reason?token=sensitive-token"`) → nota fixa `"mídia inválida"` sem vazar o texto bruto na resposta (o log normalizado é verificado na Task 21).

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_reason_test.go`:

```go
package usecase_test

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputIssueReasonClosedSet(t *testing.T) {
	pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m",
		AttachmentIssues: []service.OutputAttachmentIssue{{Index: 1, Reason: "hostile-reason?token=sensitive-token"}}}}
	u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, newMMStore(), nil)
	i := mmInput()
	i.Bot = mmBot(entity.AIProviderCustom)
	o, err := u.Execute(context.Background(), i)
	require.NoError(t, err)
	assert.Contains(t, o.Response, "mídia inválida")
	assert.NotContains(t, o.Response, "hostile-reason")
	assert.NotContains(t, o.Response, "sensitive-token")
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputIssueReasonClosedSet$' -count=1`
Expected: FAIL at runtime — sem nota `"mídia inválida"`.

---

### Task 20: Teste de saída — download permitido/bloqueado sob `egress.Policy`

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_egress_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputDownloadEgressPolicy$' -count=1` — Expected: FAIL at runtime (`out.Attachments` vazio). Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6 (incl. `mmSetupPolicy`), Task 17.
- Produces: teste de URL de saída em servidor local: com `AllowLocal: true` baixa e persiste (`remote.png`, 1 hit); com `AllowLocal: false` bloqueia sem hit no servidor, nota `"falha ao obter o arquivo"` e nada persistido.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_egress_test.go`:

```go
package usecase_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputDownloadEgressPolicy(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer srv.Close()
	pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
		{Type: "image", MimeType: "image/png", Filename: "remote.png", URL: srv.URL + "/out.png", SizeBytes: int64(len(png))},
	}}}
	// Allowed: the AI egress policy permits the loopback test server.
	st := newMMStore()
	u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, st, nil)
	i := mmInput()
	i.Bot = mmBot(entity.AIProviderCustom)
	o, err := u.Execute(context.Background(), i)
	require.NoError(t, err)
	require.Len(t, o.Attachments, 1)
	assert.Equal(t, "remote.png", o.Attachments[0].Filename)
	assert.Equal(t, int32(1), atomic.LoadInt32(&hits))
	require.Len(t, st.snap().objects, 1)

	// Blocked: the same loopback URL is refused when AllowLocal is off.
	st2 := newMMStore()
	u2, _ := mmSetupPolicy(t, "webchat", &mmMessageRepo{}, pp, st2, nil, egress.Policy{})
	i2 := mmInput()
	i2.Bot = mmBot(entity.AIProviderCustom)
	o2, err := u2.Execute(context.Background(), i2)
	require.NoError(t, err)
	assert.Empty(t, o2.Attachments)
	assert.Contains(t, o2.Response, "falha ao obter o arquivo")
	assert.Equal(t, int32(1), atomic.LoadInt32(&hits), "blocked fetch must not reach the server")
	assert.Empty(t, st2.snap().objects)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputDownloadEgressPolicy$' -count=1`
Expected: FAIL at runtime — `out.Attachments` vazio / sem nota.

---

### Task 21: Teste de saída — campos de log sanitizados em child-process

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_logs_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputLogFields$' -count=1` — Expected: FAIL at runtime (logs ausentes). Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6, Task 17, `logger.Init("warn","json")`.
- Produces: teste child-process de `ai_output_attachment_skipped`/`ai_output_attachment_rejected` com `message_id`, `conversation_id`, `channel_type`, `reason` (`capability_rejected`, `mime_rejected`, `invalid_media`), `type`/`mime_type` normalizados, sem `x-evil-param`/`sensitive-query-value`/`hostile-reason`/`sensitive-token`.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_logs_test.go`:

```go
package usecase_test

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputLogFields(t *testing.T) {
	if os.Getenv("AI_USECASE_OUTPUT_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateAIResponse_OutputLogFields$")
		cmd.Env = append(os.Environ(), "AI_USECASE_OUTPUT_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, field := range []string{
			`"msg":"ai_output_attachment_rejected"`,
			`"msg":"ai_output_attachment_skipped"`,
			`"message_id":"msg-1"`,
			`"conversation_id":"conv-1"`,
			`"channel_type":"webchat"`,
			`"reason":"capability_rejected"`,
			`"reason":"mime_rejected"`,
			`"reason":"invalid_media"`,
			`"type":"audio"`, `"mime_type":"audio/wav"`,
			`"type":"document"`, `"mime_type":"text/html"`,
		} {
			assert.Contains(t, string(b), field)
		}
		assert.NotContains(t, string(b), "x-evil-param")
		assert.NotContains(t, string(b), "sensitive-query-value")
		assert.NotContains(t, string(b), "hostile-reason")
		assert.NotContains(t, string(b), "sensitive-token")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	wav := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data")
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m",
		AttachmentIssues: []service.OutputAttachmentIssue{{Index: 3, Reason: "hostile-reason?token=sensitive-token"}},
		Attachments: []service.MediaAttachment{
			{Type: "audio", MimeType: "audio/wav", Filename: "no.wav", Data: wav, SizeBytes: int64(len(wav))},
			{Type: "document", MimeType: "text/html; x-evil-param=1", Filename: "evil.html?sig=sensitive-query-value", Data: []byte("<html>evil</html>")},
		}}}
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, newMMStore(), nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	_, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputLogFields$' -count=1`
Expected: FAIL at runtime — logs ausentes.

---

### Task 22: Teste de saída — orçamento de canal, rejeição tardia e teto agregado

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_channel_budget_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputChannelBudget$' -count=1` — Expected: FAIL at runtime. Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6, Task 17.
- Produces: testes de rejeição individual por capability (áudio WAV no Webchat mantendo imagem), `BodyBytes` do primeiro restante com texto de 1 MiB (SMS), rejeição tardia após falha do segundo upload removendo o objeto já publicado, e teto agregado de 64 MiB (33 MiB + 32 MiB no canal `teams`: segundo descartado com nota `"tamanho acima do limite"` e um único objeto persistido).

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_channel_budget_test.go`:

```go
package usecase_test

import (
	"context"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputChannelBudget(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	t.Run("channel_rejection_individual", func(t *testing.T) {
		store := newMMStore()
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "ok.png", Data: png, SizeBytes: int64(len(png))},
			{Type: "audio", MimeType: "audio/wav", Filename: "no.wav", Data: append([]byte("RIFF\x24\x00\x00\x00WAVEfmt "), make([]byte, 28)...), SizeBytes: 44},
		}}}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		assert.Equal(t, "image", out.Attachments[0].Type)
		assert.Contains(t, out.Response, "não é suportado no canal Webchat")
		assert.Contains(t, out.Response, `[Anexo "no.wav" não enviado:`)
		require.Len(t, store.snap().objects, 1)
	})
	t.Run("first_remaining_budget_uses_final_body", func(t *testing.T) {
		store := newMMStore()
		full := make([]byte, 5<<20)
		copy(full, png)
		p := &mmProvider{out: &service.CompletionResponse{
			Content: strings.Repeat("t", 1<<20), Model: "m",
			Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "first.png", Data: full, SizeBytes: int64(len(full))},
				{Type: "image", MimeType: "image/png", Filename: "second.png", Data: png, SizeBytes: int64(len(png))},
			},
		}}
		uc, _ := mmSetup(t, "sms", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		s := store.snap()
		require.Len(t, s.objects, 1)
		assert.Equal(t, "second.png", out.Attachments[0].Filename)
		assert.Contains(t, out.Response, `[Anexo "first.png" não enviado:`)
		assert.Empty(t, s.deleted, "first was rejected before upload")
	})
	t.Run("late_budget_rejection_removes_uploaded_object", func(t *testing.T) {
		store := newMMStore()
		store.failAt = 2
		full := make([]byte, (5<<20)-10)
		copy(full, png)
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "first.png", Data: full, SizeBytes: int64(len(full))},
			{Type: "image", MimeType: "image/png", Filename: "second.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, _ := mmSetup(t, "sms", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		s := store.snap()
		assert.Empty(t, out.Attachments)
		assert.Empty(t, s.objects)
		assert.GreaterOrEqual(t, len(s.deleted), 1)
		assert.Contains(t, out.Response, `[Anexo "second.png" não enviado: falha ao salvar no armazenamento`)
		assert.Contains(t, out.Response, `[Anexo "first.png" não enviado:`)
	})
	t.Run("aggregate_output_limit_skips_excess", func(t *testing.T) {
		store := newMMStore()
		first := make([]byte, 33<<20)
		copy(first, png)
		second := make([]byte, 32<<20)
		copy(second, png)
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "first.png", Data: first, SizeBytes: int64(len(first))},
			{Type: "image", MimeType: "image/png", Filename: "second.png", Data: second, SizeBytes: int64(len(second))},
		}}}
		uc, _ := mmSetup(t, "teams", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		assert.Equal(t, "first.png", out.Attachments[0].Filename)
		assert.Contains(t, out.Response, `[Anexo "second.png" não enviado: tamanho acima do limite no canal Teams.]`)
		assert.Len(t, store.snap().objects, 1)
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputChannelBudget$' -count=1`
Expected: FAIL at runtime — sem processamento de anexos/limpeza.

---

### Task 23: Teste de limpeza — janela compartilhada limitada (duas chaves; prazo de geração)

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_cleanup_bounded_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputCleanupBounded$' -count=1` — Expected: FAIL at runtime. Red baseline; a Task 34 fecha `cleanup_uses_bounded_context` e a Task 35 fecha `effective_cleanup_after_generation_timeout` (auditoria no contexto de finalize).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6, Task 17.
- Produces: testes de limpeza com contexto limitado para duas chaves com exclusão lenta (300 ms; `deleteAttempts == 2`, `deleteLive == 2` aguardados por `Eventually`, `Execute` não trava) e remoção efetiva após deadline de geração (nota de deadline revalida/remove o primeiro já gravado, auditoria preservada sem `output_attachments`).

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_cleanup_bounded_test.go`:

```go
package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputCleanupBounded(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	t.Run("cleanup_uses_bounded_context", func(t *testing.T) {
		store := newMMStore()
		store.fail = true
		store.waitDeleteCtx = true
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "a.png", Data: png, SizeBytes: int64(len(png))},
			{Type: "image", MimeType: "image/png", Filename: "b.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() { _, err := uc.Execute(ctx, in); done <- err }()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(2 * time.Second):
			t.Fatal("Execute blocked on cleanup after context deadline")
		}
		require.Eventually(t, func() bool {
			s := store.snap()
			return len(s.deleteAttempts) == 2 && s.deleteLive == 2
		}, time.Second, 5*time.Millisecond, "every discarded object must get a bounded removal attempt")
	})
	t.Run("effective_cleanup_after_generation_timeout", func(t *testing.T) {
		store := newMMStore()
		store.waitUploadAt = 2
		full := make([]byte, (5<<20)-10)
		copy(full, png)
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "first.png", Data: full, SizeBytes: int64(len(full))},
			{Type: "image", MimeType: "image/png", Filename: "second.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, audit := mmSetup(t, "sms", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		// A geração usa só metade deste prazo curto. A nota do deadline do
		// segundo upload revalida o primeiro já gravado e o descarta.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := uc.Execute(ctx, in)
		require.NoError(t, err)
		require.NoError(t, ctx.Err())
		require.Eventually(t, func() bool {
			s := store.snap()
			return len(s.deleteAttempts) == 2 && len(s.objects) == 0
		}, time.Second, 5*time.Millisecond, "detached cleanup of the expired upload must also be attempted")
		s := store.snap()
		assert.Empty(t, out.Attachments)
		assert.Empty(t, s.objects, "uploaded object must be removed after the generation deadline")
		assert.NotEmpty(t, s.deleted)
		assert.Contains(t, out.Response, `[Anexo "second.png" não enviado: falha ao salvar no armazenamento`)
		assert.Contains(t, out.Response, `[Anexo "first.png" não enviado:`)
		require.NotNil(t, audit.last, "audit must still run in the reserved window")
		assert.NotContains(t, audit.last.Prompt, "output_attachments")
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputCleanupBounded$' -count=1`
Expected: FAIL at runtime — sem processamento de saída/limpeza.

---

### Task 24: Teste de limpeza — deadline lento preserva orçamento de auditoria do sobrevivente

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_cleanup_late_audit_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputCleanupLateAudit$' -count=1` — Expected: FAIL at runtime. Red baseline (fecha na Task 36, que adiciona `output_attachments` à auditoria).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6, Task 17.
- Produces: teste tardio (caller 3 s): 3 uploads; `failed.png` (upload 2 falha) e `slow.png` (upload 3 bloqueia até o deadline) geram 2 tentativas de exclusão sob contexto vivo (`deleteAttempts == 2`, `deleteLive == 2` aguardados por `Eventually`); `survivor.png` permanece em `out.Attachments` e em `output_attachments` na auditoria, com `time.Until(deadline) > 150ms` reservado para envio.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_cleanup_late_audit_test.go`:

```go
package usecase_test

import (
	"context"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputCleanupLateAudit(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	store := newMMStore()
	store.failAt = 2       // Enfileira uma exclusão antes de expirar a geração.
	store.waitUploadAt = 3 // Só retorna quando o contexto da geração expira.
	store.waitDeleteCtx = true
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
		{Type: "image", MimeType: "image/png", Filename: "survivor.png", Data: png, SizeBytes: int64(len(png))},
		{Type: "image", MimeType: "image/png", Filename: "failed.png", Data: png, SizeBytes: int64(len(png))},
		{Type: "image", MimeType: "image/png", Filename: "slow.png", Data: png, SizeBytes: int64(len(png))},
	}}}
	uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := uc.Execute(ctx, in)
	require.NoError(t, err)
	require.NoError(t, ctx.Err(), "callback must retain time for outbound send")
	deadline, ok := ctx.Deadline()
	require.True(t, ok)
	require.Greater(t, time.Until(deadline), 150*time.Millisecond, "leave a usable send budget")
	require.Eventually(t, func() bool {
		s := store.snap()
		return len(s.deleteAttempts) == 2 && s.deleteLive == 2
	}, time.Second, 5*time.Millisecond, "shared and detached cleanup must both start under a live context")
	s := store.snap()
	require.Equal(t, 3, s.uploads)
	// One shared cleanup (failed.png) + one detached cleanup for the upload
	// that expired with ctx error (slow.png, achado 4).
	require.Len(t, s.objects, 1)
	require.Len(t, out.Attachments, 1)
	assert.Equal(t, "survivor.png", out.Attachments[0].Filename)
	assert.Contains(t, out.Response, `[Anexo "failed.png" não enviado:`)
	assert.Contains(t, out.Response, `[Anexo "slow.png" não enviado:`)
	require.NotNil(t, audit.last, "the repository rejects writes with an expired generation context")
	refs, ok := audit.last.Prompt["output_attachments"].([]map[string]interface{})
	require.True(t, ok)
	require.Len(t, refs, 1)
	require.NotEmpty(t, out.Attachments[0].URL)
	assert.Equal(t, out.Attachments[0].URL, refs[0]["url"])
	assert.Equal(t, "survivor.png", refs[0]["filename"])
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputCleanupLateAudit$' -count=1`
Expected: FAIL at runtime.

---

### Task 25: Teste de limpeza — storage que ignora `ctx` além da reserva

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_cleanup_ignore_ctx_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputCleanupIgnoringCtx$' -count=1` — Expected: FAIL at runtime. Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6, Task 17.
- Produces: `localCtxStore` (Upload ignora `ctx` e só conclui ao fechar `block`) + teste: `Execute` retorna no prazo do chamador (2 s) com auditoria preservada, nunca inicia o segundo upload, remove o objeto abandonado após concluir (eventualmente) e mantém `ctx` do chamador vivo.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_cleanup_ignore_ctx_test.go`:

```go
package usecase_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputCleanupIgnoringCtx(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	// LocalClient Upload/Delete ignore ctx. The first upload blocks past
	// the whole reserve: Execute must still return within the caller
	// deadline with audit preserved, never start the second upload, and
	// remove the object once the abandoned upload finally succeeds.
	base := newMMStore()
	store := &localCtxStore{mmStore: base, started: make(chan struct{}), block: make(chan struct{})}
	unblock := sync.OnceFunc(func() { close(store.block) })
	defer unblock()
	p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
		{Type: "image", MimeType: "image/png", Filename: "a.png", Data: png, SizeBytes: int64(len(png))},
		{Type: "image", MimeType: "image/png", Filename: "b.png", Data: png, SizeBytes: int64(len(png))},
	}}}
	uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	// Caller budget 2s: generation deadline ~1s, finalize cutoff ~1.8s.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	type result struct {
		count int
		resp  string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		o, err := uc.Execute(ctx, in)
		r := result{err: err}
		if o != nil {
			r.count = len(o.Attachments)
			r.resp = o.Response
		}
		done <- r
	}()
	select {
	case <-store.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first upload never started")
	}
	var res result
	select {
	case res = <-done:
	case <-time.After(1700 * time.Millisecond):
		t.Fatal("Execute blocked on a storage operation that ignores ctx")
	}
	require.NoError(t, res.err)
	require.NoError(t, ctx.Err(), "caller budget must survive for finalize/send")
	assert.Zero(t, res.count)
	assert.Contains(t, res.resp, `[Anexo "a.png" não enviado:`)
	assert.Contains(t, res.resp, `[Anexo "b.png" não enviado:`)
	require.NotNil(t, audit.last, "audit must still run in the reserved finalize window")
	// Cancel the caller before the abandoned upload finishes: cleanup must
	// still remove the late object with its own bounded context.
	cancel()
	unblock()
	require.Eventually(t, func() bool {
		s := base.snap()
		return s.uploads == 1 && len(s.objects) == 0 && len(s.deleted) == 1
	}, 2*time.Second, 10*time.Millisecond, "late upload object must be removed without orphan")
}

// localCtxStore mimics LocalClient (MEDIA_UPLOAD_DIR): Upload ignores ctx and
// only finishes when block is closed, then stores the object.
type localCtxStore struct {
	*mmStore
	started chan struct{}
	block   chan struct{}
	once    sync.Once
}

func (s *localCtxStore) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	s.once.Do(func() { close(s.started) })
	<-s.block
	return s.mmStore.Upload(ctx, key, data, contentType)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputCleanupIgnoringCtx$' -count=1`
Expected: FAIL at runtime.

---

### Task 26: Teste de escrita parcial + erro de upload (achado 4)

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_partial_cleanup_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_PartialWriteErrorCleanup$' -count=1` — Expected: FAIL at runtime. Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6, Task 17.
- Produces: testes do achado 4: store que grava objeto parcial e ignora `ctx` retorna erro **após** o prazo → `Execute` não bloqueia, entrega notas/auditoria no orçamento, nenhum upload novo começa e o objeto parcial é removido pela limpeza tardia destacada; store que grava parcial e retorna erro **antes** do prazo → objeto parcial removido pela limpeza normal (`discarded`).

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_partial_cleanup_test.go`:

```go
package usecase_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// partialWriteStore mimics LocalClient's os.WriteFile: it publishes a partial
// object at the key and can return an error after the caller deadline.
type partialWriteStore struct {
	*mmStore
	started chan struct{}
	block   chan struct{}
	once    sync.Once
	err     error
	blocked bool
}

func (s *partialWriteStore) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	s.mu.Lock()
	s.objects[key] = append([]byte(nil), data[:len(data)/2]...)
	s.types[key] = contentType
	s.uploads++
	s.mu.Unlock()
	s.once.Do(func() { close(s.started) })
	if s.blocked {
		<-s.block
	}
	return "", s.err
}

func TestGenerateAIResponse_PartialWriteErrorCleanup(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	t.Run("error_after_deadline_removes_partial_object", func(t *testing.T) {
		base := newMMStore()
		store := &partialWriteStore{mmStore: base, started: make(chan struct{}), block: make(chan struct{}), err: errors.New("write failed"), blocked: true}
		unblock := sync.OnceFunc(func() { close(store.block) })
		defer unblock()
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "a.png", Data: png, SizeBytes: int64(len(png))},
			{Type: "image", MimeType: "image/png", Filename: "b.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		// Caller budget 2s: generation deadline ~1s, finalize ~1.8s.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		type result struct {
			count int
			resp  string
			err   error
		}
		done := make(chan result, 1)
		go func() {
			o, err := uc.Execute(ctx, in)
			r := result{err: err}
			if o != nil {
				r.count = len(o.Attachments)
				r.resp = o.Response
			}
			done <- r
		}()
		select {
		case <-store.started:
		case <-time.After(2 * time.Second):
			t.Fatal("upload never started")
		}
		require.Len(t, base.snap().objects, 1, "partial file exists while the upload is blocked")

		var res result
		select {
		case res = <-done:
		case <-time.After(1700 * time.Millisecond):
			t.Fatal("Execute blocked on an upload that ignores ctx")
		}
		require.NoError(t, res.err)
		require.NoError(t, ctx.Err(), "caller budget must survive for finalize/send")
		assert.Zero(t, res.count)
		assert.Contains(t, res.resp, `[Anexo "a.png" não enviado: falha ao salvar no armazenamento`)
		assert.Contains(t, res.resp, `[Anexo "b.png" não enviado:`)
		require.NotNil(t, audit.last, "audit must still run in the reserved finalize window")
		// The abandoned upload finishes with an error after the deadline: the
		// partial object must still be removed, without blocking Execute.
		cancel()
		unblock()
		require.Eventually(t, func() bool {
			s := base.snap()
			return len(s.objects) == 0 && len(s.deleted) == 1 && len(s.deleteAttempts) == 1
		}, 2*time.Second, 10*time.Millisecond, "partial object from failed late upload must be removed")
	})
	t.Run("error_before_deadline_removes_partial_object", func(t *testing.T) {
		base := newMMStore()
		store := &partialWriteStore{mmStore: base, started: make(chan struct{}), block: make(chan struct{}), err: errors.New("write failed")}
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
			{Type: "image", MimeType: "image/png", Filename: "a.png", Data: png, SizeBytes: int64(len(png))},
		}}}
		uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		assert.Empty(t, out.Attachments)
		assert.Contains(t, out.Response, `[Anexo "a.png" não enviado: falha ao salvar no armazenamento`)
		s := base.snap()
		assert.Empty(t, s.objects, "partial object from failed upload must be removed")
		require.Len(t, s.deleted, 1)
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_PartialWriteErrorCleanup$' -count=1`
Expected: FAIL at runtime — sem processamento de saída/limpeza.

---

### Task 27: Teste de ciclo de vida — escalonamento e objeto aceito

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_lifecycle_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputLifecycle$' -count=1` — Expected: FAIL at runtime. Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6, Task 17.
- Produces: testes de ciclo de vida: `ShouldEscalate` (threshold 0.99) não grava objetos nem `output_attachments`; resultado aceito grava exatamente 1 objeto sob `attachments/tenant-1/ai/...`, referenciado pela URL durável em `promptData["output_attachments"]` (sem bytes) e em `output.Attachments`.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_output_lifecycle_test.go`:

```go
package usecase_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputLifecycle(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	t.Run("escalation_stores_nothing", func(t *testing.T) {
		store := newMMStore()
		p := &mmProvider{out: &service.CompletionResponse{Content: "talvez", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		in.Bot.Config.ConfidenceThreshold = 0.99
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		assert.True(t, out.ShouldEscalate)
		assert.Empty(t, out.Attachments)
		assert.Empty(t, store.snap().objects)
		require.NotNil(t, audit.last)
		assert.NotContains(t, audit.last.Prompt, "output_attachments")
	})
	t.Run("accepted_object_referenced_by_audit_and_output", func(t *testing.T) {
		store := newMMStore()
		p := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
		uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
		in := mmInput()
		in.Bot = mmBot(entity.AIProviderCustom)
		out, err := uc.Execute(context.Background(), in)
		require.NoError(t, err)
		require.Len(t, out.Attachments, 1)
		s := store.snap()
		require.Len(t, s.objects, 1)
		var storedKey string
		for k := range s.objects {
			storedKey = k
		}
		assert.Contains(t, out.Attachments[0].URL, storedKey)
		require.NotNil(t, audit.last)
		refs, ok := audit.last.Prompt["output_attachments"]
		require.True(t, ok)
		raw, err := json.Marshal(refs)
		require.NoError(t, err)
		assert.Contains(t, string(raw), out.Attachments[0].URL)
		assert.NotContains(t, string(raw), "pngdata")
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputLifecycle$' -count=1`
Expected: FAIL at runtime — sem anexos/auditoria.

---

### Task 28: Teste de saída — provider não-custom ignorado (guarda custom-only)

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_output_non_custom_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputNonCustomIgnored$' -count=1` — Expected: PASS (teste-guarda; passa antes e protege o gate `custom` introduzido na Task 34).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6, Task 17.
- Produces: teste de provider `openai` que devolve anexo: `out.Attachments` vazio, `Response` sem notas, nenhum objeto persistido e auditoria sem `output_attachments`.

- [ ] **Step 1: Write the guard test**

Criar `internal/application/usecase/generate_ai_response_output_non_custom_test.go`:

```go
package usecase_test

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputNonCustomIgnored(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	store := newMMStore()
	p := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
	uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderOpenAI)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	assert.Empty(t, out.Attachments, "non-custom providers must not output attachments")
	assert.Equal(t, "veja", out.Response)
	assert.Empty(t, store.snap().objects, "non-custom providers must not persist output objects")
	require.NotNil(t, audit.last)
	assert.NotContains(t, audit.last.Prompt, "output_attachments")
}
```

- [ ] **Step 2: Run the guard baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputNonCustomIgnored$' -count=1`
Expected: PASS (teste-guarda).

---

### Task 29: Teste da janela de URL assinada contra `MediaHandler`

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_signed_url_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_SignedURLAgainstMediaHandlerWindowClosed$' -count=1` — Expected: FAIL at runtime (anexo não é persistido). Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6, Task 17, `handlers.NewMediaHandler`, `handlers.MediaAccess`, `storage.NewLocalClient`, `storage.NewMediaSigner`, `storage.MediaKeyFromURL`.
- Produces: prova de que a saída persistida no `LocalClient` tem URL durável sem query sob `attachments/tenant-1/ai/`, a cópia assinada abre no `MediaHandler` (200) e a URL sem assinatura recebe 401 com a janela de transição fechada.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_signed_url_test.go`:

```go
package usecase_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_SignedURLAgainstMediaHandlerWindowClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	store := storage.NewLocalClient(t.TempDir(), "/uploads/media")
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	p := &mmProvider{out: &service.CompletionResponse{Content: "", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Data: png, SizeBytes: int64(len(png))}}}}
	uc, _ := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, signer)
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.Len(t, out.Attachments, 1)
	durable := out.Attachments[0].URL
	assert.NotContains(t, durable, "?")
	signed := signer.SignURL(durable)
	assert.Contains(t, signed, "exp=")
	assert.Contains(t, signed, "sig=")
	assert.Empty(t, out.Response)
	key, ok := storage.MediaKeyFromURL(durable)
	require.True(t, ok)
	assert.True(t, strings.HasPrefix(key, "attachments/tenant-1/ai/"))

	h := handlers.NewMediaHandler(store, handlers.MediaAccess{Signer: signer, UnsignedUntil: time.Now().Add(-time.Hour)})
	router := gin.New()
	router.GET("/api/v1/media/*key", h.Serve)
	u, err := url.Parse(signed)
	require.NoError(t, err)
	serve := func(rawPath string) int {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, rawPath, nil))
		return rec.Code
	}
	assert.Equal(t, http.StatusOK, serve(u.RequestURI()))
	assert.Equal(t, http.StatusUnauthorized, serve(u.Path))
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_SignedURLAgainstMediaHandlerWindowClosed$' -count=1`
Expected: FAIL at runtime — `out.Attachments` vazio.

---

### Task 30: Teste de auditoria — falha preserva saída válida com anexo

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_audit_failure_output_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_AuditFailureKeepsOutput$' -count=1` — Expected: FAIL at runtime (`out.Attachments` vazio). Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6 (`mmResponseRepo.failErr`), Task 17.
- Produces: teste de que falha de `saveAIResponse` não derruba o `Execute`: `Response="ok"`, `ShouldEscalate=false`, anexo válido `out.png` em `out.Attachments` e objeto persistido no storage; `audit.last` fica nil.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_audit_failure_output_test.go`:

```go
package usecase_test

import (
	"context"
	"errors"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_AuditFailureKeepsOutput(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	store := newMMStore()
	p := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m", Attachments: []service.MediaAttachment{{Type: "image", MimeType: "image/png", Filename: "out.png", Data: png, SizeBytes: int64(len(png))}}}}
	uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, store, nil)
	audit.failErr = errors.New("db down")
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, "ok", out.Response)
	assert.False(t, out.ShouldEscalate)
	require.Len(t, out.Attachments, 1)
	assert.Equal(t, "out.png", out.Attachments[0].Filename)
	assert.Len(t, store.snap().objects, 1, "valid output attachment survives an audit failure")
	assert.Nil(t, audit.last)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_AuditFailureKeepsOutput$' -count=1`
Expected: FAIL at runtime — `out.Attachments` vazio / sem persistência.

---

### Task 31: Teste de auditoria — log sanitizado em custom e não-custom

**Depends on:** [17]

**Files:**
- Create: `internal/application/usecase/generate_ai_response_audit_failure_log_test.go`

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_AuditFailureLog$' -count=1` — Expected: FAIL at runtime (log `ai_response_audit_failed` ausente). Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 4/6 (`mmResponseRepo.failErr`), Task 17, `logger.Init("warn","json")`.
- Produces: teste child-process de `ai_response_audit_failed` sanitizado (`message_id`, `conversation_id`, `channel_type`, `reason=audit_write_failed`) emitido em custom **e** não-custom (2 ocorrências), sem o erro bruto `"db down"`.

- [ ] **Step 1: Write the failing test**

Criar `internal/application/usecase/generate_ai_response_audit_failure_log_test.go`:

```go
package usecase_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_AuditFailureLog(t *testing.T) {
	if os.Getenv("AI_USECASE_AUDIT_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGenerateAIResponse_AuditFailureLog$")
		cmd.Env = append(os.Environ(), "AI_USECASE_AUDIT_LOG_CHILD=1")
		b, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", b)
		for _, field := range []string{
			`"msg":"ai_response_audit_failed"`,
			`"message_id":"msg-1"`,
			`"conversation_id":"conv-1"`,
			`"channel_type":"webchat"`,
			`"reason":"audit_write_failed"`,
		} {
			assert.Contains(t, string(b), field)
		}
		assert.GreaterOrEqual(t, strings.Count(string(b), `"msg":"ai_response_audit_failed"`), 2, "custom and non-custom audit failures must both log")
		assert.NotContains(t, string(b), "db down")
		return
	}
	require.NoError(t, logger.Init("warn", "json"))
	// custom
	p := &mmProvider{out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	uc, audit := mmSetup(t, "webchat", &mmMessageRepo{}, p, newMMStore(), nil)
	audit.failErr = errors.New("db down")
	in := mmInput()
	in.Bot = mmBot(entity.AIProviderCustom)
	out, err := uc.Execute(context.Background(), in)
	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, "ok", out.Response)
	// non-custom
	p2 := &mmProvider{name: entity.AIProviderOpenAI, out: &service.CompletionResponse{Content: "ok", Model: "m"}}
	uc2, audit2 := mmSetup(t, "webchat", &mmMessageRepo{}, p2, newMMStore(), nil)
	audit2.failErr = errors.New("db down")
	in2 := mmInput()
	in2.Bot = mmBot(entity.AIProviderOpenAI)
	_, err = uc2.Execute(context.Background(), in2)
	require.NoError(t, err)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_AuditFailureLog$' -count=1`
Expected: FAIL at runtime — log `ai_response_audit_failed` ausente.

---

## Phase 12: Nível 12 do grafo

> **Execution:** non-blocking — level 12 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 32: Implementar coleta/validação de candidatos de saída (`output_candidates.go`)

**Depends on:** [18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31]

**Files:**
- Create: `internal/application/usecase/output_candidates.go`

**Verify:** `go build ./...` e `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope|TestGenerateAIResponse_CancelAndSlotRelease|TestGenerateAIResponse_MultimodalInput)' -count=1` — Expected: PASS (compila; testes de saída ficam verdes nas Tasks 34–36).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `media.*` (F0), `plugin.DeliveryCapabilitiesFor`/`ValidateAttachment`/`ChannelDisplayName`, `errors` (`ErrTooLarge`), `uuid`, `logger`/`zap`; Tasks 18–31 (testes).
- Produces: `type outputCandidate struct { input *AttachmentInput; index int; key string; data []byte; uploaded bool }`; `outputIssueReason` (conjunto fechado `invalid_media | undetectable_mime | invalid_part`; qualquer outro valor vira `invalid_media`), `outputFilename` (SafeFilename + fallback `<tipo>-<n>.<ext>`), `outputNote`, `validOutputURL`, `validMediaOrigin`, `outputLogMIME`/`outputLogType`/`outputLogIdentity`/`outputLogFields`, `(*GenerateAIResponseUseCase).logOutputSkipped`/`logOutputRejected`, `collectOutputCandidates(ctx, input, channel, attachments, issues) ([]outputCandidate, []string)` — issues viram notas `anexo-<n>` com motivo normalizado; resolve `Data` ou baixa URL com `media.FetchMediaWithPolicy(..., uc.egressPolicy)`; vazio/URL inválida/tamanho > restante; `media.ValidateOutputMedia`; storage nil; origem pública; pré-validação de capability antes do upload; chave `attachments/<tenantID>/ai/<uuid><ext>`; URL durável `media.ProxyURL`; agregado `remaining = media.MaxMediaBytes`.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/application/usecase/output_candidates.go`:

```go
package usecase

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/msgfy/linktor/pkg/plugin"
	"go.uber.org/zap"
)

type outputCandidate struct {
	input    *AttachmentInput
	index    int
	key      string
	data     []byte
	uploaded bool
}

func canonicalOutputType(mimeType string) string {
	return media.CanonicalType(mimeType)
}

// outputIssueReason maps adapter-reported discard reasons into the closed set
// accepted by the use case. Unknown or hostile text never reaches logs/notes.
func outputIssueReason(reason string) string {
	switch r := strings.ToLower(strings.TrimSpace(reason)); r {
	case "invalid_media", "undetectable_mime", "invalid_part":
		return r
	default:
		return "invalid_media"
	}
}

func outputFilename(att service.MediaAttachment, idx int, mimeType string) string {
	if name := media.SafeFilename(att.Filename); name != "" {
		return name
	}
	mime := media.NormalizeMIME(mimeType)
	if mime == "" {
		mime = media.NormalizeMIME(att.MimeType)
	}
	typ := canonicalOutputType(mime)
	ext := ".bin"
	if mime != "" {
		ext = media.ExtensionForMIME(mime)
	}
	return fmt.Sprintf("%s-%d%s", typ, idx, ext)
}

func outputNote(filename, reason, channelName string) string {
	if strings.Contains(reason, "no canal ") {
		return fmt.Sprintf(`[Anexo %q não enviado: %s.]`, filename, reason)
	}
	return fmt.Sprintf(`[Anexo %q não enviado: %s no canal %s.]`, filename, reason, channelName)
}

func validOutputURL(raw string) bool {
	u, err := url.Parse(raw)
	return raw == strings.TrimSpace(raw) && err == nil &&
		(u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func validMediaOrigin(base string) bool {
	origin, err := url.Parse(base)
	return err == nil && origin.Hostname() != "" && (origin.Scheme == "https" || origin.Scheme == "http") &&
		origin.User == nil && (origin.Path == "" || origin.Path == "/") &&
		origin.RawQuery == "" && origin.Fragment == ""
}

// outputLogMIME keeps only normalized, safe MIME metadata for logs; raw
// provider metadata with parameters or control characters is omitted.
func outputLogMIME(raw string) string {
	m := media.NormalizeMIME(raw)
	if m == "" {
		return ""
	}
	for _, r := range m {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
			r == '/' || r == '.' || r == '+' || r == '-' || r == '_' {
			continue
		}
		return ""
	}
	return m
}

func outputLogType(raw string) string {
	switch t := strings.ToLower(strings.TrimSpace(raw)); t {
	case "image", "video", "audio", "document":
		return t
	default:
		return ""
	}
}

func outputLogIdentity(att service.MediaAttachment, detectedMIME string) (string, string) {
	mimeType := outputLogMIME(detectedMIME)
	if mimeType == "" {
		mimeType = outputLogMIME(att.MimeType)
	}
	return outputLogType(media.TypeForMIME(mimeType, att.Type)), mimeType
}

func outputLogFields(input *GenerateAIResponseInput, channelType string, idx int, typ, mimeType, reason string) []zap.Field {
	fields := []zap.Field{
		zap.String("message_id", input.MessageID),
		zap.String("conversation_id", input.ConversationID),
		zap.String("channel_type", channelType),
		zap.Int("attachment_index", idx),
		zap.String("reason", reason),
	}
	if typ = outputLogType(typ); typ != "" {
		fields = append(fields, zap.String("type", typ))
	}
	if mimeType = outputLogMIME(mimeType); mimeType != "" {
		fields = append(fields, zap.String("mime_type", mimeType))
	}
	return fields
}

func (uc *GenerateAIResponseUseCase) logOutputSkipped(input *GenerateAIResponseInput, channelType string, idx int, typ, mimeType, reason string) {
	logger.Warn("ai_output_attachment_skipped", outputLogFields(input, channelType, idx, typ, mimeType, reason)...)
}

func (uc *GenerateAIResponseUseCase) logOutputRejected(input *GenerateAIResponseInput, channelType string, idx int, typ, mimeType, reason string) {
	logger.Warn("ai_output_attachment_rejected", outputLogFields(input, channelType, idx, typ, mimeType, reason)...)
}

func (uc *GenerateAIResponseUseCase) collectOutputCandidates(
	ctx context.Context,
	input *GenerateAIResponseInput,
	channel *entity.Channel,
	attachments []service.MediaAttachment,
	issues []service.OutputAttachmentIssue,
) ([]outputCandidate, []string) {
	channelType := string(channel.Type)
	channelName := plugin.ChannelDisplayName(channelType)
	caps := plugin.DeliveryCapabilitiesFor(channelType)
	var candidates []outputCandidate
	var notes []string
	for _, issue := range issues {
		notes = append(notes, outputNote(fmt.Sprintf("anexo-%d", issue.Index), "mídia inválida", channelName))
		uc.logOutputSkipped(input, channelType, issue.Index, "", "", outputIssueReason(issue.Reason))
	}
	remaining := media.MaxMediaBytes
	originOK := validMediaOrigin(uc.mediaBase)
	for i, att := range attachments {
		idx := i + 1
		data := att.Data
		declaredMime := att.MimeType
		logType, logMime := outputLogIdentity(att, "")
		if len(data) == 0 && att.URL != "" {
			if !validOutputURL(att.URL) {
				notes = append(notes, outputNote(outputFilename(att, idx, ""), "URL inválida", channelName))
				uc.logOutputSkipped(input, channelType, idx, logType, logMime, "invalid_url")
				continue
			}
			fetched, _, err := media.FetchMediaWithPolicy(ctx, att.URL, att.Filename, uc.egressPolicy)
			if err != nil {
				reason, text := "download_failed", "falha ao obter o arquivo"
				if stderrors.Is(err, media.ErrTooLarge) {
					reason, text = "too_large", "tamanho acima do limite"
				}
				notes = append(notes, outputNote(outputFilename(att, idx, declaredMime), text, channelName))
				uc.logOutputSkipped(input, channelType, idx, logType, logMime, reason)
				continue
			}
			data = fetched
		}
		if len(data) == 0 {
			notes = append(notes, outputNote(outputFilename(att, idx, declaredMime), "mídia inválida", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "invalid_media")
			continue
		}
		if len(data) > remaining {
			notes = append(notes, outputNote(outputFilename(att, idx, declaredMime), "tamanho acima do limite", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "too_large")
			continue
		}
		mimeType, allowed := media.ValidateOutputMedia(declaredMime, data)
		logType, logMime = outputLogIdentity(att, mimeType)
		if !allowed {
			notes = append(notes, outputNote(outputFilename(att, idx, mimeType), "MIME incompatível ou conteúdo ativo não permitido", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "mime_rejected")
			continue
		}
		filename := outputFilename(att, idx, mimeType)
		if uc.mediaStore == nil {
			notes = append(notes, outputNote(filename, "armazenamento de mídia indisponível", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "storage_unavailable")
			continue
		}
		if !originOK {
			notes = append(notes, outputNote(filename, "origem pública de mídia indisponível", channelName))
			uc.logOutputSkipped(input, channelType, idx, logType, logMime, "media_origin_unavailable")
			continue
		}
		key := fmt.Sprintf("attachments/%s/ai/%s%s", input.TenantID, uuid.New().String(), media.ExtensionForMIME(mimeType))
		in := &AttachmentInput{
			Type: canonicalOutputType(mimeType), URL: media.ProxyURL(uc.mediaBase, key),
			Filename: filename, MimeType: mimeType, SizeBytes: int64(len(data)),
		}
		if err := plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{
			URL: in.URL, Type: in.Type, MimeType: in.MimeType, Filename: in.Filename, SizeBytes: in.SizeBytes,
		}); err != nil {
			notes = append(notes, outputNote(filename, err.Error(), channelName))
			uc.logOutputRejected(input, channelType, idx, logType, logMime, "capability_rejected")
			continue
		}
		remaining -= len(data)
		candidates = append(candidates, outputCandidate{input: in, index: idx, key: key, data: data})
	}
	return candidates, notes
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./...` e `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope|TestGenerateAIResponse_CancelAndSlotRelease|TestGenerateAIResponse_MultimodalInput)' -count=1`
Expected: PASS.

---

## Phase 13: Nível 13 do grafo

> **Execution:** non-blocking — level 13 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 33: Implementar upload, orçamento do primeiro restante e limpeza (`output_upload.go`, achado 4)

**Depends on:** [32]

**Files:**
- Create: `internal/application/usecase/output_upload.go`

**Verify:** `go build ./...` e `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope)' -count=1` — Expected: PASS (compila; saída fica verde nas Tasks 34–36).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 32 (`collectOutputCandidates`, `outputCandidate`, `outputNote`, `logOutputRejected`/`logOutputSkipped`), `plugin.DeliveryBodyBytes`/`ValidateAttachment`, `appendResponseNotes` (Task 13).
- Produces: `func (uc *GenerateAIResponseUseCase) processOutputAttachments(ctx, cleanupParent context.Context, input *GenerateAIResponseInput, channel *entity.Channel, baseText string, attachments []service.MediaAttachment, issues []service.OutputAttachmentIssue) ([]*AttachmentInput, []string)` — `recheckFirst` pré-valida `BodyBytes` do primeiro restante com o texto+notas final (inclusive objeto já gravado, que vai para limpeza); uploads sob `ctx` sem bloquear além do deadline; **achado 4:** qualquer upload que conclua ou seja abandonado com `ctx.Err() != nil` — retornando sucesso **ou erro** — agenda remoção destacada em `context.WithTimeout(context.WithoutCancel(cleanupParent), 3*time.Second)`; upload que falha com `ctx` vivo entra em `discarded`; **achado 3:** a limpeza compartilhada de `discarded` (`context.WithTimeout(cleanupParent, 3*time.Second)`) lança uma goroutine de `Delete` por chave sob o mesmo `cleanupCtx` e espera no máximo até `cleanupCtx.Done()` — toda chave descartada recebe uma tentativa limitada mesmo que outra exclusão seja lenta, e a finalização não é bloqueada; log `cleanup_failed`/`upload_deadline`/`upload_failed`; retorna os `AttachmentInput` sobreviventes e as notas.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/application/usecase/output_upload.go`:

```go
package usecase

import (
	"context"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/plugin"
)

// processOutputAttachments validates and persists the model's output media.
// Any candidate discarded after upload is removed from storage; every discard
// yields a visible note and a structured log.
func (uc *GenerateAIResponseUseCase) processOutputAttachments(
	ctx context.Context,
	cleanupParent context.Context,
	input *GenerateAIResponseInput,
	channel *entity.Channel,
	baseText string,
	attachments []service.MediaAttachment,
	issues []service.OutputAttachmentIssue,
) ([]*AttachmentInput, []string) {
	channelType := string(channel.Type)
	channelName := plugin.ChannelDisplayName(channelType)
	caps := plugin.DeliveryCapabilitiesFor(channelType)
	candidates, notes := uc.collectOutputCandidates(ctx, input, channel, attachments, issues)

	type deletion struct {
		key      string
		index    int
		typ      string
		mimeType string
	}
	var discarded []deletion
	recheckFirst := func() {
		for len(candidates) > 0 {
			first := candidates[0]
			bodyBytes := plugin.DeliveryBodyBytes(channelType, appendResponseNotes(baseText, notes), "")
			err := plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{
				URL: first.input.URL, Type: first.input.Type, MimeType: first.input.MimeType,
				Filename: first.input.Filename, SizeBytes: first.input.SizeBytes, BodyBytes: bodyBytes,
			})
			if err == nil {
				break
			}
			if first.uploaded {
				discarded = append(discarded, deletion{
					key: first.key, index: first.index,
					typ: first.input.Type, mimeType: first.input.MimeType,
				})
			}
			notes = append(notes, outputNote(first.input.Filename, err.Error(), channelName))
			uc.logOutputRejected(input, channelType, first.index, first.input.Type, first.input.MimeType, "channel_budget")
			candidates = candidates[1:]
		}
	}
	// deleteDetached removes a key whose upload finished or was abandoned after
	// the generation deadline. LocalClient uses os.WriteFile and ignores ctx, so
	// even a failed Upload may have left a partial object (achado 4): the
	// removal always runs in its own bounded context detached from the expired
	// parent, never blocking the finalize/send reserve.
	deleteDetached := func(key string, index int, typ, mimeType string) {
		go func() {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(cleanupParent), 3*time.Second)
			defer cancel()
			if err := uc.mediaStore.Delete(cleanupCtx, key); err != nil {
				uc.logOutputSkipped(input, channelType, index, typ, mimeType, "cleanup_failed")
			}
		}()
	}
	// uploadBounded never lets a storage call that ignores ctx consume the
	// audit/send reserve. The bool reports that the detached cleanup owns the
	// key (upload completed or was abandoned at/after the generation deadline).
	uploadBounded := func(c outputCandidate) (error, bool) {
		done := make(chan error, 1)
		go func() {
			_, err := uc.mediaStore.Upload(ctx, c.key, c.data, c.input.MimeType)
			done <- err
		}()
		select {
		case err := <-done:
			if ctx.Err() != nil {
				deleteDetached(c.key, c.index, c.input.Type, c.input.MimeType)
				return ctx.Err(), true
			}
			return err, false
		case <-ctx.Done():
			go func() {
				<-done
				deleteDetached(c.key, c.index, c.input.Type, c.input.MimeType)
			}()
			return ctx.Err(), true
		}
	}
	recheckFirst()
	for i := 0; i < len(candidates); {
		c := candidates[i]
		if c.uploaded {
			i++
			continue
		}
		// Do not start new uploads once the generation deadline passed; a
		// note added here changes BodyBytes and must revalidate the first
		// remaining (possibly already uploaded and needing removal).
		if ctx.Err() != nil {
			notes = append(notes, outputNote(c.input.Filename, "falha ao salvar no armazenamento", channelName))
			uc.logOutputSkipped(input, channelType, c.index, c.input.Type, c.input.MimeType, "upload_deadline")
			candidates = append(candidates[:i], candidates[i+1:]...)
			recheckFirst()
			i = 0
			continue
		}
		if err, cleanupScheduled := uploadBounded(c); err != nil {
			notes = append(notes, outputNote(c.input.Filename, "falha ao salvar no armazenamento", channelName))
			if cleanupScheduled || ctx.Err() != nil {
				uc.logOutputSkipped(input, channelType, c.index, c.input.Type, c.input.MimeType, "upload_deadline")
			} else {
				uc.logOutputSkipped(input, channelType, c.index, c.input.Type, c.input.MimeType, "upload_failed")
			}
			if !cleanupScheduled {
				discarded = append(discarded, deletion{
					key: c.key, index: c.index,
					typ: c.input.Type, mimeType: c.input.MimeType,
				})
			}
			candidates = append(candidates[:i], candidates[i+1:]...)
			recheckFirst()
			i = 0
			continue
		}
		candidates[i].uploaded = true
		i++
	}
	if len(discarded) > 0 {
		cleanupCtx, cancel := context.WithTimeout(cleanupParent, 3*time.Second)
		defer cancel()
		type cleanupResult struct {
			d   deletion
			err error
		}
		results := make(chan cleanupResult, len(discarded))
		pending := make(map[int]deletion, len(discarded))
		// Start one bounded attempt per discarded key so a slow Delete never
		// prevents the remaining keys from being attempted.
		for _, d := range discarded {
			pending[d.index] = d
			go func(d deletion) {
				results <- cleanupResult{d: d, err: uc.mediaStore.Delete(cleanupCtx, d.key)}
			}(d)
		}
		for len(pending) > 0 {
			select {
			case res := <-results:
				delete(pending, res.d.index)
				if res.err != nil {
					uc.logOutputSkipped(input, channelType, res.d.index, res.d.typ, res.d.mimeType, "cleanup_failed")
				}
			case <-cleanupCtx.Done():
				// The shared window ended: every key was already attempted
				// under cleanupCtx; log the pending ones and do not block
				// finalize on a Delete that ignores ctx (LocalClient).
				for _, d := range pending {
					uc.logOutputSkipped(input, channelType, d.index, d.typ, d.mimeType, "cleanup_failed")
				}
				pending = nil
			}
		}
	}
	out := make([]*AttachmentInput, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.input)
	}
	return out, notes
}
```

- [ ] **Step 2: Compile and run the baseline check**

Run: `go build ./...` e `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponseUseCase|TestGenerateAIResponseRejectsOutOfScope)' -count=1`
Expected: PASS.

---

## Phase 14: Nível 14 do grafo

> **Execution:** non-blocking — level 14 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 34: Ligar processamento de saída e escalonamento no `Execute` (parte A)

**Depends on:** [33]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go` — chamar `processOutputAttachments` somente quando `!output.ShouldEscalate && custom`, com `cleanupParent` limitado pelo cutoff `callDeadline - 2*reserve/5`; compor `output.Response` com notas.

**Verify:** `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponse_(OutputSecurityAndFilename|OutputIssueReasonClosedSet|OutputDownloadEgressPolicy|OutputLogFields|OutputChannelBudget|SignedURLAgainstMediaHandlerWindowClosed|AuditFailureKeepsOutput|MultimodalInput.*|CancelAndSlotRelease|UseCase.*|RejectsOutOfScope)|TestGenerateAIResponseOutput_Defaults)$' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 33 (`processOutputAttachments`), Task 17 (`callCtx`/`callDeadline`/`reserve`), Task 13 (`appendResponseNotes`).
- Produces: `custom := bot.Provider == entity.AIProviderCustom`; para custom não escalado, `cleanupParent` com deadline `callDeadline - 2*reserve/5` (`defer cancel`); `output.Attachments = processOutputAttachments(...)`; `output.Response = appendResponseNotes(completion.Content, outputNotes)`; provedores não-custom nunca processam nem expõem anexos/issues.

- [ ] **Step 1: Insert the output processing block**

Em `internal/application/usecase/generate_ai_response.go`, após o bloco `if output.Confidence < bot.Config.ConfidenceThreshold { ... }` (antes do bloco `// Add assistant message to context`), inserir:

```go
	// Escalated results are discarded by the NATS callback; do not store output
	// media for them. Only custom bots process output media.
	custom := bot.Provider == entity.AIProviderCustom
	if !output.ShouldEscalate && custom {
		cleanupParent := callCtx
		var cancelCleanup context.CancelFunc
		cleanupParent, cancelCleanup = context.WithDeadline(callCtx, callDeadline.Add(-2*reserve/5))
		defer cancelCleanup()
		outputAttachments, outputNotes := uc.processOutputAttachments(
			ctx, cleanupParent, input, channel, completion.Content, completion.Attachments, completion.AttachmentIssues,
		)
		output.Attachments = outputAttachments
		output.Response = appendResponseNotes(completion.Content, outputNotes)
	}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponse_(OutputSecurityAndFilename|OutputIssueReasonClosedSet|OutputDownloadEgressPolicy|OutputLogFields|OutputChannelBudget|SignedURLAgainstMediaHandlerWindowClosed|AuditFailureKeepsOutput|MultimodalInput.*|CancelAndSlotRelease|UseCase.*|RejectsOutOfScope)|TestGenerateAIResponseOutput_Defaults)$' -count=1`
Expected: PASS (os testes de finalize/auditoria e lifecycle continuam vermelhos até as Tasks 35–36).

---

## Phase 15: Nível 15 do grafo

> **Execution:** non-blocking — level 15 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 35: Ligar reserva de finalize, ordem e log de auditoria no `Execute` (parte B)

**Depends on:** [34]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go` — substituir os blocos finais de `AddAssistantMessage`/`saveAIResponse`/`publishResponseEvent` por `saveAudit` com reserva de finalize (`callDeadline - reserve/5`), auditoria prioritária para custom e log `ai_response_audit_failed` sanitizado para qualquer provider.

**Verify:** `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponse_(OutputCleanupBounded|OutputCleanupIgnoringCtx|PartialWriteErrorCleanup|AuditFailureLog))$' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 34 (`custom`), Task 17 (`callCtx`/`callDeadline`/`reserve`), `logger`/`zap`.
- Produces: para custom, `ctx` de finalize com deadline `callDeadline - reserve/5` (`defer cancel`), `saveAudit()` executado antes de `AddAssistantMessage` e `publishResponseEvent`; para não-custom, ordem original (`AddAssistantMessage`, `saveAudit`, `publish`) e `ctx` original; falha de `saveAIResponse` emite `ai_response_audit_failed` (`message_id`, `conversation_id`, `channel_type`, `reason=audit_write_failed`) sem o erro bruto e a saída válida continua sendo devolvida.

- [ ] **Step 1: Add imports and replace the final blocks**

Em `internal/application/usecase/generate_ai_response.go`, adicionar aos imports:

```go
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
```

Substituir os blocos:

```go
	// Add assistant message to context
	if err := uc.contextService.AddAssistantMessage(ctx, input.ConversationID, output.Response, ""); err != nil {
		// Log but continue
	}

	// Save AI response for audit
	if err := uc.saveAIResponse(ctx, input, output, bot, messages); err != nil {
		// Log but continue
	}

	// Publish response event
	uc.publishResponseEvent(ctx, input, output, bot)
```

por:

```go
	if custom {
		var cancelFinalize context.CancelFunc
		ctx, cancelFinalize = context.WithDeadline(callCtx, callDeadline.Add(-reserve/5))
		defer cancelFinalize()
	}
	saveAudit := func() {
		if err := uc.saveAIResponse(ctx, input, output, bot, messages); err != nil {
			logger.Warn("ai_response_audit_failed",
				zap.String("message_id", input.MessageID),
				zap.String("conversation_id", input.ConversationID),
				zap.String("channel_type", string(channel.Type)),
				zap.String("reason", "audit_write_failed"))
		}
	}
	if custom {
		saveAudit()
	}
	_ = uc.contextService.AddAssistantMessage(ctx, input.ConversationID, output.Response, "")
	if !custom {
		saveAudit()
	}
	uc.publishResponseEvent(ctx, input, output, bot)
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/application/usecase/... -run '^(TestGenerateAIResponse_(OutputCleanupBounded|OutputCleanupIgnoringCtx|PartialWriteErrorCleanup|AuditFailureLog))$' -count=1`
Expected: PASS.

---

## Phase 16: Nível 16 do grafo

> **Execution:** non-blocking — level 16 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 36: Registrar anexos de saída na auditoria (`saveAIResponse`)

**Depends on:** [35]

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go` — `promptData["output_attachments"]` com metadados/URL durável (sem `Data`) quando há anexos aceitos.

**Verify:** `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse' -count=1` — Expected: PASS (fecha lifecycle/late-audit e toda a suíte de saída).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 35 (`saveAudit` usando `output.Attachments`).
- Produces: `promptData["output_attachments"]` = slice de mapas `{type, url (durável, sem assinatura/query), filename, mime_type, size_bytes}`; ausente quando não há anexos aceitos; `Data` nunca é persistido.

- [ ] **Step 1: Add output attachment references to the audit prompt**

Em `internal/application/usecase/generate_ai_response.go`, em `saveAIResponse`, após `promptData["max_tokens"] = bot.Config.MaxTokens`, inserir:

```go
	if len(output.Attachments) > 0 {
		refs := make([]map[string]interface{}, 0, len(output.Attachments))
		for _, att := range output.Attachments {
			refs = append(refs, map[string]interface{}{
				"type": att.Type, "url": att.URL, "filename": att.Filename,
				"mime_type": att.MimeType, "size_bytes": att.SizeBytes,
			})
		}
		promptData["output_attachments"] = refs
	}
```

- [ ] **Step 2: Run package tests**

Run: `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse' -count=1`
Expected: PASS.

---

## Phase 17: Nível 17 do grafo

> **Execution:** non-blocking — level 17 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 37: Implementar projeção HTTP com URLs assinadas (`http_output.go`)

**Depends on:** [36]

**Files:**
- Create: `internal/application/usecase/http_output.go`

**Verify:** `go build ./...` e `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputLifecycle$' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 36 (`GenerateAIResponseOutput.Attachments` com URL durável), `mediaSigner.SignURL` (nil-safe).
- Produces: `func (uc *GenerateAIResponseUseCase) HTTPOutput(result *GenerateAIResponseOutput) *GenerateAIResponseOutput` — cópia rasa com `Attachments` copiados e `URL = mediaSigner.SignURL(copy.URL)`; `nil`/sem anexos devolve o próprio resultado; nunca muta o resultado original.

- [ ] **Step 1: Write minimal implementation**

Criar `internal/application/usecase/http_output.go`:

```go
package usecase

// HTTPOutput returns a copy of the generation result with signed media URLs
// for the HTTP caller, leaving the stored/outbound result with durable URLs.
func (uc *GenerateAIResponseUseCase) HTTPOutput(result *GenerateAIResponseOutput) *GenerateAIResponseOutput {
	if result == nil || len(result.Attachments) == 0 {
		return result
	}
	out := *result
	out.Attachments = make([]*AttachmentInput, 0, len(result.Attachments))
	for _, attachment := range result.Attachments {
		copied := *attachment
		copied.URL = uc.mediaSigner.SignURL(copied.URL)
		out.Attachments = append(out.Attachments, &copied)
	}
	return &out
}
```

- [ ] **Step 2: Compile and run the lifecycle check**

Run: `go build ./...` e `go test ./internal/application/usecase/... -run '^TestGenerateAIResponse_OutputLifecycle$' -count=1`
Expected: PASS.

---

## Phase 18: Nível 18 do grafo

> **Execution:** non-blocking — level 18 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 41: Teste do contrato HTTP na rota real publicada (`POST /api/v1/ai/generate-response`)

**Depends on:** [40, 37, 7]

**Files:**
- Create: `internal/api/handlers/ai_generate_attachments_test.go`

**Verify:** `go test ./internal/api/handlers/... -run '^TestAIHandler_GenerateResponse_ExposesAttachments$' -count=1` — Expected: FAIL at runtime (`GenerateResponse` ainda devolve URL durável sem `sig=`/`exp=`; Task 45 fecha). Red baseline.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 40 (fakes `hga*`), Task 37 (`HTTPOutput`), Task 7 (tags JSON), `handlers.NewAIHandler`, `middleware.TenantIDKey`, `storage.NewMediaSigner`.
- Produces: teste na rota real `/api/v1/ai/generate-response` (registrada como em `cmd/server/main.go:1248,1545,1556`): envelope `data.attachments[]` com `type`, `url` assinada (`sig`/`exp`), `filename` fallback `image-1*`, `mime_type`, `size_bytes`, sem `data`; projeção `HTTPOutput` não muta o resultado durável; auditoria guarda URL durável sem assinatura; `content` vazio continua 400.

- [ ] **Step 1: Write the failing test**

Criar `internal/api/handlers/ai_generate_attachments_test.go`:

```go
package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/api/handlers"
	"github.com/msgfy/linktor/internal/api/middleware"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/application/usecase"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAIHandler_GenerateResponse_ExposesAttachments(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider { return hgaProvider{} })
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })

	ch := &entity.Channel{ID: "ch-1", TenantID: "tenant-1", Type: entity.ChannelTypeWebChat, ConnectionStatus: entity.ConnectionStatusConnected, Enabled: true}
	conv := &entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}
	bot := &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderCustom,
		Model: "m", Channels: []string{"ch-1"},
		Config: entity.BotConfig{CustomBaseURL: "https://ai.example/v1"},
	}
	store := &hgaStore{}
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	respRepo := &hgaResponseRepo{}
	uc := usecase.NewGenerateAIResponseUseCase(
		service.NewAIProviderFactory(), hgaBotRepo{bot: bot}, respRepo,
		service.NewConversationContextService(hgaContextRepo{}, nil), nil, testutil.NewMockProducer(),
		hgaChannelRepo{ch: ch}, hgaConversationRepo{conv: conv},
	)
	require.NoError(t, uc.SetMultimodalDeps(hgaMessageRepo{}, store, signer, egress.Policy{AllowLocal: true}, "https://api.test"))
	const durable = "https://api.test/api/v1/media/attachments/tenant-1/ai/test.png"
	original := &usecase.GenerateAIResponseOutput{Attachments: []*usecase.AttachmentInput{{URL: durable}}}
	projection := uc.HTTPOutput(original)
	require.Len(t, projection.Attachments, 1)
	assert.Contains(t, projection.Attachments[0].URL, "sig=")
	assert.Equal(t, durable, original.Attachments[0].URL, "HTTP projection must not mutate the durable result")
	h := handlers.NewAIHandler(nil, nil, uc, nil, nil, nil, egress.Policy{})

	router := gin.New()
	api := router.Group("/api/v1")
	// Test stand-in for the auth middleware: sets the tenant key the handler reads.
	api.Use(func(c *gin.Context) { c.Set(middleware.TenantIDKey, "tenant-1") })
	ai := api.Group("/ai")
	// Real published route: cmd/server/main.go:1248,1545,1556.
	ai.POST("/generate-response", h.GenerateResponse)
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	post := func(body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/ai/generate-response", bytes.NewBufferString(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		return resp
	}

	resp := post(`{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":"analise","bot_id":"bot-1"}`)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var envelope struct {
		Data struct {
			Response    string `json:"response"`
			Attachments []struct {
				Type      string `json:"type"`
				URL       string `json:"url"`
				Filename  string `json:"filename"`
				MimeType  string `json:"mime_type"`
				SizeBytes int64  `json:"size_bytes"`
				Data      string `json:"data"`
			} `json:"attachments"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&envelope))
	assert.Equal(t, "veja", envelope.Data.Response)
	require.Len(t, envelope.Data.Attachments, 1)
	att := envelope.Data.Attachments[0]
	assert.Equal(t, "image", att.Type)
	assert.Contains(t, att.URL, "sig=")
	assert.Contains(t, att.URL, "exp=")
	assert.Equal(t, "image/png", att.MimeType)
	assert.Equal(t, int64(15), att.SizeBytes)
	assert.True(t, strings.Contains(att.URL, "/api/v1/media/attachments/tenant-1/ai/"))
	assert.True(t, strings.HasPrefix(att.Filename, "image-1"))
	assert.Empty(t, att.Data)
	// The stored result keeps the durable unsigned URL; only the HTTP copy is signed.
	require.NotNil(t, respRepo.lastResponse(), "audit must record the stored output attachments")
	refs, ok := respRepo.lastResponse().Prompt["output_attachments"].([]map[string]interface{})
	require.True(t, ok)
	require.Len(t, refs, 1)
	assert.NotContains(t, refs[0]["url"], "sig=")
	assert.Equal(t, "image-1.png", refs[0]["filename"])

	empty := post(`{"message_id":"msg-1","conversation_id":"conv-1","channel_id":"ch-1","content":""}`)
	defer empty.Body.Close()
	assert.Equal(t, http.StatusBadRequest, empty.StatusCode)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/api/handlers/... -run '^TestAIHandler_GenerateResponse_ExposesAttachments$' -count=1`
Expected: FAIL at runtime — `URL` durável não contém `sig=`/`exp=`.

---

## Phase 19: Nível 19 do grafo

> **Execution:** non-blocking — level 19 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 45: Projetar `HTTPOutput` no handler (`ai.go` — parte 1)

**Depends on:** [41]

**Files:**
- Modify: `internal/api/handlers/ai.go` — em `(*AIHandler).GenerateResponse`, devolver `h.generateResponseUC.HTTPOutput(response)` no `RespondSuccess`.

**Verify:** `go test ./internal/api/handlers/... -run '^TestAIHandler_GenerateResponse_ExposesAttachments$' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 41 (teste de contrato), Task 37 (`HTTPOutput`).
- Produces: `POST /api/v1/ai/generate-response` serializa cópias assinadas dos anexos sem alterar o resultado usado para entrega/auditoria; request inalterado.

- [ ] **Step 1: Use the signed projection**

Em `internal/api/handlers/ai.go`, na função `GenerateResponse`, substituir o final:

```go
	response, err := h.generateResponseUC.Execute(c.Request.Context(), input)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, response)
```

por:

```go
	response, err := h.generateResponseUC.Execute(c.Request.Context(), input)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, h.generateResponseUC.HTTPOutput(response))
```

- [ ] **Step 2: Run the contract test**

Run: `go test ./internal/api/handlers/... -run '^TestAIHandler_GenerateResponse_ExposesAttachments$' -count=1`
Expected: PASS.

---

## Phase 20: Nível 20 do grafo

> **Execution:** non-blocking — level 20 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 46: Respeitar o prazo HTTP no bind e como fallback no handler (`ai.go` — parte 2)

**Depends on:** [45, 43]

**Files:**
- Modify: `internal/api/handlers/ai.go` — derivar `ctx` antes de `MustGetTenantID`/bind, armar `armAIReadCutoff(c.Writer, deadline)` (sem estender o `ReadTimeout` do servidor), responder `502 BAD_GATEWAY` sanitizado quando o bind falha ou termina com `aiHTTPDeadlineExpired(ctx)`, e passar `ctx` ao `Execute`.

**Verify:** `go test ./internal/api/handlers/... -run '^(TestGenerateResponse_HTTPDeadlineBoundsSlowBodyRead|TestAIHandler_GenerateResponse_ExposesAttachments)$' -count=1` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 43 (teste de corpo lento), Task 39 (`httpGenerateResponseTimeout`, `aiHTTPDeadlineExpired`, `armAIReadCutoff`), Task 45.
- Produces: `GenerateResponse` cria `ctx, cancel := context.WithTimeout(c.Request.Context(), httpGenerateResponseTimeout)` no início (antes de `MustGetTenantID`/bind; com o wrapper o deadline anterior prevalece e autenticação/bind descontam do orçamento), arma `armAIReadCutoff(c.Writer, deadline)` (fallback quando montado sem o wrapper; nunca estende o `ReadTimeout` do servidor — o menor prazo entre orçamento e `ReadTimeout` restante prevalece), responde 502 sanitizado se `aiHTTPDeadlineExpired(ctx)` no erro de bind ou após o bind, e executa `Execute(ctx, input)`.

- [ ] **Step 1: Apply the deadline at bind time**

Em `internal/api/handlers/ai.go`, substituir o início de `(*AIHandler).GenerateResponse`:

```go
	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	var req GenerateResponseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		RespondValidationError(c, "Invalid request body", nil)
		return
	}
```

por:

```go
	// The production wrapper already carries the deadline set before routing;
	// this cap is the fallback when the handler is mounted without it.
	ctx, cancel := context.WithTimeout(c.Request.Context(), httpGenerateResponseTimeout)
	defer cancel()
	respondTimeout := func() {
		// The expired read deadline can cancel the HTTP/1 connection context.
		if c.Request.ProtoMajor == 1 {
			c.Header("Connection", "close")
		}
		RespondError(c, errors.New(errors.ErrCodeBadGateway, "AI generation timed out or was canceled"))
	}
	// Context deadlines do not interrupt ShouldBindJSON's synchronous body
	// read: arm a cutoff that never extends the server's ReadTimeout (the
	// smaller of the budget and the remaining ReadTimeout prevails).
	if deadline, ok := ctx.Deadline(); ok {
		stopRead := armAIReadCutoff(c.Writer, deadline)
		// Join the timer without clearing a deadline needed during body drain.
		defer stopRead()
	}

	tenantID := middleware.MustGetTenantID(c)
	if tenantID == "" {
		return
	}

	var req GenerateResponseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		if aiHTTPDeadlineExpired(ctx) {
			respondTimeout()
			return
		}
		RespondValidationError(c, "Invalid request body", nil)
		return
	}
	if aiHTTPDeadlineExpired(ctx) {
		respondTimeout()
		return
	}
```

E trocar a chamada:

```go
	response, err := h.generateResponseUC.Execute(c.Request.Context(), input)
```

por:

```go
	response, err := h.generateResponseUC.Execute(ctx, input)
```

- [ ] **Step 2: Run the slow-body and contract tests**

Run: `go test ./internal/api/handlers/... -run '^(TestGenerateResponse_HTTPDeadlineBoundsSlowBodyRead|TestAIHandler_GenerateResponse_ExposesAttachments)$' -count=1`
Expected: PASS.

---

## Phase 21: Nível 21 do grafo

> **Execution:** non-blocking — level 21 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as it becomes available.

### Task 47: Espera limitada, `recover` local e 502 sanitizado no `Execute` (`ai.go` — parte 3)

**Depends on:** [46, 42, 44]

**Files:**
- Modify: `internal/api/handlers/ai.go` — executar `Execute` em goroutine com `done` bufferizado, `recover` local devolvendo 500 sanitizado, `select` entre `done` e `ctx.Done()` (502 sanitizado sem resultado no prazo) e limite de execuções pendentes (`acquireAIGeneratePending`; 429 sanitizado ao exceder, slots devolvidos quando `Execute` retorna).

**Verify:** `go test ./internal/application/usecase/... ./internal/api/handlers/... -count=1` — Expected: PASS (suíte dos dois pacotes, inclusive contrato HTTP, prazo custom, resolução nativa com bind lento e com limite de pendências, bind que ultrapassa a janela e panic com servidor real).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 42 (testes de prazo custom/nativo/limite de pendências), Task 44 (teste de panic), Task 46 (`ctx`, `respondTimeout` e checagem de bind), Task 37 (`HTTPOutput`), Task 39 (`acquireAIGeneratePending`, `httpGeneratePending`).
- Produces: admissão não bloqueante antes de `Execute` (oito pendências → 429 `RATE_LIMITED`), espera limitada pelo contexto e `recover` local com 500 sanitizado. Liberar o slot no `defer` da goroutine após `Execute` terminar, inclusive panic, antes de enviar o resultado ao canal de capacidade 1. Ao expirar, entregar o resultado já pronto ou chamar `respondTimeout()` da Task 46. Request e orçamento NATS inalterados; `ai_provider.go` intocado.

- [ ] **Step 1: Replace the synchronous Execute block**

Em `internal/api/handlers/ai.go`, em `GenerateResponse`, substituir o bloco:

```go
	response, err := h.generateResponseUC.Execute(ctx, input)
	if err != nil {
		RespondError(c, err)
		return
	}

	RespondSuccess(c, h.generateResponseUC.HTTPOutput(response))
```

por:

```go
	releasePending, ok := acquireAIGeneratePending()
	if !ok {
		RespondError(c, errors.New(errors.ErrCodeRateLimited, "AI generation is busy"))
		return
	}
	type generated struct {
		output *usecase.GenerateAIResponseOutput
		err    error
	}
	done := make(chan generated, 1)
	go func() {
		var res generated
		completed := false
		defer func() {
			if !completed {
				// Gin recovery cannot catch a panic in this goroutine.
				_ = recover()
				res = generated{err: errors.New(errors.ErrCodeInternal, "An unexpected error occurred")}
			}
			releasePending()
			done <- res
		}()
		res.output, res.err = h.generateResponseUC.Execute(ctx, input)
		completed = true
	}()
	respond := func(res generated) {
		if res.err != nil {
			RespondError(c, res.err)
			return
		}
		RespondSuccess(c, h.generateResponseUC.HTTPOutput(res.output))
	}
	select {
	case res := <-done:
		respond(res)
	case <-ctx.Done():
		// Native provider credential resolution uses context.Background()
		// (ai_provider.go), so an in-flight Execute may outlive the HTTP cap:
		// answer within the WriteTimeout margin and let the canceled call
		// finish in the background (buffered channel, result discarded).
		select {
		case res := <-done:
			respond(res)
		default:
			respondTimeout()
		}
	}
```

- [ ] **Step 2: Run both package suites**

Run: `go test ./internal/application/usecase/... ./internal/api/handlers/... -count=1`
Expected: PASS.

---

## Checkpoint de verificação global (controller)

- **Antes de cada commit de task:** atualizar o code graph index (`code-review-graph update`; se o tool reportar grafo construído em outro branch, `code-review-graph build`), conforme `AGENTS.md`. Commits somente com o arquivo listado em `Files:` da task.
- Após todas as 49 tasks aprovadas e commitadas, no SHA final da branch `feat/ai-multimodal-v4-use-case`, exigir autorização registrada na spec e repetir **Verify** da Task 49 com PostgreSQL (SKIP bloqueia a integração):

1. `go build ./...` — Expected: exit 0.
2. Pacotes-alvo da V4 (sem cache):

```powershell
go test ./internal/application/usecase/... ./internal/api/handlers/... -count=1
```

   Expected: PASS (inclui `TestGenerateAIResponse_*`, `TestMultimodalAPI_SetterAndOutputField`, `TestAttachmentInput_JSONTags`, `TestAIHandler_GenerateResponse_ExposesAttachments`, `TestGenerateResponse_HTTPDeadlineLeavesWriteMargin`, `TestGenerateResponse_HTTPDeadlineNativeResolutionIgnoringContext`, `TestGenerateResponse_HTTPDeadlineNativeResolutionPendingLimit`, `TestGenerateResponse_HTTPDeadlineBoundsSlowBodyRead`, `TestGenerateResponse_HTTPDeadlineContainsExecutePanic`, `TestWithAIGenerateWriteBudget_BoundsBodyReadToPreMarginWindow`, `TestWithAIGenerateWriteBudget_RouteDeadlineAndPassthrough`, `TestWithAIGenerateWriteBudget_PreservesServerReadTimeoutWithSlowHeaders` e a suíte existente).
3. Gate global explícito do baseline Windows (reutilizado dos planos V1/V2/V3), no mesmo SHA final:

```powershell
go test -timeout 5m -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory' ./...
```

   Expected: verde. O `-skip` cobre somente os três testes determinísticos pré-existentes do baseline Windows (`TestAdapterTestSuite/TestDescarteSaiNoLog` em `internal/adapters/whatsapp/adapter_test.go:804-844`, `TestInferMimeType/.aac_extension` em `internal/adapters/whatsapp_official/media_test.go:131`, `TestLocalClient_Upload_InvalidDirectory` em `internal/infrastructure/storage/storage_test.go:117-123`). Se `internal/adapters/webchat` falhar em `TestHandleClientMessage_SameSessionKeepsOneConversation` sob carga (flake conhecido do baseline), repetir a suíte global filtrada no **mesmo SHA** e registrar ambos os resultados; não incluir esse flake no `-skip`. Se persistir no rerun, tratar como regressão.
4. A suíte global **sem filtro** permanece gate do CI Linux no PR F0→`main`; não exigir execução sem filtro no Windows.
5. Evidência a registrar no relatório do controller: SHA final, saída de `go build ./...`, `go test ./internal/application/usecase/... ./internal/api/handlers/... -count=1`, suíte global filtrada e `git status --porcelain` limpo (exceto docs permitidos). Registrar também que `cmd/server/main.go` **não foi alterado** (instalação do wrapper/validação de rota são handoff da V7, seção "Handoff para V7").

## Critérios de aceite da spec V4 (verificação)

- [ ] Entrada (Tasks 1–2, 5, 8–14, 48–49): setter recusa repositório sem `FindMessageConversationID`. Somente vínculo confirmado permite `FindByID`; erro operacional propaga sem chamar provider. Ausência, divergência e mídia fora do escopo têm logs distintos. Divergência gera nota fixa só custom, independente de anexos alheios. Anexo válido chega assinado; não-custom loga `ai_attachment_not_forwarded_non_custom` e segue texto puro, assim como o histórico. Sem setter, preservar o teste texto-only da Task 12; propagação de `MessageID` na Task 8 após a Task 14.
- [ ] Saída: processamento/persistência/auditoria/exposição só para bots `custom`; escalado não grava objetos nem `output_attachments`; aceito grava exatamente os objetos válidos sob `attachments/<tenantID>/ai/<uuid><ext>`, referenciados na auditoria (`promptData["output_attachments"]`, sem `Data`) e no output; rejeições individuais com log e nota visível; `OutputAttachmentIssue.Reason` normalizado ao conjunto fechado `invalid_media|undetectable_mime|invalid_part`; download de URL de saída respeita `egress.Policy` (permitido/bloqueado); teto agregado de 64 MiB respeitado; toda chave descartada recebe tentativa limitada de remoção (Tasks 18–36).
- [ ] Achado 4: objeto descartado tardiamente é removido **inclusive quando `Upload` retorna erro**, sem bloquear a finalização; teste de escrita parcial + erro após o prazo e antes do prazo (Tasks 26 e 33).
- [ ] Auditoria: falha de `saveAIResponse` preserva a saída válida (texto e anexo válido persistido/exposto) e emite `ai_response_audit_failed` sanitizado em custom e não-custom (Tasks 30, 31 e 35).
- [ ] Slot: segunda execução custom espera/cancela respeitando `ctx`; erro/liberação não vazam slot; geração ≤ 45 s + reserva `min(5 s, restante/2)`; `callCtx` ativo até o prazo total (Tasks 15–17).
- [ ] HTTP: `data.attachments[]` com URL assinada (`sig`/`exp`), filename fallback `image-1*`, `mime_type`, `size_bytes`, sem `data`; request com `content` vazio continua 400; rota real `/api/v1/ai/generate-response`; prazo contado antes do Gin descontando auth/bind; leitura do corpo limitada à janela anterior à margem (`armAIReadCutoff` por timer, preservando o menor prazo com o `ReadTimeout` do servidor — teste com `ReadTimeout` ativo e headers lentos) e bind que ultrapassa o limite respondendo 502 sanitizado antes do `WriteTimeout`; resolução nativa bloqueante (`context.Background()`) respondendo 502 sanitizado, com trabalho pendente limitado a 8 execuções por processo (excedente → `429 RATE_LIMITED` sanitizado `"AI generation is busy"`, slots devolvidos quando `Execute` retorna); panic em `Execute` contido localmente com 500 sanitizado e servidor seguindo; orçamento NATS inalterado; `cmd/server` intocado (handoff V7) (Tasks 38–47; achado 2, achado A e achados r3 1/3).
- [ ] `go test ./internal/application/usecase/... ./internal/api/handlers/...` verdes (Checkpoint).
