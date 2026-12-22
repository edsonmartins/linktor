# custombody V3 — Validação/extração de mídia Responses + scan de completion — Plano de implementação

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.
> **Execução:** um subagente por task, despachado pelo controller assim que as tasks em `Depends on:` estiverem aprovadas e commitadas e o arquivo da task estiver livre. O implementador nunca commita: o controller commita somente o arquivo listado em `Files:`.

**Goal:** Estender `internal/adapters/ai/custombody` para validar/extrair mídia das respostas Responses (`output[]`), fazer `ValidateResponses` delegar à validação/extração unificada e limitar `ScanCompletionJSON` a 32.768 tokens, corrigindo o achado 6 (estados `failed`/`in_progress` de `image_generation_call` deixam de gerar `MediaDiscard`/nota).

**Architecture:** Todo o trabalho fica em `internal/adapters/ai/custombody` (4 arquivos de teste novos + `media.go` novo + 3 edições em `custombody.go`). A decodificação isola cada item de `output[]` e cada parte de `content[]` via `json.RawMessage` (T46); a validação/extração de mídia (T48, `media.go`) usa a mesma decisão de validade do extrator Chat (`media.ResolveInlineMIME`) e alternativas URL/data em ordem, com teto de 50 MiB para data URL de áudio verificado antes do decode; `ValidateResponses` (T50) passa a delegar; o scanner ganha `ScanCompletionJSON` com teto de tokens e a duplicidade condicionada a `strict || apiKey != ""` (T52), mantendo `ScanJSON`/`ScanLegacyJSON` com teto 0. Cada task escreve exatamente um arquivo; testes vêm antes da implementação que os fecha (red compile/runtime documentado em cada task). Nenhum outro pacote é tocado.

**Tech Stack:** Go 1.26 (`go.mod`), `encoding/json`, `github.com/msgfy/linktor/internal/media` (F0: `ParseBase64DataURL`, `DecodeBase64`, `ResolveInlineMIME`, `NormalizeMIME`, `MaxMediaBytes`, `ResponsesAudioMaxBytes`), `testing`/`testify`.

## Restrições globais

- Escopo da spec V3: apenas `internal/adapters/ai/custombody/*`; sem adapter OpenAI (V6), sem use case (V4), sem NATS/JetStream, sem wiring (V7).
- Somente bots `Provider == "custom"` encaminham anexos; demais provedores logam `ai_attachment_not_forwarded_non_custom` e seguem texto-only (não tocado nesta fatia).
- Payload texto-only (sem anexos) permanece **byte a byte idêntico** nos dois estilos custom e nos provedores nativos (OpenAI nativo/OpenRouter) — esta fatia não altera serialização de request nem mapeamento do adapter.
- Tetos: 64 MiB binários por mídia e agregado inline por direção; **50 MiB** para data URL de áudio no Responses (`media.ResponsesAudioMaxBytes`, medido sobre a URL codificada **antes** do decode); 88 MiB de corpo JSON agregado só nas completions de conversa custom (aplicado pela V6; a V3 só respeita os tetos de decode).
- Segurança: bytes inline só são válidos com MIME concreto detectável (`media.ResolveInlineMIME` / `media.DetectMIME`); logs/erros nunca incluem credenciais, bytes binários nem URLs; `custombody` não ganha logging nesta fatia.
- Go 1.26 (`go.mod`), Windows: cada task verifica apenas os pacotes-alvo com `go test ./internal/adapters/ai/custombody/...` (ou `.../openai/...` nas tasks de delegação/scanner). A validação global fica no checkpoint do controller.
- **Um arquivo por task**; commits somente pelo controller, apenas com o arquivo da task. Antes de **cada commit** o controller atualiza o code graph index (`code-review-graph update`; se o grafo foi construído em outro branch, `build`), conforme `AGENTS.md:7–9` (responsabilidade do controller, ver Checkpoint).
- Spec-mãe e monólito: o monólito (`plano-ai-multimodal-attachments.md`) está **superado**; dele usa-se só o detalhe de T45–T52, ajustado pela spec V3 (ver seção de divergências, inclusive achado 6).

## Contratos consumidos da F0 (presentes no branch `feat/ai-multimodal-v3-custombody`, base `65126b0`)

Conferidos contra o código real em `internal/media/`:

```go
// internal/media/dataurl.go
const MaxMediaBytes = 64 << 20
const ResponsesAudioMaxBytes = 50 << 20
func DecodeBase64(raw string, limit int) ([]byte, bool)
func ParseBase64DataURL(raw string, limit int) (declared string, data []byte, ok bool)

// internal/media/mime.go
func NormalizeMIME(m string) string
func DetectMIME(data []byte) (string, bool)
func ResolveInlineMIME(declared string, data []byte) (string, bool)
```

- `ParseBase64DataURL` já checa o tamanho decodificado (com padding) antes de alocar e lê metadados por busca direta (`IndexByte`), sem `Split`.
- `ResolveInlineMIME` exige `DetectMIME` concreto (rejeita bytes nulos/`application/octet-stream`); MIME declarado concreto e não-octeto é preservado, senão devolve o detectado.
- Contratos existentes em `internal/adapters/ai/custombody/custombody.go` que **não** mudam de assinatura: `ResponsesMinOutputTokens = 16`, sentinelas `ErrInvalidResponse`/`ErrResponseFailed`/`ErrCredentialLeak`, `ResponsesResponse` (campos e `Text()`), `ScanJSON`, `ScanLegacyJSON`, `ValidateResponses(resp *ResponsesResponse, apiKey string) error`.

## Contratos-chave produzidos (spec V3)

```go
// internal/adapters/ai/custombody/media.go
type OutputMedia struct {
	Kind, URL, MIME, Format, Filename string
	Data                              []byte
}
type MediaDiscard struct {
	Index  int
	Reason string
}
func ValidateResponsesAndMedia(resp *ResponsesResponse, apiKey string) ([]OutputMedia, []MediaDiscard, error)

// internal/adapters/ai/custombody/custombody.go
func ValidateResponses(resp *ResponsesResponse, apiKey string) error // delega a ValidateResponsesAndMedia
func ScanCompletionJSON(respBody []byte, apiKey string, strict bool) error

type URLValue string // string ou {"url":...}; forma desconhecida vira ""

type ResponsesOutputItem struct {
	Type    string                 `json:"type"`
	Status  string                 `json:"status,omitempty"`
	Result  *string                `json:"result,omitempty"`
	Content []ResponsesContentItem `json:"content"`
}

type ResponsesContentItem struct {
	Type     string          `json:"type"`
	Text     *string         `json:"text"`
	ImageURL URLValue        `json:"image_url,omitempty"`
	AudioURL URLValue        `json:"audio_url,omitempty"`
	FileURL  URLValue        `json:"file_url,omitempty"`
	VideoURL URLValue        `json:"video_url,omitempty"`
	URL      URLValue        `json:"url,omitempty"`
	FileData string          `json:"file_data,omitempty"`
	Data     string          `json:"data,omitempty"`
	Format   json.RawMessage `json:"format,omitempty"`
	MimeType string          `json:"mime_type,omitempty"`
	Filename string          `json:"filename,omitempty"`
}
func (c ResponsesContentItem) FormatMIME() string
```

## Decisões e divergências (monólito × spec V3)

1. **Achado 6 (obrigatório) — `failed`/`in_progress` ignorados:** no T48 do monólito, qualquer `image_generation_call` não-`completed` chamava `add` sem dados e gerava `MediaDiscard{Reason: "invalid_media"}`; a downstream transformava isso em nota ao contato. A V3 separa:
   - `status == "failed"` ou `status == "in_progress"`: **ignorado** — não gera `OutputMedia`, não gera `MediaDiscard` e **não consome índice** (`index` não avança).
   - `status == "completed"` com `result` não vazio: tenta base64/data URL + `ResolveInlineMIME`; válido → imagem; inválido/ilegível → `invalid_media`; bytes decodificados sem MIME detectável → `undetectable_mime`.
   - `status == "completed"` com `result` ausente/nulo/vazio, ou qualquer outro status (inclusive `""`, `"queued"`, ou `status` de tipo errado que decodifica como `""`): item malformado → `MediaDiscard{Reason: "invalid_media"}`, consumindo índice.
   - Resposta só com `failed`/`in_progress` e sem texto: `ErrInvalidResponse`, `files` vazio e `discarded` vazio (sem nota/issue).
   - **Expectativa corrigida do teste do monólito:** o teste T61 do monólito (`TestOutputResponses_Extraction`, no pacote `openai`, V6) esperava `len(AttachmentIssues) == 4` (contando `failed` e `in_progress` como `invalid_media`). Com o achado 6, a expectativa correta passa a ser **2** issues: `invalid_media` (`completed` com `"!!not-base64!!"`) e `undetectable_mime` (24 bytes nulos). A V3 fixa essa expectativa no nível de `custombody` (`TestValidateResponsesAndMedia_MixedResponseCorrectedMonolithT61`, descartes nos índices 6 e 7); a V6 deve adotar 2 issues ao escrever seu plano/teste (a V3 não toca `internal/adapters/ai/openai`).
2. **`status` de tipo errado via JSON:** `ResponsesOutputItem.UnmarshalJSON` retorna imediatamente o erro de decode de `status`, antes de interpretar `result` ou `content`. Assim, mesmo quando `content` contém `output_text` malformado, `ResponsesResponse.UnmarshalJSON` recebe o erro de `status` e reduz o item a `{Type: "image_generation_call"}`. A validação gera um único `invalid_media` (índice 1 no subteste `malformed_status_via_json_decode_is_invalid_media_and_keeps_valid_siblings`), preservando o texto e a mídia dos irmãos válidos.
3. **Isolamento de `output[]`, ordem status→content e texto estrito:** `ResponsesResponse.UnmarshalJSON` decodifica item a item. `ResponsesOutputItem.UnmarshalJSON` lê `type` e `status` **antes** de interpretar `content` (que entra como `json.RawMessage`); para `image_generation_call` com `status == "failed"` ou `"in_progress"`, retorna cedo com `Type`/`Status` preenchidos e ignora `content` (mesmo de tipo incorreto ou com partes malformadas) — a validação então ignora o item sem `invalid_media`, sem `MediaDiscard` e sem consumir índice. Para os demais itens, `content[]` é decodificado por parte via `json.RawMessage`: parte `output_text` decodifica **somente** `text` (`*string`, estrito: `text` de tipo errado → `ErrInvalidResponse`) e ignora campos de mídia na mesma parte (compatível com o decoder atual, `custombody.go:156–162`, que apenas não tinha esses campos); parte de mídia com campo de tipo errado vira `{Type: <tipo>}` sem payload (descartada individualmente na validação). No nível de `output[]`, item `image_generation_call` com erro de decode (ex.: `status` de tipo errado) vira `{Type}` (→ `invalid_media` na validação); item `message` com erro de decode propaga o erro (derruba a resposta, conforme #16); outros tipos com erro são ignorados; entrada de `output[]` não-objeto é ignorada.
4. **`URLValue`:** aceita string JSON ou objeto com `url` string; qualquer outra forma (número, booleano, array, objeto com `url` não-string, `null`) vira `""` sem erro de decode. `ResponsesContentItem.FormatMIME()` lê `format` como string JSON ou objeto `{"type": string}`; qualquer outra forma vira `""`.
5. **Índice de `MediaDiscard`:** 1-based, na ordem de aparição em `resp.Output`, contando **todo candidato de mídia** passado por `add` (aceito ou descartado): partes de mídia conhecidas em `content[]` e `image_generation_call` avaliados. Partes não-mídia (texto, citações/anotações) e `image_generation_call` ignorados (`failed`/`in_progress`) não consomem índice. `OutputMedia`/`MediaDiscard` não são usados para alinhar anexos a itens no downstream (o índice só nomeia a nota/log `anexo-<n>`); ainda assim a regra fica fixada pelo teste misto.
6. **Alternativas e validade inline:** ordem das alternativas: URLs do tipo da parte (campo específico, depois `url`), depois dados inline (`data`, depois `file_data`). Alternativa `data:` é decodificada por `media.ParseBase64DataURL`; alternativa sem prefixo `data:` é tratada como base64 canônico por `media.DecodeBase64`. Ambas usam o limite restante agregado (`remaining`, inicial `media.MaxMediaBytes`); só bytes aceitos debitam `remaining`. A URL http(s) só é aceita com `Scheme` http/https, `Hostname()` não vazio, sem userinfo e sem fragmento. Para bytes inline, `MIME` final = `media.ResolveInlineMIME(declarado(data URL/mime_type), data)`; para URL, `MIME` só preserva `mime_type` após normalização e validação local como `tipo/subtipo` sem curingas, excluindo `application/octet-stream`. Declaração vazia ou inválida vira `""` sem descartar a URL ou apagar `Format` = `FormatMIME()` (o adapter V6 faz o fallback `Format`→MIME). Se nenhuma alternativa vence: `reason = "invalid_media"`, ou `"undetectable_mime"` se alguma alternativa chegou a decodificar bytes e falhou no MIME detectável.
7. **Teto de áudio por data URL:** para qualquer parte de mídia com `Kind == "audio"` (`input_audio`, `output_audio`, `audio_url`), uma alternativa que começa com `data:` (após `TrimSpace`) e tem `len(raw) > media.ResponsesAudioMaxBytes` (50 MiB) é rejeitada **antes do decode** e sem consumir `remaining`; uma alternativa válida posterior no mesmo item preserva o anexo. Para tipos não-áudio, data URLs continuam limitadas apenas por `remaining` (≤64 MiB).
8. **Ordem de validação:** `failed`/`resp.Error != nil` → `ErrResponseFailed`; parte `output_text` com `Text == nil` → `ErrInvalidResponse` (vence a checagem de credencial); credencial em `resp.Text()` (texto concatenado) → `ErrCredentialLeak`; extração; sem texto (`output_text`/top-level) e sem mídia válida → `ErrInvalidResponse` devolvendo os descartes já coletados (para log na V6). `incomplete` com texto ou mídia válida é aceito.
9. **`ValidateResponses`:** delega uma única vez a `ValidateResponsesAndMedia` (`_, _, err := ...; return err`), preservando assinatura e sentinelas; `openai.Client.CreateResponse` e o probe em `internal/api/handlers/bot.go` passam a aceitar mídia só reconhecível e continuam rejeitando `failed`/`error`/texto null/credencial.
10. **Scanner:** `ScanCompletionJSON` usa teto de 32.768 tokens de `json.Decoder.Token()` (vírgulas e `:` são elididos pelo decoder; limite inclusivo: 32.768 tokens aceitos; o 32.769º token é rejeitado com `ErrInvalidResponse`). A checagem do teto ocorre **depois** de `dec.Token()` e do tratamento de `io.EOF`, para que o JSON com exatamente o teto não seja rejeitado no EOF. `ScanJSON` mantém `strict=true, maxTokens=0` e `ScanLegacyJSON` mantém `strict=false, maxTokens=0`, ambos com o comportamento **atual** de duplicidade incondicional — verificado no código real (`custombody.go:112–122`): `ScanLegacyJSON(dup, "")` rejeita duplicata com `ErrInvalidResponse` (o `strict` só controla folding Unicode; a checagem de duplicata hoje não depende de `apiKey`). A duplicidade condicional (`strict || apiKey != ""`) vale **somente** para `ScanCompletionJSON`, via parâmetro próprio do `scanJSON` (`conditionalDup`): `ScanCompletionJSON(dup, "", false)` aceita duplicatas (Chat tokenless legado) e `ScanCompletionJSON(dup, "sk-...", false)`/`ScanCompletionJSON(dup, "", true)` rejeitam. Os wrappers sem teto (`ScanJSON`/`ScanLegacyJSON`) continuam aceitando JSON grande (>32.768 tokens), coberto em teste.
11. **Sem mudanças fora do escopo:** `Text()` e `ResponsesResponse` campos/tags permanecem; não há novo logging neste pacote; nenhuma dependência nova.

## Baseline verificado neste worktree (`65126b0`)

```text
go test ./internal/adapters/ai/custombody/... -count=1   → PASS (22 testes/subtestes)
go test ./internal/adapters/ai/openai/... -count=1       → PASS (103 testes/subtestes)
```

Arquivos existentes hoje em `internal/adapters/ai/custombody/`: apenas `custombody.go` e `custombody_test.go`.

---

## Phase 1: Nível 1 do grafo

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched immediately.

### Task 1: Testes dos tipos de mídia em `custombody` (T45)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/custombody/custombody_media_types_test.go`

**Verify:** `go test ./internal/adapters/ai/custombody/... -run 'TestURLValueAndFormatMIME|TestResponsesUnmarshalJSON_' -v` — Expected: FAIL [build failed] — `undefined: URLValue` (também `part.VideoURL`, `item.Status`, `item.Result` e `FormatMIME` ausentes). Red baseline compile-red no pacote; a Task 2 fecha.

**Acceptance criteria:**
- `URLValue` aceita string JSON e `{"url":"..."}`, e forma desconhecida (`123`, `{"url":123}`) vira `""` sem erro de decode.
- `FormatMIME` lê `format` como string ou `{"type":"..."}`; forma desconhecida vira `""`.
- `ResponsesOutputItem` expõe `Status` e `Result *string` (string vira ponteiro; `null`/não-string deixa nil) e `ResponsesContentItem` expõe `VideoURL` e demais campos de mídia.
- `UnmarshalJSON` de `ResponsesOutputItem` isola parte de mídia malformada (`{Type}` sem payload, sem erro); em parte `output_text` decodifica só `text` — campos de mídia malformados na mesma parte são ignorados e apenas `text` de tipo errado retorna `ErrInvalidResponse`.
- `status` é lido antes de `content`: `image_generation_call` `failed`/`in_progress` com `content` de tipo incorreto ou partes malformadas decodifica com `Status` preservado e sem erro.
- `image_generation_call` com `status: 123` e `content` com `output_text.text: 123` é reduzido a `{Type}`, sem erro no decode da resposta.
- `UnmarshalJSON` de `ResponsesResponse` isola item `image_generation_call` malformado (`{Type}`), preserva texto e itens válidos, e ainda derruba a resposta quando `output_text.text` tem tipo errado.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada de tasks anteriores.
- Produces: arquivo de teste do pacote `custombody`; define o helper `strPtr(s string) *string` (reutilizado pelas Tasks 3 e 5) e os testes `TestURLValueAndFormatMIME`, `TestResponsesUnmarshalJSON_IsolatesParts` e `TestResponsesUnmarshalJSON_StatusBeforeContentAndTextIsolation`.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/custombody/custombody_media_types_test.go`:

```go
package custombody

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func strPtr(s string) *string { return &s }

func TestURLValueAndFormatMIME(t *testing.T) {
	var part ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"output_image","image_url":{"url":"https://cdn.example/a.png"}}`), &part))
	require.Equal(t, URLValue("https://cdn.example/a.png"), part.ImageURL)

	require.NoError(t, json.Unmarshal([]byte(`{"type":"input_audio","format":{"type":"audio/wav"}}`), &part))
	require.Equal(t, "audio/wav", part.FormatMIME())

	require.NoError(t, json.Unmarshal([]byte(`{"type":"input_audio","format":"audio/mpeg"}`), &part))
	require.Equal(t, "audio/mpeg", part.FormatMIME())

	var bad ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"output_image","image_url":123}`), &bad))
	require.Equal(t, URLValue(""), bad.ImageURL)

	var badObj ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"output_image","image_url":{"url":123}}`), &badObj))
	require.Equal(t, URLValue(""), badObj.ImageURL)

	var unknownFormat ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"input_audio","format":123}`), &unknownFormat))
	require.Equal(t, "", unknownFormat.FormatMIME())

	var video ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"video_url","video_url":{"url":"https://cdn.example/v.mp4"}}`), &video))
	require.Equal(t, URLValue("https://cdn.example/v.mp4"), video.VideoURL)

	var file ResponsesContentItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"input_file","file_url":"https://cdn.example/d.pdf","url":{"url":"https://cdn.example/e.pdf"},"file_data":"data:application/pdf;base64,JVBERi0xLjQ=","data":"JVBERi0xLjQ=","format":"application/pdf","mime_type":"application/pdf","filename":"d.pdf"}`), &file))
	require.Equal(t, URLValue("https://cdn.example/d.pdf"), file.FileURL)
	require.Equal(t, URLValue("https://cdn.example/e.pdf"), file.URL)
	require.Equal(t, "data:application/pdf;base64,JVBERi0xLjQ=", file.FileData)
	require.Equal(t, "JVBERi0xLjQ=", file.Data)
	require.Equal(t, "application/pdf", file.FormatMIME())
	require.Equal(t, "application/pdf", file.MimeType)
	require.Equal(t, "d.pdf", file.Filename)

	var item ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"image_generation_call","status":"completed","result":"AAAA"}`), &item))
	require.Equal(t, "completed", item.Status)
	require.NotNil(t, item.Result)
	require.Equal(t, "AAAA", *item.Result)

	var nullResult ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"image_generation_call","status":"completed","result":null}`), &nullResult))
	require.Nil(t, nullResult.Result)

	var wrongResult ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"image_generation_call","status":"completed","result":123}`), &wrongResult))
	require.Equal(t, "completed", wrongResult.Status)
	require.Nil(t, wrongResult.Result)
}

func TestResponsesUnmarshalJSON_IsolatesParts(t *testing.T) {
	var item ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"message","content":[
		{"type":"output_text","text":"ok"},
		{"type":"output_image","image_url":123},
		{"type":"output_image","data":123}
	]}`), &item))
	require.Len(t, item.Content, 3)
	require.NotNil(t, item.Content[0].Text)
	require.Equal(t, "ok", *item.Content[0].Text)
	require.Equal(t, "output_image", item.Content[1].Type)
	require.Equal(t, URLValue(""), item.Content[1].ImageURL)
	require.Equal(t, "output_image", item.Content[2].Type)
	require.Equal(t, "", item.Content[2].Data)

	var badText ResponsesOutputItem
	err := json.Unmarshal([]byte(`{"type":"message","content":[{"type":"output_text","text":123}]}`), &badText)
	require.ErrorIs(t, err, ErrInvalidResponse)

	var resp ResponsesResponse
	require.NoError(t, json.Unmarshal([]byte(`{"status":"completed","output":[
		{"type":"message","content":[{"type":"output_text","text":"ok"}]},
		{"type":"image_generation_call","status":123,"result":"AAAA","content":[{"type":"output_text","text":123}]},
		{"type":"reasoning","content":[{"type":"summary_text","text":123}]}
	]}`), &resp))
	require.Len(t, resp.Output, 3)
	require.Equal(t, "ok", resp.Text())
	require.Equal(t, "message", resp.Output[0].Type)
	require.Equal(t, ResponsesOutputItem{Type: "image_generation_call"}, resp.Output[1])

	var badResp ResponsesResponse
	err = json.Unmarshal([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":123}]}]}`), &badResp)
	require.ErrorIs(t, err, ErrInvalidResponse)
}

func TestResponsesUnmarshalJSON_StatusBeforeContentAndTextIsolation(t *testing.T) {
	// output_text decodes only text: malformed media fields on the same part
	// keep the current decoder behavior (ignored) and never fail the response.
	var item ResponsesOutputItem
	require.NoError(t, json.Unmarshal([]byte(`{"type":"message","content":[
		{"type":"output_text","text":"ok","data":123,"filename":123,"mime_type":123,"image_url":123},
		{"type":"output_image","image_url":"https://cdn.example/ok.png"}
	]}`), &item))
	require.Len(t, item.Content, 2)
	require.NotNil(t, item.Content[0].Text)
	require.Equal(t, "ok", *item.Content[0].Text)
	require.Equal(t, "", item.Content[0].Data)
	require.Equal(t, "", item.Content[0].Filename)
	require.Equal(t, "output_image", item.Content[1].Type)
	require.Equal(t, URLValue("https://cdn.example/ok.png"), item.Content[1].ImageURL)

	var badText ResponsesOutputItem
	err := json.Unmarshal([]byte(`{"type":"message","content":[{"type":"output_text","text":123,"image_url":"https://cdn.example/ok.png"}]}`), &badText)
	require.ErrorIs(t, err, ErrInvalidResponse)

	// status is read before content: non-terminal image_generation_call items
	// with malformed content keep their status and never fail the response.
	var resp ResponsesResponse
	require.NoError(t, json.Unmarshal([]byte(`{"status":"completed","output":[
		{"type":"message","content":[{"type":"output_text","text":"ok"}]},
		{"type":"image_generation_call","status":"failed","content":123,"result":"AAAA"},
		{"type":"image_generation_call","status":"in_progress","content":[{"type":"output_text","text":123}]},
		{"type":"image_generation_call","status":"completed","result":"AAAA"}
	]}`), &resp))
	require.Len(t, resp.Output, 4)
	require.Equal(t, "ok", resp.Text())
	require.Equal(t, "failed", resp.Output[1].Status)
	require.Equal(t, "in_progress", resp.Output[2].Status)
	require.Equal(t, "completed", resp.Output[3].Status)
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/custombody/... -run 'TestURLValueAndFormatMIME|TestResponsesUnmarshalJSON_' -v`
Expected: FAIL [build failed] — `undefined: URLValue` / `part.VideoURL` / `item.Status` / `item.Result`.

---

## Phase 2: Nível 2 do grafo

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as they become available.

### Task 2: Estender tipos e decodificação isolada em `custombody` (T46)

**Depends on:** [1]

**Files:**
- Modify: `internal/adapters/ai/custombody/custombody.go` — `ResponsesOutputItem` com `Status`/`Result`; `URLValue`; campos de mídia e `FormatMIME` em `ResponsesContentItem`; `UnmarshalJSON` de `ResponsesResponse` e `ResponsesOutputItem`. Mantém `Text`, `ScanJSON`, `ScanLegacyJSON` e `ValidateResponses` antigos.

**Verify:** `go test ./internal/adapters/ai/custombody/... -count=1` — Expected: PASS (testes da Task 1 + suíte existente da #16).

**Acceptance criteria:**
- Bloco dos tipos substituído exatamente com tags/assinaturas do contrato; `URLValue.UnmarshalJSON` nunca falha; `FormatMIME` cobre string e `{"type":...}`.
- `ResponsesOutputItem.UnmarshalJSON` lê `type`/`status` antes de `content` (`json.RawMessage`): em `image_generation_call`, retorna imediatamente o erro de decode de `status`; `failed`/`in_progress` retornam sem erro antes de interpretar `content`/`result`. Nos demais casos, decodifica `content[]` por parte — `output_text` decodifica só `text` (estrito: tipo errado → `ErrInvalidResponse`) e ignora campos de mídia; parte de mídia malformada vira `{Type}` sem payload.
- `ResponsesResponse.UnmarshalJSON` preserva os demais campos via alias, isola erro de decode de `image_generation_call` reduzindo a `{Type}`, propaga erro de item `message`, ignora outros tipos com erro e entradas não-objeto.
- Nenhuma outra parte do arquivo muda (`ScanJSON`/`ScanLegacyJSON`/`ValidateResponses`/`Text` intactos nesta task).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (testes); `errors`, `encoding/json` já importados no arquivo.
- Produces: `ResponsesOutputItem{Type, Status string; Result *string; Content []ResponsesContentItem}`; `URLValue`; `ResponsesContentItem{Type, Text, ImageURL, AudioURL, FileURL, VideoURL, URL, FileData, Data, Format, MimeType, Filename}`; `(ResponsesContentItem).FormatMIME() string`; `(*ResponsesResponse).UnmarshalJSON`; `(*ResponsesOutputItem).UnmarshalJSON`.

- [ ] **Step 1: Substituir as definições de `ResponsesOutputItem` e `ResponsesContentItem`**

Em `internal/adapters/ai/custombody/custombody.go`, substituir o bloco atual de `// ResponsesOutputItem is one entry of output[].` até o fim do tipo `ResponsesContentItem` (linhas 150–162) por:

```go
// ResponsesOutputItem is one entry of output[]. Status/Result carry
// image_generation_call output; Content carries message parts.
type ResponsesOutputItem struct {
	Type    string                 `json:"type"`
	Status  string                 `json:"status,omitempty"`
	Result  *string                `json:"result,omitempty"`
	Content []ResponsesContentItem `json:"content"`
}

// URLValue decodes a media URL field that may be a JSON string or an object
// carrying "url" (e.g. {"url": "https://..."}). Unknown shapes are ignored
// instead of failing the whole response decode.
type URLValue string

func (v *URLValue) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*v = URLValue(s)
		return nil
	}
	var obj struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(data, &obj); err == nil {
		*v = URLValue(obj.URL)
		return nil
	}
	*v = ""
	return nil
}

// ResponsesContentItem is one entry of output[].content[]. Text is a pointer so
// a missing key or explicit null is distinguishable from an explicit empty
// string (explicit "" is valid; missing/null is not). Media fields mirror the
// known Responses media parts; citations/annotations are never read.
type ResponsesContentItem struct {
	Type     string          `json:"type"`
	Text     *string         `json:"text"`
	ImageURL URLValue        `json:"image_url,omitempty"`
	AudioURL URLValue        `json:"audio_url,omitempty"`
	FileURL  URLValue        `json:"file_url,omitempty"`
	VideoURL URLValue        `json:"video_url,omitempty"`
	URL      URLValue        `json:"url,omitempty"`
	FileData string          `json:"file_data,omitempty"`
	Data     string          `json:"data,omitempty"`
	Format   json.RawMessage `json:"format,omitempty"`
	MimeType string          `json:"mime_type,omitempty"`
	Filename string          `json:"filename,omitempty"`
}

// FormatMIME extracts a MIME from format when it is a string or {"type":...}.
func (c ResponsesContentItem) FormatMIME() string {
	if len(c.Format) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(c.Format, &s); err == nil {
		return s
	}
	var obj struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(c.Format, &obj); err == nil {
		return obj.Type
	}
	return ""
}
```

- [ ] **Step 2: Adicionar os dois `UnmarshalJSON`**

Logo após a definição de `ResponsesUsage` (antes de `func (r *ResponsesResponse) Text()`) inserir:

```go
// UnmarshalJSON isolates malformed media in output[] without weakening the
// envelope or strict decoding of message content.
func (r *ResponsesResponse) UnmarshalJSON(data []byte) error {
	type responseAlias ResponsesResponse
	var decoded responseAlias
	wire := struct {
		*responseAlias
		Output []json.RawMessage `json:"output"`
	}{responseAlias: &decoded}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	for _, raw := range wire.Output {
		var probe struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			continue
		}
		var item ResponsesOutputItem
		if err := json.Unmarshal(raw, &item); err != nil {
			if errors.Is(err, ErrInvalidResponse) {
				return err
			}
			switch probe.Type {
			case "image_generation_call":
				// Keep its type for the extractor's invalid_media issue.
				item = ResponsesOutputItem{Type: probe.Type}
			case "message":
				return err
			default:
				continue
			}
		}
		decoded.Output = append(decoded.Output, item)
	}
	*r = ResponsesResponse(decoded)
	return nil
}

// UnmarshalJSON decodes type and status before interpreting content. Content
// is parsed part by part: a media part with a wrong-typed field is reduced to
// its type with no payload (so validation discards only that part) instead of
// failing the whole response. output_text decodes only text (strict: a
// malformed text value fails the response) and ignores media fields, matching
// the previous decoder. Non-terminal image_generation_call items (failed or
// in_progress) return before content is parsed, so malformed content cannot
// turn an ignored state into a malformed item.
func (o *ResponsesOutputItem) UnmarshalJSON(data []byte) error {
	var wire struct {
		Type    string          `json:"type"`
		Status  json.RawMessage `json:"status,omitempty"`
		Result  json.RawMessage `json:"result,omitempty"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*o = ResponsesOutputItem{Type: wire.Type}
	if wire.Type == "image_generation_call" && len(wire.Status) > 0 {
		if err := json.Unmarshal(wire.Status, &o.Status); err != nil {
			return err
		}
		if o.Status == "failed" || o.Status == "in_progress" {
			return nil
		}
	}
	if len(wire.Result) > 0 && string(wire.Result) != "null" {
		var result string
		if err := json.Unmarshal(wire.Result, &result); err == nil {
			o.Result = &result
		}
	}
	var rawParts []json.RawMessage
	if len(wire.Content) > 0 && string(wire.Content) != "null" {
		if err := json.Unmarshal(wire.Content, &rawParts); err != nil {
			return err
		}
	}
	for _, raw := range rawParts {
		var probe struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(raw, &probe)
		if probe.Type == "output_text" {
			var text struct {
				Text *string `json:"text"`
			}
			if err := json.Unmarshal(raw, &text); err != nil {
				return ErrInvalidResponse
			}
			o.Content = append(o.Content, ResponsesContentItem{Type: "output_text", Text: text.Text})
			continue
		}
		var part ResponsesContentItem
		if err := json.Unmarshal(raw, &part); err != nil {
			part = ResponsesContentItem{Type: probe.Type}
		}
		o.Content = append(o.Content, part)
	}
	return nil
}
```

- [ ] **Step 3: Run tests and watch them pass**

Run: `go test ./internal/adapters/ai/custombody/... -count=1`
Expected: PASS.

---

## Phase 3: Nível 3 do grafo

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as they become available.

### Task 3: Testes de `ValidateResponsesAndMedia` e do achado 6 (T47)

**Depends on:** [2]

**Files:**
- Create: `internal/adapters/ai/custombody/custombody_media_validate_test.go`

**Verify:** `go test ./internal/adapters/ai/custombody/... -run TestValidateResponsesAndMedia -v` — Expected: FAIL [build failed] — `undefined: ValidateResponsesAndMedia` / `OutputMedia` / `MediaDiscard`. Red baseline compile-red; a Task 4 fecha.

**Acceptance criteria:**
- Mídia só reconhecível (PNG real) aceita; bytes nulos/sem MIME detectável rejeitados com `undetectable_mime` (sozinhos → `ErrInvalidResponse`; com texto → descarte).
- Partes conhecidas (`output_image`, `input_image`, `output_file`, `output_audio`, `input_file`, `video_url`) aceitas; alternativa URL inválida→válida; `video_url` lido do campo.
- `failed`/`error`, `output_text` null, credencial e `incomplete` preservados.
- Data URL de áudio em `audio_url` com exatamente 50 MiB aceita; com 4 bytes a mais rejeitada antes do decode (`invalid_media`), preservando URL alternativa válida no mesmo item.
- **Achado 6:** `failed` e `in_progress` em `image_generation_call` não geram anexo, `MediaDiscard` nem índice (inclusive via JSON com `content` de tipo incorreto ou partes malformadas); malformados (`completed` inválido/vazio, status ausente/errado/desconhecido) geram `invalid_media`. `status: 123` combinado com `output_text.text: 123` no mesmo item gera exatamente um `invalid_media`, sem perder os irmãos válidos. A resposta mista corrigida (equivalente ao T61 do monólito) retorna 5 mídias e só 2 descartes (`invalid_media` índice 6, `undetectable_mime` índice 7).
- **Compatibilidade de texto:** parte `output_text` com campo de mídia malformado (`data:123`, `filename:123`, `image_url:123`) é decodificada e preserva o texto; só `text` inválido derruba o decode.
- **Metadados de URL:** ramo de URL devolve MIME normalizado concreto (`Image/PNG`→`image/png`) ou `""` (vazio, em branco, `application/octet-stream`, `garbage`, sintaxe inválida ou curinga), preservando `Format` para o fallback da V6.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (`strPtr` em `custombody_media_types_test.go`), Task 2 (`URLValue`, `Status`/`Result`, `VideoURL`, `FormatMIME`, `UnmarshalJSON`), F0 (`media.ResponsesAudioMaxBytes`).
- Produces: arquivo de teste com `validateMediaPNG`/`validateWAV` e os testes `TestValidateResponsesAndMedia_MediaOnlyRecognizable`, `_UndetectableRejected`, `_ContentPartsAndAlternatives`, `_KeepsFailuresAndCredentialLeak`, `_IgnoresNonCompletedImageGeneration`, `_OutputTextMediaFieldIgnored`, `_MixedResponseCorrectedMonolithT61`, `_URLMIMEMetadata`, `_AudioDataURLCap`.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/custombody/custombody_media_validate_test.go`:

```go
package custombody

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/msgfy/linktor/internal/media"
	"github.com/stretchr/testify/require"
)

const validateMediaPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

const validateWAV = "RIFF\x24\x00\x00\x00WAVEfmt data"

func TestValidateResponsesAndMedia_MediaOnlyRecognizable(t *testing.T) {
	resp := &ResponsesResponse{
		Status: "completed",
		Output: []ResponsesOutputItem{{Type: "image_generation_call", Status: "completed", Result: strPtr(validateMediaPNG)}},
	}
	files, discarded, err := ValidateResponsesAndMedia(resp, "")
	require.NoError(t, err)
	require.Empty(t, discarded)
	require.Len(t, files, 1)
	require.Equal(t, "image", files[0].Kind)
	require.Equal(t, "image/png", files[0].MIME)
	require.NotEmpty(t, files[0].Data)
}

func TestValidateResponsesAndMedia_UndetectableRejected(t *testing.T) {
	zeros := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	sole := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "image_generation_call", Status: "completed", Result: strPtr(zeros)}}}
	_, discarded, err := ValidateResponsesAndMedia(sole, "")
	require.ErrorIs(t, err, ErrInvalidResponse)
	require.Len(t, discarded, 1)
	require.Equal(t, "undetectable_mime", discarded[0].Reason)

	withText := &ResponsesResponse{Output: []ResponsesOutputItem{
		{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("ok")}}},
		{Type: "image_generation_call", Status: "completed", Result: strPtr(zeros)},
	}}
	files, discarded, err := ValidateResponsesAndMedia(withText, "")
	require.NoError(t, err)
	require.Empty(t, files)
	require.Len(t, discarded, 1)
	require.Equal(t, "undetectable_mime", discarded[0].Reason)
}

func TestValidateResponsesAndMedia_ContentPartsAndAlternatives(t *testing.T) {
	for _, part := range []ResponsesContentItem{
		{Type: "output_image", ImageURL: URLValue("https://cdn.example/a.png")},
		{Type: "input_image", ImageURL: URLValue("https://cdn.example/a.png")},
		{Type: "output_file", FileURL: URLValue("https://cdn.example/a.pdf")},
		{Type: "output_audio", AudioURL: URLValue("data:audio/wav;base64,UklGRiQAAABXQVZFZm10IGRhdGE=")},
		{Type: "input_file", FileData: "data:application/pdf;base64,JVBERi0xLjQ="},
		{Type: "output_image", ImageURL: URLValue("data:image/png;base64," + validateMediaPNG)},
		{Type: "video_url", VideoURL: URLValue("https://cdn.example/v.mp4")},
	} {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{part}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.NoError(t, err, "part %+v", part)
		require.Empty(t, discarded, "part %+v", part)
		require.Len(t, files, 1)
	}

	alt := ResponsesContentItem{Type: "output_image", ImageURL: URLValue("ftp://bad/x.png"), URL: URLValue("https://cdn.example/ok.png")}
	resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{alt}}}}
	files, _, err := ValidateResponsesAndMedia(resp, "")
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "https://cdn.example/ok.png", files[0].URL)

	vid := ResponsesContentItem{Type: "video_url", VideoURL: URLValue("https://cdn.example/v.mp4")}
	resp = &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{vid}}}}
	files, _, err = ValidateResponsesAndMedia(resp, "")
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.Equal(t, "https://cdn.example/v.mp4", files[0].URL)
}

func TestValidateResponsesAndMedia_KeepsFailuresAndCredentialLeak(t *testing.T) {
	mediaItem := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr(validateMediaPNG)}
	_, _, err := ValidateResponsesAndMedia(&ResponsesResponse{Status: "failed", Output: []ResponsesOutputItem{mediaItem}}, "")
	require.ErrorIs(t, err, ErrResponseFailed)
	errRaw := json.RawMessage(`{"message":"x"}`)
	_, _, err = ValidateResponsesAndMedia(&ResponsesResponse{Error: &errRaw, Output: []ResponsesOutputItem{mediaItem}}, "")
	require.ErrorIs(t, err, ErrResponseFailed)

	nullText := &ResponsesResponse{Output: []ResponsesOutputItem{mediaItem, {Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: nil}}}}}
	_, _, err = ValidateResponsesAndMedia(nullText, "")
	require.ErrorIs(t, err, ErrInvalidResponse)

	leak := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("sk-secret")}}}}}
	_, _, err = ValidateResponsesAndMedia(leak, "sk-secret")
	require.ErrorIs(t, err, ErrCredentialLeak)

	incomplete := &ResponsesResponse{Status: "incomplete", Output: []ResponsesOutputItem{mediaItem}}
	_, _, err = ValidateResponsesAndMedia(incomplete, "")
	require.NoError(t, err)
}

func TestValidateResponsesAndMedia_OutputTextMediaFieldIgnored(t *testing.T) {
	raw := `{"status":"completed","output":[{"type":"message","content":[
		{"type":"output_text","text":"ok","data":123,"filename":123,"mime_type":123,"image_url":123},
		{"type":"output_image","image_url":"https://cdn.example/ok.png"}
	]}]}`
	var resp ResponsesResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &resp))
	files, discarded, err := ValidateResponsesAndMedia(&resp, "")
	require.NoError(t, err)
	require.Equal(t, "ok", resp.Text())
	require.Len(t, files, 1)
	require.Equal(t, "image", files[0].Kind)
	require.Empty(t, discarded)
}

func TestValidateResponsesAndMedia_URLMIMEMetadata(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mimeType string
		wantMIME string
	}{
		{"concrete_normalized", " Image/PNG ", "image/png"},
		{"empty", "", ""},
		{"octet_stream", "application/octet-stream", ""},
		{"blank", "   ", ""},
		{"bare_token", "garbage", ""},
		{"missing_subtype", "image/", ""},
		{"invalid_subtype", "image/p ng", ""},
		{"wildcard", "image/*", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{
				{Type: "output_image", ImageURL: URLValue("https://cdn.example/a.png"), MimeType: tc.mimeType, Format: json.RawMessage(`{"type":"image/png"}`)},
			}}}}
			files, discarded, err := ValidateResponsesAndMedia(resp, "")
			require.NoError(t, err)
			require.Empty(t, discarded)
			require.Len(t, files, 1)
			require.Equal(t, tc.wantMIME, files[0].MIME)
			require.Equal(t, "image/png", files[0].Format)
		})
	}
}

func TestValidateResponsesAndMedia_IgnoresNonCompletedImageGeneration(t *testing.T) {
	t.Run("failed_and_in_progress_only_are_ignored", func(t *testing.T) {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{
			{Type: "image_generation_call", Status: "failed", Result: strPtr(validateMediaPNG)},
			{Type: "image_generation_call", Status: "in_progress"},
		}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.ErrorIs(t, err, ErrInvalidResponse)
		require.Empty(t, files)
		require.Empty(t, discarded)
	})

	t.Run("ignored_states_with_text_emit_no_issue", func(t *testing.T) {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{
			{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("ok")}}},
			{Type: "image_generation_call", Status: "failed", Result: strPtr(validateMediaPNG)},
			{Type: "image_generation_call", Status: "in_progress"},
		}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.NoError(t, err)
		require.Empty(t, files)
		require.Empty(t, discarded)
	})

	t.Run("malformed_states_emit_invalid_media_without_consuming_ignored_indices", func(t *testing.T) {
		zeros := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{
			{Type: "image_generation_call", Status: "failed", Result: strPtr(validateMediaPNG)},
			{Type: "image_generation_call", Status: "in_progress"},
			{Type: "image_generation_call", Status: "completed", Result: strPtr("!!not-base64!!")},
			{Type: "image_generation_call"},
			{Type: "image_generation_call", Status: "completed", Result: strPtr(zeros)},
		}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.ErrorIs(t, err, ErrInvalidResponse)
		require.Empty(t, files)
		require.Equal(t, []MediaDiscard{
			{Index: 1, Reason: "invalid_media"},
			{Index: 2, Reason: "invalid_media"},
			{Index: 3, Reason: "undetectable_mime"},
		}, discarded)
	})

	t.Run("malformed_status_via_json_decode_is_invalid_media_and_keeps_valid_siblings", func(t *testing.T) {
		raw := `{"status":"completed","output":[
			{"type":"message","content":[{"type":"output_text","text":"ok"}]},
			{"type":"image_generation_call","status":123,"result":"` + validateMediaPNG + `","content":[{"type":"output_text","text":123}]},
			{"type":"image_generation_call","status":"failed","result":"` + validateMediaPNG + `"},
			{"type":"image_generation_call","status":"completed","result":"` + validateMediaPNG + `"}
		]}`
		var resp ResponsesResponse
		require.NoError(t, json.Unmarshal([]byte(raw), &resp))
		require.Equal(t, "ok", resp.Text())
		require.Equal(t, ResponsesOutputItem{Type: "image_generation_call"}, resp.Output[1])
		files, discarded, err := ValidateResponsesAndMedia(&resp, "")
		require.NoError(t, err)
		require.Len(t, files, 1)
		require.Equal(t, "image/png", files[0].MIME)
		require.Equal(t, []MediaDiscard{{Index: 1, Reason: "invalid_media"}}, discarded)
	})

	t.Run("failed_and_in_progress_ignore_malformed_content_via_json", func(t *testing.T) {
		zeros := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
		raw := `{"status":"completed","output":[
			{"type":"message","content":[{"type":"output_text","text":"ok"}]},
			{"type":"image_generation_call","status":"failed","content":123,"result":"` + validateMediaPNG + `"},
			{"type":"image_generation_call","status":"in_progress","content":[{"type":"output_text","text":123}]},
			{"type":"image_generation_call","status":"completed","result":"` + validateMediaPNG + `"},
			{"type":"image_generation_call","status":"completed","result":"` + zeros + `"}
		]}`
		var resp ResponsesResponse
		require.NoError(t, json.Unmarshal([]byte(raw), &resp))
		require.Equal(t, "failed", resp.Output[1].Status)
		require.Equal(t, "in_progress", resp.Output[2].Status)
		files, discarded, err := ValidateResponsesAndMedia(&resp, "")
		require.NoError(t, err)
		require.Len(t, files, 1)
		require.Equal(t, "image/png", files[0].MIME)
		require.Equal(t, []MediaDiscard{{Index: 2, Reason: "undetectable_mime"}}, discarded)
	})
}

// TestValidateResponsesAndMedia_MixedResponseCorrectedMonolithT61 locks the
// corrected achado 6 expectation of the monolith T61 response: failed and
// in_progress image_generation_call items emit no attachment and no issue, so
// only the malformed completed result (invalid_media) and the undetectable
// inline bytes (undetectable_mime) are discarded.
func TestValidateResponsesAndMedia_MixedResponseCorrectedMonolithT61(t *testing.T) {
	zeros := base64.StdEncoding.EncodeToString(make([]byte, 24))
	pdf := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4"))
	wav := base64.StdEncoding.EncodeToString([]byte(validateWAV))
	raw := `{"model":"m","status":"completed","output":[
		{"type":"message","content":[
			{"type":"output_text","text":"veja "},
			{"type":"output_image","image_url":"ftp://bad/x","url":"https://cdn.example/resp.png"},
			{"type":"input_file","file_data":"data:application/pdf;base64,` + pdf + `","filename":"r.pdf"},
			{"type":"output_audio","audio_url":"data:audio/wav;base64,` + wav + `"},
			{"type":"video_url","video_url":{"url":"https://cdn.example/v.mp4"}},
			{"type":"output_text","text":"fim","annotations":[{"type":"url_citation","url":"https://cdn.example/citation"}]}
		]},
		{"type":"image_generation_call","status":"completed","result":"` + validateMediaPNG + `"},
		{"type":"image_generation_call","status":"failed","result":"` + validateMediaPNG + `"},
		{"type":"image_generation_call","status":"in_progress"},
		{"type":"image_generation_call","status":"completed","result":"!!not-base64!!"},
		{"type":"message","content":[{"type":"output_image","data":"` + zeros + `"}]}
	]}`
	var resp ResponsesResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &resp))
	require.Equal(t, "veja fim", resp.Text())
	files, discarded, err := ValidateResponsesAndMedia(&resp, "")
	require.NoError(t, err)
	require.Len(t, files, 5)
	require.Equal(t, []MediaDiscard{
		{Index: 6, Reason: "invalid_media"},
		{Index: 7, Reason: "undetectable_mime"},
	}, discarded)
}

func TestValidateResponsesAndMedia_AudioDataURLCap(t *testing.T) {
	const prefix = "data:audio/x-wav;base64," // 24 bytes (multiple of 4)
	payloadLen := media.ResponsesAudioMaxBytes - len(prefix)
	require.Zero(t, payloadLen%4)
	decodedLen := payloadLen / 4 * 3
	decoded := make([]byte, decodedLen)
	copy(decoded, []byte(validateWAV))
	exact := prefix + base64.StdEncoding.EncodeToString(decoded)
	require.Len(t, exact, media.ResponsesAudioMaxBytes)

	t.Run("exact_value_accepted", func(t *testing.T) {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{
			{Type: "output_audio", AudioURL: URLValue(exact)},
		}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.NoError(t, err)
		require.Empty(t, discarded)
		require.Len(t, files, 1)
		require.Equal(t, "audio", files[0].Kind)
		require.Equal(t, "audio/wav", files[0].MIME)
	})

	t.Run("first_value_above_rejected_before_decode", func(t *testing.T) {
		over := exact + "AAAA"
		require.Len(t, over, media.ResponsesAudioMaxBytes+4)
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{
			{Type: "output_audio", AudioURL: URLValue(over)},
		}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.ErrorIs(t, err, ErrInvalidResponse)
		require.Empty(t, files)
		require.Len(t, discarded, 1)
		require.Equal(t, "invalid_media", discarded[0].Reason)
	})

	t.Run("oversized_data_url_does_not_hide_valid_alternative", func(t *testing.T) {
		resp := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{
			{Type: "output_audio", AudioURL: URLValue(exact + "AAAA"), URL: URLValue("https://cdn.example/a.wav")},
		}}}}
		files, discarded, err := ValidateResponsesAndMedia(resp, "")
		require.NoError(t, err)
		require.Empty(t, discarded)
		require.Len(t, files, 1)
		require.Equal(t, "https://cdn.example/a.wav", files[0].URL)
	})
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/custombody/... -run TestValidateResponsesAndMedia -v`
Expected: FAIL [build failed] — `undefined: ValidateResponsesAndMedia`.

---

## Phase 4: Nível 4 do grafo

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as they become available.

### Task 4: Implementar `ValidateResponsesAndMedia` em `media.go` (T48)

**Depends on:** [3]

**Files:**
- Create: `internal/adapters/ai/custombody/media.go`

**Verify:** `go test ./internal/adapters/ai/custombody/... -count=1` — Expected: PASS (testes da Task 3 + Tasks 1/2 + suíte existente).

**Acceptance criteria:**
- Contrato exato: `OutputMedia{Kind, URL, MIME, Format, Filename string; Data []byte}`, `MediaDiscard{Index int; Reason string}`, `ValidateResponsesAndMedia(resp *ResponsesResponse, apiKey string) ([]OutputMedia, []MediaDiscard, error)`.
- Mesma decisão de validade do extrator Chat (`media.ResolveInlineMIME`); alternativas URL/data em ordem; motivos `invalid_media`/`undetectable_mime`; URL só http/https sem host vazio/userinfo/fragmento.
- Ramo de URL: `MIME` é o MIME normalizado e validado localmente como `tipo/subtipo` sem curingas ou `""` — vazio, octeto genérico e declarações inválidas não afetam a URL nem `Format` = `FormatMIME()`. `NormalizeMIME` de F0 não valida sintaxe (`internal/media/mime.go:12–26`); `ResolveInlineMIME` exige bytes. Use `mime.ParseMediaType` (já usado em `internal/api/handlers/attachment.go:120`) com checagem explícita de `/`, pois o parser também aceita tokens isolados. F0 e a regra inline não mudam.
- Teto de áudio (`media.ResponsesAudioMaxBytes`) checado sobre a data URL codificada (após trim) antes do decode, sem descartar o item se outra alternativa for válida.
- **Achado 6:** `image_generation_call` com `status` `failed`/`in_progress` é ignorado (sem anexo, sem descarte, sem índice); `completed` com `result` não vazio tenta inline; demais estados/result ausente/vazio = item malformado (`invalid_media`, consome índice); `undetectable_mime` quando houve bytes decodificados sem MIME detectável.
- Sem texto (`output_text`/top-level) e sem mídia válida → `ErrInvalidResponse` retornando `discarded`; ordem de validação preserva `ErrResponseFailed`, `ErrInvalidResponse` de `output_text` null e `ErrCredentialLeak`.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 3 (testes), Task 2 (tipos `ResponsesResponse`/`ResponsesOutputItem`/`ResponsesContentItem`/`URLValue`/`FormatMIME`), F0 (`media.ParseBase64DataURL`, `media.DecodeBase64`, `media.ResolveInlineMIME`, `media.NormalizeMIME`, `media.MaxMediaBytes`, `media.ResponsesAudioMaxBytes`).
- Produces: `custombody.OutputMedia`, `custombody.MediaDiscard`, `custombody.ValidateResponsesAndMedia` (consumidos pelas Tasks 5/6 e pela V6).

- [ ] **Step 1: Write minimal implementation**

Criar `internal/adapters/ai/custombody/media.go`:

```go
package custombody

import (
	"mime"
	"net/url"
	"strings"

	"github.com/msgfy/linktor/internal/media"
)

// OutputMedia is one structurally valid media item extracted from a Responses
// payload, in response order.
type OutputMedia struct {
	Kind     string
	URL      string
	MIME     string
	Format   string
	Filename string
	Data     []byte
}

// MediaDiscard reports one media item discarded during validation/extraction.
type MediaDiscard struct {
	Index  int
	Reason string
}

// ValidateResponsesAndMedia validates and extracts media in one pass. Validity
// of inline bytes requires a concrete MIME detected from the bytes
// (media.ResolveInlineMIME), the same rule the Chat extractor uses.
func ValidateResponsesAndMedia(resp *ResponsesResponse, apiKey string) ([]OutputMedia, []MediaDiscard, error) {
	if resp.Error != nil || resp.Status == "failed" {
		return nil, nil, ErrResponseFailed
	}
	hasText := resp.OutputText != nil
	for _, item := range resp.Output {
		for _, part := range item.Content {
			if part.Type == "output_text" {
				if part.Text == nil {
					return nil, nil, ErrInvalidResponse
				}
				hasText = true // an explicit empty string is valid
			}
		}
	}
	if apiKey != "" && strings.Contains(resp.Text(), apiKey) {
		return nil, nil, ErrCredentialLeak
	}
	var files []OutputMedia
	var discarded []MediaDiscard
	remaining, index := media.MaxMediaBytes, 0
	add := func(meta OutputMedia, urls, datas []string) {
		index++
		declared := media.NormalizeMIME(meta.MIME)
		undetectable := false
		tryInline := func(raw string) bool {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				return false
			}
			// Responses audio data URLs have their own encoded-size ceiling
			// (50 MiB), checked before decoding; another alternative in the
			// same item may still be valid.
			if meta.Kind == "audio" && strings.HasPrefix(raw, "data:") && len(raw) > media.ResponsesAudioMaxBytes {
				return false
			}
			var data []byte
			var dataMime string
			var ok bool
			if strings.HasPrefix(raw, "data:") {
				dataMime, data, ok = media.ParseBase64DataURL(raw, remaining)
			} else {
				data, ok = media.DecodeBase64(raw, remaining)
			}
			if !ok {
				return false
			}
			mime, ok := media.ResolveInlineMIME(firstMIMEType(declared, dataMime), data)
			if !ok {
				undetectable = true
				return false
			}
			remaining -= len(data)
			cand := meta
			cand.MIME, cand.Data, cand.URL = mime, data, ""
			files = append(files, cand)
			return true
		}
		for _, raw := range urls {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			if strings.HasPrefix(raw, "data:") {
				if tryInline(raw) {
					return
				}
				continue
			}
			u, err := url.Parse(raw)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
				continue
			}
			cand := meta
			cand.URL = raw
			cand.MIME = ""
			if parsedMIME, _, err := mime.ParseMediaType(declared); err == nil &&
				strings.Contains(parsedMIME, "/") && !strings.Contains(parsedMIME, "*") &&
				parsedMIME != "application/octet-stream" {
				cand.MIME = parsedMIME
			}
			files = append(files, cand)
			return
		}
		for _, raw := range datas {
			if tryInline(raw) {
				return
			}
		}
		reason := "invalid_media"
		if undetectable {
			reason = "undetectable_mime"
		}
		discarded = append(discarded, MediaDiscard{Index: index, Reason: reason})
	}
	for _, item := range resp.Output {
		if item.Type == "image_generation_call" {
			// Only completed generations carry media. Known non-terminal
			// states are ignored (no attachment and no discard/issue); any
			// other state is a malformed item and is reported as such.
			if item.Status == "failed" || item.Status == "in_progress" {
				continue
			}
			var datas []string
			if item.Status == "completed" && item.Result != nil {
				datas = []string{*item.Result}
			}
			add(OutputMedia{Kind: "image"}, nil, datas)
			continue
		}
		for _, p := range item.Content {
			var kind string
			var urls, datas []string
			switch p.Type {
			case "output_image", "input_image", "image_url":
				kind = "image"
				urls = []string{string(p.ImageURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			case "input_audio", "output_audio", "audio_url":
				kind = "audio"
				urls = []string{string(p.AudioURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			case "input_file", "output_file", "file_url":
				kind = "document"
				urls = []string{string(p.FileURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			case "input_video", "output_video", "video_url":
				kind = "video"
				urls = []string{string(p.VideoURL), string(p.URL)}
				datas = []string{p.Data, p.FileData}
			default:
				continue
			}
			add(OutputMedia{Kind: kind, MIME: p.MimeType, Format: p.FormatMIME(), Filename: p.Filename}, urls, datas)
		}
	}
	if !hasText && len(files) == 0 {
		return nil, discarded, ErrInvalidResponse
	}
	return files, discarded, nil
}

func firstMIMEType(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/adapters/ai/custombody/... -count=1`
Expected: PASS.

---

## Phase 5: Nível 5 do grafo

> **Execution:** non-blocking — level 5 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as they become available.

### Task 5: Teste do wrapper `ValidateResponses` delegando (T49)

**Depends on:** [4]

**Files:**
- Create: `internal/adapters/ai/custombody/custombody_validate_delegate_test.go`

**Verify:** `go test ./internal/adapters/ai/custombody/... -run 'TestValidateResponses_MediaOnlyAndInvalid|TestValidateResponses_DelegatesToValidateResponsesAndMedia' -v` — Expected: FAIL em runtime — o `ValidateResponses` atual ainda rejeita resposta só de mídia (`ErrInvalidResponse`); o teste de equivalência também falha nesse caso. Red baseline desta task; a Task 6 fecha.

**Acceptance criteria:**
- `ValidateResponses` aceita mídia só reconhecível (`image_generation_call` PNG completo) e `video_url`; mantém `incomplete` com mídia aceito.
- Rejeita bytes sem MIME detectável (`ErrInvalidResponse`), `failed`/`error` (`ErrResponseFailed`), `output_text` null (`ErrInvalidResponse`), credencial (`ErrCredentialLeak`) e citação isolada (`ErrInvalidResponse`).
- Matriz de casos prova que `ValidateResponses` devolve o mesmo erro de `ValidateResponsesAndMedia` (delegação).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (`strPtr`), Task 2 (tipos), Task 3 (`validateMediaPNG`), Task 4 (`ValidateResponsesAndMedia`, `OutputMedia`, `MediaDiscard`).
- Produces: arquivo de teste com `TestValidateResponses_MediaOnlyAndInvalid` e `TestValidateResponses_DelegatesToValidateResponsesAndMedia`.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/custombody/custombody_validate_delegate_test.go`:

```go
package custombody

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateResponses_MediaOnlyAndInvalid(t *testing.T) {
	mediaItem := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr(validateMediaPNG)}
	require.NoError(t, ValidateResponses(&ResponsesResponse{Status: "completed", Output: []ResponsesOutputItem{mediaItem}}, ""))

	video := ResponsesOutputItem{Type: "message", Content: []ResponsesContentItem{{Type: "video_url", VideoURL: URLValue("https://cdn.example/v.mp4")}}}
	require.NoError(t, ValidateResponses(&ResponsesResponse{Output: []ResponsesOutputItem{video}}, ""))

	zeros := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	undetectable := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr(zeros)}
	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Output: []ResponsesOutputItem{undetectable}}, ""), ErrInvalidResponse)

	incomplete := &ResponsesResponse{Status: "incomplete", Output: []ResponsesOutputItem{mediaItem}}
	require.NoError(t, ValidateResponses(incomplete, ""))

	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Status: "failed", Output: []ResponsesOutputItem{mediaItem}}, ""), ErrResponseFailed)
	errRaw := json.RawMessage(`{"message":"x"}`)
	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Error: &errRaw, Output: []ResponsesOutputItem{mediaItem}}, ""), ErrResponseFailed)
	nullText := &ResponsesResponse{Output: []ResponsesOutputItem{mediaItem, {Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: nil}}}}}
	require.ErrorIs(t, ValidateResponses(nullText, ""), ErrInvalidResponse)
	leak := &ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("sk-secret")}}}}}
	require.ErrorIs(t, ValidateResponses(leak, "sk-secret"), ErrCredentialLeak)
	require.ErrorIs(t, ValidateResponses(&ResponsesResponse{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "file_citation", URL: URLValue("https://cdn.example/cite")}}}}}, ""), ErrInvalidResponse)
}

func TestValidateResponses_DelegatesToValidateResponsesAndMedia(t *testing.T) {
	mediaItem := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr(validateMediaPNG)}
	zerosItem := ResponsesOutputItem{Type: "image_generation_call", Status: "completed", Result: strPtr("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")}
	errRaw := json.RawMessage(`{"message":"x"}`)
	cases := []*ResponsesResponse{
		{Status: "completed", Output: []ResponsesOutputItem{mediaItem}},
		{Output: []ResponsesOutputItem{zerosItem}},
		{Status: "failed", Output: []ResponsesOutputItem{mediaItem}},
		{Error: &errRaw},
		{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "output_text", Text: strPtr("sk-secret")}}}}},
		{Output: []ResponsesOutputItem{{Type: "message", Content: []ResponsesContentItem{{Type: "file_citation", URL: URLValue("https://cdn.example/cite")}}}}},
	}
	for i, resp := range cases {
		_, _, wantErr := ValidateResponsesAndMedia(resp, "sk-secret")
		gotErr := ValidateResponses(resp, "sk-secret")
		if wantErr == nil {
			require.NoError(t, gotErr, "case %d", i)
			continue
		}
		require.ErrorIs(t, gotErr, wantErr, "case %d", i)
	}
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/custombody/... -run 'TestValidateResponses_MediaOnlyAndInvalid|TestValidateResponses_DelegatesToValidateResponsesAndMedia' -v`
Expected: FAIL em runtime — `ValidateResponses` rejeita a resposta só de mídia com `invalid custom OpenAI response`.

---

## Phase 6: Nível 6 do grafo

> **Execution:** non-blocking — level 6 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as they become available.

### Task 6: `ValidateResponses` delega para `ValidateResponsesAndMedia` (T50)

**Depends on:** [5]

**Files:**
- Modify: `internal/adapters/ai/custombody/custombody.go` — substituir o comentário e o corpo de `ValidateResponses` por delegação a `ValidateResponsesAndMedia`.

**Verify:** `go test ./internal/adapters/ai/custombody/... ./internal/adapters/ai/openai/... -count=1` — Expected: PASS (inclui a Task 5 e os testes existentes de `CreateResponse`/probe que usam o wrapper).

**Acceptance criteria:**
- `ValidateResponses(resp, apiKey)` executa exatamente `_, _, err := ValidateResponsesAndMedia(resp, apiKey); return err` (uma única validação/decodificação).
- Assinatura e sentinelas preservados; suíte `custombody` inteira e `openai` verdes (mensagens de erro existentes inalteradas).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 5 (testes), Task 4 (`ValidateResponsesAndMedia`).
- Produces: `ValidateResponses` como wrapper fino; nenhum símbolo novo.

- [ ] **Step 1: Replace the `ValidateResponses` implementation**

Em `internal/adapters/ai/custombody/custombody.go`, substituir desde o comentário `// ValidateResponses enforces the Responses contract...` até o fechamento da função `ValidateResponses` por:

```go
// ValidateResponses enforces the Responses contract on an already-decoded body
// using the same media validation/extraction decision as the adapter.
func ValidateResponses(resp *ResponsesResponse, apiKey string) error {
	_, _, err := ValidateResponsesAndMedia(resp, apiKey)
	return err
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/adapters/ai/custombody/... ./internal/adapters/ai/openai/... -count=1`
Expected: PASS.

---

## Phase 7: Nível 7 do grafo

> **Execution:** non-blocking — level 7 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as they become available.

### Task 7: Teste do teto de tokens no scanner de completion (T51)

**Depends on:** [6]

**Files:**
- Create: `internal/adapters/ai/custombody/custombody_scan_limit_test.go`

**Verify:** `go test ./internal/adapters/ai/custombody/... -run TestScanCompletionJSON_Limit -v` — Expected: FAIL [build failed] — `undefined: ScanCompletionJSON`. Red baseline compile-red; a Task 8 fecha.

**Acceptance criteria:**
- `ScanCompletionJSON` aceita JSON pequeno (strict true/false, com/sem apiKey) e rejeita >32.768 tokens com `ErrInvalidResponse` (inclusive `strict=false`).
- Limite inclusivo: 32.768 tokens (array `[` + 32.766 números + `]`) aceitos em `strict` true e false; 32.769 tokens (primeiro token excedente, array `[` + 32.767 números + `]`) rejeitados em `strict` true e false.
- Duplicidade condicional só no completion: `ScanCompletionJSON(dup, "", false)` aceita (tokenless legado); `ScanCompletionJSON(dup, "sk-test", false)` e `ScanCompletionJSON(dup, "", true)` rejeitam.
- Wrappers sem teto mantêm o comportamento atual: `ScanJSON`/`ScanLegacyJSON` aceitam JSON grande (>32.768 tokens, `many`); `ScanJSON(dup, "")`, `ScanJSON(dup, "sk-test")`, `ScanLegacyJSON(dup, "")` e `ScanLegacyJSON(dup, "sk-test")` rejeitam duplicata (comportamento atual incondicional, verificado em `custombody.go:112–122`); `ScanLegacyJSON({"model":"a","MODEL":"b"}, "sk-test")` aceita chaves literais distintas.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Tasks 1–6 (pacote `custombody` compilando; `ErrInvalidResponse`, `ScanJSON`, `ScanLegacyJSON` existentes).
- Produces: arquivo de teste `TestScanCompletionJSON_Limit`.

- [ ] **Step 1: Write the failing test**

Criar `internal/adapters/ai/custombody/custombody_scan_limit_test.go`:

```go
package custombody

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScanCompletionJSON_Limit(t *testing.T) {
	require.NoError(t, ScanCompletionJSON([]byte(`{"a":"x"}`), "", true))
	require.NoError(t, ScanCompletionJSON([]byte(`{"a":"x"}`), "sk-test", false))

	many := make([]byte, 0, 100000)
	many = append(many, '[')
	for i := 0; i < 32770; i++ {
		if i > 0 {
			many = append(many, ',')
		}
		many = append(many, '1')
	}
	many = append(many, ']')
	require.ErrorIs(t, ScanCompletionJSON(many, "", true), ErrInvalidResponse)
	require.ErrorIs(t, ScanCompletionJSON(many, "", false), ErrInvalidResponse)

	exact := []byte{'['}
	for i := 0; i < 32766; i++ {
		if i > 0 {
			exact = append(exact, ',')
		}
		exact = append(exact, '1')
	}
	exact = append(exact, ']')
	require.NoError(t, ScanCompletionJSON(exact, "", false))
	require.NoError(t, ScanCompletionJSON(exact, "", true))

	over := []byte{'['}
	for i := 0; i < 32767; i++ {
		if i > 0 {
			over = append(over, ',')
		}
		over = append(over, '1')
	}
	over = append(over, ']')
	require.ErrorIs(t, ScanCompletionJSON(over, "", true), ErrInvalidResponse)
	require.ErrorIs(t, ScanCompletionJSON(over, "", false), ErrInvalidResponse)

	// Wrappers without cap keep scanning large bodies.
	require.NoError(t, ScanJSON(many, ""))
	require.NoError(t, ScanLegacyJSON(many, ""))

	dup := []byte(`{"a":1,"a":2}`)
	require.NoError(t, ScanCompletionJSON(dup, "", false))
	require.ErrorIs(t, ScanCompletionJSON(dup, "sk-test", false), ErrInvalidResponse)
	require.ErrorIs(t, ScanCompletionJSON(dup, "", true), ErrInvalidResponse)
	require.ErrorIs(t, ScanJSON(dup, ""), ErrInvalidResponse)
	require.ErrorIs(t, ScanJSON(dup, "sk-test"), ErrInvalidResponse)
	require.ErrorIs(t, ScanLegacyJSON(dup, ""), ErrInvalidResponse)
	require.ErrorIs(t, ScanLegacyJSON(dup, "sk-test"), ErrInvalidResponse)
	require.NoError(t, ScanLegacyJSON([]byte(`{"model":"a","MODEL":"b"}`), "sk-test"))
}
```

- [ ] **Step 2: Run the test and record the failing baseline**

Run: `go test ./internal/adapters/ai/custombody/... -run TestScanCompletionJSON_Limit -v`
Expected: FAIL [build failed] — `undefined: ScanCompletionJSON`.

---

## Phase 8: Nível 8 do grafo

> **Execution:** non-blocking — level 8 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as they become available.

### Task 8: Implementar `ScanCompletionJSON` com teto de 32.768 tokens (T52)

**Depends on:** [7]

**Files:**
- Modify: `internal/adapters/ai/custombody/custombody.go` — `ScanCompletionJSON(respBody, apiKey, strict)`; `scanJSON` com `maxTokens` e `conditionalDup`; teto de 32.768 tokens; duplicidade condicional (`strict || apiKey != ""`) só no completion; `ScanJSON`/`ScanLegacyJSON` com cap 0 e duplicidade incondicional (comportamento atual).

**Verify:** `go test ./internal/adapters/ai/custombody/... ./internal/adapters/ai/openai/... -count=1` — Expected: PASS (todos os testes do pacote + suíte do client OpenAI que usa `ScanJSON`/`ScanLegacyJSON`).

**Acceptance criteria:**
- `ScanCompletionJSON(respBody []byte, apiKey string, strict bool) error` chama `scanJSON(respBody, apiKey, strict, 32768, true)`; teto `32768` inclusivo: 32.768 tokens aceitos, 32.769 rejeitados no primeiro token excedente via `ErrInvalidResponse` (checagem do teto depois de `dec.Token()`/`io.EOF`).
- `ScanJSON` = `scanJSON(..., true, 0, false)`; `ScanLegacyJSON` = `scanJSON(..., false, 0, false)` — cap 0 e comportamento atual preservado (folding Unicode/duplicata incondicional em `ScanJSON`; duplicata literal incondicional em `ScanLegacyJSON`, inclusive `ScanLegacyJSON(dup, "")`; credencial em valores string; profundidade máxima e JSON completo).
- Duplicidade condicional só quando `conditionalDup` é true: `(strict || apiKey != "") && keys[key]`; `ScanCompletionJSON(dup, "", false)` aceita duplicata e `ScanCompletionJSON(dup, "sk-...", false)`/`(dup, "", true)` rejeitam.
- Nenhuma outra mudança no arquivo; `ValidateResponsesAndMedia`/`ValidateResponses` permanecem como nas Tasks 4/6.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 7 (testes); `encoding/json`, `bytes`, `io`, `strings` já importados no arquivo.
- Produces: `custombody.ScanCompletionJSON(respBody []byte, apiKey string, strict bool) error` (consumido pela V6 em `postCustomWithBudget`); `scanJSON(respBody []byte, apiKey string, strict bool, maxTokens int, conditionalDup bool) error` interno.

- [ ] **Step 1: Replace the scanner block**

Em `internal/adapters/ai/custombody/custombody.go`, substituir os wrappers `ScanJSON`/`ScanLegacyJSON` e a função `scanJSON` (do comentário `// ScanJSON scans...` até o fim de `scanJSON`, mantendo `foldJSONKey` e `maxCustomScanDepth` intactos) por:

```go
// ScanJSON scans the raw JSON token stream: every string value is checked
// against the credential (when non-empty) and duplicate keys in the same object
// are rejected, so duplicate keys cannot hide a credential, a failed status or
// an in-band error from the final decode. Field names are keys, never values.
// Requires one complete JSON value. Keys use encoding/json Unicode folding.
func ScanJSON(respBody []byte, apiKey string) error {
	return scanJSON(respBody, apiKey, true, 0, false)
}

// ScanLegacyJSON preserves literal duplicate-key checks for authenticated
// custom Chat Completions and Embeddings.
func ScanLegacyJSON(respBody []byte, apiKey string) error {
	return scanJSON(respBody, apiKey, false, 0, false)
}

// ScanCompletionJSON is the custom completion scanner: it keeps the duplicate
// key/credential checks and caps the token count so a body near the wire limit
// cannot amplify into millions of tiny tokens/parts.
func ScanCompletionJSON(respBody []byte, apiKey string, strict bool) error {
	return scanJSON(respBody, apiKey, strict, 32768, true)
}

func scanJSON(respBody []byte, apiKey string, strict bool, maxTokens int, conditionalDup bool) error {
	type frame struct {
		object    bool
		keys      map[string]bool
		expectKey bool
	}
	var stack []frame
	seenRoot := false
	dec := json.NewDecoder(bytes.NewReader(respBody))
	// Keep out-of-range numeric literals from failing the token scan.
	dec.UseNumber()
	for count := 0; ; count++ {
		tok, err := dec.Token()
		if err == io.EOF {
			if strict && (!seenRoot || len(stack) != 0) {
				return ErrInvalidResponse
			}
			return nil
		}
		if err != nil {
			return ErrInvalidResponse
		}
		// Checked after EOF so a body with exactly maxTokens tokens is accepted.
		if maxTokens > 0 && count >= maxTokens {
			return ErrInvalidResponse
		}
		if strict && len(stack) == 0 {
			if seenRoot {
				return ErrInvalidResponse
			}
			seenRoot = true
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{':
				if len(stack) >= maxCustomScanDepth {
					return ErrInvalidResponse
				}
				stack = append(stack, frame{object: true, keys: map[string]bool{}, expectKey: true})
			case '[':
				if len(stack) >= maxCustomScanDepth {
					return ErrInvalidResponse
				}
				stack = append(stack, frame{})
			case '}', ']':
				if len(stack) == 0 {
					return ErrInvalidResponse
				}
				stack[len(stack)-1] = frame{}
				stack = stack[:len(stack)-1]
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
			case ',':
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
			}
		case string:
			if len(stack) > 0 && stack[len(stack)-1].object && stack[len(stack)-1].expectKey {
				key := t
				if strict {
					key = foldJSONKey(key)
				}
				if (!conditionalDup || strict || apiKey != "") && stack[len(stack)-1].keys[key] {
					return ErrInvalidResponse
				}
				stack[len(stack)-1].keys[key] = true
				stack[len(stack)-1].expectKey = false
			} else {
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
				if apiKey != "" && strings.Contains(t, apiKey) {
					return ErrCredentialLeak
				}
			}
		default:
			if len(stack) > 0 && stack[len(stack)-1].object && !stack[len(stack)-1].expectKey {
				stack[len(stack)-1].expectKey = true
			}
		}
	}
}
```

- [ ] **Step 2: Run tests and watch them pass**

Run: `go test ./internal/adapters/ai/custombody/... ./internal/adapters/ai/openai/... -count=1`
Expected: PASS.

---

## Checkpoint de verificação global (controller)

- **Antes de cada commit de task** (responsabilidade do controller, conforme `AGENTS.md:7–9`), atualizar o code graph index: rodar `code-review-graph update` no repositório; se o tool reportar grafo construído em outro branch, rodar `code-review-graph build`. Vale para todos os commits deste plano, não só o final.
- Após a Task 8 aprovada e commitada, no worktree da branch `feat/ai-multimodal-v3-custombody` e no SHA final:

1. `go build ./...` — Expected: exit 0.
2. Gate global explícito do baseline Windows (reutilizado do plano da V1), no mesmo SHA final:

```powershell
go test -timeout 5m -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory' ./...
```

   Expected: verde. O `-skip` cobre somente os três testes determinísticos pré-existentes do baseline Windows. Se `internal/adapters/webchat` falhar em `TestHandleClientMessage_SameSessionKeepsOneConversation` sob carga (flake conhecido do baseline), repetir a suíte global no mesmo SHA antes de tratar a falha como regressão e registrar ambos os resultados; não incluir esse flake no `-skip`.
3. A suíte global **sem filtro** permanece gate do CI Linux no PR F0→`main` (`.github/workflows/ci.yml`, `ubuntu-latest`, `go test -race -count=1 ./...`); não exigir execução sem filtro no Windows.
4. `go test ./internal/adapters/ai/custombody/... ./internal/adapters/ai/openai/... -count=1` — Expected: PASS (sem cache).
