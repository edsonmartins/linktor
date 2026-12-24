# Plano de Implementação — F0 Fundação: pacote `mediamap` compartilhado (issue #46)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Extrair do pacote `internal/adapters/ai/openai` para o novo pacote `internal/adapters/ai/mediamap` a infraestrutura única de inferência multimodal de entrada (fetch + tetos, classificação, degradação, helpers inline, `ChatPart`, contrato de preparação, admissão de mídia e política de retry), fazendo o caminho custom chat delegar sem alterar um byte do wire.

**Architecture:** `mediamap` concentra as regras compartilhadas (vocabulário fechado, fetch com orçamento, helpers inline, `ChatPart`, `Prepare`/`PrepareChatMessage`, `Admission`, `RetryEligible`). O pacote `openai` mantém o envelope `customContent`/`customResponsesPart` e seus marshalers, delega a preparação do Chat custom ao `mediamap` e consome os helpers no caminho Responses. Um teste de golden files (congelado antes da extração) fixa os corpos HTTP completos de Chat e Responses. O split entrada/resposta de `ChatMessage` e a tipagem de erro do Chat (`APIStatusError` sem texto upstream) preparam o contrato para P1–P5.

**Tech Stack:** Go 1.26 (`module github.com/msgfy/linktor`), `testing` + `github.com/stretchr/testify`, `net/http/httptest`, `encoding/json`, `encoding/base64`, `go.uber.org/zap`, `github.com/google/uuid`, `internal/media`, `internal/egress`, `internal/application/service`, `pkg/logger`, `golangci-lint` (config `.golangci.yml`).

## Global Constraints

- Escopo: `internal/adapters/ai/mediamap/**` (novo), os arquivos de `internal/adapters/ai/openai/` listados em **Arquivos tocados** e as adaptações estritamente exigidas pelos requisitos 6 e 7 em `internal/api/handlers/bot.go` e nos testes do probe. A lista completa e definitiva está na seção **Arquivos tocados**; arquivos marcados lá exigem expansão da matriz do orquestrador. P1–P5 e G são outras specs.
- **Não tocar:** `openai/retry.go`, `openai/completion_slot.go`, o envelope `customContent`/`textContent`/`chatPartsContent`/`responsesPartsContent`/`customResponsesPart` (+ marshaler `input_text`), `internal/media/**`, `openrouter/**`, `anthropic/**`, `ollama/**`, `opencode/**`, use case/wiring.
- `mediamap` **nunca** importa `openai` (evita dependência circular B1).
- Wire do caminho custom **byte-idêntico** antes/depois (golden files + suíte existente).
- Limites preservados: 64 MiB por mídia e agregado por direção (bytes brutos, `media.MaxMediaBytes`); filename sempre sanitizado (`media.SafeFilename`); logs nunca carregam URL, credencial, bytes, MIME cru ou ids não canônicos (só `message_id` UUID canônico minúsculo).
- Motivos de degradação (vocabulário fechado): `invalid_url`, `too_large`, `empty_download`, `fetch_failed`, `provider_rejected`, `unsupported_media` (detalhe `tipo não suportado pelo provedor`).
- `ResolveInlineMIME` continua sendo o resolvedor **permissivo de entrada** (`inline_media.go:15–27`); nunca substituir por `media.ResolveInlineMIME` (resolvedor de saída, `media/mime.go:85–98`) — S2.
- `ChatPart.MarshalJSON` preserva `text` mesmo vazio na parte `text`; o marshaler de Responses (`customResponsesPart`, `input_text`) permanece intacto em `openai` — S3.
- Admissão: `Acquire(ctx)` devolve uma liberação vinculada à aquisição (`func()`, `sync.Once`, idempotente mesmo com outros titulares ativos), cancelável via ctx; adquirida **antes do primeiro GET** e mantida **até o término do retry**; texto-only **nunca** adquire; limite fixado neste plano (`AdmissionLimit = 2`).
- Commits apenas pelo controller (um arquivo por task; atualizar code graph antes de cada commit). Implementador deixa os arquivos não commitados.

---

## Contratos do pacote `mediamap` (assinaturas exatas)

Refinamento dos contratos-chave da spec (a spec permite refinar assinaturas; os invariantes são contrato). Todos os símbolos abaixo ficam em `internal/adapters/ai/mediamap`.

```go
// degrade.go
const (
    ReasonInvalidURL       = "invalid_url"
    ReasonTooLarge         = "too_large"
    ReasonEmptyDownload    = "empty_download"
    ReasonFetchFailed      = "fetch_failed"
    ReasonProviderRejected = "provider_rejected"
    ReasonUnsupportedMedia = "unsupported_media"
)
func IsClosedDegradeReason(reason string) bool
func DegradeReasonDetail(reason string) string
func InputKind(att service.MediaAttachment) string
func AttachmentNote(att service.MediaAttachment, reason string) string
func CombineTextNotes(text string, notes []string) string
func LogAttachmentDegraded(req *service.CompletionRequest, att service.MediaAttachment, reason string)

// fetch.go
func FetchWithBudget(ctx context.Context, att service.MediaAttachment, remaining int, policy egress.Policy) ([]byte, string)

// inline.go
func ResolveInlineMIME(att service.MediaAttachment, data []byte) string
func InlineDataURL(mimeType string, data []byte) string
func InlineAudioFormat(mimeType string) string
func InlineFilename(att service.MediaAttachment, mimeType string) string

// chatpart.go
type ChatPart struct {
    Type       string      `json:"type"`
    Text       string      `json:"text"`
    ImageURL   *ImageURL   `json:"image_url,omitempty"`
    InputAudio *InputAudio `json:"input_audio,omitempty"`
    File       *File       `json:"file,omitempty"`
}
func (p ChatPart) MarshalJSON() ([]byte, error)
type ImageURL struct{ URL string `json:"url"` }
type InputAudio struct {
    Data   string `json:"data"`
    Format string `json:"format"`
}
type File struct {
    FileData string `json:"file_data"`
    Filename string `json:"filename,omitempty"`
}

// prepare.go
type Budget struct{ Remaining int }
func NewBudget() *Budget // &Budget{Remaining: media.MaxMediaBytes}
type Supports func(kind, mime string) bool
func SupportsAll(kind, mime string) bool       // OpenAI family: sempre true
func SupportsAnthropic(kind, mime string) bool // image∧{jpeg,png,gif,webp} ∨ (document∧pdf)
func SupportsOllama(kind, mime string) bool    // image
type BuildPart[T any] func(att service.MediaAttachment, data []byte, mimeType string) (part T, cost int, reason string)
type Prepared[T any] struct {
    Parts     []T
    Notes     []string
    Sent      []service.MediaAttachment
    Remaining int
}
func Prepare[T any](ctx context.Context, req *service.CompletionRequest, atts []service.MediaAttachment,
    budget *Budget, policy egress.Policy, supports Supports, build BuildPart[T]) (Prepared[T], error)
func PrepareChatMessage(ctx context.Context, req *service.CompletionRequest,
    atts []service.MediaAttachment, budget *Budget, policy egress.Policy, supports Supports) (Prepared[ChatPart], error)
func ChatContentParts(text string, notes []string, media []ChatPart) []ChatPart
func BuildChatAttachment(ctx context.Context, att service.MediaAttachment, remaining int, policy egress.Policy) (ChatPart, int, string)
// ^ REMOVIDO na revisão pós-execução (sem consumidor de produção; PrepareChatMessage o substituiu) — ver "Arquivos tocados"
func RetryAttachmentNote(att service.MediaAttachment) string

// admission.go
const AdmissionLimit = 2
type Admission struct{ /* sem chan struct{} */ }
func NewAdmission(limit int) *Admission
func (a *Admission) Acquire(ctx context.Context) (release func(), err error)
var DefaultAdmission = NewAdmission(AdmissionLimit)

// retry.go
type StatusError interface {
    error
    HTTPStatus() int
}
func RetryEligible(err error, sentAttachments int) bool
func LogRetryTextOnly(req *service.CompletionRequest, status, sentAttachments int)
```

Invariantes do contrato de preparação:

- `Prepare` aplica, na ordem dos anexos: checagem de ctx na entrada; `Supports(kind, NormalizeMIME(att.MimeType))` — `false` degrada com `unsupported_media` **sem GET**; `FetchWithBudget` com `budget.Remaining` e `policy`; checagem de ctx após o download (ctx cancelado aborta com `ctx.Err()` e **nenhuma** parte/nota/log/debito do anexo interrompido); `build(att, data, ResolveInlineMIME(att, data))` (reason não vazio degrada com débito zero); nota + `LogAttachmentDegraded` para todo motivo; anexo enviado entra em `Parts`/`Sent` e debita `cost` de `budget.Remaining`.
- `PrepareChatMessage` é `Prepare` com o builder de `ChatPart` (image → `image_url` data URL; audio → `input_audio` base64 puro + `InlineAudioFormat`; demais → `file` data URL + `InlineFilename`): devolve **somente as partes de mídia** (na ordem dos anexos), `Notes`, `Sent` e `Remaining`. `ChatContentParts(text, notes, media)` monta o array de content do Chat: prepende `{type:"text", text: CombineTextNotes(text, notes)}` quando `text != ""` ou há notas, seguido das partes de mídia em ordem. O adapter decide string vs array por `len(Prepared.Sent) == 0` (texto-only preservado byte-a-byte) — o Chat custom mantém `mapped.parts` como único armazenamento de partes nos dois estilos.
- `Prepared.Sent` é a lista ordenada dos anexos efetivamente enviados; a contagem é `len(Prepared.Sent)`; `RetryAttachmentNote` gera a nota de retirada do retry texto-only a partir de cada anexo em `Sent`.
- `Admission.Acquire(ctx)` devolve `(release func(), err error)`: a espera é cancelável (ctx já cancelado falha antes da disputa; cancelado esperando devolve `ctx.Err()` sem release; grant correndo com o cancelamento devolve a permissão); o `release` retornado é vinculado àquela aquisição e protegido por `sync.Once` (chamar mais de uma vez é seguro e nunca libera a permissão de outro titular).
- `StatusError` é implementado por erros de adapter que carregam status HTTP (real ou 4xx reconhecido em gateway); `RetryEligible` exige `sentAttachments > 0`, status 400–499 e `err` que não seja `context.Canceled`/`context.DeadlineExceeded`.

## Dimensionamento da admissão de mídia (req. 8 / ressalva m5)

Orçamento agregado por mensagem: 64 MiB de mídia bruta (`media.MaxMediaBytes`; `FetchMediaWithPolicy` lê até `MaxMediaBytes+1`). Base: `b64 = ⌈64 MiB / 3⌉ × 4 = 89.478.488 B = 85,33 MiB`; o JSON de um data URL/áudio base64 ≈ `b64` (base64 e o prefixo `data:<mime>;base64,` não são escapados pelo `encoding/json`). Cálculo estático fase a fase, ancorado no código: cada buffer nomeado é uma alocação distinta que pode coexistir até o GC coletar (nenhum valor desta tabela foi medido; a medição é a Task 31):

| # | Fase (código) | Buffers coexistentes | Pico (MiB) |
|---|---|---|---|
| A | Conversão do anexo (`mediamap/inline.go` `InlineDataURL`; `prepare.go` `chatPart`) | download `data` 64,00 + `EncodeToString`: `buf` interno 85,33 + cópia `[]byte→string` 85,33 + concatenação do data URL 85,33 (enquanto `encoded` vive) | **320,00** |
| B | `chatPartsContent` → `json.Marshal(parts)` (`custom_types.go:39–45`) com `ChatPart.MarshalJSON` (`custom_types.go:71–80`) | data URLs retidas 85,33 + resíduo do download 64,00 + `encodeState` do `MarshalJSON` (pool do `encoding/json`, retém capacidade) 85,4 + resultado do `MarshalJSON` 85,4 + `encodeState` externo de `json.Marshal(parts)` 85,4 + cópia final `append([]byte(nil), e.Bytes()...)` 85,4 | **~491** |
| C | `requestBody` → `json.Marshal(customChatRequest)` (`request_body.go:94–106`; `customContent.MarshalJSON` `custom_types.go:21–26` devolve `raw` sem cópia interna, mas o `encoding/json` copia o raw para o `encodeState` externo) | content raw retido em `wire`/`mapped` 85,4 + data URLs 85,33 + `encodeState` externo do request 85,4 + cópia final do `json.Marshal` 85,4 | **~342** (~491 se o lixo da fase B ainda não foi coletado) |
| D | POST + leitura da resposta (`complete_chat.go:26–33`/`complete_responses.go:27–35`; `client.go:475–482` `completionBodyLimit = 88 MiB`; `json.Unmarshal(respBody, &raw)` para `json.RawMessage`) | corpo do request 85,4 (variável `body` viva durante `postWithRetry`) + data URLs retidas em `msgs`/closure `rebuild` 85,33 + `respBody` até 88 + cópia no `json.RawMessage` até 88 | **~347** (resposta típica pequena: ~171) |
| D' | Nativo (`CreateChatCompletion`, `client.go:246` `json.Marshal(req)`) com `ChatMessage.Content = []mediamap.ChatPart` | data URLs 85,33 + resultado do `ChatPart.MarshalJSON` 85,4 + `encodeState` externo 85,4 + cópia final 85,4 + resíduo do download 64,00 | **~406–491** |

- Pico conservador por completion: **~491 MiB** transitório (fases B/D' — marshaling aninhado com as cópias do `encoding/json` e o pool do `MarshalJSON`), limite superior estático.
- Margem operacional (GOGC=100: heap pode chegar a ~2× o vivo antes do ciclo; arredondamento do alocador; buffers net/http/TLS; lixo retido entre anexos): teto de **640 MiB por completion** (10× o bruto de 64 MiB; 491 × 1,3 ≈ 638).
- Sem admissão: os 50 workers de `internal/infrastructure/nats/ai_consumer.go` (`MaxAckPending: 50` linha 148; `workers := max(1, cfg.MaxAckPending)` linhas 524–531) em conversas distintas → 50 × 640 MiB = **31,25 GiB** (piso só do bruto: 50 × 64 MiB = 3,125 GiB).
- O caminho custom já tem slot processo-wide de capacidade 1 (`completion_slot.go`, não tocado) e **não** usa a admissão: no pior caso convivem `AdmissionLimit` completions nativas com mídia + 1 completion custom.
- **Valor fixado: `AdmissionLimit = 2`.** Pior caso = (2 + 1) × 640 MiB = **1,92 GiB** (≈16× menor que 31,25 GiB): mantém o pior caso de mídia abaixo de 2 GiB, com margem para o processo base e para texto-only (que nunca adquire e por isso não é estrangulado). `AdmissionLimit = 3` elevaria a 4 × 640 MiB = 2,56 GiB; `1` serializaria toda mídia nativa entre conversas. O semáforo é cancelável via ctx; completions com mídia além do limite enfileiram até o release ou cancelamento.
- **Validação empírica obrigatória (Task 31, antes de P1–P5):** `TestWorstCaseWirePeakMemory` constrói a completion custom de pior caso (um anexo de 64 MiB), amostra `runtime.MemStats.HeapAlloc` durante `Provider.Complete` e falha se o pico exceder o teto de 640 MiB (logando o valor medido). Se o teto for excedido, o controller reavalia `AdmissionLimit` antes das verticais; o valor 2 permanece justificado pelo limite estático + medição aprovada.
- O valor fica centralizado em `mediamap.AdmissionLimit` (comentário com esta conta) para reavaliação única se o orçamento de memória do deploy mudar.

## Estratégia de golden files (req. 10 + m1)

- **Um arquivo** `internal/adapters/ai/openai/testdata/wire_golden.json`: objeto JSON `chave → string`, onde a string é o **corpo HTTP completo** compacto capturado (o escape da string JSON preserva os bytes exatos, sem reformatação). 12 chaves: `chat/<cenário>` e `responses/<cenário>`.
- **Seis cenários** (por estilo, via `Provider.Complete` real com servidor HTTP local de mídia e de API):
  1. `texto_vazio` — mensagem `user` com `content:""`;
  2. `caracteres_escapados` — aspas, barra invertida, `<tag> &`, unicode e `\n`/`\t` (fixa o escape HTML do `encoding/json`);
  3. `midia_isolada` — sem texto, uma imagem PNG (parte `image_url`/`input_image` isolada, sem parte de texto);
  4. `partes_mistas` — texto + imagem PNG + áudio WAV + PDF (3 GETs);
  5. `degradacao_parcial` — URL inválida (`ftp://`, sem GET) + imagem válida + `SizeBytes = media.MaxMediaBytes+1` (`too_large` sem GET): 1 parte + 2 notas no texto;
  6. `retry` — imagem válida + documento declarado acima do teto; primeiro POST responde 400, o golden é o corpo do **segundo POST** (texto-only com notas de degradação + nota de retirada; 2 POSTs, 1 GET).
- **Congelamento antes da extração:** Task 2 cria o teste `golden_wire_test.go` (com flag `-update` que grava o golden); Task 3 roda `-update` contra o código **pré-extração** e commita o JSON. Todas as tasks que alteram o wire em `openai` dependem da Task 3 (direta ou transitivamente).
- O teste compara `want[key] == corpoCapturado` byte a byte. Ele **não substitui** os testes comportamentais existentes (contagem de GETs, cancelamento, logs, budget) — esses continuam verdes.

## Rastreabilidade requisitos → tasks

| Requisito da spec F0 | Tasks |
|---|---|
| 1. Fetch + tetos (`FetchWithBudget`, egress como parâmetro) | 5, 6, 12, 18, 20, 21 |
| 2. Vocabulário fechado + `unsupported_media` + `IsClosedDegradeReason` | 1, 4, 12 |
| 3. Contrato de preparação único + `Supports` (OpenAI/Anthropic/Ollama) | 1, 4, 9, 10, 11, 12, 20 |
| 4. Helpers inline (resolvedor permissivo de entrada) | 7, 8, 18, 21, 23 |
| 5. `ChatPart` + subtipos + `MarshalJSON` (envelope/marshaler Responses ficam em openai) | 9, 10, 17, 18, 20 |
| 6. Split entrada/resposta no client openai (m2) | 24, 25, 26, 27, 28, 29, 30 |
| 7. Tipagem de erro do Chat (M4 + m4) | 16 (`StatusError`), 24, 28, 30 |
| 8. Admissão de mídia (M1 + m5) | 13, 14, 31 |
| 9. Política de retry (S1: elegibilidade + logging) | 15, 16, 28 |
| 10. Delegação do custom chat + wire byte-idêntico | 2, 3, 17, 18, 19, 20, 21, 22, 23, 30 (golden validado em 30 e no gate final) |

## Arquivos tocados (lista completa e definitiva)

**Criados em `internal/adapters/ai/mediamap/` (matriz F0 já cobre `mediamap/**`):**
- `degrade.go`, `degrade_test.go` (Tasks 1, 4)
- `fetch.go`, `fetch_test.go` (Tasks 5, 6)
- `inline.go`, `inline_test.go` (Tasks 7, 8)
- `chatpart.go`, `chatpart_test.go` (Tasks 9, 10)
- `prepare.go`, `prepare_test.go` (Tasks 11, 12)
- `admission.go`, `admission_test.go` (Tasks 13, 14)
- `retry.go`, `retry_test.go` (Tasks 15, 16)
- `peak_memory_test.go` (Task 31; `package mediamap_test`, importa `openai` para medir o pior caso via `Provider.Complete`)

**Criados em `internal/adapters/ai/openai/` (cobertos por "golden files (novos, `openai/`)"):**
- `golden_wire_test.go` (Task 2)
- `testdata/wire_golden.json` (Task 3)

**Alterados em `internal/adapters/ai/openai/` (matriz F0 já cobre):**
- `custom_types.go` (Tasks 17, 19)
- `input_chat.go` (Task 18)
- `request_body.go` (Task 20)
- `input_responses.go` (Task 21)
- `input_media.go` (Task 22)
- `inline_media.go` (Task 23)
- `client.go` (Tasks 28, 30)
- `client_test.go` (Task 24)

**Exigem expansão da matriz do orquestrador (`plano-orquestrador.md:66–69`):**
- `internal/adapters/ai/openai/chat_contract_test.go` — **novo** arquivo de teste de contrato do split de tipos (Task 27; não é golden file).
- `internal/adapters/ai/openai/provider_test.go` — fixtures de resposta reescritas como JSON de wire para sobreviver ao split sem nomear o tipo de resposta (Task 25; requisito 6).
- `internal/adapters/ai/openai/custom_provider_test.go` — mesma adaptação (Task 26).
- `internal/api/handlers/bot.go` — `probeCustomEndpoint` decodifica `message` em `*openai.ChatResponseMessage` (Task 29), preservando a validação estrita de `content` textual exigida por `bot_custom_style_probe_test.go:92–93` e `ai_validate_style_test.go:245`.

**Não tocados:** `openai/retry.go`, `openai/completion_slot.go`, o envelope `customContent`/`textContent`/`chatPartsContent`/`responsesPartsContent`/`customResponsesPart` (+ marshaler `input_text`), `internal/media/**`, `openrouter/**`, `anthropic/**`, `ollama/**`, `opencode/**`, use case/wiring.

### Revisão pós-execução (revisão integral do diff — etapa 4)

A revisão integral do diff (`revisor-pleno`, sobre `4366fe3..HEAD`) rejeitou 3 achados de integração; resolvidos no commit `b904d73` sem regenerar o golden (wire byte-idêntico — `TestWireGolden` sem `-update` verde; gates plenos verdes):

1. **Par órfão removido**: `Provider.mapChatAttachment` (openai) e `mediamap.BuildChatAttachment` sem consumidor de produção (o ramo Chat usa `PrepareChatMessage`); `openai/input_chat.go` deletado; a cobertura de seleção de parte de `input_chat_test.go` foi portada para `TestPrepareChatMessagePartSelection` (`mediamap/prepare_test.go`).
2. **Shims mortos removidos**: `openai/inline_media.go` (4 shims) e `openai/input_media.go` (wrappers/consts só-de-teste: `degradeReasonDetail`, `isClosedDegradeReason`, `fetchAttachmentMedia`, `degradeInvalidURL`/`degradeTooLarge`/`degradeEmptyDownload`) deletados; `request_body.go` passa a chamar `mediamap.*` direto; `openai/inline_media_test.go` e `openai/input_media_test.go` deletados (cobertura já existente nos testes do mediamap; a `log_matriz` exclusiva foi portada para `TestLogAttachmentDegraded` em `mediamap/degrade_test.go`). A política de Riscos de "testes legados intactos" (abaixo) é aqui substituída: código morto removido com a cobertura preservada por portabilidade.
3. **Ramo Responses — exceção documentada (M3)**: a orquestração permanece local (loop em `request_body.go`) porque `Prepare`/`BuildPart` não expressa o teto pré-GET de áudio do Responses (`media.ResponsesAudioMaxBytes` → `too_large` sem GET) sem mudar o contrato fixo ou divergir o wire; as operações atômicas são do mediamap; o loop espelha o contrato de ordenação/saldo/contagem/cancelamento de `Prepare`. Comentário no call site registra a decisão.

**Lista de arquivos emendada**: os itens acima removem `openai/input_chat.go`, `openai/input_media.go`, `openai/inline_media.go` (antes listados como "Alterados" — agora deletados) e eliminam `openai/input_chat_test.go`, `openai/input_media_test.go`, `openai/inline_media_test.go` (antes não listados; cobertura portada conforme acima). O gate final (item 7) compara `git diff --name-only 4366fe3..HEAD` com a lista desta seção (32 arquivos) + o próprio arquivo do plano (`plano-f0-fundacao.md`, deste commit de revisão).

## Riscos e pontos de atenção

- **Dependência circular (B1):** `customContent`, `textContent`, `chatPartsContent`, `responsesPartsContent`, `customMessage`, `customResponsesRequest`, `customResponsesPart` + seu `MarshalJSON` (`input_text`) **ficam** em `openai`. Só `ChatPart` + `ImageURL`/`InputAudio`/`File` + `MarshalJSON` saem para `mediamap`; `openai` mantém o alias `customChatPart = mediamap.ChatPart` para o envelope e os testes existentes. Nunca importar `openai` de dentro de `mediamap`.
- **Consumidores externos de `ChatMessage`:** `openrouter/provider.go` (linhas 179–190, 333, 415) só constrói **entrada** — compila sem alteração porque `ChatMessage` permanece o tipo de entrada e `string` é atribuível a `Content any`; a leitura de resposta usa `choice.Message.Content`, que é `string` em `ChatResponseMessage`. `internal/api/handlers/bot.go:1349–1353` decodificava respostas em `*openai.ChatMessage`; com `Content any` isso aceitaria `content` numérico e quebraria `bot_custom_style_probe_test.go:92–93` e `ai_validate_style_test.go:245`. A F0 adapta o probe a `*openai.ChatResponseMessage` (Task 29, arquivo em expansão da matriz) e inclui os testes do probe/handlers no gate.
- **Preparação para o split sem janela vermelha:** as fixtures de resposta de `client_test.go`, `provider_test.go` e `custom_provider_test.go` passam a escrever JSON de wire (Task 24–26) antes de qualquer mudança de tipo, então cada task do split compila e roda a suíte inteira; a única falha é o vermelho comportamental intencional das Tasks 24 (erro tipado) e 27 (contrato do split), fechado pelas Tasks 28 e 30. Gates de fixtures usam comandos que compilam `_test.go` (`go test -run`, `go vet`), nunca `go build ./...` sozinho.
- **`APIStatusError` x `upstreamerr.Wrap` e status antes do read:** no Chat nativo (`ErrorBodyReadLimit == 0`), não-200 retorna `*APIStatusError` **sem ler o corpo** (corpo truncado ou enorme não vira erro de leitura nem vaza conteúdo); com `ErrorBodyReadLimit > 0` o fluxo dos gateways (`readResponseBody` → `ReadHTTPError`/`UpstreamError` limitado e sanitizado) é preservado, inclusive porque `upstreamerr.Wrap` extrai o status do texto `"API error (<status>): ..."` do `UpstreamError`. Embeddings mantêm o comportamento legado do corpo bruto (cobertura independente na Task 24); rodar `go test ./internal/adapters/ai/openrouter/...` e `go test ./internal/api/handlers -run 'TestProbeCustomEndpoint|TestValidate'` no gate final.
- **`logMessageIDField` duplicado de propósito:** `openai/client.go` mantém o seu (usado por `retry.go`, que não pode ser tocado, e por `custom_http_test.go`); `mediamap/degrade.go` tem uma cópia idêntica (não pode importar `openai`). Não alterar `openai/retry.go`.
- **`ChatMessage.Content` zero-value:** `any(nil)` serializaria `"content":null` (antes `""`). Nenhum produtor real deixa `Content` nil (provider nativo e OpenRouter sempre atribuem string; fixtures do pacote também). Não adicionar marshaler extra; o golden de `texto_vazio` cobre `""` explicitamente.
- **`input_media.go`/`inline_media.go`/pkg openai mantêm shims de delegação** para que os testes existentes do pacote (`input_media_test.go`, `inline_media_test.go`, `custom_types_test.go`, `input_chat_test.go`) fiquem intocados e verdes; só wrappers realmente referenciados ficam (evitar código morto/lint).
- **Dependências de pacote em Go:** tasks que editam o mesmo pacote (`mediamap` ou `openai`) estão encadeadas por `Depends on:` porque `go test` compila o pacote inteiro (inclusive `_test.go`); tasks de `openai` também esperam a cadeia `mediamap` terminar porque importam `mediamap`.
- **P1–P5 consomem, não alteram:** P1/P2/P5 usam `PrepareChatMessage` + `SupportsAll` + `ChatContentParts` (a decisão string vs array é `len(Prepared.Sent) == 0`); P3 usa `Prepare` + `SupportsAnthropic`; P4 usa `Prepare` + `SupportsOllama`. Todos usam `DefaultAdmission.Acquire(ctx)` → `(release, err)` com `defer release()`, `RetryEligible`/`LogRetryTextOnly`, `FetchWithBudget`, `ResolveInlineMIME`/`InlineDataURL`/`InlineAudioFormat`/`InlineFilename` e `RetryAttachmentNote`. Nenhuma interface genérica de transporte em `mediamap` (S1).
- **`AdmissionLimit` e memória:** o teto de 640 MiB/completion é estático (seção de dimensionamento); a Task 31 mede `HeapAlloc` no pior caso de 64 MiB e falha acima do teto. A task é pesada (~0,5 GiB de pico, alguns segundos) e roda antes de P1–P5; se falhar, o controller reavalia o limite antes das verticais.

---

## Phase 1: Fundação (testes iniciais)

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 1: Testes do vocabulário/notas/log do mediamap

**Depends on:** [] — global numeric task IDs; `[]` if this task waits for nothing

**Files:**
- Create: `internal/adapters/ai/mediamap/degrade_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected to FAIL (undefined: `ReasonInvalidURL`, `IsClosedDegradeReason`, `DegradeReasonDetail`, `InputKind`, `AttachmentNote`, `CombineTextNotes`, `LogAttachmentDegraded`). The red test is this task's deliverable.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nothing.
- Produces: the test contract for `mediamap` degradation vocabulary/notes/log (implemented by Task 4).

- [ ] **Step 1: Write the test file**

```go
package mediamap

import (
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
)

func TestDegradeVocabulary(t *testing.T) {
	for _, reason := range []string{
		ReasonInvalidURL, ReasonTooLarge, ReasonEmptyDownload,
		ReasonFetchFailed, ReasonProviderRejected, ReasonUnsupportedMedia,
	} {
		assert.True(t, IsClosedDegradeReason(reason), "motivo deve estar no vocabulário fechado: %q", reason)
	}
	for _, reason := range []string{"", "unsupported_type", "unsupported_mime", "v6im_hostile_reason"} {
		assert.False(t, IsClosedDegradeReason(reason), "motivo fora do vocabulário: %q", reason)
		assert.Equal(t, "anexo não suportado", DegradeReasonDetail(reason), "detalhe genérico: %q", reason)
	}
	assert.Equal(t, "URL inválida", DegradeReasonDetail(ReasonInvalidURL))
	assert.Equal(t, "tamanho acima do limite", DegradeReasonDetail(ReasonTooLarge))
	assert.Equal(t, "arquivo vazio", DegradeReasonDetail(ReasonEmptyDownload))
	assert.Equal(t, "falha ao obter o arquivo", DegradeReasonDetail(ReasonFetchFailed))
	assert.Equal(t, "o provedor rejeitou a solicitação com mídia", DegradeReasonDetail(ReasonProviderRejected))
	assert.Equal(t, "tipo não suportado pelo provedor", DegradeReasonDetail(ReasonUnsupportedMedia))
}

func TestInputKind(t *testing.T) {
	cases := []struct{ name, typ, mime, want string }{
		{"image", "image", "", "image"},
		{"audio", "audio", "", "audio"},
		{"video", "video", "", "video"},
		{"document", "document", "", "document"},
		{"caixa_espacos", " Image ", "", "image"},
		{"vazio_mime_imagem", "", "image/png", "image"},
		{"vazio_mime_pdf", "", "application/pdf", "document"},
		{"vazio_mime_audio", "", "audio/wav", "audio"},
		{"vazio_mime_video", "", "video/mp4", "video"},
		{"tipo_desconhecido_fica_vazio", "sticker", "image/png", ""},
		{"vazio_sem_mime", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			att := service.MediaAttachment{Type: tc.typ, MimeType: tc.mime}
			assert.Equal(t, tc.want, InputKind(att))
		})
	}
}

func TestAttachmentNote(t *testing.T) {
	att := service.MediaAttachment{
		Type:      "document",
		MimeType:  "application/pdf",
		Filename:  "a/b.pdf",
		URL:       "https://cdn.v6im.example/a/b.pdf?sig=v6im_signed_query",
		SizeBytes: 987654321,
	}
	note := AttachmentNote(att, ReasonTooLarge)
	require.NotEmpty(t, note)
	assert.Contains(t, note, "a_b.pdf")
	assert.NotContains(t, note, "a/b.pdf")
	for _, forbidden := range []string{"v6im_signed_query", "cdn.v6im.example", "https://", "987654321"} {
		assert.NotContains(t, note, forbidden)
	}
	assert.NotEqual(t, note, AttachmentNote(att, ReasonFetchFailed), "a nota depende do motivo fechado")

	hostile := service.MediaAttachment{
		Type:     "v6im_hostile_type",
		MimeType: "text/html; x_v6im_evil=1",
		Filename: "evil.html",
		URL:      "https://cdn.v6im.example/e.html?sig=v6im_signed_query",
	}
	note = AttachmentNote(hostile, ReasonTooLarge)
	assert.Contains(t, note, "desconhecido")
	assert.Contains(t, note, "tamanho acima do limite")
	assert.NotContains(t, note, "v6im_hostile_type")
	assert.NotContains(t, note, "x_v6im_evil")
	assert.NotContains(t, note, "v6im_signed_query")
}

func TestCombineTextNotes(t *testing.T) {
	assert.Equal(t, "n1\nn2", CombineTextNotes("", []string{"n1", "n2"}), "sem linha inicial vazia")
	assert.Equal(t, "  texto  \nn1", CombineTextNotes("  texto  ", []string{"n1"}), "conteúdo preservado sem trim")
	assert.Equal(t, "texto\nn1", CombineTextNotes("texto", []string{"", "n1"}), "nota vazia ignorada")
	assert.Equal(t, "texto", CombineTextNotes("texto", nil))
	assert.Equal(t, "", CombineTextNotes("", nil))
}

func TestLogAttachmentDegraded(t *testing.T) {
	if os.Getenv("MEDIAMAP_DEGRADE_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLogAttachmentDegraded$")
		cmd.Env = append(os.Environ(), "MEDIAMAP_DEGRADE_LOG_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)
		for _, field := range []string{
			`"msg":"ai_attachment_degraded"`,
			`"type":"image"`,
			`"reason":"unsupported_media"`,
			`"message_id":"3f2504e0-4f89-11d3-9a0c-0305e82c3828"`,
		} {
			assert.Contains(t, text, field)
		}
		for _, forbidden := range []string{
			"conversation_id", "attachment_id", "3f2504e0-4f89-11d3-9a0c-0305e82c3829",
			"3f2504e0-4f89-11d3-9a0c-0305e82c3830", "hostile", "https://", "cdn.v6im.example",
		} {
			assert.NotContains(t, text, forbidden)
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	req := &service.CompletionRequest{
		MessageID:      "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
		ConversationID: "3f2504e0-4f89-11d3-9a0c-0305e82c3829",
	}
	att := service.MediaAttachment{
		ID:       "3f2504e0-4f89-11d3-9a0c-0305e82c3830",
		Type:     "image",
		MimeType: "image/png",
		Filename: "foto.png",
		URL:      "https://cdn.v6im.example/foto.png?sig=v6im_signed_query",
	}
	LogAttachmentDegraded(req, att, ReasonUnsupportedMedia)
	req.MessageID = "https://cdn.v6im.example/?sig=hostile"
	LogAttachmentDegraded(req, att, "hostile_reason")
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: FAIL to build with undefined symbols (package `mediamap` has only this test file).

### Task 2: Teste de golden files do wire custom (Chat e Responses)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/golden_wire_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestWireGolden$' -count=1` — expected to FAIL with `"golden ausente: gere com -update antes da extração"` (arquivo criado pela Task 3). O teste vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewProvider`, `Provider.Complete`, `service.CompletionRequest/Message/MediaAttachment`, `entity.CustomAPIStyleResponses`, `media.MaxMediaBytes` (todos existentes).
- Produces: `TestWireGolden` e a flag `-update` que regenera `testdata/wire_golden.json` (Task 3).

- [ ] **Step 1: Write the test file**

```go
package openai

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/media"
)

var updateWireGolden = flag.Bool("update", false, "regenerate testdata/wire_golden.json")

const (
	wireGoldenFile      = "testdata/wire_golden.json"
	wireGoldenMessageID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"

	wireGoldenChatOK      = `{"id":"chatcmpl-golden","object":"chat.completion","created":1,"model":"golden-model","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	wireGoldenResponsesOK = `{"id":"resp-golden","model":"golden-model","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
)

var (
	wireGoldenPNG = []byte("\x89PNG\r\n\x1a\ngolden-png")
	wireGoldenWAV = []byte("RIFF\x18\x00\x00\x00WAVEgolden")
	wireGoldenPDF = []byte("%PDF-1.4\ngolden-pdf\n")
)

type wireGoldenScenario struct {
	message    service.Message
	wantPosts  int
	wantGets   int
	retryFirst bool
}

func wireGoldenScenarioByName(t *testing.T, name string, url func(string) string) wireGoldenScenario {
	t.Helper()
	image := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: url("/foto.png")}
	audio := service.MediaAttachment{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: url("/audio.wav")}
	doc := service.MediaAttachment{Type: "document", MimeType: "application/pdf", Filename: "doc.pdf", URL: url("/doc.pdf")}
	tooLarge := service.MediaAttachment{Type: "document", MimeType: "application/pdf", Filename: "grande.pdf", URL: url("/doc.pdf"), SizeBytes: media.MaxMediaBytes + 1}
	invalid := service.MediaAttachment{Type: "document", MimeType: "application/pdf", Filename: "invalido.pdf", URL: "ftp://example.invalid/doc.pdf"}
	switch name {
	case "texto_vazio":
		return wireGoldenScenario{message: service.Message{Role: "user", Content: ""}, wantPosts: 1}
	case "caracteres_escapados":
		return wireGoldenScenario{message: service.Message{Role: "user", Content: "ele disse \"olá\" e \\ barra <tag> & 漢字 🎧\nlinha2\ttab"}, wantPosts: 1}
	case "midia_isolada":
		return wireGoldenScenario{message: service.Message{Role: "user", Attachments: []service.MediaAttachment{image}}, wantPosts: 1, wantGets: 1}
	case "partes_mistas":
		return wireGoldenScenario{message: service.Message{Role: "user", Content: "olha os anexos", Attachments: []service.MediaAttachment{image, audio, doc}}, wantPosts: 1, wantGets: 3}
	case "degradacao_parcial":
		return wireGoldenScenario{message: service.Message{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{invalid, image, tooLarge}}, wantPosts: 1, wantGets: 1}
	case "retry":
		return wireGoldenScenario{message: service.Message{Role: "user", Content: "olha", Attachments: []service.MediaAttachment{image, tooLarge}}, wantPosts: 2, wantGets: 1, retryFirst: true}
	default:
		t.Fatalf("cenário desconhecido: %s", name)
		return wireGoldenScenario{}
	}
}

func wireGoldenCapture(t *testing.T, style, name string) string {
	t.Helper()
	var mu sync.Mutex
	gets := 0
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gets++
		mu.Unlock()
		switch r.URL.Path {
		case "/foto.png":
			_, _ = w.Write(wireGoldenPNG)
		case "/audio.wav":
			_, _ = w.Write(wireGoldenWAV)
		case "/doc.pdf":
			_, _ = w.Write(wireGoldenPDF)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(mediaSrv.Close)
	sc := wireGoldenScenarioByName(t, name, func(path string) string { return mediaSrv.URL + path })

	var postMu sync.Mutex
	var bodies []string
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		postMu.Lock()
		bodies = append(bodies, string(raw))
		attempt := len(bodies)
		postMu.Unlock()
		if sc.retryFirst && attempt == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"golden-reject"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/responses") {
			_, _ = w.Write([]byte(wireGoldenResponsesOK))
		} else {
			_, _ = w.Write([]byte(wireGoldenChatOK))
		}
	}))
	t.Cleanup(apiSrv.Close)

	p := NewProvider(&ProviderConfig{
		APIKey:              "sk-golden-key",
		BaseURL:             apiSrv.URL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		CustomAPIStyle:      style,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	_, err := p.Complete(ctx, &service.CompletionRequest{
		Model:       "golden-model",
		MessageID:   wireGoldenMessageID,
		Messages:    []service.Message{sc.message},
		MaxTokens:   32,
		Temperature: 0.5,
	})
	require.NoError(t, err)

	postMu.Lock()
	defer postMu.Unlock()
	require.Len(t, bodies, sc.wantPosts, "POSTs do cenário %s", name)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, sc.wantGets, gets, "GETs do cenário %s", name)
	return bodies[len(bodies)-1]
}

func TestWireGolden(t *testing.T) {
	got := map[string]string{}
	for _, style := range []struct{ key, style string }{
		{"chat", ""},
		{"responses", entity.CustomAPIStyleResponses},
	} {
		for _, name := range []string{"texto_vazio", "caracteres_escapados", "midia_isolada", "partes_mistas", "degradacao_parcial", "retry"} {
			got[style.key+"/"+name] = wireGoldenCapture(t, style.style, name)
		}
	}
	if *updateWireGolden {
		raw, err := json.MarshalIndent(got, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(wireGoldenFile), 0o755))
		require.NoError(t, os.WriteFile(wireGoldenFile, append(raw, '\n'), 0o600))
	}
	raw, err := os.ReadFile(wireGoldenFile)
	require.NoError(t, err, "golden ausente: gere com -update antes da extração")
	var want map[string]string
	require.NoError(t, json.Unmarshal(raw, &want))
	require.Len(t, want, len(got))
	for key, body := range got {
		assert.Equal(t, want[key], body, "corpo HTTP congelado diverge: %s", key)
	}
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai -run '^TestWireGolden$' -count=1`
Expected: FAIL — `golden ausente: gere com -update antes da extração`.

## Phase 2: Golden congelado e vocabulário

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 3: Congelar golden files antes da extração

**Depends on:** [2]

**Files:**
- Create: `internal/adapters/ai/openai/testdata/wire_golden.json` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestWireGolden$' -count=1 -update` (gera o arquivo) e depois `go test ./internal/adapters/ai/openai -run '^TestWireGolden$' -count=1` — expected PASS. O arquivo gerado contém exatamente 12 chaves (`chat/*` e `responses/*`) com os corpos HTTP compactos do código **pré-extração**.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `TestWireGolden` + `-update` da Task 2.
- Produces: `testdata/wire_golden.json`, referência byte-a-byte para todas as tasks de extração.

- [ ] **Step 1: Confirmar que o código está pré-extração**

`git diff --stat` não pode mostrar alterações em `internal/adapters/ai/openai/*.go` nem em `internal/adapters/ai/mediamap/`.

- [ ] **Step 2: Gerar o golden**

Run: `go test ./internal/adapters/ai/openai -run '^TestWireGolden$' -count=1 -update`
Expected: PASS e criação de `internal/adapters/ai/openai/testdata/wire_golden.json`.

- [ ] **Step 3: Verificar leitura sem `-update`**

Run: `go test ./internal/adapters/ai/openai -run '^TestWireGolden$' -count=1`
Expected: PASS.

- [ ] **Step 4: Conferir o conteúdo (sem editar)**

`Get-Content internal/adapters/ai/openai/testdata/wire_golden.json` — 12 chaves, corpos compactos, sem URL do servidor de teste (`127.0.0.1`) e sem credencial. **Não rodar `-update` novamente após a Task 3.**

### Task 4: Implementar vocabulário/notas/log do mediamap

**Depends on:** [1]

**Files:**
- Create: `internal/adapters/ai/mediamap/degrade.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: tests da Task 1.
- Produces: `Reason*`, `IsClosedDegradeReason`, `DegradeReasonDetail`, `InputKind`, `AttachmentNote`, `CombineTextNotes`, `LogAttachmentDegraded`, `logMessageIDField`.

- [ ] **Step 1: Write `degrade.go`** (código movido de `openai/input_media.go:16–52,79–156` e `openai/client.go:519–527`, exportado e com `ReasonUnsupportedMedia`)

```go
package mediamap

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

// Closed degradation vocabulary (R4): the only reason values allowed in notes
// and in the ai_attachment_degraded log. Anything outside this set is omitted
// from logs and described generically in notes, so a hostile type/MIME/reason
// can never leak (R9).
const (
	ReasonInvalidURL       = "invalid_url"
	ReasonTooLarge         = "too_large"
	ReasonEmptyDownload    = "empty_download"
	ReasonFetchFailed      = "fetch_failed"
	ReasonProviderRejected = "provider_rejected"
	ReasonUnsupportedMedia = "unsupported_media"
)

// InputKind normalizes the attachment kind: a canonical declared type
// (image, audio, video, document) is preserved, an empty type is derived from
// the normalized MIME, and an explicitly unknown type stays unsupported ("")
// instead of being guessed as a document.
func InputKind(att service.MediaAttachment) string {
	switch kind := strings.ToLower(strings.TrimSpace(att.Type)); kind {
	case "image", "audio", "video", "document":
		return kind
	case "":
		return media.TypeForMIME(att.MimeType, "")
	default:
		return ""
	}
}

// AttachmentNote builds the degradation note for one attachment: safe kind,
// sanitized filename and the closed-reason detail. It never carries the URL,
// the raw type/MIME, local ids or byte counts (R9).
func AttachmentNote(att service.MediaAttachment, reason string) string {
	name := media.SafeFilename(att.Filename)
	if name == "" {
		name = "anexo"
	}
	kind := InputKind(att)
	if kind == "" {
		kind = "desconhecido"
	}
	return fmt.Sprintf("[Anexo %s %q não enviado ao modelo: %s.]", kind, name, DegradeReasonDetail(reason))
}

// DegradeReasonDetail maps a closed reason to a human-readable, URL-free
// detail. An unrecognized reason falls back to a generic label so hostile
// input cannot inject text into the note.
func DegradeReasonDetail(reason string) string {
	switch reason {
	case ReasonInvalidURL:
		return "URL inválida"
	case ReasonTooLarge:
		return "tamanho acima do limite"
	case ReasonEmptyDownload:
		return "arquivo vazio"
	case ReasonFetchFailed:
		return "falha ao obter o arquivo"
	case ReasonProviderRejected:
		return "o provedor rejeitou a solicitação com mídia"
	case ReasonUnsupportedMedia:
		return "tipo não suportado pelo provedor"
	default:
		return "anexo não suportado"
	}
}

// CombineTextNotes joins the message text with degradation notes by LF: the
// text is preserved verbatim (no trim), empty pieces are dropped, so the
// result never starts with an empty line.
func CombineTextNotes(text string, notes []string) string {
	items := make([]string, 0, len(notes)+1)
	if text != "" {
		items = append(items, text)
	}
	for _, note := range notes {
		if note != "" {
			items = append(items, note)
		}
	}
	return strings.Join(items, "\n")
}

// LogAttachmentDegraded emits ai_attachment_degraded with only closed fields:
// the safe type, the closed reason and the canonical message_id from
// logMessageIDField. conversation_id and attachment_id never enter an adapter
// log (R9 revision 2); a non-canonical type or reason is omitted rather than
// sanitized into a new value, so nothing hostile is ever logged.
func LogAttachmentDegraded(req *service.CompletionRequest, att service.MediaAttachment, reason string) {
	fields := logMessageIDField(req.MessageID)
	if kind := InputKind(att); kind != "" {
		fields = append(fields, zap.String("type", kind))
	}
	if IsClosedDegradeReason(reason) {
		fields = append(fields, zap.String("reason", reason))
	}
	logger.Warn("ai_attachment_degraded", fields...)
}

// IsClosedDegradeReason reports whether reason belongs to the closed R4
// vocabulary. Only these values may reach the ai_attachment_degraded log.
func IsClosedDegradeReason(reason string) bool {
	switch reason {
	case ReasonInvalidURL, ReasonTooLarge, ReasonEmptyDownload,
		ReasonFetchFailed, ReasonProviderRejected, ReasonUnsupportedMedia:
		return true
	default:
		return false
	}
}

// logMessageIDField exposes a message id as a correlation log field only when
// it is already a canonical lowercase UUID; anything else is dropped (R9).
func logMessageIDField(raw string) []zap.Field {
	id, err := uuid.Parse(raw)
	if err != nil || id.String() != raw {
		return nil
	}
	return []zap.Field{zap.String("message_id", raw)}
}
```

- [ ] **Step 2: Run the tests**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: PASS.

## Phase 3: Fetch — teste

> **Execution:** non-blocking — level 3 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 5: Testes do fetch com orçamento e egress

**Depends on:** [4]

**Files:**
- Create: `internal/adapters/ai/mediamap/fetch_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected to FAIL (undefined: `FetchWithBudget`). The red test is this task's deliverable.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Reason*` da Task 4.
- Produces: matriz de comportamento de `FetchWithBudget` (Task 6).

- [ ] **Step 1: Write the test file** (matriz portada de `openai/input_media_test.go:94–192` com `egress.Policy` explícito e sem `Provider`)

```go
package mediamap

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
)

type fetchTestServer struct {
	mu     sync.Mutex
	gets   int
	method string
	auth   bool
	status int
	body   []byte
	srv    *httptest.Server
}

func newFetchTestServer(status int, body []byte) *fetchTestServer {
	s := &fetchTestServer{status: status, body: body}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.gets++
		s.method = r.Method
		_, s.auth = r.Header["Authorization"]
		s.mu.Unlock()
		if s.status != http.StatusOK {
			w.WriteHeader(s.status)
		}
		_, _ = w.Write(s.body)
	}))
	return s
}

func (s *fetchTestServer) close() { s.srv.Close() }

func (s *fetchTestServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

func (s *fetchTestServer) sawAuth() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auth
}

func (s *fetchTestServer) host() string { return strings.TrimPrefix(s.srv.URL, "http://") }

func fetchTestCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestFetchWithBudget(t *testing.T) {
	const payload = "01234567"
	balance := len(payload)
	newAtt := func(url string) service.MediaAttachment {
		return service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "a.png", URL: url}
	}
	allow := egress.Policy{AllowLocal: true}
	deny := egress.Policy{AllowLocal: false}

	srv := newFetchTestServer(http.StatusOK, []byte(payload))
	defer srv.close()
	ctx := fetchTestCtx(t)

	t.Run("url_invalida_sem_get", func(t *testing.T) {
		for _, raw := range []string{
			"http://v6im_user:v6im_pass@" + srv.host() + "/a.png",
			"http:///sem-host.png",
			"http://" + srv.host() + "/a.png#v6im_fragment",
			"ftp://" + srv.host() + "/a.png",
		} {
			data, reason := FetchWithBudget(ctx, newAtt(raw), balance, allow)
			assert.Empty(t, data, raw)
			assert.Equal(t, ReasonInvalidURL, reason, raw)
		}
	})
	assert.Zero(t, srv.count(), "URL inválida não pode chegar ao servidor")

	t.Run("loopback_negado_sem_get", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		data, reason := FetchWithBudget(fetchTestCtx(t), newAtt(s.srv.URL+"/a.png"), balance, deny)
		assert.Empty(t, data)
		assert.Equal(t, ReasonFetchFailed, reason)
		assert.Zero(t, s.count(), "AllowLocal=false bloqueia o dial antes do GET")
	})

	t.Run("allow_local_sem_credencial", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		data, reason := FetchWithBudget(fetchTestCtx(t), newAtt(s.srv.URL+"/a.png"), balance, allow)
		assert.Equal(t, payload, string(data))
		assert.Empty(t, reason)
		assert.Equal(t, 1, s.count())
		assert.Equal(t, http.MethodGet, s.method)
		assert.False(t, s.sawAuth(), "o download não envia credencial")
	})

	t.Run("nao_encontrado", func(t *testing.T) {
		s := newFetchTestServer(http.StatusNotFound, []byte("corpo"))
		defer s.close()
		data, reason := FetchWithBudget(ctx, newAtt(s.srv.URL+"/a.png"), balance, allow)
		assert.Empty(t, data)
		assert.Equal(t, ReasonFetchFailed, reason)
	})

	t.Run("download_vazio", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, nil)
		defer s.close()
		data, reason := FetchWithBudget(ctx, newAtt(s.srv.URL+"/a.png"), balance, allow)
		assert.Empty(t, data)
		assert.Equal(t, ReasonEmptyDownload, reason)
	})

	t.Run("declarado_acima_do_teto_sem_get", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		att := newAtt(s.srv.URL + "/a.png")
		att.SizeBytes = media.MaxMediaBytes + 1
		data, reason := FetchWithBudget(ctx, att, int(media.MaxMediaBytes), allow)
		assert.Empty(t, data)
		assert.Equal(t, ReasonTooLarge, reason)
		assert.Zero(t, s.count(), "SizeBytes acima do teto não faz GET")
	})

	t.Run("declarado_acima_do_saldo_sem_get", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		att := newAtt(s.srv.URL + "/a.png")
		att.SizeBytes = int64(balance + 1)
		data, reason := FetchWithBudget(ctx, att, balance, allow)
		assert.Empty(t, data)
		assert.Equal(t, ReasonTooLarge, reason)
		assert.Zero(t, s.count())
	})

	t.Run("real_acima_do_saldo_pos_get", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		data, reason := FetchWithBudget(ctx, newAtt(s.srv.URL+"/a.png"), balance-1, allow)
		assert.Empty(t, data)
		assert.Equal(t, ReasonTooLarge, reason)
		assert.Equal(t, 1, s.count())
	})

	t.Run("saldo_exato", func(t *testing.T) {
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		att := newAtt(s.srv.URL + "/a.png")
		att.SizeBytes = int64(balance)
		data, reason := FetchWithBudget(ctx, att, balance, allow)
		require.NoError(t, nil)
		assert.Equal(t, payload, string(data))
		assert.Empty(t, reason)
	})

	t.Run("ctx_cancelado", func(t *testing.T) {
		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		s := newFetchTestServer(http.StatusOK, []byte(payload))
		defer s.close()
		_, reason := FetchWithBudget(cctx, newAtt(s.srv.URL+"/a.png"), balance, allow)
		assert.NotEmpty(t, reason)
	})
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: FAIL to build — undefined `FetchWithBudget`.

## Phase 4: Fetch — implementação

> **Execution:** non-blocking — level 4 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 6: Implementar `FetchWithBudget`

**Depends on:** [5]

**Files:**
- Create: `internal/adapters/ai/mediamap/fetch.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Reason*` da Task 4, `validMediaURL` (movido de `openai/input_media.go:28–37`).
- Produces: `FetchWithBudget(ctx, att, remaining, policy) (data []byte, reason string)` (Task 12 e delegates).

- [ ] **Step 1: Write `fetch.go`** (semântica idêntica a `fetchAttachmentMedia`, `input_media.go:59–77`, com `policy` como parâmetro)

```go
package mediamap

import (
	"context"
	"net/url"
	"strings"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
)

// validMediaURL reports whether raw is syntactically fetchable as media: no
// surrounding whitespace, http/https scheme, hostname present, no embedded
// credentials and no fragment. Network policy (loopback, redirects) belongs to
// the egress layer, not to this syntactic gate.
func validMediaURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && raw == strings.TrimSpace(raw) &&
		(u.Scheme == "http" || u.Scheme == "https") &&
		u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

// FetchWithBudget downloads one input attachment through policy. The second
// return value is the closed degradation reason, empty on success. The
// declared SizeBytes is checked against the media cap and the remaining
// budget before any GET; the real size is checked after the download.
func FetchWithBudget(ctx context.Context, att service.MediaAttachment, remaining int, policy egress.Policy) ([]byte, string) {
	if !validMediaURL(att.URL) {
		return nil, ReasonInvalidURL
	}
	if att.SizeBytes > 0 && (att.SizeBytes > media.MaxMediaBytes || att.SizeBytes > int64(remaining)) {
		return nil, ReasonTooLarge
	}
	data, _, err := media.FetchMediaWithPolicy(ctx, att.URL, att.Filename, policy)
	if err != nil {
		return nil, media.ErrorReason(err)
	}
	if len(data) == 0 {
		return nil, ReasonEmptyDownload
	}
	if len(data) > remaining {
		return nil, ReasonTooLarge
	}
	return data, ""
}
```

- [ ] **Step 2: Run the tests**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: PASS.

## Phase 5: Helpers inline — teste

> **Execution:** non-blocking — level 5 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 7: Testes dos helpers inline

**Depends on:** [6]

**Files:**
- Create: `internal/adapters/ai/mediamap/inline_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected to FAIL (undefined: `ResolveInlineMIME`, `InlineDataURL`, `InlineAudioFormat`, `InlineFilename`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nothing novo.
- Produces: matriz dos helpers de entrada (Task 8).

- [ ] **Step 1: Write the test file** (matriz portada de `openai/inline_media_test.go`, com os nomes exportados)

```go
package mediamap

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/msgfy/linktor/internal/application/service"
)

func TestResolveInlineMIME(t *testing.T) {
	pngBytes := []byte("\x89PNG\r\n\x1a\npngdata")
	wavBytes := []byte("RIFF\x24\x00\x00\x00WAVEfmt data")
	pdfBytes := []byte("%PDF-1.4\ninline-media-pdf\n")
	zipBytes := []byte("PK\x03\x04zipdata")
	undetectable := make([]byte, 32)

	cases := []struct {
		name string
		att  service.MediaAttachment
		data []byte
		want string
	}{
		{"declarado_caixa_parameters", service.MediaAttachment{MimeType: " Image/PNG; charset=binary "}, pngBytes, "image/png"},
		{"declarado_alias_mp3", service.MediaAttachment{MimeType: "AUDIO/MP3; charset=binary"}, nil, "audio/mpeg"},
		{"declarado_alias_x_wav", service.MediaAttachment{MimeType: "audio/x-wav"}, nil, "audio/wav"},
		{"declarado_alias_jpg", service.MediaAttachment{MimeType: "image/jpg"}, nil, "image/jpeg"},
		{"declarado_fora_whitelist", service.MediaAttachment{MimeType: "text/html; charset=utf-8"}, pngBytes, "text/html"},
		{"declarado_octet_stream_vence", service.MediaAttachment{MimeType: "application/octet-stream"}, pdfBytes, "application/octet-stream"},
		{"declarado_vence_deteccao", service.MediaAttachment{MimeType: "image/jpeg"}, pngBytes, "image/jpeg"},
		{"vazio_detecta_png", service.MediaAttachment{}, pngBytes, "image/png"},
		{"vazio_detecta_wav", service.MediaAttachment{}, wavBytes, "audio/wav"},
		{"vazio_detecta_pdf", service.MediaAttachment{}, pdfBytes, "application/pdf"},
		{"vazio_detecta_zip", service.MediaAttachment{}, zipBytes, "application/zip"},
		{"vazio_indetectavel", service.MediaAttachment{}, undetectable, "application/octet-stream"},
		{"vazio_sem_bytes", service.MediaAttachment{}, nil, "application/octet-stream"},
		{"espacos_detecta", service.MediaAttachment{MimeType: "   "}, wavBytes, "audio/wav"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ResolveInlineMIME(tc.att, tc.data))
		})
	}
}

func TestInlineDataURL(t *testing.T) {
	payload62 := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	cases := []struct {
		name     string
		mimeType string
		data     []byte
		want     string
	}{
		{"exata", "image/png", []byte("abc"), "data:image/png;base64,YWJj"},
		{"normaliza_mime", " Image/PNG; charset=binary ", []byte("abc"), "data:image/png;base64,YWJj"},
		{"alias_wav", "audio/x-wav", []byte("abc"), "data:audio/wav;base64,YWJj"},
		{"mime_vazio", "", []byte("abc"), "data:application/octet-stream;base64,YWJj"},
		{"mime_espacos", "   ", []byte("abc"), "data:application/octet-stream;base64,YWJj"},
		{"padding_62_bytes", "image/png", payload62, "data:image/png;base64,MDEyMzQ1Njc4OWFiY2RlZmdoaWprbG1ub3BxcnN0dXZ3eHl6QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVo="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := InlineDataURL(tc.mimeType, tc.data)
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, "\n")
			assert.NotContains(t, got, "\r")
		})
	}
}

func TestInlineAudioFormat(t *testing.T) {
	cases := []struct{ name, mimeType, want string }{
		{"wav", "audio/wav", "wav"},
		{"x_wav", "audio/x-wav", "wav"},
		{"mpeg", "audio/mpeg", "mp3"},
		{"mp3", "audio/mp3", "mp3"},
		{"ogg", "audio/ogg", "ogg"},
		{"opus", "audio/opus", "opus"},
		{"mp4", "audio/mp4", "mp4"},
		{"webm", "audio/webm", "webm"},
		{"wav_caixa_parameters", "Audio/Wav; codecs=PCM", "wav"},
		{"vazio", "", "bin"},
		{"octet_stream", "application/octet-stream", "bin"},
		{"fora_audio", "image/png", "bin"},
		{"audio_sem_subtipo", "audio/", "bin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, InlineAudioFormat(tc.mimeType))
		})
	}
}

func TestInlineFilename(t *testing.T) {
	cases := []struct {
		name     string
		att      service.MediaAttachment
		mimeType string
		want     string
	}{
		{"sanitiza_path", service.MediaAttachment{Filename: "a/b.pdf"}, "application/pdf", "a_b.pdf"},
		{"sanitiza_aspas", service.MediaAttachment{Filename: `rel"atorio.pdf`}, "application/pdf", "rel_atorio.pdf"},
		{"sanitiza_controls", service.MediaAttachment{Filename: "a\r\nb.pdf"}, "application/pdf", "a__b.pdf"},
		{"sanitiza_apostrofo", service.MediaAttachment{Filename: "O'Brien.pdf"}, "application/pdf", "O_Brien.pdf"},
		{"nome_utilizavel", service.MediaAttachment{Filename: " foto.png "}, "image/png", "foto.png"},
		{"fallback_pdf", service.MediaAttachment{}, "application/pdf", "document.pdf"},
		{"fallback_pdf_normalizado", service.MediaAttachment{Filename: " .. "}, "Application/PDF; charset=binary", "document.pdf"},
		{"fallback_bin_octet_stream", service.MediaAttachment{}, "application/octet-stream", "document.bin"},
		{"fallback_bin_zip", service.MediaAttachment{Filename: "\r\n"}, "application/zip", "document.bin"},
		{"fallback_bin_mime_vazio", service.MediaAttachment{Filename: ""}, "", "document.bin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := InlineFilename(tc.att, tc.mimeType)
			assert.Equal(t, tc.want, got)
			for _, bad := range []string{"/", `\`, `"`, "'", "\r", "\n"} {
				assert.NotContains(t, got, bad)
			}
		})
	}
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: FAIL to build — undefined helpers.

## Phase 6: Helpers inline — implementação

> **Execution:** non-blocking — level 6 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 8: Implementar helpers inline do mediamap

**Depends on:** [7]

**Files:**
- Create: `internal/adapters/ai/mediamap/inline.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: tests da Task 7.
- Produces: `ResolveInlineMIME`, `InlineDataURL`, `InlineAudioFormat`, `InlineFilename` (Tasks 12, 17, 21 e P1–P5).

- [ ] **Step 1: Write `inline.go`** (movido como está de `openai/inline_media.go:11–63`, nomes exportados; **não** usar `media.ResolveInlineMIME` — S2)

```go
package mediamap

import (
	"encoding/base64"
	"strings"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

// inlineOctetStreamMIME é o fallback quando o anexo não declara MIME e os
// bytes não são detectáveis.
const inlineOctetStreamMIME = "application/octet-stream"

// ResolveInlineMIME devolve o MIME declarado normalizado quando não vazio,
// inclusive application/octet-stream ou valor fora de whitelist. Declarado
// vazio tenta detectar dos bytes e cai para application/octet-stream. Nunca
// recusa o anexo.
func ResolveInlineMIME(att service.MediaAttachment, data []byte) string {
	if declared := media.NormalizeMIME(att.MimeType); declared != "" {
		return declared
	}
	if detected, ok := media.DetectMIME(data); ok {
		return detected
	}
	return inlineOctetStreamMIME
}

// InlineDataURL monta o data URL com base64 padrão canônico (sem quebras de
// linha); MIME normalizado vazio cai para application/octet-stream.
func InlineDataURL(mimeType string, data []byte) string {
	mimeType = media.NormalizeMIME(mimeType)
	if mimeType == "" {
		mimeType = inlineOctetStreamMIME
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// InlineAudioFormat mapeia o MIME para o campo format do input_audio do Chat
// Completions: wav/mp3 canônicos colapsam, outros audio/<subtipo> preservam o
// subtipo e qualquer outro valor vira "bin".
func InlineAudioFormat(mimeType string) string {
	m := media.NormalizeMIME(mimeType)
	switch m {
	case "audio/wav":
		return "wav"
	case "audio/mpeg":
		return "mp3"
	}
	if sub, ok := strings.CutPrefix(m, "audio/"); ok && sub != "" {
		return sub
	}
	return "bin"
}

// InlineFilename devolve o filename sanitizado; sem nome utilizável usa
// "document" mais a extensão derivada do MIME.
func InlineFilename(att service.MediaAttachment, mimeType string) string {
	if name := media.SafeFilename(att.Filename); name != "" {
		return name
	}
	return "document" + media.ExtensionForMIME(mimeType)
}
```

- [ ] **Step 2: Run the tests**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: PASS.

## Phase 7: ChatPart — teste

> **Execution:** non-blocking — level 7 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 9: Testes do `ChatPart` e seu marshaler

**Depends on:** [8]

**Files:**
- Create: `internal/adapters/ai/mediamap/chatpart_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected to FAIL (undefined: `ChatPart`, `ImageURL`, `InputAudio`, `File`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Produces: contrato JSON do `ChatPart` (Task 10).

- [ ] **Step 1: Write the test file**

```go
package mediamap

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func marshalPart(t *testing.T, part ChatPart) map[string]any {
	t.Helper()
	raw, err := json.Marshal(part)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(raw, &got), string(raw))
	return got
}

func TestChatPartMarshal(t *testing.T) {
	t.Run("text_preserva_vazio", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "text", Text: ""})
		assert.Equal(t, map[string]any{"type": "text", "text": ""}, got)
	})

	t.Run("text_com_valor", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "text", Text: "olá \"x\"\n"})
		assert.Equal(t, map[string]any{"type": "text", "text": "olá \"x\"\n"}, got)
	})

	t.Run("image_url", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/png;base64,YWJj"}})
		assert.Equal(t, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": "data:image/png;base64,YWJj"},
		}, got)
	})

	t.Run("input_audio", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "input_audio", InputAudio: &InputAudio{Data: "YWJj", Format: "wav"}})
		assert.Equal(t, map[string]any{
			"type":        "input_audio",
			"input_audio": map[string]any{"data": "YWJj", "format": "wav"},
		}, got)
	})

	t.Run("file_com_nome", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "file", File: &File{FileData: "data:application/pdf;base64,YWJj", Filename: "doc.pdf"}})
		assert.Equal(t, map[string]any{
			"type": "file",
			"file": map[string]any{"file_data": "data:application/pdf;base64,YWJj", "filename": "doc.pdf"},
		}, got)
	})

	t.Run("file_sem_nome_omite_filename", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "file", File: &File{FileData: "data:application/octet-stream;base64,YWJj"}})
		assert.Equal(t, map[string]any{
			"type": "file",
			"file": map[string]any{"file_data": "data:application/octet-stream;base64,YWJj"},
		}, got)
	})

	t.Run("parte_de_midia_omite_text", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "image_url", ImageURL: &ImageURL{URL: "u"}})
		_, hasText := got["text"]
		assert.False(t, hasText, "partes de mídia não carregam a chave text")
	})

	t.Run("text_nao_vazio_em_outro_tipo_aparece", func(t *testing.T) {
		got := marshalPart(t, ChatPart{Type: "image_url", Text: "x", ImageURL: &ImageURL{URL: "u"}})
		assert.Equal(t, map[string]any{
			"type":      "image_url",
			"text":      "x",
			"image_url": map[string]any{"url": "u"},
		}, got)
	})

	t.Run("slice_com_texto_vazio", func(t *testing.T) {
		raw, err := json.Marshal([]ChatPart{{Type: "text", Text: ""}})
		require.NoError(t, err)
		assert.JSONEq(t, `[{"type":"text","text":""}]`, string(raw))
	})
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: FAIL to build — undefined `ChatPart`.

## Phase 8: ChatPart — implementação

> **Execution:** non-blocking — level 8 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 10: Implementar `ChatPart`

**Depends on:** [9]

**Files:**
- Create: `internal/adapters/ai/mediamap/chatpart.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: tests da Task 9.
- Produces: `ChatPart`, `ImageURL`, `InputAudio`, `File`, `ChatPart.MarshalJSON` (Task 12, 18 e P1/P2/P5).

- [ ] **Step 1: Write `chatpart.go`** (código movido como está de `openai/custom_types.go:56–95`, renomeado; o marshaler de Responses **não** entra aqui — S3)

```go
package mediamap

import "encoding/json"

// ChatPart is one part of a Chat Completions content array (R4). Text is
// present on the text part (even empty) and omitted from media parts; the
// media fields appear only on their own part.
type ChatPart struct {
	Type       string      `json:"type"`
	Text       string      `json:"text"`
	ImageURL   *ImageURL   `json:"image_url,omitempty"`
	InputAudio *InputAudio `json:"input_audio,omitempty"`
	File       *File       `json:"file,omitempty"`
}

// MarshalJSON drops an empty text from the media parts: only the text part
// carries text, and there the key is always present, even empty. The outer
// *string shadows the embedded Text field: nil omits the key, a non-nil
// pointer emits it even when empty.
func (p ChatPart) MarshalJSON() ([]byte, error) {
	type chatPartAlias ChatPart
	wire := struct {
		chatPartAlias
		Text *string `json:"text,omitempty"`
	}{chatPartAlias: chatPartAlias(p)}
	if p.Type == "text" || p.Text != "" {
		wire.Text = &p.Text
	}
	return json.Marshal(wire)
}

type ImageURL struct {
	URL string `json:"url"`
}

type InputAudio struct {
	Data   string `json:"data"`
	Format string `json:"format"`
}

type File struct {
	FileData string `json:"file_data"`
	Filename string `json:"filename,omitempty"`
}
```

- [ ] **Step 2: Run the tests**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: PASS.

## Phase 9: Preparação — teste

> **Execution:** non-blocking — level 9 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 11: Testes do contrato de preparação (`Prepare`, `PrepareChatMessage`, predicados)

**Depends on:** [10]

**Files:**
- Create: `internal/adapters/ai/mediamap/prepare_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected to FAIL (undefined: `Budget`, `NewBudget`, `Supports`, `SupportsAll`, `SupportsAnthropic`, `SupportsOllama`, `Prepare`, `PrepareChatMessage`, `ChatContentParts`, `BuildChatAttachment`, `RetryAttachmentNote`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ChatPart` (Task 10), `FetchWithBudget` (Task 6), helpers (Task 8), vocabulário (Task 4).
- Produces: matriz de ordem/saldo/contagem/cancelamento/Supports (Task 12).

- [ ] **Step 1: Write the test file**

```go
package mediamap

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
)

var (
	preparePNG = []byte("\x89PNG\r\n\x1a\nprepare-png")
	prepareWAV = []byte("RIFF\x18\x00\x00\x00WAVEprepare")
)

func prepareTestServer(t *testing.T, payloads map[string][]byte) (string, func() int) {
	t.Helper()
	var mu sync.Mutex
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gets++
		mu.Unlock()
		body, ok := payloads[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() int {
		mu.Lock()
		defer mu.Unlock()
		return gets
	}
}

func prepareAtt(base, path, kind, mime, name string) service.MediaAttachment {
	return service.MediaAttachment{Type: kind, MimeType: mime, Filename: name, URL: base + path}
}

func TestSupportsPredicates(t *testing.T) {
	t.Run("all", func(t *testing.T) {
		for _, k := range []string{"image", "audio", "video", "document", ""} {
			for _, m := range []string{"", "image/png", "application/pdf", "text/html", "video/mp4"} {
				assert.True(t, SupportsAll(k, m))
			}
		}
	})
	t.Run("anthropic", func(t *testing.T) {
		for _, m := range []string{"image/jpeg", "image/png", "image/gif", "image/webp"} {
			assert.True(t, SupportsAnthropic("image", m), m)
		}
		for _, tc := range [][2]string{
			{"image", "image/bmp"}, {"image", "image/svg+xml"}, {"image", ""},
			{"document", "application/pdf"}, {"document", "text/plain"},
			{"audio", "audio/wav"}, {"video", "video/mp4"}, {"", "image/png"}, {"", ""},
		} {
			want := tc[0] == "document" && tc[1] == "application/pdf"
			assert.Equal(t, want, SupportsAnthropic(tc[0], tc[1]), "%v", tc)
		}
	})
	t.Run("ollama", func(t *testing.T) {
		assert.True(t, SupportsOllama("image", "image/png"))
		assert.True(t, SupportsOllama("image", ""))
		assert.False(t, SupportsOllama("audio", "audio/wav"))
		assert.False(t, SupportsOllama("document", "application/pdf"))
		assert.False(t, SupportsOllama("video", "video/mp4"))
		assert.False(t, SupportsOllama("", ""))
	})
}

func TestPrepareChatMessageOrderAndBudget(t *testing.T) {
	pngA := []byte("\x89PNG\r\n\x1a\nprepare-a")
	pngB := []byte("\x89PNG\r\n\x1a\nprepare-b")
	base, gets := prepareTestServer(t, map[string][]byte{
		"/a.png": pngA,
		"/b.png": pngB,
		"/c.wav": prepareWAV,
	})
	req := &service.CompletionRequest{}
	atts := []service.MediaAttachment{
		prepareAtt(base, "/a.png", "image", "image/png", "a.png"),
		prepareAtt(base, "/b.png", "image", "image/png", "b.png"),
		prepareAtt(base, "/c.wav", "audio", "audio/wav", "c.wav"),
	}
	budget := NewBudget()
	require.Equal(t, media.MaxMediaBytes, budget.Remaining)
	prepared, err := PrepareChatMessage(context.Background(), req, atts, budget, egress.Policy{AllowLocal: true}, SupportsAll)
	require.NoError(t, err)
	assert.Equal(t, 3, gets())
	require.Len(t, prepared.Sent, 3)
	assert.Equal(t, "a.png", prepared.Sent[0].Filename)
	assert.Equal(t, "b.png", prepared.Sent[1].Filename)
	assert.Equal(t, "c.wav", prepared.Sent[2].Filename)
	debit := len(pngA) + len(pngB) + len(prepareWAV)
	assert.Equal(t, media.MaxMediaBytes-debit, budget.Remaining)
	assert.Equal(t, budget.Remaining, prepared.Remaining)
	require.Len(t, prepared.Parts, 3, "PrepareChatMessage devolve somente partes de mídia")
	assert.Equal(t, "image_url", prepared.Parts[0].Type)
	assert.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngA), prepared.Parts[0].ImageURL.URL)
	assert.Equal(t, "image_url", prepared.Parts[1].Type)
	assert.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngB), prepared.Parts[1].ImageURL.URL)
	assert.Equal(t, "input_audio", prepared.Parts[2].Type)
	assert.Equal(t, base64.StdEncoding.EncodeToString(prepareWAV), prepared.Parts[2].InputAudio.Data)
	assert.Equal(t, "wav", prepared.Parts[2].InputAudio.Format)
	assert.Empty(t, prepared.Notes)

	content := ChatContentParts("olha", prepared.Notes, prepared.Parts)
	require.Len(t, content, 4, "parte text primeiro, depois as partes de mídia em ordem")
	assert.Equal(t, "text", content[0].Type)
	assert.Equal(t, "olha", content[0].Text)
	assert.Equal(t, "image_url", content[1].Type)
	assert.Equal(t, "image_url", content[2].Type)
	assert.Equal(t, "input_audio", content[3].Type)
	assert.Len(t, ChatContentParts("", nil, prepared.Parts), 3, "sem texto/notas não há parte text")
}

func TestPrepareChatMessageSemTexto(t *testing.T) {
	base, _ := prepareTestServer(t, map[string][]byte{"/a.png": preparePNG})
	atts := []service.MediaAttachment{prepareAtt(base, "/a.png", "image", "image/png", "a.png")}
	prepared, err := PrepareChatMessage(context.Background(), &service.CompletionRequest{}, atts, NewBudget(), egress.Policy{AllowLocal: true}, SupportsAll)
	require.NoError(t, err)
	require.Len(t, prepared.Parts, 1)
	assert.Equal(t, "image_url", prepared.Parts[0].Type)
	assert.Len(t, ChatContentParts("", nil, prepared.Parts), 1, "sem texto/notas não há parte text")
}

func TestPrepareSupportsFalseSemGet(t *testing.T) {
	base, gets := prepareTestServer(t, map[string][]byte{"/a.wav": prepareWAV, "/b.png": preparePNG})
	supports := func(kind, mime string) bool { return kind == "image" && mime == "image/png" }
	atts := []service.MediaAttachment{
		prepareAtt(base, "/a.wav", "audio", "audio/wav", "a.wav"),
		prepareAtt(base, "/b.png", "image", "image/png", "b.png"),
	}
	budget := NewBudget()
	prepared, err := PrepareChatMessage(context.Background(), &service.CompletionRequest{}, atts, budget, egress.Policy{AllowLocal: true}, supports)
	require.NoError(t, err)
	assert.Equal(t, 1, gets(), "só a imagem suportada pode ir ao GET")
	require.Len(t, prepared.Sent, 1)
	require.Len(t, prepared.Notes, 1)
	assert.Contains(t, prepared.Notes[0], "tipo não suportado pelo provedor")
	assert.Equal(t, media.MaxMediaBytes-len(preparePNG), budget.Remaining)
	require.Len(t, prepared.Parts, 1)
	assert.Equal(t, "image_url", prepared.Parts[0].Type)
	content := ChatContentParts("oi", prepared.Notes, prepared.Parts)
	require.Len(t, content, 2)
	assert.Equal(t, "text", content[0].Type)
	assert.Contains(t, content[0].Text, "tipo não suportado pelo provedor")
	assert.Equal(t, "image_url", content[1].Type)
}

func TestPrepareDegradacaoESaldo(t *testing.T) {
	base, gets := prepareTestServer(t, map[string][]byte{"/a.png": preparePNG})
	invalid := service.MediaAttachment{Type: "image", MimeType: "image/png", Filename: "i.png", URL: "ftp://example.invalid/i.png"}
	tooLarge := prepareAtt(base, "/a.png", "image", "image/png", "grande.png")
	tooLarge.SizeBytes = media.MaxMediaBytes + 1
	overBudget := prepareAtt(base, "/a.png", "image", "image/png", "a.png")
	atts := []service.MediaAttachment{invalid, tooLarge, overBudget}
	budget := &Budget{Remaining: len(preparePNG) - 1}
	prepared, err := PrepareChatMessage(context.Background(), &service.CompletionRequest{}, atts, budget, egress.Policy{AllowLocal: true}, SupportsAll)
	require.NoError(t, err)
	assert.Equal(t, 1, gets(), "URL inválida e SizeBytes acima do teto não fazem GET; só o anexo acima do saldo baixa")
	assert.Empty(t, prepared.Sent)
	assert.Empty(t, prepared.Parts, "nenhuma parte de mídia sobrevive")
	require.Len(t, prepared.Notes, 3)
	assert.Contains(t, prepared.Notes[0], "URL inválida")
	assert.Contains(t, prepared.Notes[1], "tamanho acima do limite")
	assert.Contains(t, prepared.Notes[2], "tamanho acima do limite")
	assert.Equal(t, len(preparePNG)-1, budget.Remaining, "nada é debitado em degradação")
	content := ChatContentParts("olha", prepared.Notes, prepared.Parts)
	require.Len(t, content, 1, "só a parte text com o texto + notas")
	assert.Equal(t, "text", content[0].Type)
	assert.Contains(t, content[0].Text, "URL inválida")
}

func TestPrepareCancellation(t *testing.T) {
	base, gets := prepareTestServer(t, map[string][]byte{"/a.png": preparePNG})
	atts := []service.MediaAttachment{prepareAtt(base, "/a.png", "image", "image/png", "a.png")}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	budget := NewBudget()
	prepared, err := PrepareChatMessage(ctx, &service.CompletionRequest{}, atts, budget, egress.Policy{AllowLocal: true}, SupportsAll)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, prepared.Parts)
	assert.Empty(t, prepared.Notes)
	assert.Empty(t, prepared.Sent)
	assert.Zero(t, gets())
	assert.Equal(t, media.MaxMediaBytes, budget.Remaining)

	base2, gets2 := prepareTestServer(t, map[string][]byte{"/a.png": preparePNG, "/b.png": preparePNG})
	atts2 := []service.MediaAttachment{
		prepareAtt(base2, "/a.png", "image", "image/png", "a.png"),
		prepareAtt(base2, "/b.png", "image", "image/png", "b.png"),
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	budget2 := NewBudget()
	prepared2, err := Prepare(ctx2, &service.CompletionRequest{}, atts2, budget2, egress.Policy{AllowLocal: true}, SupportsAll,
		func(att service.MediaAttachment, data []byte, mime string) (string, int, string) {
			cancel2()
			return "p", len(data), ""
		})
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, prepared2.Parts)
	assert.Empty(t, prepared2.Notes)
	assert.Equal(t, 1, gets2(), "o anexo seguinte não pode ser buscado após o cancelamento")
	assert.Equal(t, media.MaxMediaBytes, budget2.Remaining)
}

func TestPrepareGenericBuilderReason(t *testing.T) {
	base, gets := prepareTestServer(t, map[string][]byte{"/a.png": preparePNG, "/b.png": preparePNG})
	atts := []service.MediaAttachment{
		prepareAtt(base, "/a.png", "image", "image/png", "a.png"),
		prepareAtt(base, "/b.png", "image", "image/png", "b.png"),
	}
	budget := NewBudget()
	prepared, err := Prepare(context.Background(), &service.CompletionRequest{}, atts, budget, egress.Policy{AllowLocal: true}, SupportsAll,
		func(att service.MediaAttachment, data []byte, mime string) (string, int, string) {
			if att.Filename == "b.png" {
				return "", 0, ReasonProviderRejected
			}
			return base64.StdEncoding.EncodeToString(data), len(data), ""
		})
	require.NoError(t, err)
	assert.Equal(t, 2, gets())
	require.Len(t, prepared.Parts, 1)
	require.Len(t, prepared.Sent, 1)
	assert.Equal(t, "a.png", prepared.Sent[0].Filename)
	require.Len(t, prepared.Notes, 1)
	assert.Contains(t, prepared.Notes[0], "o provedor rejeitou")
	assert.Equal(t, media.MaxMediaBytes-len(preparePNG), budget.Remaining)
}

func TestRetryAttachmentNote(t *testing.T) {
	assert.Equal(t,
		`[Anexo image "a_b.png" retirado nesta tentativa somente texto.]`,
		RetryAttachmentNote(service.MediaAttachment{Type: "image", Filename: "a/b.png"}))
	assert.Equal(t,
		`[Anexo desconhecido "anexo" retirado nesta tentativa somente texto.]`,
		RetryAttachmentNote(service.MediaAttachment{Type: "sticker", Filename: ""}))
}

func TestBuildChatAttachment(t *testing.T) {
	base, gets := prepareTestServer(t, map[string][]byte{"/a.png": preparePNG})
	att := prepareAtt(base, "/a.png", "image", "image/png", "a.png")
	part, cost, reason := BuildChatAttachment(context.Background(), att, media.MaxMediaBytes, egress.Policy{AllowLocal: true})
	require.Empty(t, reason)
	assert.Equal(t, len(preparePNG), cost)
	assert.Equal(t, "image_url", part.Type)
	assert.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(preparePNG), part.ImageURL.URL)
	assert.Equal(t, 1, gets())
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: FAIL to build — undefined preparation symbols.

## Phase 10: Preparação — implementação

> **Execution:** non-blocking — level 10 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 12: Implementar o contrato de preparação

**Depends on:** [11]

**Files:**
- Create: `internal/adapters/ai/mediamap/prepare.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `FetchWithBudget` (Task 6), `ResolveInlineMIME`/`InlineDataURL`/`InlineAudioFormat`/`InlineFilename` (Task 8), `ChatPart` (Task 10), `InputKind`/`AttachmentNote`/`LogAttachmentDegraded`/`CombineTextNotes` (Task 4).
- Produces: `Budget`, `NewBudget`, `Supports`, `SupportsAll`, `SupportsAnthropic`, `SupportsOllama`, `BuildPart`, `Prepared`, `Prepare`, `PrepareChatMessage`, `ChatContentParts`, `BuildChatAttachment`, `RetryAttachmentNote` (Tasks 17, 18, 20 e P1–P5).

- [ ] **Step 1: Write `prepare.go`**

```go
package mediamap

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
)

// Budget is the aggregate raw media balance of one message (bytes): the sum
// of the real sizes of the attachments actually sent never exceeds it.
type Budget struct{ Remaining int }

// NewBudget returns a Budget starting at media.MaxMediaBytes (64 MiB).
func NewBudget() *Budget {
	return &Budget{Remaining: media.MaxMediaBytes}
}

// Supports decides whether an attachment kind and its normalized declared MIME
// (media.NormalizeMIME(att.MimeType); empty when undeclared) have a slot in
// the adapter. A false result degrades locally with unsupported_media and
// performs no GET.
type Supports func(kind, mime string) bool

// SupportsAll is the OpenAI-family predicate: every kind and MIME is sent and
// left to the provider (a provider rejection follows the text-only retry).
func SupportsAll(kind, mime string) bool { return true }

// SupportsAnthropic is the Anthropic matrix: image jpeg/png/gif/webp and PDF
// documents.
func SupportsAnthropic(kind, mime string) bool {
	switch kind {
	case "image":
		switch mime {
		case "image/jpeg", "image/png", "image/gif", "image/webp":
			return true
		}
	case "document":
		return mime == "application/pdf"
	}
	return false
}

// SupportsOllama is the Ollama matrix: images only.
func SupportsOllama(kind, mime string) bool { return kind == "image" }

// BuildPart turns one downloaded attachment into the adapter part and returns
// the budget debit (normally len(data)) plus a closed degradation reason: a
// non-empty reason degrades the attachment with zero debit.
type BuildPart[T any] func(att service.MediaAttachment, data []byte, mimeType string) (part T, cost int, reason string)

// Prepared is the ordered outcome of preparing the attachments of one message.
// Parts follows the attachment order; Sent holds the attachments actually sent
// in the same order (its count is the sent-part count); Notes holds one
// degradation note per refused attachment.
type Prepared[T any] struct {
	Parts     []T
	Notes     []string
	Sent      []service.MediaAttachment
	Remaining int
}

// Prepare runs the shared preparation rules over the attachments of one
// message: ordering, Supports (unsupported_media without GET), FetchWithBudget
// with budget balance and debit, one degradation note + log per refusal, and
// ctx cancellation (checked on entry, after every fetch and after every build;
// a canceled context aborts with ctx.Err() and no part, note, log or debit for
// the interrupted attachment).
func Prepare[T any](ctx context.Context, req *service.CompletionRequest, atts []service.MediaAttachment,
	budget *Budget, policy egress.Policy, supports Supports, build BuildPart[T]) (Prepared[T], error) {
	if err := ctx.Err(); err != nil {
		return Prepared[T]{}, err
	}
	out := Prepared[T]{Remaining: budget.Remaining}
	for _, att := range atts {
		var (
			part   T
			cost   int
			reason string
		)
		if !supports(InputKind(att), media.NormalizeMIME(att.MimeType)) {
			reason = ReasonUnsupportedMedia
		} else {
			data, fetchReason := FetchWithBudget(ctx, att, budget.Remaining, policy)
			if err := ctx.Err(); err != nil {
				return Prepared[T]{}, err
			}
			if fetchReason != "" {
				reason = fetchReason
			} else {
				part, cost, reason = build(att, data, ResolveInlineMIME(att, data))
				if err := ctx.Err(); err != nil {
					return Prepared[T]{}, err
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return Prepared[T]{}, err
		}
		if reason != "" {
			out.Notes = append(out.Notes, AttachmentNote(att, reason))
			LogAttachmentDegraded(req, att, reason)
			continue
		}
		out.Parts = append(out.Parts, part)
		out.Sent = append(out.Sent, att)
		budget.Remaining -= cost
		out.Remaining = budget.Remaining
	}
	return out, nil
}

// chatPart builds the Chat Completions part of one fetched attachment: image
// is a data URL in image_url, audio is pure standard base64 with the format
// from InlineAudioFormat, and any other kind (document, video, empty or
// unknown type) is a file data URL with the filename from InlineFilename.
func chatPart(att service.MediaAttachment, data []byte, mimeType string) (ChatPart, int, string) {
	switch InputKind(att) {
	case "image":
		return ChatPart{
			Type:     "image_url",
			ImageURL: &ImageURL{URL: InlineDataURL(mimeType, data)},
		}, len(data), ""
	case "audio":
		return ChatPart{
			Type: "input_audio",
			InputAudio: &InputAudio{
				Data:   base64.StdEncoding.EncodeToString(data),
				Format: InlineAudioFormat(mimeType),
			},
		}, len(data), ""
	default:
		return ChatPart{
			Type: "file",
			File: &File{
				FileData: InlineDataURL(mimeType, data),
				Filename: InlineFilename(att, mimeType),
			},
		}, len(data), ""
	}
}

// BuildChatAttachment fetches one attachment with FetchWithBudget and builds
// its Chat Completions part. It returns the part, the bytes debited and the
// closed degradation reason (empty on success); it is the single-attachment
// path behind PrepareChatMessage, used by the custom Chat callback point.
func BuildChatAttachment(ctx context.Context, att service.MediaAttachment, remaining int, policy egress.Policy) (ChatPart, int, string) {
	data, reason := FetchWithBudget(ctx, att, remaining, policy)
	if reason != "" {
		return ChatPart{}, 0, reason
	}
	return chatPart(att, data, ResolveInlineMIME(att, data))
}

// PrepareChatMessage runs Prepare with the Chat Completions builder and
// returns only the media parts (in attachment order), the degradation notes,
// the sent attachments and the remaining budget. ChatContentParts assembles
// the Chat content array (text part first, media parts next); callers emit
// their text-only representation when len(Prepared.Sent) == 0.
func PrepareChatMessage(ctx context.Context, req *service.CompletionRequest,
	atts []service.MediaAttachment, budget *Budget, policy egress.Policy, supports Supports) (Prepared[ChatPart], error) {
	return Prepare(ctx, req, atts, budget, policy, supports, chatPart)
}

// ChatContentParts assembles the Chat Completions content parts: the text part
// carrying CombineTextNotes(text, notes) comes first when text is non-empty or
// notes exist, followed by the media parts in attachment order.
func ChatContentParts(text string, notes []string, media []ChatPart) []ChatPart {
	parts := make([]ChatPart, 0, len(media)+1)
	if text != "" || len(notes) > 0 {
		parts = append(parts, ChatPart{Type: "text", Text: CombineTextNotes(text, notes)})
	}
	return append(parts, media...)
}

// RetryAttachmentNote builds the note appended for one sent attachment on the
// text-only retry (R5): it identifies the attachment by safe kind and
// sanitized filename only — no URL, id or byte count (R9) — and is a single
// line so the retry text keeps one note per line.
func RetryAttachmentNote(att service.MediaAttachment) string {
	name := media.SafeFilename(att.Filename)
	if name == "" {
		name = "anexo"
	}
	kind := InputKind(att)
	if kind == "" {
		kind = "desconhecido"
	}
	return fmt.Sprintf("[Anexo %s %q retirado nesta tentativa somente texto.]", kind, name)
}
```

- [ ] **Step 2: Run the tests**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: PASS.

## Phase 11: Admissão — teste

> **Execution:** non-blocking — level 11 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 13: Testes da admissão de mídia

**Depends on:** [12]

**Files:**
- Create: `internal/adapters/ai/mediamap/admission_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected to FAIL (undefined: `Admission`, `NewAdmission`, `AdmissionLimit`, `DefaultAdmission`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Produces: contrato de bloqueio/cancelamento/liberação vinculada à aquisição (`sync.Once`) da admissão (Task 14).

- [ ] **Step 1: Write the test file**

```go
package mediamap

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdmissionBlocksBeyondLimit(t *testing.T) {
	a := NewAdmission(2)
	ctx := context.Background()
	rel1, err := a.Acquire(ctx)
	require.NoError(t, err)
	rel2, err := a.Acquire(ctx)
	require.NoError(t, err)

	waitCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	rel3, err := a.Acquire(waitCtx)
	assert.ErrorIs(t, err, context.DeadlineExceeded, "terceiro acquire bloqueia além do limite")
	assert.Nil(t, rel3, "falha não devolve liberação")

	rel1()
	rel3, err = a.Acquire(ctx)
	require.NoError(t, err, "após um release o limite volta a permitir")
	rel2()
	rel3()
}

func TestAdmissionCancelsViaContext(t *testing.T) {
	a := NewAdmission(1)
	rel, err := a.Acquire(context.Background())
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		release func()
		err     error
	}
	done := make(chan result, 1)
	go func() {
		r, e := a.Acquire(ctx)
		done <- result{r, e}
	}()
	select {
	case got := <-done:
		t.Fatalf("Acquire não podia prosseguir com o limite cheio: %v", got.err)
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	got := <-done
	assert.ErrorIs(t, got.err, context.Canceled)
	assert.Nil(t, got.release, "cancelamento não devolve liberação")
	rel()

	pre, preCancel := context.WithCancel(context.Background())
	preCancel()
	relPre, err := a.Acquire(pre)
	assert.ErrorIs(t, err, context.Canceled, "ctx já cancelado falha antes da disputa")
	assert.Nil(t, relPre)
}

func TestAdmissionReleaseBoundToAcquisition(t *testing.T) {
	a := NewAdmission(2)
	ctx := context.Background()
	rel1, err := a.Acquire(ctx)
	require.NoError(t, err)
	rel2, err := a.Acquire(ctx)
	require.NoError(t, err)

	rel1()
	rel1() // duplicada: NÃO pode liberar a permissão do segundo titular

	rel3, err := a.Acquire(ctx)
	require.NoError(t, err, "uma vaga voltou; a segunda ainda pertence a rel2")
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	rel4, err := a.Acquire(waitCtx)
	assert.ErrorIs(t, err, context.DeadlineExceeded, "rel2 continua ativo: limite 2 cheio")
	assert.Nil(t, rel4)

	rel2()
	rel3()
}

func TestAdmissionReleaseSingleAcquireTwice(t *testing.T) {
	a := NewAdmission(1)
	rel, err := a.Acquire(context.Background())
	require.NoError(t, err)
	rel()
	rel() // duplicada sem outros titulares: no-op

	rel2, err := a.Acquire(context.Background())
	require.NoError(t, err)
	waitCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	rel3, err := a.Acquire(waitCtx)
	assert.ErrorIs(t, err, context.DeadlineExceeded, "releases extras não aumentam a capacidade")
	assert.Nil(t, rel3)
	rel2()
}

func TestDefaultAdmission(t *testing.T) {
	require.NotNil(t, DefaultAdmission)
	assert.Equal(t, AdmissionLimit, cap(DefaultAdmission.sem))
	assert.Equal(t, 2, AdmissionLimit, "valor dimensionado no plano F0 (teto 640 MiB/completion)")
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: FAIL to build — undefined `Admission`.

## Phase 12: Admissão — implementação

> **Execution:** non-blocking — level 12 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 14: Implementar `Admission` e `AdmissionLimit = 2`

**Depends on:** [13]

**Files:**
- Create: `internal/adapters/ai/mediamap/admission.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: tests da Task 13.
- Produces: `AdmissionLimit` (2), `Admission`, `NewAdmission`, `Acquire(ctx) (func(), error)`, `DefaultAdmission` (P1–P5).

- [ ] **Step 1: Write `admission.go`**

```go
package mediamap

import (
	"context"
	"sync"
)

// AdmissionLimit is the process-wide cap on concurrent native completions that
// carry attachments. Dimensioned from the static worst-case peak of one media
// completion: 64 MiB of raw media with nested encoding/json marshaling reach
// ~491 MiB transient (download + base64 + data URL + content/body JSON copies
// + MarshalJSON pool); with GC/operational headroom the ceiling is 640 MiB.
// 2 admitted completions + 1 custom completion (its own slot) stay within
// ~1.92 GiB instead of the 50-worker worst case (~31.25 GiB). Task 31 measures
// the peak empirically before P1–P5.
const AdmissionLimit = 2

// Admission is a counting semaphore shared process-wide by the native media
// completions. Acquire is cancellable via ctx and returns a release bound to
// that acquisition: the release frees exactly this permit once (sync.Once), so
// calling it more than once is safe and never frees another holder's permit.
// Use NewAdmission; the zero value is unusable.
type Admission struct {
	sem chan struct{}
}

// NewAdmission returns an Admission limited to limit concurrent holders
// (limit < 1 is clamped to 1).
func NewAdmission(limit int) *Admission {
	if limit < 1 {
		limit = 1
	}
	return &Admission{sem: make(chan struct{}, limit)}
}

// DefaultAdmission is the process-wide instance shared by the native adapters
// (OpenAI, OpenRouter, Anthropic, Ollama, OpenCode). Text-only completions
// never acquire it.
var DefaultAdmission = NewAdmission(AdmissionLimit)

// Acquire takes one permit, waiting until one is free or ctx is done, and
// returns its release. An already canceled ctx fails before the contention; a
// ctx canceled while waiting fails with ctx.Err() and no release; a grant
// racing the cancellation hands the permit back. The returned release frees
// exactly this permit once (sync.Once).
func (a *Admission) Acquire(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case a.sem <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-a.sem
			return nil, err
		}
		var once sync.Once
		return func() { once.Do(func() { <-a.sem }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
```

- [ ] **Step 2: Run the tests**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: PASS.

## Phase 13: Retry — teste

> **Execution:** non-blocking — level 13 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 15: Testes de `RetryEligible` e do log de retry

**Depends on:** [14]

**Files:**
- Create: `internal/adapters/ai/mediamap/retry_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected to FAIL (undefined: `StatusError`, `RetryEligible`, `LogRetryTextOnly`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Produces: matriz de elegibilidade 4xx/5xx/cancelado/zero anexos (Task 16).

- [ ] **Step 1: Write the test file**

```go
package mediamap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
)

type testStatusError struct{ status int }

func (e testStatusError) Error() string   { return fmt.Sprintf("status %d", e.status) }
func (e testStatusError) HTTPStatus() int { return e.status }

type wrappedStatusError struct {
	status int
	cause  error
}

func (e wrappedStatusError) Error() string   { return "wrapped" }
func (e wrappedStatusError) HTTPStatus() int { return e.status }
func (e wrappedStatusError) Unwrap() error   { return e.cause }

func TestRetryEligible(t *testing.T) {
	cases := []struct {
		name string
		err  error
		sent int
		want bool
	}{
		{"4xx", testStatusError{400}, 1, true},
		{"429", testStatusError{429}, 1, true},
		{"499", testStatusError{499}, 1, true},
		{"4xx_wrapped", fmt.Errorf("OpenAI completion failed: %w", testStatusError{401}), 2, true},
		{"4xx_reconhecido_embutido", testStatusError{402}, 1, true},
		{"5xx", testStatusError{500}, 1, false},
		{"503", testStatusError{503}, 1, false},
		{"399_fora", testStatusError{399}, 1, false},
		{"200_fora", testStatusError{200}, 1, false},
		{"zero_anexos", testStatusError{400}, 0, false},
		{"anexos_negativos", testStatusError{400}, -1, false},
		{"erro_nil", nil, 1, false},
		{"sem_status", errors.New("API error (401): mensagem"), 1, false},
		{"cancelado", wrappedStatusError{status: 400, cause: context.Canceled}, 1, false},
		{"deadline", wrappedStatusError{status: 400, cause: context.DeadlineExceeded}, 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, RetryEligible(tc.err, tc.sent))
		})
	}
}

func TestLogRetryTextOnly(t *testing.T) {
	if os.Getenv("MEDIAMAP_RETRY_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLogRetryTextOnly$")
		cmd.Env = append(os.Environ(), "MEDIAMAP_RETRY_LOG_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)
		for _, field := range []string{
			`"msg":"ai_multimodal_retry_text_only"`,
			`"status":400`,
			`"attachment_count":3`,
			`"message_id":"6ba7b810-9dad-11d1-80b4-00c04fd430c8"`,
		} {
			assert.Contains(t, text, field)
		}
		for _, forbidden := range []string{"conversation_id", "attachment_id", "hostile", "https://"} {
			assert.NotContains(t, text, forbidden)
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	req := &service.CompletionRequest{
		MessageID:      "6ba7b810-9dad-11d1-80b4-00c04fd430c8",
		ConversationID: "6ba7b811-9dad-11d1-80b4-00c04fd430c8",
	}
	LogRetryTextOnly(req, 400, 3)
	req.MessageID = "https://cdn.example/?sig=hostile"
	LogRetryTextOnly(req, 400, 3)
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: FAIL to build — undefined retry symbols.

## Phase 14: Retry — implementação

> **Execution:** non-blocking — level 14 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 16: Implementar `StatusError`, `RetryEligible` e `LogRetryTextOnly`

**Depends on:** [15]

**Files:**
- Create: `internal/adapters/ai/mediamap/retry.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap/... -count=1` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `logMessageIDField` (Task 4).
- Produces: `StatusError`, `RetryEligible`, `LogRetryTextOnly` (Task 23 e P1–P5).

- [ ] **Step 1: Write `retry.go`** (S1: só elegibilidade + logging; sem transporte, rate limiter ou reconstrução)

```go
package mediamap

import (
	"context"
	"errors"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
	"go.uber.org/zap"
)

// StatusError is implemented by adapter errors that carry the HTTP status of
// the failure: a real response status or a status the adapter recognized in an
// in-band gateway error.
type StatusError interface {
	error
	HTTPStatus() int
}

// RetryEligible reports whether a failed completion should be retried once as
// text-only: at least one attachment was actually sent, err carries a
// recognized 4xx status (400–499), and the failure is not a context
// cancellation.
func RetryEligible(err error, sentAttachments int) bool {
	if err == nil || sentAttachments <= 0 {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var statusErr StatusError
	if !errors.As(err, &statusErr) {
		return false
	}
	status := statusErr.HTTPStatus()
	return status >= 400 && status <= 499
}

// LogRetryTextOnly emits ai_multimodal_retry_text_only with only the status,
// the sent attachment count and the canonical message id (dropped unless it is
// a canonical lowercase UUID).
func LogRetryTextOnly(req *service.CompletionRequest, status, sentAttachments int) {
	logger.Warn("ai_multimodal_retry_text_only", append(logMessageIDField(req.MessageID),
		zap.Int("status", status),
		zap.Int("attachment_count", sentAttachments),
	)...)
}
```

- [ ] **Step 2: Run the tests**

Run: `go test ./internal/adapters/ai/mediamap/... -count=1`
Expected: PASS.

## Phase 15: Extração do `ChatPart` no pacote openai

> **Execution:** non-blocking — level 15 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 17: `custom_types.go` usa `mediamap.ChatPart` por alias (incluindo subtipos) e mantém o envelope

**Depends on:** [3, 10, 16]

**Files:**
- Modify: `internal/adapters/ai/openai/custom_types.go:1-160` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -count=1` — expected PASS (suíte completa + `TestWireGolden`; o alias é adicionado antes de qualquer uso de `mediamap.ChatPart` no pacote).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mediamap.ChatPart`/`ImageURL`/`InputAudio`/`File` (Task 10); `testdata/wire_golden.json` congelado (Task 3); cadeia mediamap concluída (Task 16).
- Produces: aliases `customChatPart = mediamap.ChatPart`, `customImageURL = mediamap.ImageURL`, `customInputAudio = mediamap.InputAudio`, `customFile = mediamap.File` (os três subtipos são transitórios: sustentam `input_chat.go` até a Task 18 e saem na Task 19). Envelope `customContent`/`textContent`/`chatPartsContent`/`responsesPartsContent`/`customResponsesPart` (+ `MarshalJSON` `input_text`), `customMessage` e requests **inalterados**. Não adicionar campo novo em `mappedMessage` (`mapped.parts` continua o único armazenamento de partes nos dois estilos).

- [ ] **Step 1: Aplicar as alterações**

1. Remover as definições de `customChatPart`, `customChatPart.MarshalJSON`, `customImageURL`, `customInputAudio` e `customFile` (linhas 56–95) e substituir por:

```go
// Chat Completions parts are owned by mediamap; the custom wire keeps the
// historical names as aliases during the extraction so chatPartsContent, the
// custom callbacks and their tests stay intact. The envelope (customContent,
// chatPartsContent, responsesPartsContent, customResponsesPart and its
// input_text marshaler) stays in this package.
type customChatPart = mediamap.ChatPart
type customImageURL = mediamap.ImageURL
type customInputAudio = mediamap.InputAudio
type customFile = mediamap.File
```

2. Acrescentar o import `"github.com/msgfy/linktor/internal/adapters/ai/mediamap"`.

3. **Não tocar** em `customContent`, `textContent`, `chatPartsContent`, `responsesPartsContent`, `customResponsesPart`/`MarshalJSON`, `customAudioFormat`, `customMessage`, `customChatRequest`, `customResponsesRequest`, `mappedMessage`.

- [ ] **Step 2: Run the full package test suite**

Run: `go test ./internal/adapters/ai/openai -count=1`
Expected: PASS (inclui `TestV6Content`, `TestV6Wire` e `TestWireGolden`).

## Phase 16: Delegação do Chat custom

> **Execution:** non-blocking — level 16 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 18: `input_chat.go` delega `mapChatAttachment` ao mediamap

**Depends on:** [17, 12]

**Files:**
- Modify: `internal/adapters/ai/openai/input_chat.go:1-51` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -count=1` — expected PASS (suíte completa + `TestWireGolden`; o alias `customChatPart` da Task 17 é idêntico a `mediamap.ChatPart`, então a conversão em `request_body.go` continua válida).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mediamap.BuildChatAttachment(ctx, att, remaining, policy)` (Task 12); aliases da Task 17.
- Produces: `mapChatAttachment` devolvendo `mediamap.ChatPart` (como `any`) em sucesso e `nil, 0, reason` em degradação.

- [ ] **Step 1: Substituir o arquivo**

```go
package openai

import (
	"context"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
)

// mapChatAttachment maps one input attachment onto its Chat Completions part
// (R4) through mediamap.BuildChatAttachment, with the endpoint egress policy.
// It returns the part, the bytes debited (the real downloaded size) and the
// closed degradation reason (empty on success). The URL, declared size and
// egress checks live in mediamap.FetchWithBudget, so a failed fetch debits
// nothing and remains a closed reason; no log is emitted here: the caller logs
// ai_attachment_degraded once per refusal (R9).
func (p *Provider) mapChatAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string) {
	part, cost, reason := mediamap.BuildChatAttachment(ctx, att, remaining, egress.Policy{AllowLocal: p.client.allowLocal})
	if reason != "" {
		return nil, 0, reason
	}
	return part, cost, ""
}
```

- [ ] **Step 2: Run the full package test suite**

Run: `go test ./internal/adapters/ai/openai -count=1`
Expected: PASS.

## Phase 17: Limpeza dos aliases de subtipo

> **Execution:** non-blocking — level 17 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 19: `custom_types.go` remove os aliases de subtipo não mais usados

**Depends on:** [18]

**Files:**
- Modify: `internal/adapters/ai/openai/custom_types.go:56-66` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -count=1` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `input_chat.go` delegado (Task 18) — `mapChatAttachment` não referencia mais `customImageURL`/`customInputAudio`/`customFile`.
- Produces: `custom_types.go` com apenas o alias `customChatPart = mediamap.ChatPart` (usado por `chatPartsContent`, `request_body.go` e `custom_types_test.go`).

- [ ] **Step 1: Remover as três linhas de alias de subtipo**

Deletar de `custom_types.go`:

```go
type customImageURL = mediamap.ImageURL
type customInputAudio = mediamap.InputAudio
type customFile = mediamap.File
```

Manter `type customChatPart = mediamap.ChatPart` e ajustar o comentário do bloco para mencionar apenas o alias `customChatPart` (usado por `chatPartsContent`, `request_body.go` e `custom_types_test.go`). Nenhum outro arquivo referencia os subtipos (grep em `internal/adapters/ai/openai` por `customImageURL|customInputAudio|customFile` deve sair vazio).

- [ ] **Step 2: Run the full package test suite**

Run: `go test ./internal/adapters/ai/openai -count=1`
Expected: PASS.

## Phase 18: Delegação da preparação no `request_body.go`

> **Execution:** non-blocking — level 18 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 20: `request_body.go` delega o Chat custom a `PrepareChatMessage` mantendo `mapped.parts`

**Depends on:** [19, 12]

**Files:**
- Modify: `internal/adapters/ai/openai/request_body.go:1-191` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -count=1` — expected PASS (suíte completa + `TestWireGolden` byte-a-byte + `request_body_test.go:598–604` nos dois estilos).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mediamap.PrepareChatMessage`, `NewBudget`, `SupportsAll`, `RetryAttachmentNote` (Task 12); helpers `attachmentNote`, `logAttachmentDegraded`, `combineTextNotes` (existentes em `input_media.go`, delegados na Task 22); `mappedMessage.parts` (único armazenamento de partes, nos dois estilos).
- Produces: ramo Chat de `mapMessages` populando `mapped.parts` (cada parte de mídia `mediamap.ChatPart`, idêntica ao alias `customChatPart`), `mapped.notes`, `mapped.retryNotes` e `count`; `messageContent` **inalterado** (continua prependendo a parte `text` a partir de `m.text`/`m.notes` e fazendo o type assertion `part.(customChatPart)`); `retryAttachmentNote` delegando ao mediamap.

- [ ] **Step 1: Substituir `mapMessages` por**

```go
func (p *Provider) mapMessages(ctx context.Context, req *service.CompletionRequest, responses bool) ([]mappedMessage, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	msgs := make([]mappedMessage, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		msgs = append(msgs, mappedMessage{role: "system", text: req.SystemPrompt})
	}
	count := 0
	last := len(req.Messages) - 1
	policy := egress.Policy{AllowLocal: p.client.allowLocal}
	for i, msg := range req.Messages {
		mapped := mappedMessage{role: msg.Role, text: msg.Content}
		if i == last {
			if responses {
				remaining := media.MaxMediaBytes
				for _, att := range msg.Attachments {
					part, cost, reason := p.mapResponsesAttachment(ctx, req, att, remaining)
					if err := ctx.Err(); err != nil {
						return nil, 0, err
					}
					if reason != "" {
						mapped.notes = append(mapped.notes, attachmentNote(att, reason))
						logAttachmentDegraded(req, att, reason)
						continue
					}
					mapped.parts = append(mapped.parts, part)
					mapped.retryNotes = append(mapped.retryNotes, retryAttachmentNote(att))
					count++
					remaining -= cost
				}
			} else {
				prepared, err := mediamap.PrepareChatMessage(ctx, req, msg.Attachments,
					mediamap.NewBudget(), policy, mediamap.SupportsAll)
				if err != nil {
					return nil, 0, err
				}
				mapped.notes = prepared.Notes
				for _, part := range prepared.Parts {
					mapped.parts = append(mapped.parts, part)
				}
				for _, att := range prepared.Sent {
					mapped.retryNotes = append(mapped.retryNotes, retryAttachmentNote(att))
				}
				count += len(prepared.Sent)
			}
		}
		msgs = append(msgs, mapped)
	}
	return msgs, count, nil
}
```

- [ ] **Step 2: Substituir `retryAttachmentNote` por delegação e ajustar imports**

```go
func retryAttachmentNote(att service.MediaAttachment) string {
	return mediamap.RetryAttachmentNote(att)
}
```

Imports finais do arquivo: `context`, `encoding/json`, `errors`, `mediamap`, `custombody`, `service`, `media`, `egress`. Remover `fmt` (não usado).

- [ ] **Step 3: NÃO alterar `messageContent`** — ele continua montando a parte `text` (`combineTextNotes(m.text, m.notes)` quando `m.text != "" || len(m.notes) > 0`), convertendo `m.parts` para `[]customChatPart` (alias de `mediamap.ChatPart`) e usando o retry texto-only; assim `mapped.parts` permanece o único armazenamento e `request_body_test.go:598–604` continua válido para Chat e Responses.

- [ ] **Step 4: Run the full package test suite**

Run: `go test ./internal/adapters/ai/openai -count=1`
Expected: PASS (`TestWireGolden` byte-a-byte + `TestV6Bodies`/`v6rbBudget` nos dois estilos).

## Phase 19: Delegação de `input_responses.go`

> **Execution:** non-blocking — level 19 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 21: `input_responses.go` consome o mediamap

**Depends on:** [20]

**Files:**
- Modify: `internal/adapters/ai/openai/input_responses.go:1-90` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -count=1` — expected PASS (inclui `TestV6ResponsesInput`, `TestV6InlineSize`, `TestV6Wire`, `TestWireGolden`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mediamap.FetchWithBudget`, `ResolveInlineMIME`, `InlineDataURL`, `InlineFilename`, `InputKind`, `ReasonTooLarge` (Tasks 4, 6, 8).
- Produces: `mapResponsesAttachment` e `responsesAudioDeclaredReason` usando apenas o mediamap para fetch/helpers/motivo; **deixa de usar** `inputKind`, `degradeTooLarge`, `resolveInlineMIME`, `inlineDataURL` e `inlineFilename` de `input_media.go`/`inline_media.go` (pré-requisito para a Task 22 remover `inputKind`). O teto de áudio 50 MiB do Responses continua local (regra específica do estilo).

- [ ] **Step 1: Aplicar as alterações**

```go
package openai

import (
	"context"
	"encoding/base64"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/msgfy/linktor/internal/media"
)

// mapResponsesAttachment maps one input attachment onto its Responses inline
// part (R4): every kind is downloaded through mediamap.FetchWithBudget (valid
// URL, declared size, egress, empty download, 64 MiB balance and real-byte
// debit kept) and sent as a data URL — image as input_image.image_url, audio
// as input_audio.audio_url with the resolved MIME as format.type, any other
// kind (document, video, empty or unknown) as input_file.file_data with a safe
// filename. The only local cap is the audio encoded limit of
// media.ResponsesAudioMaxBytes (prefix included), checked against a declared
// size before the GET and against the resolved MIME and real length after the
// GET. It returns the part, the bytes debited (len(data)) and the closed
// degradation reason (empty on success), and the wire never carries the
// Linktor URL. No log is emitted here: the caller logs ai_attachment_degraded
// once per refusal (R9).
func (p *Provider) mapResponsesAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string) {
	policy := egress.Policy{AllowLocal: p.client.allowLocal}
	switch mediamap.InputKind(att) {
	case "image":
		data, reason := mediamap.FetchWithBudget(ctx, att, remaining, policy)
		if reason != "" {
			return nil, 0, reason
		}
		mimeType := mediamap.ResolveInlineMIME(att, data)
		return customResponsesPart{
			Type:     "input_image",
			ImageURL: mediamap.InlineDataURL(mimeType, data),
		}, len(data), ""
	case "audio":
		if reason := responsesAudioDeclaredReason(att); reason != "" {
			return nil, 0, reason
		}
		data, reason := mediamap.FetchWithBudget(ctx, att, remaining, policy)
		if reason != "" {
			return nil, 0, reason
		}
		mimeType := mediamap.ResolveInlineMIME(att, data)
		if len("data:"+mimeType+";base64,")+base64.StdEncoding.EncodedLen(len(data)) > media.ResponsesAudioMaxBytes {
			return nil, 0, mediamap.ReasonTooLarge
		}
		return customResponsesPart{
			Type:     "input_audio",
			AudioURL: mediamap.InlineDataURL(mimeType, data),
			Format:   &customAudioFormat{Type: mimeType},
		}, len(data), ""
	default:
		data, reason := mediamap.FetchWithBudget(ctx, att, remaining, policy)
		if reason != "" {
			return nil, 0, reason
		}
		mimeType := mediamap.ResolveInlineMIME(att, data)
		return customResponsesPart{
			Type:     "input_file",
			FileData: mediamap.InlineDataURL(mimeType, data),
			Filename: mediamap.InlineFilename(att, mimeType),
		}, len(data), ""
	}
}

// responsesAudioDeclaredReason applies the 50 MiB encoded audio cap to a
// declared SizeBytes before the GET. The raw int64 is guarded against
// media.ResponsesAudioMaxBytes before any int conversion, so a huge declared
// size never overflows. With a non-empty declared MIME the encoded length is
// computed with that MIME's data URL prefix; with an empty declared MIME the
// pre-GET check is conservative (raw size only) and the post-GET verdict uses
// the resolved MIME and the real length.
func responsesAudioDeclaredReason(att service.MediaAttachment) string {
	if att.SizeBytes <= 0 {
		return ""
	}
	if att.SizeBytes > int64(media.ResponsesAudioMaxBytes) {
		return mediamap.ReasonTooLarge
	}
	declared := media.NormalizeMIME(att.MimeType)
	if declared == "" {
		return ""
	}
	prefix := "data:" + declared + ";base64,"
	if len(prefix)+base64.StdEncoding.EncodedLen(int(att.SizeBytes)) > media.ResponsesAudioMaxBytes {
		return mediamap.ReasonTooLarge
	}
	return ""
}
```

- [ ] **Step 2: Run the full package test suite**

Run: `go test ./internal/adapters/ai/openai -count=1`
Expected: PASS.

## Phase 20: Delegação de `input_media.go`

> **Execution:** non-blocking — level 20 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 22: `input_media.go` vira ponto de delegação

**Depends on:** [21, 4, 6]

**Files:**
- Modify: `internal/adapters/ai/openai/input_media.go:1-156` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -count=1` — expected PASS (inclui `TestV6Fetch`, `TestV6Notes` e `TestWireGolden`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mediamap.Reason*`, `AttachmentNote`, `DegradeReasonDetail`, `CombineTextNotes`, `LogAttachmentDegraded`, `IsClosedDegradeReason`, `FetchWithBudget` (Tasks 4, 6).
- Produces: shims `degradeInvalidURL`, `degradeTooLarge`, `degradeEmptyDownload`, `attachmentNote`, `degradeReasonDetail`, `combineTextNotes`, `logAttachmentDegraded`, `isClosedDegradeReason`, `(*Provider).fetchAttachmentMedia`. `inputKind` é removido com segurança porque `request_body.go` (Task 20) e `input_responses.go` (Task 21) já não o usam.

- [ ] **Step 1: Substituir o arquivo**

```go
package openai

import (
	"context"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/egress"
)

// Closed degradation reasons used by the custom path; the vocabulary and its
// rules live in mediamap.
const (
	degradeInvalidURL    = mediamap.ReasonInvalidURL
	degradeTooLarge      = mediamap.ReasonTooLarge
	degradeEmptyDownload = mediamap.ReasonEmptyDownload
)

// The helpers below are the custom path's consumption points into mediamap;
// their rules (fetch, closed vocabulary, notes, log) are implemented once
// there and the custom wire stays byte-identical.
func attachmentNote(att service.MediaAttachment, reason string) string {
	return mediamap.AttachmentNote(att, reason)
}

func degradeReasonDetail(reason string) string {
	return mediamap.DegradeReasonDetail(reason)
}

func combineTextNotes(text string, notes []string) string {
	return mediamap.CombineTextNotes(text, notes)
}

func logAttachmentDegraded(req *service.CompletionRequest, att service.MediaAttachment, reason string) {
	mediamap.LogAttachmentDegraded(req, att, reason)
}

func isClosedDegradeReason(reason string) bool {
	return mediamap.IsClosedDegradeReason(reason)
}

// fetchAttachmentMedia downloads one input attachment through the client
// egress policy (AllowLocal mirrors the endpoint configuration); the second
// return is the closed degradation reason, empty on success.
func (p *Provider) fetchAttachmentMedia(ctx context.Context, att service.MediaAttachment, remaining int) ([]byte, string) {
	return mediamap.FetchWithBudget(ctx, att, remaining, egress.Policy{AllowLocal: p.client.allowLocal})
}
```

- [ ] **Step 2: Run the full package test suite**

Run: `go test ./internal/adapters/ai/openai -count=1`
Expected: PASS.

## Phase 21: Delegação de `inline_media.go`

> **Execution:** non-blocking — level 21 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 23: `inline_media.go` vira ponto de delegação

**Depends on:** [22, 8]

**Files:**
- Modify: `internal/adapters/ai/openai/inline_media.go:1-63` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -count=1` — expected PASS (inclui `TestInlineMediaMIME/DataURL/AudioFormat/Filename` e `TestWireGolden`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `mediamap.ResolveInlineMIME`, `InlineDataURL`, `InlineAudioFormat`, `InlineFilename` (Task 8).
- Produces: shims `resolveInlineMIME`, `inlineDataURL`, `inlineAudioFormat`, `inlineFilename` (usados pelos testes existentes do pacote; `input_responses.go` passou a consumir o mediamap diretamente na Task 21).

- [ ] **Step 1: Substituir o arquivo**

```go
package openai

import (
	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
)

// Delegation points to mediamap's inline helpers (input-permissive MIME
// resolver and canonical encoders).
func resolveInlineMIME(att service.MediaAttachment, data []byte) string {
	return mediamap.ResolveInlineMIME(att, data)
}

func inlineDataURL(mimeType string, data []byte) string {
	return mediamap.InlineDataURL(mimeType, data)
}

func inlineAudioFormat(mimeType string) string {
	return mediamap.InlineAudioFormat(mimeType)
}

func inlineFilename(att service.MediaAttachment, mimeType string) string {
	return mediamap.InlineFilename(att, mimeType)
}
```

- [ ] **Step 2: Run the full package test suite**

Run: `go test ./internal/adapters/ai/openai -count=1`
Expected: PASS.

## Phase 22: Testes de contrato do erro tipado (m4) — primeiro

> **Execution:** non-blocking — level 22 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 24: `client_test.go` — testes de erro tipado/sem upstream e fixtures de resposta em JSON de wire

**Depends on:** [23]

**Files:**
- Modify: `internal/adapters/ai/openai/client_test.go:84-143,145-173,175-205,270-310,512-556,606-680` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestClient_' -count=1` — compila (fixtures válidas) e expected **FAIL** nas asserções novas do Chat (hoje `CreateChatCompletion` devolve `fmt.Errorf("API error (%d): %s", …)` com texto upstream, não `*APIStatusError`; `chat legacy` no corpo truncado devolve erro de leitura sem status). O teste vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `*APIStatusError` (já existente em `client.go`), `httptest`, `newTruncatedBodyServer`.
- Produces: contrato comportamental m4 (Chat tipado sem texto upstream, Embeddings legado independente, 4xx truncado) e fixtures de resposta em JSON de wire (o arquivo deixa de nomear o tipo de mensagem de resposta, sobrevivendo ao split sem quebrar compilação).

- [ ] **Step 1: Reescrever as fixtures de resposta como JSON de wire**

Em `client_test.go`, substituir as construções de resposta que nomeiam o tipo de mensagem:

- `TestClient_CreateChatCompletion` (linhas 84–143): remover `mockResp := ChatCompletionResponse{...}` e no handler escrever:

```go
_, _ = io.WriteString(w, `{"id":"chatcmpl-123","object":"chat.completion","created":1700000000,"model":"gpt-4-turbo-preview","choices":[{"index":0,"message":{"role":"assistant","content":"Hello! How can I help you?"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20}}`)
```

  manter as mesmas asserções sobre `resp`.
- `TestClient_CreateChatCompletion_WithOrgHeader` (handler, linha 150): trocar o `json.NewEncoder(w).Encode(ChatCompletionResponse{...})` por:

```go
_, _ = io.WriteString(w, `{"id":"chatcmpl-org","object":"chat.completion","model":"gpt-4","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
```
- Handler de `newHeaderCaptureServer` (linha 278) e dos testes de redirect (linhas 612 e 665): mesmo JSON mínimo `{"id":"chatcmpl-headers","object":"chat.completion","model":"gpt-4","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}` via `_, _ = io.WriteString(w, ...)` (mantendo `w.Header().Set("Content-Type", "application/json")`).
- `TestClient_CreateEmbedding` (linha 236, `mockResp` de `EmbeddingResponse`) permanece como está.

- [ ] **Step 2: Atualizar `TestClient_CreateChatCompletion_Error` (linha 204)**

Substituir `assert.Contains(t, err.Error(), "Invalid API key")` por:

```go
	var statusErr *APIStatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusUnauthorized, statusErr.StatusCode, "status HTTP tipado")
	assert.EqualError(t, err, "API error (401)")
	assert.NotContains(t, err.Error(), "Invalid API key", "caminho Chat não carrega texto upstream")
```

- [ ] **Step 3: Atualizar `TestClient_NonOK_InterruptedBody` (linhas 512–553)**

Trocar a tabela e as asserções por (corpo truncado em 502 e 401; cobertura independente de Chat e Embeddings):

```go
// TestClient_NonOK_InterruptedBody covers a non-200 response whose declared
// Content-Length is larger than the fragment written (interrupted body):
// chat native (limit 0) returns the typed status without reading the body;
// chat with the read limit and embeddings keep their sanitized/legacy flows.
func TestClient_NonOK_InterruptedBody(t *testing.T) {
	tests := []struct {
		name   string
		status int
		limit  int64
		chat   bool
	}{
		{"chat legacy 502", http.StatusBadGateway, 0, true},
		{"chat legacy 401", http.StatusUnauthorized, 0, true},
		{"chat limited 502", http.StatusBadGateway, 64, true},
		{"chat limited 401", http.StatusUnauthorized, 64, true},
		{"embedding legacy 502", http.StatusBadGateway, 0, false},
		{"embedding legacy 401", http.StatusUnauthorized, 0, false},
		{"embedding limited 502", http.StatusBadGateway, 64, false},
		{"embedding limited 401", http.StatusUnauthorized, 64, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newTruncatedBodyServer(tt.status)
			defer server.Close()

			// ExtraHeaders stays nil: the read limit is independent of it.
			client := NewClient(&ClientConfig{
				APIKey:             "sk-test",
				BaseURL:            server.URL,
				ErrorBodyReadLimit: tt.limit,
			})

			var err error
			if tt.chat {
				err = callChatCompletion(client)
			} else {
				err = callEmbedding(client)
			}
			require.Error(t, err)
			assert.NotContains(t, err.Error(), interruptedBodyFragment)
			switch {
			case tt.chat && tt.limit == 0:
				var statusErr *APIStatusError
				require.ErrorAs(t, err, &statusErr, "status tipado mesmo com corpo truncado")
				assert.Equal(t, tt.status, statusErr.StatusCode)
				assert.EqualError(t, err, "API error ("+strconv.Itoa(tt.status)+")")
				assert.NotContains(t, err.Error(), "read response")
			case tt.chat:
				assert.EqualError(t, err, "API error ("+strconv.Itoa(tt.status)+"): body unavailable: redaction not guaranteed")
			case tt.limit == 0:
				assert.True(t, strings.HasPrefix(err.Error(), "read response: "), "got %q", err.Error())
				assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
				assert.NotContains(t, err.Error(), "API error")
			default:
				assert.EqualError(t, err, "API error ("+strconv.Itoa(tt.status)+"): body unavailable: redaction not guaranteed")
			}
		})
	}
}
```

Acrescentar o import `"strconv"` (o `io` já é usado).

- [ ] **Step 4: Substituir `TestClient_NonOK_LegacyPreservesRawBody` (linhas 644–656) por**

```go
func TestClient_NonOK_ChatTypedEmbeddingLegacy(t *testing.T) {
	const raw = `{"detail":"body containing \u0073\u006b-test"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(raw))
	}))
	defer server.Close()

	t.Run("chat_status_tipado_sem_conteudo_upstream", func(t *testing.T) {
		client := NewClient(&ClientConfig{APIKey: "sk-test", BaseURL: server.URL})
		err := callChatCompletion(client)
		require.Error(t, err)
		var statusErr *APIStatusError
		require.ErrorAs(t, err, &statusErr)
		assert.Equal(t, http.StatusUnauthorized, statusErr.StatusCode)
		assert.EqualError(t, err, "API error (401)")
		assert.NotContains(t, err.Error(), raw, "caminho Chat não incorpora o corpo bruto")
		assert.NotContains(t, err.Error(), "detail")
	})

	t.Run("embedding_preserva_corpo_bruto_legacy", func(t *testing.T) {
		client := NewClient(&ClientConfig{APIKey: "sk-test", BaseURL: server.URL})
		assert.EqualError(t, callEmbedding(client), "API error (401): "+raw,
			"Embeddings mantém cobertura independente do comportamento legado")
	})
}
```

- [ ] **Step 5: Rodar o contrato e registrar o vermelho comportamental**

Run: `go test ./internal/adapters/ai/openai -run '^TestClient_' -count=1`
Expected: compila e FAIL — `TestClient_CreateChatCompletion_Error` (statusErr nil / "Invalid API key" presente), `TestClient_NonOK_ChatTypedEmbeddingLegacy/chat_...` (idem) e `TestClient_NonOK_InterruptedBody/chat_legacy_*` (erro de leitura ou texto upstream em vez de `*APIStatusError`).

## Phase 23: Fixtures de `provider_test.go` em JSON de wire

> **Execution:** non-blocking — level 23 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 25: `provider_test.go` — fixtures de resposta como JSON de wire

**Depends on:** [24]

**Files:**
- Modify: `internal/adapters/ai/openai/provider_test.go:67-152` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestProvider_Complete' -count=1` — expected PASS (compila hoje e segue compilando após o split, pois deixa de nomear o tipo de mensagem de resposta).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada novo (JSON de wire).
- Produces: fixtures de resposta independentes do tipo Go da mensagem de resposta.

- [ ] **Step 1: Substituir as duas fixtures**

- `TestProvider_Complete` (linhas 67–131): remover `mockResp := ChatCompletionResponse{...}` e no handler trocar `json.NewEncoder(w).Encode(mockResp)` por:

```go
_, _ = io.WriteString(w, `{"id":"chatcmpl-prov","object":"chat.completion","created":1700000000,"model":"gpt-4-turbo-preview","choices":[{"index":0,"message":{"role":"assistant","content":"The answer is 42."},"finish_reason":"stop"}],"usage":{"prompt_tokens":15,"completion_tokens":10,"total_tokens":25}}`)
```

  manter todas as asserções sobre `resp` e `<-captured`.
- `TestProvider_Complete_WithSystemPrompt` (handler, linhas 145–151): trocar `json.NewEncoder(w).Encode(ChatCompletionResponse{...})` por:

```go
_, _ = io.WriteString(w, `{"id":"chatcmpl-sys","object":"chat.completion","model":"gpt-4-turbo-preview","choices":[{"index":0,"message":{"role":"assistant","content":"Sure!"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`)
```
- Acrescentar `io` ao import; `encoding/json` continua usado para decodificar `ChatCompletionRequest`.

- [ ] **Step 2: Rodar o foco**

Run: `go test ./internal/adapters/ai/openai -run '^TestProvider_Complete' -count=1`
Expected: PASS.

## Phase 24: Fixture de `custom_provider_test.go` em JSON de wire

> **Execution:** non-blocking — level 24 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 26: `custom_provider_test.go` — fixture de resposta como JSON de wire

**Depends on:** [25]

**Files:**
- Modify: `internal/adapters/ai/openai/custom_provider_test.go:26-34` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestProvider_' -count=1` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada novo (JSON de wire).
- Produces: fixture de resposta independente do tipo Go da mensagem de resposta.

- [ ] **Step 1: Substituir a fixture (linhas 26–33)**

Trocar:

```go
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
			ID:      "chatcmpl-custom",
			Object:  "chat.completion",
			Model:   model,
			Choices: []Choice{{Index: 0, Message: ChatMessage{Role: "assistant", Content: "ok"}, FinishReason: "stop"}},
			Usage:   Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2},
		})
```

por:

```go
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-custom","object":"chat.completion","model":"modelo-1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
```

Ajustar imports: adicionar `io` e remover `encoding/json` se não houver outro uso no arquivo (verificar com `go vet`).

- [ ] **Step 2: Rodar o foco**

Run: `go test ./internal/adapters/ai/openai -run '^TestProvider_' -count=1`
Expected: PASS.

## Phase 25: Testes de contrato do split de tipos — primeiro

> **Execution:** non-blocking — level 25 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 27: `chat_contract_test.go` — contrato de entrada multipart e resposta estritamente textual

**Depends on:** [26]

**Files:**
- Create: `internal/adapters/ai/openai/chat_contract_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestChatContract' -count=1` — compila e expected **FAIL** comportamental em `TestChatContractInputContent` (`ChatMessage.Content` ainda é `string`, não `any`). O teste vermelho é o deliverable desta task.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ChatMessage`, `ChatCompletionRequest`, `Choice`, `NewClient`, `CreateChatCompletion`, `mediamap.ChatPart` (todos existentes).
- Produces: contrato do split (entrada `Content any` serializa string em texto-only e array de partes em multipart; resposta decodifica `content` estritamente como string e rejeita numérico).

- [ ] **Step 1: Write the test file**

```go
package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
)

// TestChatContractInputContent pins the input contract: ChatMessage.Content is
// any so text-only stays a JSON string (byte-identical) and attachments
// serialize as a []mediamap.ChatPart array.
func TestChatContractInputContent(t *testing.T) {
	content, ok := reflect.TypeOf(ChatMessage{}).FieldByName("Content")
	require.True(t, ok)
	require.Equal(t, reflect.Interface, content.Type.Kind(),
		"ChatMessage.Content (entrada) deve ser any: string sem anexos, []mediamap.ChatPart com anexos")

	msg := ChatMessage{Role: "user"}
	reflect.ValueOf(&msg).Elem().FieldByName("Content").Set(reflect.ValueOf("oi"))
	raw, err := json.Marshal(ChatCompletionRequest{Model: "m", Messages: []ChatMessage{msg}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"model":"m","messages":[{"role":"user","content":"oi"}]}`, string(raw),
		"texto-only continua content string")

	reflect.ValueOf(&msg).Elem().FieldByName("Content").Set(reflect.ValueOf([]mediamap.ChatPart{{Type: "text", Text: "oi"}}))
	raw, err = json.Marshal(ChatCompletionRequest{Model: "m", Messages: []ChatMessage{msg}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"oi"}]}]}`, string(raw),
		"entrada multipart: content é o array de partes")
}

// TestChatContractResponseStrictText pins the response contract: Choice.Message
// decodes content strictly as string; a numeric content is an unmarshal error.
func TestChatContractResponseStrictText(t *testing.T) {
	message, ok := reflect.TypeOf(Choice{}).FieldByName("Message")
	require.True(t, ok)
	content, ok := message.Type.FieldByName("Content")
	require.True(t, ok)
	assert.Equal(t, reflect.String, content.Type.Kind(),
		"resposta decodifica content estritamente como string")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":42},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()
	client := NewClient(&ClientConfig{APIKey: "sk-test", BaseURL: server.URL})
	_, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model: "gpt-4", Messages: []ChatMessage{{Role: "user", Content: "Hi"}},
	})
	require.Error(t, err, "content numérico na resposta não pode ser aceito")
}
```

- [ ] **Step 2: Run it and record the failing baseline**

Run: `go test ./internal/adapters/ai/openai -run '^TestChatContract' -count=1`
Expected: FAIL — `expected: reflect.Interface, actual: reflect.String` em `TestChatContractInputContent` (o teste de resposta estrita já passa e permanece verde após o split).

## Phase 26: Erro tipado do Chat e tipo de resposta

> **Execution:** non-blocking — level 26 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 28: `client.go` — status tipado antes do read, `APIStatusError.HTTPStatus` e tipo `ChatResponseMessage`

**Depends on:** [27]

**Files:**
- Modify: `internal/adapters/ai/openai/client.go:124-165,218-291` — the one file this task writes.

**Verify:**
- `go test ./internal/adapters/ai/openai -run '^TestClient_' -count=1` — expected PASS (fecha o vermelho da Task 24).
- `go vet ./internal/adapters/ai/openai/...` — expected PASS (compila todas as fixtures e o arquivo de contrato; `TestChatContractInputContent` continua vermelho só na execução, até a Task 30).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato de erro da Task 24.
- Produces: `ChatResponseMessage` (Role/Content string/Name) ainda **não** usado por `Choice.Message`; `(*APIStatusError).HTTPStatus() int`; `CreateChatCompletion` com não-200 nativo retornando `*APIStatusError` **sem ler o corpo** e gateways (`ErrorBodyReadLimit > 0`) preservando o fluxo sanitizado/limitado.

- [ ] **Step 1: Acrescentar o tipo `ChatResponseMessage` (sem trocar `Choice.Message` ainda)**

Após a definição de `ChatMessage` (`client.go:131–135`), acrescentar:

```go
// ChatResponseMessage is one assistant message of ChatCompletionResponse:
// response content is always text. Decoded from responses once Choice.Message
// switches to it (Task 30); the probe handler (Task 29) already consumes it.
type ChatResponseMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	Name    string `json:"name,omitempty"`
}
```

- [ ] **Step 2: Tipar o erro e ler o status antes do corpo no Chat**

Em `APIStatusError` (`client.go:228–237`), atualizar o comentário e acrescentar o método:

```go
// APIStatusError reports an OpenAI failure by HTTP status only: the response
// body is never read or included, so no upstream content can travel with it
// (R9). Used by the custom endpoint path and the native Chat path.
type APIStatusError struct {
	StatusCode int
}

// Error returns the sanitized status message shared with the legacy routes.
func (e *APIStatusError) Error() string {
	return fmt.Sprintf("API error (%d)", e.StatusCode)
}

// HTTPStatus implements mediamap.StatusError so RetryEligible classifies it.
func (e *APIStatusError) HTTPStatus() int { return e.StatusCode }
```

Em `CreateChatCompletion` (`client.go:266–283`), substituir o trecho entre `defer resp.Body.Close()` e o decode do resultado por:

```go
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if c.errorBodyReadLimit > 0 {
			// Dedicated gateways keep their bounded, sanitized read
			// (upstreamerr.ReadHTTPError via readResponseBody).
			_, err := c.readResponseBody(resp)
			return nil, err
		}
		// Native path: status only; the body is never read, so a truncated or
		// huge body can neither become a read error nor leak upstream content.
		return nil, &APIStatusError{StatusCode: resp.StatusCode}
	}

	respBody, err := c.readResponseBody(resp)
	if err != nil {
		return nil, err
	}
```

Remover o bloco antigo `if resp.StatusCode != http.StatusOK { var apiErr APIError ... }` e a leitura antecipada do corpo. `CreateEmbedding` **não** muda (preserva o corpo bruto legado e a cobertura independente).

- [ ] **Step 3: Verificar**

Run: `go test ./internal/adapters/ai/openai -run '^TestClient_' -count=1`
Expected: PASS.

Run: `go vet ./internal/adapters/ai/openai/...`
Expected: PASS.

## Phase 27: Probe do handler com tipo de resposta estrito

> **Execution:** non-blocking — level 27 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 29: `handlers/bot.go` — probe decodifica `*openai.ChatResponseMessage`

**Depends on:** [28]

**Files:**
- Modify: `internal/api/handlers/bot.go:1345-1353` — the one file this task writes.

**Verify:** `go test ./internal/api/handlers -run 'TestProbeCustomEndpoint|TestValidate' -count=1` — expected PASS; `go vet ./internal/api/handlers/...` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `openai.ChatResponseMessage` (Task 28).
- Produces: `probeCustomEndpoint` continua exigindo `message` presente e `content` textual (numérico rejeitado), agora com `Content string` — preserva `bot_custom_style_probe_test.go:92–93` e `ai_validate_style_test.go:245` mesmo depois do split (Task 30).

- [ ] **Step 1: Trocar o tipo no struct de decodificação**

Em `internal/api/handlers/bot.go:1349`:

```go
		Choices []struct {
			Error   *json.RawMessage           `json:"error"`
			Message *openai.ChatResponseMessage `json:"message"`
		} `json:"choices"`
```

- [ ] **Step 2: Verificar os testes do probe e validação**

Run: `go test ./internal/api/handlers -run 'TestProbeCustomEndpoint|TestValidate' -count=1`
Expected: PASS.

Run: `go vet ./internal/api/handlers/...`
Expected: PASS.

## Phase 28: Split entrada/resposta

> **Execution:** non-blocking — level 28 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 30: `client.go` — split `ChatMessage` (entrada, `Content any`) / `ChatResponseMessage` (resposta, `Content string`)

**Depends on:** [29]

**Files:**
- Modify: `internal/adapters/ai/openai/client.go:124-165` — the one file this task writes.

**Verify:**
- `go test ./internal/adapters/ai/openai/... -count=1` — expected PASS (fecha o vermelho da Task 27; inclui `TestWireGolden`, `TestChatContract*`, `TestClient_*` e a suíte existente).
- `go vet ./internal/adapters/ai/openai/...` — expected PASS.
- `go test ./internal/adapters/ai/openrouter/... -count=1` — expected PASS (entrada com `Content: string` continua compilando; resposta lê `choice.Message.Content` string).
- `go test ./internal/api/handlers -run 'TestProbeCustomEndpoint|TestValidate' -count=1` — expected PASS.
- `go build ./...` — expected PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: contrato da Task 27; `ChatResponseMessage` e bot.go adaptado (Tasks 28–29); fixtures JSON das Tasks 24–26.
- Produces: `ChatMessage{Role, Content any, Name}` (entrada de `ChatCompletionRequest.Messages` e `ResponsesRequest.Input`) e `Choice.Message ChatResponseMessage` (resposta com `Content string`).

- [ ] **Step 1: Aplicar o split**

Substituir a definição de `ChatMessage` (`client.go:130–135`) por:

```go
// ChatMessage is one input message of ChatCompletionRequest.Messages or
// ResponsesRequest.Input. Content is a string on text-only requests (wire
// byte-identical to the previous typed string) or a parts array (for Chat:
// []mediamap.ChatPart) when attachments are sent. Responses decode into
// ChatResponseMessage; this input type is never used to decode a response.
type ChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
	Name    string `json:"name,omitempty"`
}
```

Manter `ChatResponseMessage` (Task 28) e em `Choice` (`client.go:157–164`) trocar `Message ChatMessage` por `Message ChatResponseMessage`.

- [ ] **Step 2: Rodar os gates**

Run: `go test ./internal/adapters/ai/openai/... -count=1`
Expected: PASS.

Run: `go vet ./internal/adapters/ai/openai/...`
Expected: PASS.

Run: `go test ./internal/adapters/ai/openrouter/... -count=1`
Expected: PASS.

Run: `go test ./internal/api/handlers -run 'TestProbeCustomEndpoint|TestValidate' -count=1`
Expected: PASS.

Run: `go build ./...`
Expected: PASS.

## Phase 29: Validação empírica do pico de memória

> **Execution:** non-blocking — level 29 of the dependency graph. 1 task, one subagent, dispatched as soon as its `Depends on:` tasks are approved and committed and its file is free; it does not wait for the previous phase to finish.

### Task 31: `peak_memory_test.go` — mede o pico real da completion de pior caso (64 MiB) contra o teto de 640 MiB

**Depends on:** [30]

**Files:**
- Create: `internal/adapters/ai/mediamap/peak_memory_test.go` — the one file this task writes.

**Verify:** `go test ./internal/adapters/ai/mediamap -run '^TestWorstCaseWirePeakMemory$' -count=1 -v` — expected PASS; o log deve mostrar pico ≤ 640 MiB. Se o pico exceder o teto, o teste falha e o controller reavalia `AdmissionLimit` antes de P1–P5 (não alterar o limite silenciosamente).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `openai.NewProvider`, `Provider.Complete` (Tasks 30), `service.CompletionRequest/Message/MediaAttachment`.
- Produces: confirmação empírica do teto de 640 MiB/completion que sustenta `AdmissionLimit = 2` (seção de dimensionamento); roda antes de P1–P5 mergearem.

- [ ] **Step 1: Write the test file** (`package mediamap_test`, externa para importar `openai` sem ciclo)

```go
package mediamap_test

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/openai"
	"github.com/msgfy/linktor/internal/application/service"
)

// TestWorstCaseWirePeakMemory mede o pico de HeapAlloc de uma completion custom
// de pior caso (um anexo de 64 MiB => data URL de 85,33 MiB) para confirmar o
// teto de 640 MiB/completion que sustenta AdmissionLimit = 2. Deve rodar antes
// de P1–P5; se o teto for excedido, o limite é reavaliado pelo controller.
func TestWorstCaseWirePeakMemory(t *testing.T) {
	const ceiling = 640 << 20
	const raw = 64 << 20
	minBody := int64(base64.StdEncoding.EncodedLen(raw)) // 4 × ceil(67.108.864 / 3) = 89.478.488 bytes
	var gets, posts, bodyBytes atomic.Int64
	var postHeap atomic.Uint64
	payload := make([]byte, raw)
	copy(payload, []byte("\x89PNG\r\n\x1a\n"))
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "expected GET", http.StatusMethodNotAllowed)
			return
		}
		gets.Add(1)
		_, _ = w.Write(payload)
	}))
	defer mediaSrv.Close()
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "expected POST", http.StatusMethodNotAllowed)
			return
		}
		posts.Add(1)
		// Antes de drenar o POST, o cliente ainda retém o JSON serializado.
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		postHeap.Store(m.HeapAlloc)
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil {
			http.Error(w, "incomplete POST", http.StatusInternalServerError)
			return
		}
		bodyBytes.Store(n)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-peak","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer apiSrv.Close()

	p := openai.NewProvider(&openai.ProviderConfig{
		APIKey:              "sk-peak",
		BaseURL:             apiSrv.URL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
	})
	req := &service.CompletionRequest{
		Model: "m",
		Messages: []service.Message{{
			Role:    "user",
			Content: "olha",
			Attachments: []service.MediaAttachment{{
				Type: "image", MimeType: "image/png", Filename: "grande.png", URL: mediaSrv.URL + "/grande.png",
			}},
		}},
	}

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	baseline := before.HeapAlloc

	var wg sync.WaitGroup
	var peak, samples uint64
	done := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				samples++
				peak = max(peak, m.HeapAlloc)
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, err := p.Complete(ctx, req)
	close(done)
	wg.Wait()
	require.NoError(t, err)
	require.Equal(t, int64(1), gets.Load())
	require.Equal(t, int64(1), posts.Load())
	require.GreaterOrEqual(t, bodyBytes.Load(), minBody, "POST sem a mídia de 64 MiB")
	require.Positive(t, samples, "nenhuma amostra periódica durante Complete")
	require.Greater(t, postHeap.Load(), baseline, "sem aumento de HeapAlloc durante o POST")

	got := max(peak, postHeap.Load()) - baseline
	t.Logf("pico HeapAlloc na completion de pior caso (64 MiB): %.1f MiB (teto %d MiB)",
		float64(got)/(1<<20), ceiling>>20)
	require.LessOrEqual(t, got, uint64(ceiling),
		"pico real excedeu o teto de 640 MiB que sustenta AdmissionLimit = 2; reavaliar o limite antes de P1–P5")
}
```

- [ ] **Step 2: Rodar a medição**

Run: `go test ./internal/adapters/ai/mediamap -run '^TestWorstCaseWirePeakMemory$' -count=1 -v`
Expected: PASS com log `pico HeapAlloc na completion de pior caso (64 MiB): ... MiB (teto 640 MiB)` ≤ 640 MiB.

---

## Verificação final da spec (gate de aceite)

Após a Task 31 (controller, na branch da F0):

1. `go test ./internal/adapters/ai/openai/... ./internal/adapters/ai/mediamap/... -count=1` → PASS (inclui `TestWireGolden` sem `-update`, `TestChatContract*`, `TestClient_NonOK_*` e `TestWorstCaseWirePeakMemory`).
2. `go test ./internal/adapters/ai/openrouter/... -count=1` → PASS (consumidor de `ChatMessage`/`ChatCompletionResponse`, não alterado).
3. `go test ./internal/api/handlers -run 'TestProbeCustomEndpoint|TestValidate' -count=1` → PASS (validação estrita do probe com `ChatResponseMessage`: `bot_custom_style_probe_test.go:92–93` e `ai_validate_style_test.go:245`).
4. `go vet ./internal/adapters/ai/openai/... ./internal/api/handlers/...` → PASS.
5. `go build ./...` → PASS.
6. `golangci-lint run ./internal/adapters/ai/...` → limpo nos arquivos da spec; `golangci-lint run ./internal/api/handlers/...` limpo em `bot.go`.
7. `git diff --name-only <base>..HEAD` → usar como `<base>` o SHA do commit do plano aprovado (`docs(plano): ... (#46)`) na branch `feat/issue-46-f0-fundacao`, anterior à Task 1. Exigir exatamente a lista da seção **Arquivos tocados** (nada em `retry.go`, `completion_slot.go`, `internal/media/**`, `openrouter/**`, `anthropic/**`, `ollama/**`, `opencode/**`, use case/wiring).
8. Conferir que `TestWireGolden` passou sem `-update` (golden pré-extração intocado) e que o log de `TestWorstCaseWirePeakMemory` registrou pico ≤ 640 MiB.
