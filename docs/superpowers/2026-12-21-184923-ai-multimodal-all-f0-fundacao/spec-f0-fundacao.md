# Spec F0 — Fundação: pacote `mediamap` compartilhado (issue #46)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/46
Onda: 0. Depende de: — (todas as outras specs dependem desta).
Proposta revisada pelo `revisor-senior`: APROVADO COM RESSALVAS (v2); ressalvas m4/m5/S3 incorporadas abaixo.

## Goal

Extrair do pacote `internal/adapters/ai/openai` para um novo pacote compartilhado
`internal/adapters/ai/mediamap` a infraestrutura única de inferência multimodal de entrada
(fetch + tetos, classificação, degradação, helpers inline, partes Chat Completions, contrato de
entrada com split entrada/resposta, tipagem de erro do client openai, admissão de mídia e política
de retry), fazendo o caminho custom chat **delegar** sem alterar um byte do wire.

## Escopo

**Dentro:**
- `internal/adapters/ai/mediamap/` (novo pacote + testes);
- `internal/adapters/ai/openai/`: `input_media.go`, `inline_media.go`, `custom_types.go` (apenas a
  extração de `customChatPart` e subtipos), `client.go` (split entrada/resposta + tipagem de erro),
  `request_body.go`, `input_chat.go`, `input_responses.go` (pontos de delegação),
  `client_test.go` (atualização m4), golden files novos;
- primitiva de admissão de mídia no `mediamap`.

**Fora:**
- Envelope `customContent`, `textContent`, `chatPartsContent`, `responsesPartsContent`,
  `customResponsesPart` + seu marshaler (`input_text`) — **ficam no pacote openai** (B1: movê-los
  criaria dependência circular);
- `postWithRetry` e slot do custom (`retry.go`, `completion_slot.go`) — não tocados;
- pacotes anthropic/ollama/openrouter/opencode (P1–P5), use case/legado/wiring (G).

## Requisitos

1. **Fetch + tetos** — `mediamap.FetchWithBudget(ctx, att service.MediaAttachment, remaining int,
   policy egress.Policy) ([]byte, string)`: semântica idêntica a `fetchAttachmentMedia`
   (`input_media.go:59–77`): `validMediaURL` → `SizeBytes` declarado vs `media.MaxMediaBytes` e
   saldo **antes** do GET → `media.FetchMediaWithPolicy` → download vazio → saldo após download.
   O egress vira **parâmetro** (hoje lê `p.client.allowLocal`); cada adapter passa sua política.
2. **Vocabulário fechado de degradação** — mover os cinco motivos existentes
   (`invalid_url`, `too_large`, `empty_download`, `fetch_failed`, `provider_rejected`) e adicionar o
   motivo novo **`unsupported_media`** (detalhe: "tipo não suportado pelo provedor"), registrado em
   `IsClosedDegradeReason` (motivo não registrado desaparece do log — `input_media.go:148–155`).
3. **Contrato de preparação único** — `InputKind`, `AttachmentNote`, `DegradeReasonDetail`,
   `CombineTextNotes`, `LogAttachmentDegraded` (somente UUID canônico via `logMessageIDField`),
   moved as-is; mais a preparação de mensagem: dado (texto, anexos, saldo de orçamento,
   predicado de capacidade `Supports func(kind, mime string) bool`), devolve partes ordenadas,
   notas, contagem de partes efetivamente enviadas e débito do orçamento, com cancelamento via ctx.
   `Supports == false` → nota com `unsupported_media` (sem GET). As regras de ordem/saldo/contagem/
   cancelamento **não podem ser duplicadas nas verticais** (M3). Predicados: família OpenAI =
   sempre true; Anthropic = image∧{jpeg,png,gif,webp} ∨ (document∧pdf); Ollama = image.
4. **Helpers inline** — `ResolveInlineMIME` (resolvedor **permissivo de entrada**,
   `inline_media.go:15–27`; **não** substituir pelo resolvedor de saída
   `internal/media/mime.go:85–98` — S2), `InlineDataURL`, `InlineAudioFormat`, `InlineFilename`.
5. **Partes Chat Completions** — extrair `ChatPart` (ex-`customChatPart`,
   `custom_types.go:59–65`) + subtipos `ImageURL`/`InputAudio`/`File` + `MarshalJSON`
   (**preserva `text` mesmo vazio na parte `text`; o marshaler de Responses (`input_text`,
   `custom_types.go:112–122`) permanece intacto em openai — S3**). Mover como está; o mapeamento
   de requisito 3 produz `[]ChatPart`; cada adapter embrulha na sua representação de content.
6. **Split entrada/resposta no client openai (m2)** — `ChatMessage` hoje compartilha o tipo entre
   request (`ChatCompletionRequest.Messages`, `ResponsesRequest.Input`) e response
   (`Choices[].Message` — `client.go:117,131–135,159,297`). Separar: tipo de **entrada** com
   `Content any` (string sem anexos; array de partes com anexos) e tipo de **resposta** com
   `Content string`. Adaptar consumidores e fixtures do pacote **antes da onda 1** (OpenRouter
   consome esses tipos — `openrouter/provider.go:32,77–84`).
7. **Tipagem de erro do client openai (M4 + m4)** — `client.go:277–282` incorpora conteúdo
   upstream ao erro. Tipificar com status HTTP e **sem texto upstream** no caminho Chat. Atualizar
   `client_test.go:204,644–655`: o teste da mensagem original e o do corpo bruto (assertiva
   compartilhada Chat/Embeddings) passam a verificar **status tipado e ausência de conteúdo
   upstream** no Chat, preservando cobertura **independente** para Embeddings.
8. **Admissão de mídia (M1 + m5)** — primitiva `mediamap.Admission` (processo-wide, compartilhada
   entre os nativos): `Acquire(ctx) error` / `Release()`; limitado e **cancelável via ctx**;
   adquirida **antes do primeiro GET** e mantida **até o término do retry**. Instância default no
   pacote. O limite é constante cujo valor o plano do F0 fixa dimensionando pelo **pico real de
   memória por completion**: buffers de download + base64 + data URL + corpo JSON coexistindo
   (`input_chat.go:23–49`, `inline_media.go:31–36`, `client.go:246`), concorrência do custom e
   margem operacional — não apenas o tamanho expandido em base64. Texto-only **nunca adquire**.
   Contexto: 50 workers NATS em conversas distintas × 64 MiB = 3,125 GiB de pior caso
   (`nats/ai_consumer.go:148,487–488,524–531`).
9. **Política de retry (S1)** — compartilhada **apenas elegibilidade + logging**:
   `RetryEligible(err, sentAttachments) bool` (4xx real/reconhecido, anexos efetivamente enviados
   > 0, não cancelado) e log `ai_multimodal_retry_text_only`. **Sem interface genérica de
   transporte**: transporte, rate limiter e reconstrução pertencem a cada client.
10. **Delegação do custom chat** — `input_chat.go` (`mapChatAttachment`) e pontos de consumo em
    `input_responses.go`/`request_body.go` passam a usar o mediamap; envelope e construtores
    continuam os de openai. Wire byte-idêntico.

## Contratos-chave

```go
package mediamap

func FetchWithBudget(ctx context.Context, att service.MediaAttachment, remaining int,
    policy egress.Policy) ([]byte, string) // ([]byte, motivo fechado vazio em sucesso)

type Budget struct{ Remaining int } // 64 MiB por direção (media.MaxMediaBytes)

type Supports func(kind, mime string) bool

func PrepareChatMessage(ctx context.Context, text string, atts []service.MediaAttachment,
    budget *Budget, supports Supports) (parts []ChatPart, notes []string, sent int)

type Admission struct{ /* ... */ }
func (a *Admission) Acquire(ctx context.Context) error
func (a *Admission) Release()
var DefaultAdmission *Admission

func RetryEligible(err error, sentAttachments int) bool
```

Assinaturas exatas são refinadas no plano; os invariantes acima são contrato.

## Testes obrigatórios

- Unitários do pacote novo: matriz de fetch (URL inválida sem GET; `SizeBytes` acima do teto sem
  GET; download vazio; saldo excedido antes/depois; débito do tamanho real); classificação de
  `InputKind`; notas com motivo fechado; log com `unsupported_media` registrado; `Admission`
  (bloqueia além do limite, cancela via ctx, `Release` idempotente); `RetryEligible` (4xx/5xx/
  cancelado/zero anexos).
- Golden files (requisito 10 + m1): congelar **corpos HTTP completos** de Chat **e** Responses
  **antes** da extração — cenários: texto vazio, caracteres escapados, mídia isolada, partes
  mistas, degradação parcial, retry. Teste novo compara os corpos marshaled com os golden files.
  Golden files **não substituem** os testes comportamentais existentes (contagem de GETs,
  cancelamento, logs).
- `client_test.go` atualizado (m4): Chat com status tipado sem conteúdo upstream; Embeddings com
  cobertura independente mantida.
- Suíte existente do pacote openai verde (byte-a-byte).

## Critérios de aceite

- `go test ./internal/adapters/ai/openai/... ./internal/adapters/ai/mediamap/... -count=1` verde.
- Golden files batem com os corpos produzidos pós-extração (Chat e Responses).
- `golangci-lint run ./internal/adapters/ai/...` limpo nos arquivos da spec.
- Nenhum comportamento novo fora do openai/mediamap (P1–P5 e G consomem).