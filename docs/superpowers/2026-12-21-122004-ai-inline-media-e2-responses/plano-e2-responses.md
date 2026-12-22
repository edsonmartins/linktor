# Responses: envio inline de todas as mídias (E2) — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** No caminho `CustomEndpoint == true` com estilo Responses, baixar todo anexo via
`fetchAttachmentMedia` e enviá-lo inline como data URL (imagem, áudio e arquivo), sem nenhuma
recusa local por tipo/MIME, mantendo o teto de 50 MiB do áudio e sem nenhuma URL do Linktor no
corpo.

**Architecture:** `mapResponsesAttachment` classifica por `inputKind(att)` (`image` →
`input_image`, `audio` → `input_audio`, qualquer outro → `input_file`), baixa cada parte com
`fetchAttachmentMedia` e monta o payload com os helpers da E0 (`resolveInlineMIME`,
`inlineDataURL`, `inlineFilename`), debitando `len(data)`. Um helper novo privado aplica o teto
`media.ResponsesAudioMaxBytes` (prefixo `data:<mime>;base64,` incluso) ao `SizeBytes` declarado
antes do GET e o veredito exato (MIME resolvido + tamanho real) depois do GET. Em
`custom_types.go`, `customResponsesPart` troca `FileURL` (`file_url`) por `FileData`
(`file_data`). Os testes de `input_responses_test.go` e `complete_responses_test.go` fixam a
nova matriz inline.

**Tech Stack:** Go 1.26.0 (`go.mod:3`), biblioteca padrão (`context`, `encoding/base64`,
`encoding/json`, `net/http/httptest`), `github.com/msgfy/linktor/internal/media`,
`github.com/msgfy/linktor/internal/application/service`, `github.com/stretchr/testify/assert`
e `require`.

Issue: https://github.com/LeonardoDiasRR/linktor/issues/35
Spec de origem: `docs/superpowers/2026-12-21-122004-ai-inline-media-e2-responses/spec-e2-responses.md`
Branch/worktree: `feat/issue-35-e2-responses-inline` (base efetiva: `feat/issue-35-inline-media`,
`git merge-base` = `853ecdd`, merge da E0)

## Global Constraints

- **Propriedade de arquivos (rígida — somente estes 4 arquivos):**
  - `internal/adapters/ai/openai/input_responses.go` (alterar)
  - `internal/adapters/ai/openai/input_responses_test.go` (alterar)
  - `internal/adapters/ai/openai/complete_responses_test.go` (alterar)
  - `internal/adapters/ai/openai/custom_types.go` (alterar **somente** `customResponsesPart`:
    `FileURL string \`json:"file_url,omitempty"\`` → `FileData string \`json:"file_data,omitempty"\``;
    campos de saída em `extract_chat.go` NÃO mudam)
  - **NÃO tocar:** `input_chat.go`, `input_media.go`, `request_body.go`, `extract_chat.go`,
    `inline_media.go`, e os testes compartilhados `request_body_test.go`, `custom_wire_test.go`,
    `custom_retry_test.go` (pertencem à E1/E3). Nenhum arquivo fora do worktree.
- **Gate da spec:** `go test ./internal/adapters/ai/openai -run '^(TestV6ResponsesInput|TestV6CompleteResponses)$' -count=1`
  verde. **Nota visível:** a suíte compartilhada PODE permanecer vermelha nesta branch até a E3
  (por desenho: `custom_wire_test.go` espera imagem/documento Responses por URL e `file_url`;
  `custom_retry_test.go` espera degradação `unsupported_type`). **Não perseguir nem editar esses
  testes.**
- **Contrato inline (spec):**
  1. Toda parte baixa via `p.fetchAttachmentMedia(ctx, att, remaining)` mantendo URL válida
     (`invalid_url`), `SizeBytes` declarado contra teto/saldo pré-GET, egresso, `empty_download`,
     saldo agregado de 64 MiB e débito dos bytes reais; falha de fetch degrada com o motivo
     fechado existente e débito zero.
  2. MIME resolvido por `resolveInlineMIME(att, data)` (declarado normalizado vence, inclusive
     `application/octet-stream`/fora de whitelist; declarado vazio detecta dos bytes ou cai para
     `application/octet-stream`).
  3. Imagem: `{"type":"input_image","image_url":inlineDataURL(mime,data)}`.
  4. Áudio: `{"type":"input_audio","audio_url":inlineDataURL(mime,data),"format":{"type":"<mime>"}}`,
     com `format.type` igual ao MIME resolvido (sem whitelist). **Não usar `inlineAudioFormat`
     aqui** (o Responses usa o MIME normalizado, não `wav`/`mp3`/`bin`).
  5. Arquivo (`document`, `video`, `""`, desconhecido): `{"type":"input_file","file_data":inlineDataURL(mime,data),"filename":inlineFilename(att,mime)}`.
  6. `cost = len(data)` para toda parte aceita. Nenhuma URL do Linktor no corpo; o wire de entrada
     nunca emite `file_url`.
  7. Teto de áudio Responses mantido: `len("data:"+mime+";base64,")+base64.StdEncoding.EncodedLen(tamanho) <= media.ResponsesAudioMaxBytes`
     (50 MiB, prefixo incluso).
     - Pré-GET com `SizeBytes > 0`: guardar `SizeBytes > int64(media.ResponsesAudioMaxBytes)` →
       `too_large` **antes** de qualquer conversão `int(...)`; se o MIME declarado normalizado não
       for vazio, checar o codificado com o prefixo desse MIME; se declarado vazio, só a guarda
       bruta (conservadora).
     - Pós-GET: recalcular com o MIME resolvido e `len(data)` real; excesso → `too_large`, débito
       zero.
  8. Remover `responsesAudioMIME` e as recusas `unsupported_mime`/`unsupported_type` de
     `input_responses.go`; nenhuma referência nova a esses motivos nos arquivos da E2. Os
     comentários de `input_responses.go` descrevem o contrato inline (sem "image/document by URL",
     "audio MIME list").
  9. `complete_responses_test.go`: fixture de imagem servido pelo servidor de teste e baixado 1x;
     primeiro POST com data URL decodificando para o payload e sem a URL; retry texto-only sem
     mídia, sem URL e sem `data:`.
- **TDD:** tasks de teste vêm primeiro (RED registrado) e a de implementação restaura o GREEN.
  Cada task escreve **um único arquivo**. O implementer não commita; o controller commita apenas
  o arquivo da task após aprovação do `revisor-pleno`, rodando `code-review-graph update` antes
  de cada commit (`AGENTS.md`).
- **Lições da E0 (obrigatórias):**
  - Nomes de subtestes (`t.Run`) e casos de teste em **INGLÊS** (gate `misspell` locale US reprova
    `parametros`/`controles` etc.).
  - Imports em 3 grupos, separados por linha em branco, alfabéticos: 1) stdlib; 2) terceiros
    (`github.com/stretchr/testify/...`); 3) LOCAL `github.com/msgfy/linktor/...` por último
    (`goimports` com `local-prefixes: github.com/msgfy/linktor`).
  - O implementer **não** roda lint (o binário global `golangci-lint` v2.10.1 é incompatível com o
    Go 1.27.4 do ambiente). O lint é gate do controller, pela seção "Procedimento de lint",
    executado **somente após os commits GREEN** (Tasks 4 e 5).
- **Sem placeholders:** todo código e comando está escrito por extenso nas tasks abaixo.

### Procedimento de lint (gate verificado — controller-only)

> **Nota do controller (herdada da E0):** o binário global `golangci-lint` v2.10.1 não typecheca
> este ambiente (Go 1.27.4): `export data version 5 is greater than maximum supported version 2`.
> O gate usa instalação isolada **v2.16.0** (x/tools v0.53.0) + config v2 espelho do
> `.golangci.yml` + cópia LF do HEAD commitado + `--new-from-rev`. O `.golangci.yml` do repo e o
> binário global NÃO são alterados.

Artefatos (fora do repo):

- Binário: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\golintbin\golangci-lint.exe`
  (v2.16.0; se reinstalar, fixar `@v2.16.0`).
- Config: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\linktor-golangci-v2.yml`
  (version "2"; espelha o `.golangci.yml`: errcheck, govet+shadow, ineffassign, staticcheck,
  unused, misspell, unconvert, bodyclose, nilerr, nilnil, noctx, prealloc, predeclared,
  whitespace; formatters gofmt+goimports com `local-prefixes: github.com/msgfy/linktor`;
  exclusões `_test.go` (errcheck, govet) e `internal/grpc/gen/`; `relative-path-mode: gomod`).

Gate (executado no worktree da branch **somente após o commit GREEN da Task 4** e na verificação
final da Task 5; **não** rodar após os commits RED/não-compilantes das Tasks 1–3):

```powershell
$tmp = "$env:LOCALAPPDATA\Temp\opencode"
$cfg = "$tmp\linktor-golangci-v2.yml"
$lint = "$tmp\golintbin\golangci-lint.exe"
$repo = (git rev-parse --show-toplevel)
$head = (git rev-parse HEAD)
$base = (git merge-base feat/issue-35-inline-media HEAD)   # base efetiva da spec (853ecdd)
$check = Join-Path $tmp ("linktor-lint-" + [guid]::NewGuid())
git clone --quiet --no-checkout --no-hardlinks "$repo" "$check"
git -C $check -c core.autocrlf=false checkout --quiet --detach $head
Push-Location $check
try { & $lint run --config $cfg --new-from-rev $base ./internal/adapters/ai/openai/... }
finally { Pop-Location }
Remove-Item -LiteralPath $check -Recurse -Force
```

Expected: exit 0 (`0 issues.`). Aviso novo real nos arquivos da E2 → corrigir o código e
re-executar. O fallback CI-equivalente só é admitido por falha de infraestrutura do toolchain
(nunca por finding) e deve ser documentado no PR.

### Contratos reais consumidos (confirmados no código)

```go
// internal/application/service/ai_provider.go:18-26
type MediaAttachment struct {
	ID        string `json:"id,omitempty"`
	Type      string `json:"type"`
	MimeType  string `json:"mime_type,omitempty"`
	Filename  string `json:"filename,omitempty"`
	URL       string `json:"url,omitempty"`
	Data      []byte `json:"-"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

// internal/adapters/ai/openai/inline_media.go (E0, já na base)
func resolveInlineMIME(att service.MediaAttachment, data []byte) string
func inlineDataURL(mimeType string, data []byte) string
func inlineAudioFormat(mimeType string) string
func inlineFilename(att service.MediaAttachment, mimeType string) string

// internal/adapters/ai/openai/input_media.go (não é alterado)
func inputKind(att service.MediaAttachment) string            // "image"|"audio"|"video"|"document"|""
func (p *Provider) fetchAttachmentMedia(ctx context.Context, att service.MediaAttachment, remaining int) ([]byte, string)
// fetchAttachmentMedia: validMediaURL → invalid_url; SizeBytes > 0 && (SizeBytes > media.MaxMediaBytes
// || SizeBytes > int64(remaining)) → too_large pré-GET; GET via media.FetchMediaWithPolicy com
// egress.Policy{AllowLocal: p.client.allowLocal}; erro → media.ErrorReason(err)
// (too_large|invalid_url|fetch_failed); len(data)==0 → empty_download; len(data) > remaining →
// too_large.

// internal/media
const MaxMediaBytes = 64 << 20
const ResponsesAudioMaxBytes = 50 << 20
func NormalizeMIME(m string) string   // lower/trim, corta em ';', audio/mp3→audio/mpeg, audio/x-wav→audio/wav, image/jpg→image/jpeg
func DetectMIME(data []byte) (string, bool)
func SafeFilename(name string) string
func ExtensionForMIME(mimeType string) string
```

### Assumptions e divergências spec × código real (resolvidas)

1. **`inputKind` real (`input_media.go:45-54`):** tipo canônico explícito (`image`, `audio`,
   `video`, `document`) é preservado; tipo vazio deriva do MIME (`media.TypeForMIME`); tipo
   desconhecido explícito (ex.: `sticker`) devolve `""`. A spec manda `"image"` → `input_image`,
   `"audio"` → `input_audio` e **qualquer outro valor** (`document`, `video`, `""`, desconhecido)
   → `input_file`. Implementação: `switch inputKind(att)` com `case "image"`, `case "audio"`,
   `default`. O teste usa `Type: "sticker"` + payload indetectável (zeros) → `input_file` com
   `application/octet-stream` e fallback `document.bin`.
2. **Guarda atual do teto de áudio (`input_responses.go:43-60`):** o código atual usa
   `responsesAudioMIME` (whitelist wav/mpeg/mp4/ogg/webm) e prefixo `data:<format>;base64,`. A
   nova guarda usa `media.NormalizeMIME(att.MimeType)` (declarado normalizado, sem whitelist) como
   MIME do prefixo pré-GET; MIME declarado vazio faz apenas a guarda bruta conservadora
   (`SizeBytes > int64(media.ResponsesAudioMaxBytes)`), e o veredito exato pós-GET usa
   `resolveInlineMIME(att, data)` e `len(data)`. A ordem `att.SizeBytes > int64(media.ResponsesAudioMaxBytes)`
   precede a conversão `int(att.SizeBytes)` (curto-circuito), evitando overflow com `1<<62`.
3. **Precedência URL × teto de áudio:** a checagem declarada do teto de áudio roda antes de
   `fetchAttachmentMedia` (como no código atual, onde formato/tamanho de áudio vinham antes do
   fetch). Assim, áudio com URL inválida **e** `SizeBytes` gigante devolve `too_large`; os testes
   de URL inválida usam `SizeBytes: 0` → `invalid_url` sem GET. Não há requisito da spec sobre a
   ordem entre os dois motivos.
4. **`resolveInlineMIME` (E0):** não usa `media.ResolveInlineMIME`; declarado não vazio sempre
   vence normalizado (inclusive `application/octet-stream`/fora de whitelist); declarado vazio
   detecta pelos bytes; indetectável → `application/octet-stream`. Nenhuma recusa por MIME.
5. **`inlineFilename` (E0):** `media.SafeFilename(att.Filename)` quando utilizável; senão
   `"document" + media.ExtensionForMIME(mimeType)`: `application/pdf` → `document.pdf`;
   `application/zip`/`application/octet-stream`/outros → `document.bin`. Para o caso `sticker`
   com MIME declarado vazio, o payload de teste é `make([]byte, 32)` (indetectável; `DetectMIME`
   não retorna `text/plain` como faria com bytes ASCII) → fallback `document.bin`.
6. **`format.type` do áudio Responses:** é o MIME resolvido normalizado (ex.: `audio/opus`,
   `audio/aac`, `audio/wav`), diferente do Chat (E1), que usa `inlineAudioFormat`
   (`wav`/`mp3`/`bin`). O `input_audio` do Responses permanece
   `{"type":"input_audio","audio_url":"...","format":{"type":"<mime>"}}` (campo plano
   `audio_url`, não aninhado como no Chat).
7. **Acoplamento de compilação do rename `FileURL` → `FileData`:** o campo é usado em
   `custom_types.go` e `input_responses.go`; com uma task por arquivo, um estado intermediário não
   compila. Ordem adotada: (1) `input_responses_test.go` RED (compila contra o código atual);
   (2) `complete_responses_test.go` RED (usa `newV6RIServer` da Task 1); (3) `custom_types.go`
   (rename; build falha com `unknown field FileURL` em `input_responses.go:41` — intermediário
   documentado, sem lint); (4) `input_responses.go` (restaura a compilação e fecha o GREEN do
   gate). `custom_types_test.go` só usa `customResponsesPart{Type, Text}` (não quebra com o
   rename); nenhum outro arquivo referencia `FileURL` do tipo de entrada (`extract_chat.go` tem
   structs de saída próprias, intactas).
8. **`complete_responses_test.go`:** o `v6crImageURL` atual aponta para um host externo
   (`https://cdn.v13.example/...`) que não é baixável; o fixture passa a ser o PNG já detectável
   `v6crPNG` servido por `newV6RIServer` (helper da Task 1, mesmo `package openai`), com URL
   `mediaSrv.srv.URL + "/foto.png?sig=v13_signed_query"` para provar ausência da URL e da query
   assinada. `v6crPNG` é base64 padrão canônico, então `inlineDataURL("image/png", pngBytes)`
   produz exatamente `"data:image/png;base64," + v6crPNG`. O retry é reconstruído de `mappedMessage`
   sem novo download → `mediaSrv.count() == 1`.
9. **Suíte compartilhada vermelha por desenho:** `custom_wire_test.go` (linhas 454-464 esperam
   imagem/documento Responses por URL e `file_url`) e `custom_retry_test.go` (linha 700 espera
   `unsupported_type`) falharão no pacote; pertencem à E3 e **não são tocados**. O gate é apenas
   o `-run` focado da spec.
10. **`req` não usado em `mapResponsesAttachment`:** a assinatura da spec mantém
    `req *service.CompletionRequest`; o parâmetro segue não utilizado (como no código atual).
11. **`customResponsesPart.MarshalJSON`:** mantém a omissão de `text` em partes de mídia e a
    emissão de `text` em `input_text`; `file_data` usa `omitempty` como o antigo `file_url`.
    Campos de saída (`extract_chat.go`: `ResponsesPart`/`OutputFile`) não mudam.
12. **Nomes de teste:** os subtestes novos ficam em inglês (`image_inline`, `file_inline`,
    `audio_matrix`, `audio_cap_50mib`, `negatives`, etc.) pela lição do gate `misspell` da E0;
    comentários e mensagens seguem o estilo pt-BR do repo. O bloco de imports de
    `complete_responses_test.go` é reordenado para 3 grupos (stdlib / testify / local) ao ser
    tocado.

### Cobertura da spec (requisitos 1–9 e testes obrigatórios)

| Requisito / critério | Task(s) | Teste / verificação |
|---|---|---|
| 1. `customResponsesPart`: `FileURL`→`FileData` (`file_data`), sem `file_url` de entrada | 3, 4 | `input_file` map exato sem `file_url` (Task 1); `custom_types.go` editado só no campo |
| 2. Classificação por `inputKind`: image/audio/outros→file | 4 | `image_inline`, `file_inline` (pdf, zip, video, sticker, tipo vazio), `audio_matrix` |
| 3. `fetchAttachmentMedia` em toda parte (URL, SizeBytes, egresso, vazio, 64 MiB, débito real) | 4 | `negatives` (invalid_url, empty_download, insufficient_balance); accepted == len(payload) em todos |
| 4. Payloads inline por helper E0 (image/audio/file; `format.type` = MIME resolvido; filename) | 4 | `image_inline`, `audio_matrix`, `file_inline` (mapas JSON exatos) |
| 5. `cost = len(data)`; nenhuma URL do Linktor no corpo | 4 | `accepted` e `assert.NotContains(raw, att.URL)` em todos os positivos |
| 6. Teto 50 MiB (desconhecido dentro/+1, declarado excessivo pré-GET, declarado vazio conservador + veredito pós-GET, `too_large` sem débito) | 4 | `audio_cap_50mib` |
| 7. Remover `responsesAudioMIME` e recusas `unsupported_mime`/`unsupported_type` | 4 | Task 5 grep nos arquivos da E2 |
| 8. Comentários de `input_responses.go` no contrato inline | 4 | revisão do diff |
| 9. `complete_responses_test.go` (fixture baixado 1x, data URL no 1º POST, retry texto-only) | 2, 4 | `TestV6CompleteResponses` |
| Critério: gate focado verde | 4, 5 | comando exato da spec |
| Critério: lint sem novos avisos; suíte compartilhada intocada | 5 | procedimento de lint + `git diff` |
| TDD RED→GREEN | 1, 2 (RED) → 4 (GREEN) | baselines registrados nas tasks |

---

## Phase 1: Nível 1 do grafo — contrato de testes do Responses input (RED)

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched immediately.

### Task 1: Matriz inline de `TestV6ResponsesInput` (`input_responses_test.go`)

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/input_responses_test.go` — único arquivo desta task.

**Critério de aceite:** o arquivo é reescrito com a matriz inline da spec (imagem, arquivo, áudio,
teto 50 MiB, negativos), nomes de subteste em inglês, imports em 3 grupos, e o comando de
verificação compila e falha apenas em asserções (RED), sem erro de sintaxe/import/símbolo.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6ResponsesInput$' -count=1`
— Expected: FAIL (RED) com o código atual: `TestV6ResponsesInput` compila, mas subtests falham
(ex.: `accepted` 0 vs `len(payload)` em imagem/arquivo; `reason` `unsupported_mime` em
`audio/opus`/`aac`/MIME vazio; `too_large`/GET ausentes nos casos de MIME declarado vazio). Não
deve haver erro de compilação. Não rodar lint.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/input_responses_test.go` após o report do implementer e a
aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit).

**Interfaces:**
- Consumes: `Provider.mapResponsesAttachment(ctx, req, att, remaining)` (assinatura atual);
  `service.MediaAttachment`; `media.MaxMediaBytes`, `media.ResponsesAudioMaxBytes`,
  `media.SafeFilename`; `github.com/stretchr/testify/assert` e `require`.
- Produces: `TestV6ResponsesInput` reescrito; helpers de teste `v6riServer`/`newV6RIServer`
  (campos `srv *httptest.Server`, métodos `count()`/`close()`), `v6riProvider`, `v6riCtx`,
  `v6riPayload`, `v6riAtt`, `v6riPartObject` e `v6riDecodeDataURL` — `newV6RIServer` é consumido
  pela Task 2 (`complete_responses_test.go`).

- [ ] **Step 1: Substituir todo o conteúdo de `internal/adapters/ai/openai/input_responses_test.go` pelo código abaixo**

```go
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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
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

// v6riDecodeDataURL strips prefix and decodes the canonical base64 payload.
func v6riDecodeDataURL(t *testing.T, dataURL, prefix string) []byte {
	t.Helper()
	require.True(t, strings.HasPrefix(dataURL, prefix), "prefixo do data URL %q: %q", prefix, dataURL)
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(dataURL, prefix))
	require.NoError(t, err, "data URL deve ser base64 padrão")
	return decoded
}

// TestV6ResponsesInput fixa a matriz inline do Responses (R4 -> A1): todo
// anexo é baixado uma vez via fetchAttachmentMedia e enviado inline como data
// URL — imagem em input_image.image_url, áudio em input_audio.audio_url com o
// MIME resolvido em format.type, qualquer outro tipo em input_file.file_data
// com filename seguro — com débito dos bytes reais e sem URL do Linktor nem
// file_url no wire. O teto codificado de áudio (media.ResponsesAudioMaxBytes,
// prefixo incluso) é mantido; falhas degradam com motivo fechado e débito
// zero.
func TestV6ResponsesInput(t *testing.T) {
	req := &service.CompletionRequest{
		Model: "v6ri-modelo",
		Messages: []service.Message{{
			Role:    "user",
			Content: "descreva o anexo",
		}},
	}

	pngPayload := []byte("\x89PNG\r\n\x1a\npngdata")
	wavPayload := []byte("RIFF\x24\x00\x00\x00WAVEfmt data")
	pdfPayload := []byte("%PDF-1.4\nresponses-pdf\n")
	zipPayload := []byte("PK\x03\x04zipdata")
	plainPayload := v6riPayload(64)
	undetectable := make([]byte, 32)

	t.Run("image_inline", func(t *testing.T) {
		cases := []struct {
			name     string
			declared string
			payload  []byte
			wantMIME string
		}{
			{"declared_normalized", "Image/PNG; charset=binary", plainPayload, "image/png"},
			{"declared_alias_jpg", "image/jpg", plainPayload, "image/jpeg"},
			{"empty_detects_png", "", pngPayload, "image/png"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := newV6RIServer(http.StatusOK, tc.payload)
				defer srv.close()
				p := v6riProvider(srv.srv.URL + "/v1/")

				att := v6riAtt("image", tc.declared, "photo.png", srv.srv.URL+"/photo.png?sig=v6ri_signed", 0)
				part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
				require.Empty(t, reason)
				assert.Equal(t, len(tc.payload), accepted, "imagem inline debita os bytes reais do GET")
				assert.Equal(t, 1, srv.count(), "um GET por imagem inline")

				prefix := "data:" + tc.wantMIME + ";base64,"
				obj := v6riPartObject(t, part)
				assert.Equal(t, map[string]any{
					"type":      "input_image",
					"image_url": prefix + base64.StdEncoding.EncodeToString(tc.payload),
				}, obj)
				assert.NotContains(t, obj, "file_url", "wire nunca emite file_url")
				imageURL, ok := obj["image_url"].(string)
				require.True(t, ok, "image_url deve ser string")
				assert.Equal(t, tc.payload, v6riDecodeDataURL(t, imageURL, prefix))
				raw, err := json.Marshal(part)
				require.NoError(t, err)
				assert.NotContains(t, string(raw), att.URL, "wire nunca leva a URL do Linktor")
			})
		}
	})

	t.Run("file_inline", func(t *testing.T) {
		cases := []struct {
			name         string
			kind         string
			declared     string
			filename     string
			payload      []byte
			wantMIME     string
			wantFilename string
		}{
			{"pdf", "document", "application/pdf", "report final.pdf", pdfPayload, "application/pdf", "report final.pdf"},
			{"sanitized_name", "document", "application/pdf", "../a b;.pdf", pdfPayload, "application/pdf", media.SafeFilename("../a b;.pdf")},
			{"fallback_pdf", "document", "application/pdf", "", pdfPayload, "application/pdf", "document.pdf"},
			{"not_pdf_zip", "document", "application/zip", "archive.zip", zipPayload, "application/zip", "archive.zip"},
			{"fallback_bin", "document", "application/zip", "", zipPayload, "application/zip", "document.bin"},
			{"video_as_file", "video", "video/mp4", "clip.mp4", plainPayload, "video/mp4", "clip.mp4"},
			{"unknown_kind", "sticker", "", "", undetectable, "application/octet-stream", "document.bin"},
			{"empty_kind_pdf", "", "application/pdf", "doc.pdf", pdfPayload, "application/pdf", "doc.pdf"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := newV6RIServer(http.StatusOK, tc.payload)
				defer srv.close()
				p := v6riProvider(srv.srv.URL + "/v1/")

				att := v6riAtt(tc.kind, tc.declared, tc.filename, srv.srv.URL+"/asset.dat?sig=v6ri_signed", 0)
				part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
				require.Empty(t, reason)
				assert.Equal(t, len(tc.payload), accepted, "arquivo inline debita os bytes reais do GET")
				assert.Equal(t, 1, srv.count(), "um GET por arquivo inline")

				prefix := "data:" + tc.wantMIME + ";base64,"
				obj := v6riPartObject(t, part)
				assert.Equal(t, map[string]any{
					"type":      "input_file",
					"file_data": prefix + base64.StdEncoding.EncodeToString(tc.payload),
					"filename":  tc.wantFilename,
				}, obj)
				assert.NotContains(t, obj, "file_url", "input_file nunca leva file_url")
				fileData, ok := obj["file_data"].(string)
				require.True(t, ok, "file_data deve ser string")
				assert.Equal(t, tc.payload, v6riDecodeDataURL(t, fileData, prefix))
				raw, err := json.Marshal(part)
				require.NoError(t, err)
				assert.NotContains(t, string(raw), att.URL, "wire nunca leva a URL do Linktor")
			})
		}
	})

	t.Run("audio_matrix", func(t *testing.T) {
		paddingPayload := v6riPayload(62) // 62 bytes exercita o padding do base64 padrão
		cases := []struct {
			name     string
			declared string
			payload  []byte
			want     string
		}{
			{"wav", "audio/wav", paddingPayload, "audio/wav"},
			{"x_wav", "audio/x-wav", paddingPayload, "audio/wav"},
			{"mpeg", "audio/mpeg", paddingPayload, "audio/mpeg"},
			{"mp3", "audio/mp3", paddingPayload, "audio/mpeg"},
			{"mp4", "audio/mp4", paddingPayload, "audio/mp4"},
			{"webm", "audio/webm", paddingPayload, "audio/webm"},
			{"ogg", "audio/ogg", paddingPayload, "audio/ogg"},
			{"wav_case_parameters", "Audio/Wav; codecs=PCM", paddingPayload, "audio/wav"},
			{"ogg_codecs_opus", "audio/ogg; codecs=opus", paddingPayload, "audio/ogg"},
			{"upper_mpeg", "AUDIO/MPEG", paddingPayload, "audio/mpeg"},
			{"opus_inline", "audio/opus", paddingPayload, "audio/opus"},
			{"aac_inline", "audio/aac", paddingPayload, "audio/aac"},
			{"empty_detects_wav", "", wavPayload, "audio/wav"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := newV6RIServer(http.StatusOK, tc.payload)
				defer srv.close()
				p := v6riProvider(srv.srv.URL + "/v1/")

				att := v6riAtt("audio", tc.declared, "audio.dat", srv.srv.URL+"/audio.dat?sig=v6ri_signed", 0)
				part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
				require.Empty(t, reason)
				assert.Equal(t, len(tc.payload), accepted, "áudio inline debita os bytes reais do GET")
				assert.Equal(t, 1, srv.count(), "um GET por áudio")

				prefix := "data:" + tc.want + ";base64,"
				obj := v6riPartObject(t, part)
				assert.Equal(t, map[string]any{
					"type":      "input_audio",
					"audio_url": prefix + base64.StdEncoding.EncodeToString(tc.payload),
					"format":    map[string]any{"type": tc.want},
				}, obj)
				assert.NotContains(t, obj, "file_url", "wire nunca emite file_url")
				audioURL, ok := obj["audio_url"].(string)
				require.True(t, ok, "audio_url deve ser string")
				assert.Equal(t, tc.payload, v6riDecodeDataURL(t, audioURL, prefix))
				raw, err := json.Marshal(part)
				require.NoError(t, err)
				assert.NotContains(t, string(raw), att.URL, "wire nunca leva a URL do Linktor")
			})
		}
	})

	t.Run("audio_cap_50mib", func(t *testing.T) {
		const prefix = "data:audio/wav;base64,"
		maxRaw := 3 * ((media.ResponsesAudioMaxBytes - len(prefix)) / 4)

		// O teto vale sobre o URL codificado, prefixo incluso: maxRaw é o
		// maior bruto que cabe; +1 byte excede.
		require.LessOrEqual(t, len(prefix)+base64.StdEncoding.EncodedLen(maxRaw), media.ResponsesAudioMaxBytes)
		require.Greater(t, len(prefix)+base64.StdEncoding.EncodedLen(maxRaw+1), media.ResponsesAudioMaxBytes)
		assert.Equal(t, media.ResponsesAudioMaxBytes-2, len(prefix)+base64.StdEncoding.EncodedLen(maxRaw),
			"maxRaw é o maior tamanho bruto que cabe")

		big := v6riPayload(maxRaw + 1)
		srvFits := newV6RIServer(http.StatusOK, big[:maxRaw])
		defer srvFits.close()
		srvOver := newV6RIServer(http.StatusOK, big)
		defer srvOver.close()
		p := v6riProvider(srvFits.srv.URL + "/v1/")

		// Tamanho desconhecido (SizeBytes=0): o veredito vem do comprimento
		// real depois do GET.
		attFits := v6riAtt("audio", "audio/wav", "audio.wav", srvFits.srv.URL+"/audio.wav", 0)
		part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, attFits, media.MaxMediaBytes)
		require.Empty(t, reason)
		assert.Equal(t, maxRaw, accepted)
		assert.Equal(t, 1, srvFits.count())
		obj := v6riPartObject(t, part)
		assert.Equal(t, "input_audio", obj["type"])
		assert.Equal(t, map[string]any{"type": "audio/wav"}, obj["format"])
		audioURL, ok := obj["audio_url"].(string)
		require.True(t, ok, "audio_url deve ser string")
		assert.True(t, strings.HasPrefix(audioURL, prefix), "prefixo data URL canônico: %q", audioURL)
		assert.LessOrEqual(t, len(audioURL), media.ResponsesAudioMaxBytes, "audio_url codificado cabe em 50 MiB")
		assert.Equal(t, big[:maxRaw], v6riDecodeDataURL(t, audioURL, prefix), "audio_url decodifica para os bytes do GET")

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

		// MIME declarado vazio: a checagem pré-GET é conservadora (só o
		// SizeBytes bruto contra ResponsesAudioMaxBytes).
		srvEmptyOver := newV6RIServer(http.StatusOK, wavPayload)
		attEmptyOver := v6riAtt("audio", "", "audio.wav", srvEmptyOver.srv.URL+"/audio.wav", int64(media.ResponsesAudioMaxBytes)+1)
		emptyPart, emptyAccepted, emptyReason := p.mapResponsesAttachment(v6riCtx(t), req, attEmptyOver, media.MaxMediaBytes)
		assert.Nil(t, emptyPart, "MIME declarado vazio acima do teto bruto não produz parte")
		assert.Zero(t, emptyAccepted, "MIME declarado vazio acima do teto bruto não consome saldo")
		assert.Equal(t, "too_large", emptyReason)
		assert.Zero(t, srvEmptyOver.count(), "MIME declarado vazio acima do teto bruto é recusado antes do GET")
		srvEmptyOver.close()

		// MIME declarado vazio com SizeBytes abaixo do teto bruto: o GET
		// acontece e o veredito final usa o MIME detectado (audio/wav) e o
		// tamanho real.
		wavBig := append(append([]byte{}, wavPayload...), v6riPayload(maxRaw+1-len(wavPayload))...)
		srvWavOver := newV6RIServer(http.StatusOK, wavBig)
		defer srvWavOver.close()
		srvWavFits := newV6RIServer(http.StatusOK, wavBig[:maxRaw])
		defer srvWavFits.close()

		attWavOver := v6riAtt("audio", "", "audio.wav", srvWavOver.srv.URL+"/audio.wav", int64(maxRaw+1))
		part, accepted, reason = p.mapResponsesAttachment(v6riCtx(t), req, attWavOver, media.MaxMediaBytes)
		assert.Nil(t, part, "+1 byte detectado não produz parte")
		assert.Zero(t, accepted, "excesso detectado não consome saldo")
		assert.Equal(t, "too_large", reason)
		assert.Equal(t, 1, srvWavOver.count(), "MIME declarado vazio exige o GET para o veredito exato")

		attWavFits := v6riAtt("audio", "", "audio.wav", srvWavFits.srv.URL+"/audio.wav", int64(maxRaw))
		part, accepted, reason = p.mapResponsesAttachment(v6riCtx(t), req, attWavFits, media.MaxMediaBytes)
		require.Empty(t, reason)
		assert.Equal(t, maxRaw, accepted)
		assert.Equal(t, 1, srvWavFits.count())
		obj = v6riPartObject(t, part)
		assert.Equal(t, map[string]any{"type": "audio/wav"}, obj["format"])
		wavURL, ok := obj["audio_url"].(string)
		require.True(t, ok, "audio_url deve ser string")
		assert.True(t, strings.HasPrefix(wavURL, prefix), "prefixo usa o MIME detectado: %q", wavURL)
		assert.LessOrEqual(t, len(wavURL), media.ResponsesAudioMaxBytes)
		assert.Equal(t, wavBig[:maxRaw], v6riDecodeDataURL(t, wavURL, prefix))
	})

	t.Run("negatives", func(t *testing.T) {
		t.Run("invalid_url_no_get", func(t *testing.T) {
			for _, kind := range []string{"image", "document", "audio", "video"} {
				srv := newV6RIServer(http.StatusOK, pngPayload)
				p := v6riProvider(srv.srv.URL + "/v1/")

				att := v6riAtt(kind, "image/png", "asset.png", srv.srv.URL+"/asset.png#frag", 0)
				part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
				assert.Nil(t, part, kind)
				assert.Zero(t, accepted, kind)
				assert.Equal(t, "invalid_url", reason, kind)
				assert.Zero(t, srv.count(), "URL inválida é recusada antes do GET: %s", kind)
				srv.close()
			}
		})

		t.Run("empty_download", func(t *testing.T) {
			for _, kind := range []string{"image", "document", "audio"} {
				srv := newV6RIServer(http.StatusOK, nil)
				p := v6riProvider(srv.srv.URL + "/v1/")

				att := v6riAtt(kind, "application/pdf", "asset.pdf", srv.srv.URL+"/asset.pdf", 0)
				part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, media.MaxMediaBytes)
				assert.Nil(t, part, kind)
				assert.Zero(t, accepted, kind)
				assert.Equal(t, "empty_download", reason, kind)
				assert.Equal(t, 1, srv.count(), kind)
				srv.close()
			}
		})

		t.Run("insufficient_balance", func(t *testing.T) {
			payload := v6riPayload(64)

			// Tamanho desconhecido: o tamanho real é conferido contra o saldo
			// depois do GET.
			srv := newV6RIServer(http.StatusOK, payload)
			defer srv.close()
			p := v6riProvider(srv.srv.URL + "/v1/")
			att := v6riAtt("image", "image/png", "photo.png", srv.srv.URL+"/photo.png", 0)
			part, accepted, reason := p.mapResponsesAttachment(v6riCtx(t), req, att, 10)
			assert.Nil(t, part)
			assert.Zero(t, accepted)
			assert.Equal(t, "too_large", reason)
			assert.Equal(t, 1, srv.count())

			// Tamanho declarado acima do saldo: recusado antes do GET.
			srvDeclared := newV6RIServer(http.StatusOK, payload)
			defer srvDeclared.close()
			attDeclared := v6riAtt("document", "application/pdf", "doc.pdf", srvDeclared.srv.URL+"/doc.pdf", 100)
			part, accepted, reason = p.mapResponsesAttachment(v6riCtx(t), req, attDeclared, 10)
			assert.Nil(t, part)
			assert.Zero(t, accepted)
			assert.Equal(t, "too_large", reason)
			assert.Zero(t, srvDeclared.count(), "tamanho declarado acima do saldo é recusado antes do GET")
		})
	})
}
```

- [ ] **Step 2: Rodar o teste e registrar o baseline RED**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6ResponsesInput$' -count=1`
Expected: FAIL (RED) — o pacote compila e o teste falha em asserções (imagem/arquivo com
`accepted` 0 em vez de `len(payload)`; áudio `audio/opus`/`audio/aac`/MIME vazio com
`unsupported_mime`; casos de MIME declarado vazio no teto de 50 MiB em vez de `too_large`/GET).
Sem erro de sintaxe, import não usado ou colisão de símbolo.

- [ ] **Step 3: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída do comando e confirmar que apenas
`internal/adapters/ai/openai/input_responses_test.go` foi alterado.

---

## Phase 2: Nível 2 do grafo — contrato do retry de `TestV6CompleteResponses` (RED)

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as Task 1 is approved and committed.

### Task 2: Fixture de imagem inline no retry (`complete_responses_test.go`)

**Depends on:** [1] — usa `newV6RIServer` (helper criado na Task 1) e ambos os arquivos de teste
compilam/rodam juntos no mesmo pacote.

**Files:**
- Modify: `internal/adapters/ai/openai/complete_responses_test.go` — único arquivo desta task.

**Critério de aceite:** o arquivo importa os pacotes em 3 grupos; remove `v6crImageURL`;
`v6crImageReq(imageURL string)` recebe a URL do servidor de teste; o subteste
`retry_422_para_200` sobe o servidor de mídia com o PNG da fixture, exige 1 GET, confere o
primeiro POST com `image_url` data URL que decodifica para o payload e sem a URL/query assinada,
e o retry texto-only sem URL, sem query e sem `data:`; o restante do arquivo fica inalterado.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6CompleteResponses$' -count=1`
— Expected: FAIL (RED) com o código atual: o primeiro POST ainda leva a URL original e
`mediaSrv.count()` é 0 em vez de 1. Não deve haver erro de compilação. Não rodar lint.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/complete_responses_test.go` após o report do implementer e a
aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit).

**Interfaces:**
- Consumes: `newV6RIServer`, `(*v6riServer).srv`, `count()`, `close()` (Task 1);
  `v6crPNG`, `v6crWAV`, `v6crDecodeB64`, `v6crProvider`, `v6crCtx`, `newV6CRServer`,
  `completeCustomResponses`, `ResponsesRequest`.
- Produces: `v6crImageReq(imageURL string) *service.CompletionRequest`; fixture de mídia servida
  localmente no subteste `retry_422_para_200`; asserções inline que a Task 4 torna verdes.

- [ ] **Step 1: Reordenar o bloco de imports para 3 grupos (stdlib / testify / local)**

Substituir o bloco `import (...)` atual por:

```go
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
```

- [ ] **Step 2: Remover a constante `v6crImageURL` do bloco `const`**

Substituir o bloco de constantes de URLs por (gofmt mantém o alinhamento com
`v6crOKImageURL`):

```go
	v6crDocURL     = "https://cdn.v13.example/relatorio.pdf"
	v6crVideoURL   = "https://cdn.v13.example/clip.mp4"
	v6crOKImageURL = "https://cdn.v13.example/valida.png"
```

(Nenhuma outra referência a `v6crImageURL` existe no repositório; confirmado por `git grep`.)

- [ ] **Step 3: Atualizar `v6crImageReq` para receber a URL do servidor de teste**

Substituir o comentário e a função (`complete_responses_test.go:155-174`) por:

```go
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
```

- [ ] **Step 4: Atualizar o subteste `retry_422_para_200`**

No início do subteste, após `p := v6crProvider(srv.srv.URL)`, subir o servidor de mídia e
trocar a chamada (substituir de `start := time.Now()` até `require.NoError(t, err)`):

```go
		png := v6crDecodeB64(t, v6crPNG)
		mediaSrv := newV6RIServer(http.StatusOK, png)
		defer mediaSrv.close()
		attURL := mediaSrv.srv.URL + "/foto.png?sig=v13_signed_query"

		start := time.Now()
		resp, err := p.completeCustomResponses(v6crCtx(t), v6crImageReq(attURL), v6crModel, 3, 0.9, start)
		require.NoError(t, err)
		assert.Equal(t, 1, mediaSrv.count(), "imagem inline é baixada uma vez, não no retry")
```

Trocar o comentário do Corpo 1 e as asserções da parte `input_image` (substituir o comentário
`// Corpo 1: ...` e o trecho de `assert.True(t, textFound, ...)` até
`assert.Equal(t, v6crImageURL, imageURL, ...)`):

```go
		// Corpo 1: multimodal. store:false explícito, clamp 3→16, nenhuma
		// temperatura e parte de imagem com data URL inline.
```

```go
		assert.True(t, textFound, "texto presente antes das partes")
		imagePrefix := "data:image/png;base64,"
		assert.Equal(t, imagePrefix+v6crPNG, imageURL, "imagem vai inline em data URL")
		decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(imageURL, imagePrefix))
		require.NoError(t, err, "image_url deve ser base64 padrão")
		assert.Equal(t, png, decoded, "image_url decodifica para o payload da fixture")
		assert.False(t, strings.Contains(calls[0].body, attURL), "primeiro POST não leva URL do anexo")
		assert.False(t, strings.Contains(calls[0].body, "v13_signed_query"), "primeiro POST não leva query assinada")
		assert.False(t, strings.Contains(calls[0].body, "file_url"), "wire de entrada nunca emite file_url")
```

Nas asserções do Corpo 2, substituir as duas linhas finais (`v6crImageURL` e
`v13_signed_query`) por:

```go
		assert.False(t, strings.Contains(calls[1].body, attURL), "retry não leva URL do anexo")
		assert.False(t, strings.Contains(calls[1].body, "v13_signed_query"), "retry não leva query assinada")
		assert.False(t, strings.Contains(calls[1].body, "data:"), "retry texto-only não leva mídia inline")
```

No bloco de mapeamento da resposta incompleta, remover a linha duplicada
`png := v6crDecodeB64(t, v6crPNG)` (o `png` já foi declarado acima no mesmo subteste) e manter
`wav := v6crDecodeB64(t, v6crWAV)`.

- [ ] **Step 5: Rodar o teste e registrar o baseline RED**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6CompleteResponses$' -count=1`
Expected: FAIL (RED) no subteste `retry_422_para_200` — `mediaSrv.count()` 0 vs 1 e o primeiro
POST ainda com a URL original; os demais subtestes do top-level seguem verdes. Sem erro de
compilação.

- [ ] **Step 6: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída do comando e confirmar que apenas
`internal/adapters/ai/openai/complete_responses_test.go` foi alterado.

---

## Phase 3: Nível 3 do grafo — rename do campo de entrada (`custom_types.go`)

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as Task 2 is approved and committed.

### Task 3: `customResponsesPart.FileURL` → `FileData` (`custom_types.go`)

**Depends on:** [2] — as Tasks 1–2 rodam `go test` no pacote; este rename deixa o pacote não
compilante até a Task 4 (estado intermediário documentado de um rename em dois arquivos).

**Files:**
- Modify: `internal/adapters/ai/openai/custom_types.go` — alterar **somente** o campo
  `FileURL` de `customResponsesPart` (linha 103).

**Critério de aceite:** `customResponsesPart` tem
`FileData string \`json:"file_data,omitempty"\`` e não tem mais `FileURL`/`file_url`; nenhuma
outra linha do arquivo muda (campos de saída em `extract_chat.go` intocados). **Estado
intermediário esperado:** o pacote não compila até a Task 4 porque `input_responses.go:41`
ainda referencia `FileURL`; não rodar teste nem lint após esta task.

**Verify:** `go build ./internal/adapters/ai/openai` — Expected: FAIL **apenas** com
`unknown field FileURL in struct literal of type customResponsesPart` em
`input_responses.go:41` (intermediário documentado; a Task 4 restaura o build). Complemento sem
build: `git grep -n -E 'File(URL|Data)' -- internal/adapters/ai/openai/custom_types.go` —
Expected: exatamente duas linhas `FileData` — a pré-existente `customFile.FileData`
`FileData string \`json:"file_data"\`` (linha 93, sem `omitempty`, campo do Chat não alterado) e a
nova `customResponsesPart.FileData` `FileData string \`json:"file_data,omitempty"\`` — e nenhuma
linha `FileURL`.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/custom_types.go` após o report do implementer e a aprovação
do `revisor-pleno` na task (com `code-review-graph update` antes do commit). Não rodar lint
neste commit (build não compila por desenho).

**Interfaces:**
- Consumes: `customResponsesPart` existente (`custom_types.go:98-106`).
- Produces: campo exportado `FileData string` com tag `json:"file_data,omitempty"` em
  `customResponsesPart`, consumido pela Task 4 (`input_responses.go`).

- [ ] **Step 1: Confirmar o baseline RED das Tasks 1–2 (commits já aplicados pelo controller)**

Run: `git log --oneline -2`
Expected: os dois commits de teste das Tasks 1–2 no topo (sem commits de produção ainda).

- [ ] **Step 2: Alterar o campo na struct `customResponsesPart`**

Substituir em `internal/adapters/ai/openai/custom_types.go`:

```go
	FileURL  string             `json:"file_url,omitempty"`
```

por:

```go
	FileData string             `json:"file_data,omitempty"`
```

O bloco final da struct fica:

```go
// customResponsesPart is one part of a Responses input content array (R4).
type customResponsesPart struct {
	Type     string             `json:"type"`
	Text     string             `json:"text"`
	ImageURL string             `json:"image_url,omitempty"`
	AudioURL string             `json:"audio_url,omitempty"`
	FileData string             `json:"file_data,omitempty"`
	Filename string             `json:"filename,omitempty"`
	Format   *customAudioFormat `json:"format,omitempty"`
}
```

- [ ] **Step 3: Rodar o probe de build e o grep do campo**

Run: `go build ./internal/adapters/ai/openai`
Expected: FAIL com `unknown field FileURL in struct literal of type customResponsesPart` em
`input_responses.go:41` — único erro esperado (o estado é fechado pela Task 4).

Run: `git grep -n -E 'File(URL|Data)' -- internal/adapters/ai/openai/custom_types.go`
Expected: exatamente duas linhas `FileData` — `customFile.FileData`
`FileData string \`json:"file_data"\`` (linha 93, pré-existente, sem `omitempty`, intocada) e
`customResponsesPart.FileData` `FileData string \`json:"file_data,omitempty"\`` — e nenhuma linha
`FileURL`.

Run: `git diff --stat`
Expected: apenas `internal/adapters/ai/openai/custom_types.go` modificado (1 linha).

- [ ] **Step 4: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída dos comandos, deixar claro que o erro de build é o intermediário esperado, e
confirmar que apenas `internal/adapters/ai/openai/custom_types.go` foi alterado.

---

## Phase 4: Nível 4 do grafo — implementação inline de `mapResponsesAttachment` (GREEN)

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as Tasks 1–3 are approved and committed.

### Task 4: Implementação inline do Responses (`input_responses.go`)

**Depends on:** [1, 2, 3] — consome o contrato de `input_responses_test.go` (Task 1), fecha o
gate junto com `complete_responses_test.go` (Task 2) e usa `FileData` (Task 3).

**Files:**
- Modify: `internal/adapters/ai/openai/input_responses.go` — único arquivo desta task.

**Critério de aceite:** `mapResponsesAttachment` classifica por `inputKind` (`image` →
`input_image`, `audio` → `input_audio`, default → `input_file`), baixa toda parte via
`fetchAttachmentMedia`, resolve o MIME com `resolveInlineMIME`, monta data URL com
`inlineDataURL` (e `inlineFilename` no arquivo), devolve `cost = len(data)`, mantém o teto de
50 MiB do áudio nos termos da spec (helper `responsesAudioDeclaredReason` + checagem pós-GET),
remove `responsesAudioMIME` e qualquer recusa `unsupported_mime`/`unsupported_type`; imports em
2 grupos (stdlib / local); comentários descrevem o contrato inline.

**Verify:** `go test ./internal/adapters/ai/openai -run '^(TestV6ResponsesInput|TestV6CompleteResponses)$' -count=1`
— Expected: PASS (todos os subtests dos dois top-level; gate da spec).

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/input_responses.go` após o report do implementer e a
aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit). Após este
commit GREEN, o controller executa o "Procedimento de lint".

**Interfaces:**
- Consumes: `inputKind` e `fetchAttachmentMedia` (`input_media.go`, intocados);
  `resolveInlineMIME`, `inlineDataURL`, `inlineFilename` (`inline_media.go`, E0);
  `customResponsesPart.FileData` (Task 3); `customAudioFormat`; `media.NormalizeMIME`,
  `media.ResponsesAudioMaxBytes`, `degradeInvalidURL`/`degradeTooLarge`/`degradeEmptyDownload`
  (via `fetchAttachmentMedia`).
- Produces: `mapResponsesAttachment` inline com assinatura inalterada; helper privado
  `responsesAudioDeclaredReason(att service.MediaAttachment) string`.

- [ ] **Step 1: Confirmar o baseline RED das Tasks 1–2 e o build quebrado da Task 3**

Run: `go test ./internal/adapters/ai/openai -run '^(TestV6ResponsesInput|TestV6CompleteResponses)$' -count=1`
Expected: FAIL no build do pacote de teste com `unknown field FileURL in struct literal of type customResponsesPart` em `input_responses.go:41` (Task 3 commitada, Task 4 ainda não).

- [ ] **Step 2: Substituir todo o conteúdo de `internal/adapters/ai/openai/input_responses.go` pelo código abaixo**

```go
package openai

import (
	"context"
	"encoding/base64"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

// mapResponsesAttachment maps one input attachment onto its Responses inline
// part (R4): every kind is downloaded through fetchAttachmentMedia (valid URL,
// declared size, egress, empty download, 64 MiB balance and real-byte debit
// kept) and sent as a data URL — image as input_image.image_url, audio as
// input_audio.audio_url with the resolved MIME as format.type, any other kind
// (document, video, empty or unknown) as input_file.file_data with a safe
// filename. No local refusal by type or MIME remains; the only local cap is
// the audio encoded limit of media.ResponsesAudioMaxBytes (prefix included),
// checked against a declared size before the GET and against the resolved
// MIME and real length after the GET. It returns the part, the bytes debited
// (len(data)) and the closed degradation reason (empty on success), and the
// wire never carries the Linktor URL. No log is emitted here: the caller logs
// ai_attachment_degraded once per refusal (R9).
func (p *Provider) mapResponsesAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string) {
	switch inputKind(att) {
	case "image":
		data, reason := p.fetchAttachmentMedia(ctx, att, remaining)
		if reason != "" {
			return nil, 0, reason
		}
		mimeType := resolveInlineMIME(att, data)
		return customResponsesPart{
			Type:     "input_image",
			ImageURL: inlineDataURL(mimeType, data),
		}, len(data), ""
	case "audio":
		if reason := responsesAudioDeclaredReason(att); reason != "" {
			return nil, 0, reason
		}
		data, reason := p.fetchAttachmentMedia(ctx, att, remaining)
		if reason != "" {
			return nil, 0, reason
		}
		mimeType := resolveInlineMIME(att, data)
		if len("data:"+mimeType+";base64,")+base64.StdEncoding.EncodedLen(len(data)) > media.ResponsesAudioMaxBytes {
			return nil, 0, degradeTooLarge
		}
		return customResponsesPart{
			Type:     "input_audio",
			AudioURL: inlineDataURL(mimeType, data),
			Format:   &customAudioFormat{Type: mimeType},
		}, len(data), ""
	default:
		data, reason := p.fetchAttachmentMedia(ctx, att, remaining)
		if reason != "" {
			return nil, 0, reason
		}
		mimeType := resolveInlineMIME(att, data)
		return customResponsesPart{
			Type:     "input_file",
			FileData: inlineDataURL(mimeType, data),
			Filename: inlineFilename(att, mimeType),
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
		return degradeTooLarge
	}
	declared := media.NormalizeMIME(att.MimeType)
	if declared == "" {
		return ""
	}
	prefix := "data:" + declared + ";base64,"
	if len(prefix)+base64.StdEncoding.EncodedLen(int(att.SizeBytes)) > media.ResponsesAudioMaxBytes {
		return degradeTooLarge
	}
	return ""
}
```

- [ ] **Step 3: Rodar o gate focado e confirmar GREEN**

Run: `go test ./internal/adapters/ai/openai -run '^(TestV6ResponsesInput|TestV6CompleteResponses)$' -count=1`
Expected: PASS (todos os subtests de `TestV6ResponsesInput` e `TestV6CompleteResponses`).

- [ ] **Step 4: Verificar que não restaram referências removidas**

Run: `git grep -n -E 'responsesAudioMIME|unsupported_mime|unsupported_type' -- internal/adapters/ai/openai/input_responses.go internal/adapters/ai/openai/input_responses_test.go internal/adapters/ai/openai/complete_responses_test.go`
Expected: sem saída (exit 1 do grep).

- [ ] **Step 5: Lint — gate do controller (pós-commit)**

O lint formal é executado pelo controller SOMENTE após o commit GREEN desta task, pela seção
"Procedimento de lint" (`--new-from-rev $(git merge-base feat/issue-35-inline-media HEAD)`).
O implementer não executa lint (o binário global é incompatível com o ambiente); escreve o
código em estilo gofmt/goimports padrão do pacote e imports em 3 grupos.

- [ ] **Step 6: Reportar o resultado e deixar o arquivo sem commit**

Reportar as saídas dos comandos e confirmar que apenas
`internal/adapters/ai/openai/input_responses.go` foi alterado nesta task.

---

## Phase 5: Nível 5 do grafo — gate final da E2 e conformidade de escopo

> **Execution:** non-blocking — level 5 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as Task 4 is approved and committed.

### Task 5: Gate final da E2 (testes focados, lint e matriz de propriedade)

**Depends on:** [4]

**Files:**
- Nenhum arquivo (task de verificação sem diff, mesma exceção do gate da E0). Não commitar.

**Critério de aceite:** o gate focado da spec passa; o lint do procedimento não traz avisos nos
arquivos da E2; o diff contra a base efetiva contém somente o plano aprovado e os 4 arquivos
próprios da E2 (nenhuma alteração em `input_chat.go`, `input_media.go`, `request_body.go`,
`request_body_test.go`, `custom_wire_test.go`, `custom_retry_test.go`); nenhuma referência
removida nos arquivos da E2; worktree limpo.

**Verify:** comandos dos Steps 1–5 abaixo no worktree da branch `feat/issue-35-e2-responses-inline` —
Expected: teste PASS, lint exit 0, diff restrito aos 4 arquivos + plano, grep removido vazio.

**Commit (controller only):** sem commit (verificação sem diff). Registrar no relatório do
controller as saídas dos comandos.

**Interfaces:**
- Consumes: os 4 arquivos commitados nas Tasks 1–4 e o plano aprovado
  `docs/superpowers/2026-12-21-122004-ai-inline-media-e2-responses/plano-e2-responses.md`.
- Produces: evidência do gate final da spec E2 para o PR da branch.

- [ ] **Step 1: Rodar o gate exato da spec**

Run: `go test ./internal/adapters/ai/openai -run '^(TestV6ResponsesInput|TestV6CompleteResponses)$' -count=1`
Expected: PASS.

**Nota visível:** a suíte completa do pacote (`go test ./internal/adapters/ai/openai/... -count=1`)
pode estar vermelha nesta branch por desenho (`custom_wire_test.go` e `custom_retry_test.go`
pertencem à E3 e esperam o contrato antigo por URL / `unsupported_type`). **Não rodar nem
corrigir a suíte compartilhada nesta spec.**

- [ ] **Step 2: Rodar o gate de lint**

Run: procedimento da seção "Procedimento de lint" (cópia LF do HEAD + binário isolado v2.16.0 +
config v2 + `--new-from-rev $(git merge-base feat/issue-35-inline-media HEAD)`), no worktree da
branch.
Expected: exit 0 (`0 issues.`), sem avisos novos nos arquivos da E2 (incluindo `misspell`,
`goimports`/`gofmt`, `unused`, `unconvert`).

- [ ] **Step 3: Conferir a matriz de propriedade de arquivos**

Run:

```powershell
$base = (git merge-base HEAD feat/issue-35-inline-media).Trim()
git diff --name-status $base HEAD
git diff --name-status $base HEAD --diff-filter=MDR
git status --porcelain
```

Expected:
- `git diff --name-status $base HEAD` lista somente:
  - `A docs/superpowers/2026-12-21-122004-ai-inline-media-e2-responses/plano-e2-responses.md`
  - `M internal/adapters/ai/openai/complete_responses_test.go`
  - `M internal/adapters/ai/openai/custom_types.go`
  - `M internal/adapters/ai/openai/input_responses.go`
  - `M internal/adapters/ai/openai/input_responses_test.go`
- `git diff --name-status $base HEAD --diff-filter=MDR` contém apenas os 4 arquivos próprios da
  E2, nenhum arquivo compartilhado/E1/E0;
- `git status --porcelain` vazio (exceto os não rastreados pré-existentes
  `web/admin/AGENTS.md`/`web/admin/CLAUDE.md`, fora do escopo e de qualquer commit).

- [ ] **Step 4: Conferir que o contrato inline está no código e o vocabulário removido saiu**

Run:

```powershell
git grep -n -E 'responsesAudioMIME|unsupported_mime|unsupported_type' -- internal/adapters/ai/openai/input_responses.go internal/adapters/ai/openai/input_responses_test.go internal/adapters/ai/openai/complete_responses_test.go internal/adapters/ai/openai/custom_types.go
git grep -n -E 'file_url|FileURL' -- internal/adapters/ai/openai/input_responses.go internal/adapters/ai/openai/custom_types.go
git grep -n -E 'fetchAttachmentMedia|resolveInlineMIME|inlineDataURL|inlineFilename' -- internal/adapters/ai/openai/input_responses.go
```

Expected:
- primeiro grep vazio;
- segundo grep vazio nos arquivos de produção da E2 (o `customResponsesPart` só tem
  `file_data`; `extract_chat.go` de saída não é verificado aqui);
- terceiro grep mostra o uso dos helpers no contrato inline (incluindo
  `inlineDataURL` para imagem/áudio/arquivo e `inlineFilename` no arquivo).

- [ ] **Step 5: Reportar o resultado do gate final (sem commit)**

Registrar as saídas de testes, lint, diff e greps no relatório do controller para o PR.
