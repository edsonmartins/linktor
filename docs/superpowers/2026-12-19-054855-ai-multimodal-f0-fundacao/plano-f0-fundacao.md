# Fundação multimodal (F0) — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Entregar a fundação da inferência multimodal: gate da issue #16 revalidado, contratos aditivos em `service` (`MediaAttachment`, `OutputAttachmentIssue`, `Message.Attachments`, `CompletionResponse.Attachments`/`AttachmentIssues`, `CompletionRequest.MessageID`) e o pacote `internal/media` (data URL/base64, MIME com distinção WebM áudio×vídeo, filename seguro, escopo de URL e fetch), sem tocar adapter, use case, senders ou wiring.

**Architecture:** `internal/media` concentra os primitivos consumidos pelas verticais V1–V7; os contratos `service` são aditivos (`omitempty`/`json:"-"`), preservando payload texto-only byte a byte. A distinção WebM áudio×vídeo é resolvida em duas camadas: `DetectMIME` refina o `video/webm` que o `mimetype` v1.4.2 devolve para todo contêiner WebM inspecionando o elemento EBML `Tracks` (`webm.go`, sem nova dependência), e `ValidateOutputMedia`/`ResolveInlineMIME`/`TypeForMIME`/`CanonicalType` herdam essa classificação. Nenhum adapter/use case/sender é alterado nesta fatia (migração de `outbound.FetchMedia` fica na V2).

**Tech Stack:** Go 1.26 (`go.mod:3` exige `go 1.26.0`; toolchain local `go1.27.4`), `github.com/gabriel-vasile/mimetype v1.4.2`, `internal/egress` (`egress.Policy`, `egress.NewHTTPClient`), `internal/infrastructure/storage` (`NewLocalClient`, `MediaSigner`, `MediaProxyPath`, `MediaKeyFromURL`, `AttachmentTypeFromMime`), `github.com/stretchr/testify`.

## Global Constraints

- **Gate #16 (Task 1):** nada é implementado antes de confirmar que o merge `52d4a65` (`feat/bot-custom-api-style`, PR #18) está em `origin/main` e em `HEAD`, revalidar os contratos da #16 no `HEAD` (`EffectiveCustomAPIStyle`, `CreateResponse`, `ResponsesRequest`, `ResponsesResponse`, `ValidateResponses`, `postCustomWithScan`, `customAPIStyle string`, `ResponsesMinOutputTokens`, `ScanJSON`, `ScanLegacyJSON`), rodar `go build ./...` e a suíte com `go test -timeout 5m -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory' ./...`. O `-skip` exclui somente três testes pré-existentes que falham/travam deterministicamente neste ambiente Windows (fora do escopo da F0, não editados): `TestAdapterTestSuite/TestDescarteSaiNoLog` (`internal/adapters/whatsapp/adapter_test.go:804-844`; aponta `os.Stderr` para a ponta de escrita de um `os.Pipe` e chama `logger.Sync()` antes de drenar o pipe → `FlushFileBuffers` bloqueia até o timeout de 10 min do pacote), `TestInferMimeType/.aac_extension` (`internal/adapters/whatsapp_official/media_test.go:131`; o registro MIME do Windows devolve `audio/vnd.dlna.adts` para `.aac`, fora da lista aceita pelo teste) e `TestLocalClient_Upload_InvalidDirectory` (`internal/infrastructure/storage/storage_test.go:117-123`; usa `/dev/null/impossible`, que no Windows vira um path criável e o teste segue para nil pointer). Registrar esses testes/causas como baseline de ambiente no Step 2; `go test ./...` sem filtro permanece requisito de CI/Linux. Sem stub nem duplicação de contratos da #16. Task 1 é a única task sem arquivo/commit (gate de verificação, sem diff).
- **Contrato canônico aditivo:** campos novos opcionais com `omitempty` e obrigatórios explícitos (`MediaAttachment.Type` é `json:"type"`, sem `omitempty`); campos internos/de saída com `json:"-"`; mensagens sem anexos continuam produzindo payloads **byte a byte idênticos** aos atuais (texto-only nos dois estilos custom e provedores nativos). `MediaAttachment.Data` de saída nunca serializa (`json:"-"`); `CompletionRequest.MessageID` e `CompletionResponse.AttachmentIssues` nunca serializam (`json:"-"`).
- **Tetos:** `media.MaxMediaBytes = 64 << 20` (64 MiB); `media.ResponsesAudioMaxBytes = 50 << 20` (50 MiB, data URL de áudio Responses). `FitsBase64` confere o tamanho decodificado (padding incluído) antes de alocar; `ParseBase64DataURL` lê metadados por busca direta (`IndexByte`/sufixo `;base64`) sem alocação proporcional a separadores e checa o teto antes do decode. O teto de 88 MiB de corpo JSON custom fica nas verticais (F0 não altera limites de request/response).
- **MIME e WebM (achado 5):** `ValidateOutputMedia` exige MIME concreto detectável, valida declarado vs detectado e aplica allowlist não ativa (PNG/JPEG/GIF/WebP; WAV/MP3/MP4/OGG/WebM áudio; MP4/WebM/QuickTime vídeo; texto puro), rejeitando HTML/SVG/PDF/desconhecido. WebM áudio (sem faixa de vídeo) é `audio/webm`; WebM com faixa de vídeo é `video/webm`; coberto por fixtures reais (`testdata/webm-audio.webm`, `testdata/webm-video.webm`).
- **Filename seguro:** `SafeFilename` substitui controles C0/C1, CR/LF, aspas (simples e duplas), `;`, `/` e `\` por `_`, faz trim de espaços/pontos, limita a 120 runas e devolve `""` quando não sobra nome utilizável.
- **Escopo de URL de entrada:** `ScopedInputURL` autoriza só a origem configurada ou path local, canonicaliza `/uploads/media/`→`/api/v1/media/`, rejeita `..`, `//`, userinfo, host estranho, query/fragment herdados e chave fora de `attachments/<tenant>/...` ou `inbound/<tipo>/<canal>/...`.
- **Fetch e logs:** `FetchMedia` (cliente legado, teto 64 MiB) e `FetchMediaWithPolicy` (egresso da IA via `egress.Policy`, honra `ctx`); falhas de transporte retornam o erro sanitizado `media fetch failed` (sentinela interna, sem `%w` de `*url.Error`, que embute URL/query assinada); `ErrorReason` devolve apenas `too_large`/`invalid_url`/`fetch_failed` (ou `""` para `nil`). Logs e erros nunca incluem credenciais, bytes binários nem URLs.
- **Go/dependências:** `go.mod` já contém `go 1.26.0` e `github.com/gabriel-vasile/mimetype v1.4.2`; nenhuma dependência nova. `internal/egress` e `internal/infrastructure/storage` já existem (`internal/egress/policy.go`; `internal/infrastructure/storage/{storage.go,mediasign.go,mediatype.go}`).
- **Um arquivo por task; testes e fixtures são tasks próprias:** cada task grava exatamente um arquivo (exceto a Task 1, gate sem diff). Task de teste depende da task de implementação correspondente (logo não há baseline vermelho; o teste passa contra a implementação já commitada). Commits são feitos somente pelo controller, apenas com o arquivo listado em `Files:`, após o implementer reportar; o controller atualiza o índice do grafo antes do commit conforme `AGENTS.md`.

### Contratos-chave (assinaturas exatas da spec F0)

```go
// internal/application/service/ai_provider.go
type MediaAttachment struct {
    ID        string   `json:"id,omitempty"`
    Type      string   `json:"type"`               // image | video | audio | document
    MimeType  string   `json:"mime_type,omitempty"`
    Filename  string   `json:"filename,omitempty"`
    URL       string   `json:"url,omitempty"`
    Data      []byte   `json:"-"`                   // só saída (inline)
    SizeBytes int64    `json:"size_bytes,omitempty"`
}
type OutputAttachmentIssue struct{ Index int; Reason string } // json:"-" no response
// Message.Attachments []MediaAttachment `json:"attachments,omitempty"`
// CompletionRequest.MessageID string `json:"-"`
// CompletionResponse.Attachments []MediaAttachment `json:"attachments,omitempty"`
// CompletionResponse.AttachmentIssues []OutputAttachmentIssue `json:"-"`
```

```go
// internal/media
const MaxMediaBytes = 64 << 20
const ResponsesAudioMaxBytes = 50 << 20
func FitsBase64(raw string, limit int) bool
func DecodeBase64(raw string, limit int) ([]byte, bool)
func ParseBase64DataURL(raw string, limit int) (declared string, data []byte, ok bool)
func NormalizeMIME(m string) string
func ExtensionForMIME(mimeType string) string
func DetectMIME(data []byte) (string, bool)
func ResolveInlineMIME(declared string, data []byte) (string, bool)
func TypeForMIME(mime, hint string) string
func CanonicalType(mimeType string) string
func ValidateOutputMedia(declared string, data []byte) (string, bool)
func SafeFilename(name string) string
func ProxyURL(base, key string) string
func ScopedInputURL(raw, base, tenant, channelType, channelID string) (string, bool)
func FetchMedia(ctx context.Context, mediaURL, fallbackName string) ([]byte, string, error)
func FetchMediaWithPolicy(ctx context.Context, mediaURL, fallbackName string, policy egress.Policy) ([]byte, string, error)
func ErrorReason(err error) string
```

Arquivos do pacote `internal/media`: `dataurl.go`, `webm.go` (helper não exportado `webmMIME`), `mime.go`, `filename.go`, `urls.go`, `fetch.go`; testes `dataurl_test.go`, `mime_test.go`, `filename_test.go`, `urls_test.go`, `fetch_test.go`; fixtures `testdata/webm-audio.webm` e `testdata/webm-video.webm`.

### Organização e divergências justificadas

- **Gate sem rebase (e sem os testes pré-existentes que falham/travam no Windows):** a branch `feat/ai-multimodal-f0-fundacao` já descende de `52d4a65` (`origin/main`), portanto a Task 1 só verifica ancestralidade, contratos, build e suíte (não reescreve histórico nem faz stash). O toolchain instalado é `go1.27.4` (compatível com `go 1.26.0` do `go.mod`); o gate checa a diretiva `go 1.26` no `go.mod` e deixa o `go build` impor a versão mínima, em vez de exigir go1.26 exato. No Windows, a suíte roda com `-timeout 5m -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory'` para contornar apenas testes pré-existentes de ambiente (fora do escopo da F0, não editados): deadlock de `TestAdapterTestSuite/TestDescarteSaiNoLog` (`internal/adapters/whatsapp/adapter_test.go:804-844`, pipe em `os.Stderr` + `logger.Sync()`→`FlushFileBuffers` antes de drenar), divergência do registro MIME do Windows em `TestInferMimeType/.aac_extension` (`internal/adapters/whatsapp_official/media_test.go:131`, `.aac`→`audio/vnd.dlna.adts`) e `TestLocalClient_Upload_InvalidDirectory` (`internal/infrastructure/storage/storage_test.go:117-123`, path `/dev/null/impossible` criável no Windows). Os três são registrados como baseline de ambiente no Step 2; `go test ./...` sem filtro permanece requisito de CI/Linux.
- **Task 1 sem arquivo:** exceção explícita do contrato de grafo para task de verificação (apenas comandos + registro no relatório do controller).
- **Erros de transporte sanitizados:** `FetchMedia`/`FetchMediaWithPolicy` não embrulham mais `*url.Error` (que carrega a URL assinada com `exp`/`sig`); devolvem a sentinela interna `errFetchFailed` (`"media fetch failed"`). `ErrorReason` continua mapeando qualquer erro que não seja `ErrTooLarge`/`ErrInvalidURL` para `fetch_failed`; a restrição "logs/erros sem URL/credencial" vale também para falhas de transporte.
- **Cobertura pós-revisão:** `TestMediaLimits` (Task 11) afirma `MaxMediaBytes == 64 << 20` e `ResponsesAudioMaxBytes == 50 << 20`; `TestFetchMedia_TransportErrorSanitized` (Task 16) prova que a falha de transporte não expõe URL/query assinada; os testes de contrato (Task 14) fixam `omitempty`/obrigatoriedade campo a campo e a igualdade exata do JSON texto-only.
- **`webm.go` novo (não listado nas assinaturas):** helper interno para o achado 5. O `mimetype` v1.4.2 detecta WebM apenas pelo DocType e sempre devolve `video/webm` (`audio/webm` é alias que o detector nunca retorna). `DetectMIME` intercepta `video/webm` e refina pelas faixas EBML (`Tracks`→`TrackEntry`→`TrackType`: 1 = vídeo, 2 = áudio). Um WebM só com faixa de áudio vira `audio/webm`; com qualquer faixa de vídeo permanece `video/webm`; sem `Tracks` legível mantém o `video/webm` detectado. A varredura para em `Tracks` (antes de `Cluster`) e não lê payload de mídia.
- **`CanonicalType` reutiliza `storage.AttachmentTypeFromMime`:** mesma regra já usada por uploads do sistema (DRY); `internal/media` já importa `storage` em `urls.go` (`MediaProxyPath`/`MediaKeyFromURL`).
- **`NormalizeMIME`/`ExtensionForMIME`:** além dos aliases do monólito (`audio/mp3`→`audio/mpeg`, `audio/x-wav`→`audio/wav`), mapeia `image/jpg`→`image/jpeg` e cobre extensões da allowlist de saída (`video/webm`→`.webm`, `video/quicktime`→`.mov`, `text/plain`→`.txt`) para o fallback `<tipo>-<n>.<ext>`.
- **Correção de teste do monólito:** o teste de `SafeFilename` do plano superado esperava `SafeFilename("x\\y;z") == "x_y;z"`, contradizendo o requisito 6 e a própria implementação (`;`→`_`); este plano fixa `"x_y_z"`.
- **Fixtures WebM reais:** `webm-audio.webm` (9.840 bytes, Vorbis, `TrackType=2`, sem faixa de vídeo, origem WPT `media/test-a-128k-44100Hz-1ch.webm`) e `webm-video.webm` (185 bytes, VP8 8×8, `TrackType=1`, origem `mathiasbynens/small` `webm.webm`), embutidas em base64 nas Tasks 6–7 para criação determinística sem rede.
- **Testes após implementação:** por contrato deste plano, cada task de teste depende da task de implementação; todas verificam PASS.

### Cobertura da spec F0 (requisitos 1–8)

| Requisito | Task(s) |
|---|---|
| 1. Gate #16 | 1 |
| 2. Contrato aditivo `service` | 8, 14 |
| 3. Tipo canônico derivado do MIME/`Type` | 9, 15 |
| 4. Tetos 64 MiB / 50 MiB; limite antes do decode; sem alocação proporcional | 2, 11 |
| 5. MIME de saída (allowlist não ativa, rejeita HTML/SVG/PDF/desconhecido) + achado 5 WebM áudio×vídeo | 5, 6, 7, 9, 15 |
| 6. Filename seguro (`SafeFilename`) | 3, 12 |
| 7. Escopo de URL de entrada (`ScopedInputURL`/`ProxyURL`) | 4, 13 |
| 8. Fetch (`FetchMedia`/`FetchMediaWithPolicy`/`ErrorReason`) | 10, 16 |

---

## Phase 1: Nível 1 do grafo — Gate #16

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent each, dispatched as they become available.

### Task 1: Gate #16 — merge em `origin/main`, contratos no `HEAD`, build e suíte

**Depends on:** []

**Files:**
- Nenhum arquivo (task de verificação sem diff; não commitar — exceção do contrato apenas para o gate #16).

**Verify:** rodar o script abaixo no worktree da branch `feat/ai-multimodal-f0-fundacao` — Expected: exit 0, com `sha16`/`origin/main`/`HEAD` registrados, os 10 contratos encontrados no `HEAD`, `go 1.26` e `mimetype v1.4.2` no `go.mod`, `go build ./...` verde e a suíte `go test -timeout 5m -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory' ./...` verde (o `-skip` exclui apenas os três testes pré-existentes de ambiente Windows, registrados como baseline no Step 2; `go test ./...` sem filtro permanece requisito de CI/Linux). Se o gate falhar, nenhuma outra task pode ser despachada e o controller deve reportar a falha.

**Commit (controller only):** sem commit (gate de verificação sem diff). Registrar no relatório do controller `sha16`, `origin/main`, `HEAD`, saída dos greps de contrato, `go version`, build, resultado da suíte com `-skip` e o baseline de ambiente Windows.

**Interfaces:**
- Consumes: `origin/main` com o merge `52d4a65` (PR #18, `feat/bot-custom-api-style`); `go.mod` (`go 1.26.0`, `github.com/gabriel-vasile/mimetype v1.4.2`).
- Produces: evidência de que `HEAD` contém o merge da #16 e os contratos `EffectiveCustomAPIStyle`, `CreateResponse`, `ResponsesRequest`, `ResponsesResponse`, `ValidateResponses`, `postCustomWithScan`, `customAPIStyle string`, `ResponsesMinOutputTokens`, `ScanJSON`, `ScanLegacyJSON` compilam e a suíte passa (com o `-skip` dos três testes pré-existentes de ambiente Windows documentados); nenhum arquivo do repositório é alterado.

- [ ] **Step 1: Executar o gate no worktree da F0**

```powershell
if ((git branch --show-current) -ne 'feat/ai-multimodal-f0-fundacao') { throw 'Worktree/branch errado' }
git fetch origin main
if ($LASTEXITCODE -ne 0) { throw 'git fetch origin main falhou' }
$sha16 = '52d4a65a02f828299eb1c7f9624a9e852a6bce04'
$base = (git rev-parse origin/main).Trim()
if ($LASTEXITCODE -ne 0) { throw 'origin/main ausente' }
git merge-base --is-ancestor $sha16 origin/main
if ($LASTEXITCODE -ne 0) { throw "Gate bloqueado: merge da #16 ($sha16) não está em origin/main ($base)" }
git merge-base --is-ancestor $sha16 HEAD
if ($LASTEXITCODE -ne 0) { throw "Gate bloqueado: HEAD não contém o merge da #16 ($sha16)" }
$contracts = @(
    'func (c BotConfig) EffectiveCustomAPIStyle() string',
    'func (c *Client) CreateResponse(',
    'type ResponsesRequest struct',
    'type ResponsesResponse struct',
    'func ValidateResponses(resp *ResponsesResponse, apiKey string) error',
    'postCustomWithScan',
    'customAPIStyle string',
    'ResponsesMinOutputTokens',
    'func ScanLegacyJSON(',
    'func ScanJSON('
)
foreach ($contract in $contracts) {
    git grep -n -F $contract HEAD -- internal/domain/entity/bot.go internal/adapters/ai/openai internal/adapters/ai/custombody
    if ($LASTEXITCODE -ne 0) { throw "Contrato pós-#16 ausente no HEAD: $contract" }
}
git grep -n -F 'go 1.26' HEAD -- go.mod
if ($LASTEXITCODE -ne 0) { throw 'go.mod sem Go 1.26 no HEAD' }
git grep -n -F 'github.com/gabriel-vasile/mimetype v1.4.2' HEAD -- go.mod
if ($LASTEXITCODE -ne 0) { throw 'go.mod sem mimetype v1.4.2 no HEAD' }
go version
go build ./...
if ($LASTEXITCODE -ne 0) { throw 'go build ./... falhou' }
go test -timeout 5m -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory' ./...
if ($LASTEXITCODE -ne 0) { throw 'go test (com skip dos três testes pré-existentes de ambiente) falhou' }
Write-Output "sha16=$sha16 origin/main=$base HEAD=$((git rev-parse HEAD).Trim())"
```

- [ ] **Step 2: Registrar a evidência e o resultado**

Reportar `sha16`, `origin/main`, `HEAD`, os 10 achados de contrato, `go version`, resultado de `go build ./...` e de `go test -timeout 5m -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory' ./...`. Registrar no relatório o baseline de ambiente (testes pré-existentes, fora do escopo da F0 e não editados, pulados apenas no gate Windows):
- `TestAdapterTestSuite/TestDescarteSaiNoLog` (`internal/adapters/whatsapp/adapter_test.go:804-844`): aponta `os.Stderr` para a ponta de escrita de um `os.Pipe` e chama `logger.Sync()` antes de drenar o pipe; no Windows `Sync`→`FlushFileBuffers` bloqueia até o timeout de 10 min do pacote.
- `TestInferMimeType/.aac_extension` (`internal/adapters/whatsapp_official/media_test.go:131`): o registro MIME do Windows devolve `audio/vnd.dlna.adts` para `.aac`, fora da lista aceita (`audio/aac`, `audio/x-aac`).
- `TestLocalClient_Upload_InvalidDirectory` (`internal/infrastructure/storage/storage_test.go:117-123`): usa `/dev/null/impossible`, que no Windows vira um path criável; o `assert.Error` falha e o teste segue para nil pointer.

`go test ./...` sem filtro permanece requisito de CI/Linux. Não commitar nada. Nenhuma task 2–16 pode ser despachada antes deste PASS.

---

## Phase 2: Nível 2 do grafo — Contratos `service`, base do pacote `media` e fixtures WebM

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 7 tasks, one subagent each, dispatched as they become available.

### Task 2: Implementar data URL e limite de base64 (`internal/media/dataurl.go`)

**Depends on:** [1]

**Files:**
- Create: `internal/media/dataurl.go`

**Verify:** `go build ./internal/media/` — Expected: exit 0, sem saída (compilação do pacote; comportamento fixado pela Task 11).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (gate); stdlib `encoding/base64`, `strings`.
- Produces: `media.MaxMediaBytes = 64 << 20`; `media.ResponsesAudioMaxBytes = 50 << 20`; `media.FitsBase64(raw string, limit int) bool`; `media.DecodeBase64(raw string, limit int) ([]byte, bool)`; `media.ParseBase64DataURL(raw string, limit int) (declared string, data []byte, ok bool)`. `FitsBase64` confere o tamanho decodificado (padding incluído) antes de alocar; `ParseBase64DataURL` lê metadados por `IndexByte`/sufixo `;base64` (sem `Split`) e checa o teto antes do decode.

- [ ] **Step 1: Criar `internal/media/dataurl.go`**

```go
package media

import (
	"encoding/base64"
	"strings"
)

// MaxMediaBytes caps download/base64 media (64 MiB).
const MaxMediaBytes = 64 << 20

// ResponsesAudioMaxBytes caps the encoded data URL for Responses audio
// (50 MiB), including the data: prefix and base64 payload.
const ResponsesAudioMaxBytes = 50 << 20

// FitsBase64 reports whether raw is canonical base64 (length multiple of 4 and
// no line breaks) whose decoded size is in (0, limit].
func FitsBase64(raw string, limit int) bool {
	if raw == "" || len(raw)%4 != 0 || strings.ContainsAny(raw, "\r\n") {
		return false
	}
	size := base64.StdEncoding.DecodedLen(len(raw))
	if strings.HasSuffix(raw, "==") {
		size -= 2
	} else if strings.HasSuffix(raw, "=") {
		size--
	}
	return size > 0 && size <= limit
}

// DecodeBase64 checks the decoded size before decoding, so oversized payloads
// are rejected without allocating the decoded buffer.
func DecodeBase64(raw string, limit int) ([]byte, bool) {
	if !FitsBase64(raw, limit) {
		return nil, false
	}
	data, err := base64.StdEncoding.Strict().DecodeString(raw)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	return data, true
}

// ParseBase64DataURL parses data:<mime>[;param...];base64,<payload> without
// splitting the metadata, so a header with many separators does not allocate
// proportionally to them. The payload limit is checked before decoding.
func ParseBase64DataURL(raw string, limit int) (declared string, data []byte, ok bool) {
	if !strings.HasPrefix(raw, "data:") {
		return "", nil, false
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return "", nil, false
	}
	meta := raw[len("data:"):comma]
	if len(meta) < len(";base64") || !strings.EqualFold(meta[len(meta)-len(";base64"):], ";base64") {
		return "", nil, false
	}
	if semi := strings.IndexByte(meta, ';'); semi > 0 {
		declared = strings.TrimSpace(meta[:semi])
	}
	data, ok = DecodeBase64(raw[comma+1:], limit)
	if !ok {
		return "", nil, false
	}
	return declared, data, true
}
```

- [ ] **Step 2: Compilar**

Run: `go build ./internal/media/`
Expected: exit 0, sem saída. Reportar o resultado.

---

### Task 3: Implementar sanitização de filename (`internal/media/filename.go`)

**Depends on:** [1]

**Files:**
- Create: `internal/media/filename.go`

**Verify:** `go build ./internal/media/` — Expected: exit 0, sem saída (comportamento fixado pela Task 12).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (gate); stdlib `strings`.
- Produces: `media.SafeFilename(name string) string` — substitui controles C0/C1 (`<0x20`, `0x7f`, `0x80–0x9f`, incluindo CR/LF), aspas (`"` e `'`), `;`, `/` e `\` por `_`, faz trim de espaços/pontos nas bordas, limita a 120 runas e devolve `""` quando não sobra nome utilizável.

- [ ] **Step 1: Criar `internal/media/filename.go`**

```go
package media

import "strings"

// SafeFilename replaces characters that are unsafe in filenames and MIME
// header values (controls including CR/LF, quotes, path separators and ';')
// with '_' and trims surrounding spaces/dots. It returns "" when nothing
// usable remains, so callers can apply their fallback name.
func SafeFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			b.WriteRune('_')
		case r == '"' || r == '\'' || r == '\\' || r == '/' || r == ';':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), " .")
	if out == "" {
		return ""
	}
	if runes := []rune(out); len(runes) > 120 {
		out = strings.TrimRight(string(runes[:120]), " .")
	}
	return out
}
```

- [ ] **Step 2: Compilar**

Run: `go build ./internal/media/`
Expected: exit 0, sem saída. Reportar o resultado.

---

### Task 4: Implementar `ProxyURL` e `ScopedInputURL` (`internal/media/urls.go`)

**Depends on:** [1]

**Files:**
- Create: `internal/media/urls.go`

**Verify:** `go build ./internal/media/` — Expected: exit 0, sem saída (comportamento fixado pela Task 13).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (gate); stdlib `net/url`, `strings`; `storage.MediaProxyPath` (`/api/v1/media/`) e `storage.MediaKeyFromURL` (`internal/infrastructure/storage/mediasign.go`).
- Produces: `media.ProxyURL(base, key string) string` (URL durável de proxy, path escapado); `media.ScopedInputURL(raw, base, tenant, channelType, channelID string) (string, bool)` — autoriza origem configurada ou path root-relative, canonicaliza `/uploads/media/`→`/api/v1/media/`, rejeita `..`/`.`/segmento vazio/`//`/userinfo/query/fragment em base/host estranho e chave fora de `attachments/<tenant>/...` ou `inbound/<tipo>/<canal>/...`; retorna a URL durável de `ProxyURL(base, key)` (sem query/assinatura).

- [ ] **Step 1: Criar `internal/media/urls.go`**

```go
package media

import (
	"net/url"
	"strings"

	"github.com/msgfy/linktor/internal/infrastructure/storage"
)

// ProxyURL builds the durable media-proxy URL for a stored key.
func ProxyURL(base, key string) string {
	return strings.TrimRight(base, "/") + (&url.URL{Path: storage.MediaProxyPath + key}).EscapedPath()
}

// ScopedInputURL trusts only the configured API origin or a root-relative
// stored path. LocalClient's default path maps to the identical proxy key.
func ScopedInputURL(raw, base, tenant, channelType, channelID string) (string, bool) {
	u, err := url.Parse(raw)
	origin, baseErr := url.Parse(base)
	if err != nil || baseErr != nil || origin.User != nil ||
		(origin.Scheme != "https" && origin.Scheme != "http") || origin.Hostname() == "" ||
		(origin.Path != "" && origin.Path != "/") || origin.RawQuery != "" || origin.Fragment != "" ||
		u.User != nil || u.Fragment != "" || u.Opaque != "" || strings.HasPrefix(raw, "//") {
		return "", false
	}
	if u.IsAbs() && (!strings.EqualFold(u.Scheme, origin.Scheme) || !strings.EqualFold(u.Host, origin.Host)) {
		return "", false
	}
	if !u.IsAbs() && u.Host != "" {
		return "", false
	}
	proxyPath := u.Path
	if localKey, ok := strings.CutPrefix(proxyPath, "/uploads/media/"); ok {
		proxyPath = storage.MediaProxyPath + localKey
	}
	if !strings.HasPrefix(proxyPath, storage.MediaProxyPath) {
		return "", false
	}
	key, ok := storage.MediaKeyFromURL((&url.URL{Path: proxyPath}).String())
	if !ok || strings.Contains(key, "\\") {
		return "", false
	}
	segments := strings.Split(key, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return "", false
		}
	}
	if tenant != "" && len(segments) > 2 && segments[0] == "attachments" && segments[1] == tenant ||
		channelID != "" && len(segments) > 3 && segments[0] == "inbound" && segments[1] == channelType && segments[2] == channelID {
		return ProxyURL(base, key), true
	}
	return "", false
}
```

- [ ] **Step 2: Compilar**

Run: `go build ./internal/media/`
Expected: exit 0, sem saída. Reportar o resultado.

---

### Task 5: Implementar inspeção de trilhas WebM (`internal/media/webm.go`)

**Depends on:** [1]

**Files:**
- Create: `internal/media/webm.go`

**Verify:** `go build ./internal/media/` — Expected: exit 0, sem saída (comportamento fixado pelas Tasks 9, 15 com as fixtures das Tasks 6–7).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (gate); apenas stdlib.
- Produces: helper não exportado `webmMIME(data []byte) (string, bool)` — para bytes com magic EBML (`1A 45 DF A3`) e `Tracks` legível: devolve `"audio/webm"` quando há `TrackType` 2 (áudio) e nenhuma faixa de vídeo, `"video/webm"` quando há `TrackType` 1 (vídeo), e `"", false` quando não há informação de trilha (o chamador mantém o MIME detectado). Varre somente cabeçalhos EBML de `Segment`/`Tracks`/`TrackEntry`/`TrackType`; para em `Tracks` e antes de `Cluster`, sem ler payload de mídia.

- [ ] **Step 1: Criar `internal/media/webm.go`**

```go
package media

// EBML/WebM element IDs used to tell audio-only WebM from video containers.
const (
	ebmlSegmentID    = 0x18538067
	ebmlTracksID     = 0x1654AE6B
	ebmlTrackEntryID = 0xAE
	ebmlTrackTypeID  = 0x83
	ebmlClusterID    = 0x1F43B675
)

// webmMIME inspects the EBML Tracks element of a WebM stream to tell
// audio-only from video containers. mimetype.Detect only reads the DocType and
// reports video/webm for every WebM; ok is false when no track information is
// found (callers keep the detected MIME).
func webmMIME(data []byte) (string, bool) {
	if len(data) < 4 || data[0] != 0x1A || data[1] != 0x45 || data[2] != 0xDF || data[3] != 0xA3 {
		return "", false
	}
	var audio, video bool
	scanWebM(data, &audio, &video)
	switch {
	case video:
		return "video/webm", true
	case audio:
		return "audio/webm", true
	default:
		return "", false
	}
}

// ebmlVint reads an EBML variable-length integer. With keepMarker the marker
// bit is kept (element IDs); otherwise it is stripped (element sizes).
func ebmlVint(data []byte, pos int, keepMarker bool) (uint64, int, bool) {
	if pos < 0 || pos >= len(data) {
		return 0, 0, false
	}
	first := data[pos]
	mask := byte(0x80)
	width := 1
	for width <= 8 && first&mask == 0 {
		mask >>= 1
		width++
	}
	if width > 8 || pos+width > len(data) {
		return 0, 0, false
	}
	v := uint64(first)
	if !keepMarker {
		v = uint64(first & (mask - 1))
	}
	for i := 1; i < width; i++ {
		v = v<<8 | uint64(data[pos+i])
	}
	return v, width, true
}

// ebmlElement reads the element header at pos and returns its ID and payload
// bounds. An unknown size (all size value bits set) extends to the end of data.
func ebmlElement(data []byte, pos int) (id uint64, start, end int, ok bool) {
	id, idLen, ok := ebmlVint(data, pos, true)
	if !ok {
		return 0, 0, 0, false
	}
	size, sizeLen, ok := ebmlVint(data, pos+idLen, false)
	if !ok {
		return 0, 0, 0, false
	}
	start = pos + idLen + sizeLen
	maxSize := uint64(1)<<(7*sizeLen) - 1
	if size == maxSize {
		return id, start, len(data), true
	}
	if size > uint64(len(data)-start) {
		return 0, 0, 0, false
	}
	return id, start, start + int(size), true
}

// scanWebM walks EBML children until Segment and then its children until
// Tracks. WebM tracks precede the first Cluster, so the scan is bounded by the
// Tracks element and never reads media payloads.
func scanWebM(data []byte, audio, video *bool) {
	pos := 0
	for pos < len(data) {
		id, start, end, ok := ebmlElement(data, pos)
		if !ok {
			return
		}
		if id == ebmlSegmentID {
			scanSegment(data[start:end], audio, video)
			return
		}
		pos = end
	}
}

func scanSegment(data []byte, audio, video *bool) {
	pos := 0
	for pos < len(data) {
		id, start, end, ok := ebmlElement(data, pos)
		if !ok {
			return
		}
		switch id {
		case ebmlTracksID:
			scanTracks(data[start:end], audio, video)
			return
		case ebmlClusterID:
			return
		}
		pos = end
	}
}

func scanTracks(data []byte, audio, video *bool) {
	pos := 0
	for pos < len(data) {
		id, start, end, ok := ebmlElement(data, pos)
		if !ok {
			return
		}
		if id == ebmlTrackEntryID {
			scanTrackEntry(data[start:end], audio, video)
		}
		pos = end
	}
}

func scanTrackEntry(data []byte, audio, video *bool) {
	pos := 0
	for pos < len(data) {
		id, start, end, ok := ebmlElement(data, pos)
		if !ok {
			return
		}
		if id == ebmlTrackTypeID && start < end && end-start <= 8 {
			var trackType uint64
			for _, b := range data[start:end] {
				trackType = trackType<<8 | uint64(b)
			}
			switch trackType {
			case 1:
				*video = true
			case 2:
				*audio = true
			}
		}
		pos = end
	}
}
```

- [ ] **Step 2: Compilar**

Run: `go build ./internal/media/`
Expected: exit 0, sem saída. Reportar o resultado.

---

### Task 6: Fixture WebM áudio real (`internal/media/testdata/webm-audio.webm`)

**Depends on:** [1]

**Files:**
- Create: `internal/media/testdata/webm-audio.webm`

**Verify:** escrever o arquivo a partir do base64 embutido e conferir tamanho e hash — Expected: exit 0 (9.840 bytes, SHA-256 `24AA4E3864D18DA9E9B9D45252B03499C256EED4585ECF74DB7379DF49B7B71B`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (gate).
- Produces: fixture WebM real somente áudio (origem: WPT `media/test-a-128k-44100Hz-1ch.webm`, 9.840 bytes, EBML DocType `webm`, Vorbis `TrackType=2`, sem faixa de vídeo), usada pela Task 15 para provar a distinção áudio×vídeo WebM (achado 5).

- [ ] **Step 1: Gravar a fixture a partir do base64 embutido**

```powershell
New-Item -ItemType Directory -Force -Path 'internal/media/testdata' | Out-Null
$b64 = @'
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
Ui1VVD1VVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVVXVNE3TNIHQkJUAABkAAGTB9yCEEA6j1EIwQWjMQQap5KBBSaXV
1oPmEDOMOe+VhJJJSj1YzkHEkPMgIccUY0ppKy1l1BjBQOfcceUQBEJDVgQAUQAAgDGGMcQYcs5JyaREzjEpnZTIOUelk9JJKS2W
GDMpJbYSY+Sco9JJyqSUGEuLHaUSY4mtAACAAAcAgAALodCQFQFAFAAAYgxSCimFlFLOKeaQUsox5RxSSjmmnFPOOQgdhMoxBp2D
ECmlHFPOKecchMxB5ZyD0EEoAAAgwAEAIMBCKDRkRQAQJwDgkBzPkzRLFCVLE0VPFGXXE01XljTNFDVRVFXLE1XVVFXbFk1VtiVN
E0VN9FRVE0VVFVXTlk1VtW3PNG3ZVF3dFlVVt2Xb9n1XtoXfM01ZFlXV1k3VtXXXln1ftnVdmDTNNDVRVFVNFFXVdFXdNlXXtjVR
dF1RVWVZVFVZVmXZFlZZ1n1LFFXVU03ZFVVVllXZ9W1Vln3fdF1dV2XZ91VZ9nXbF4bl9n2jqKq2bsqur6uy7Pu2bvNt3zdKmmaa
mii6qiaKqmuqqm6bqmvbliiqqqiqsuyZqiursizsqivbuiaKqiuqqiyLqirLquz6virLui2qqq2rsuzrpiv7vu772LLuG6eq6roq
276xyrKv676vtHXd9z3TlGXTVX3dVFVfl3XfKNu6MIyqquuqLPvGKsu+sPs+uvETRlXVdVV2hV2VbV/YjZ2w+76xzLrNuH1fOW5f
V5bfWPKFuLYtDLNvM25fN/rGrwzHMuSZpm2Lrqrrpurqwqzrxm/7ujGMqurrqizzVVf2dd33CbvuG8PoqrqwyrLvq7bs+7ruG8tv
/Li2zbd9nzHbuk/4jXxfWMq2LbSFn3LrurEMv5Gu/AgAABhwAAAIMKEMFBqyIgCIEwBgEHJOMQWhUgxCByGlDkJJFWMQMuekVMxB
CaW0FkJJrWIMQuWYhMw5KaGElkIpLXUQUgqltBZKaS21FmtKLcYOQkqhlJZCKa2llmJMrcVYMQYhc0xKxpyUUEpLoZTWMuekdA5S
6iCkVFJqrZTUYsWYlAw6Kp2DkkoqMZWUWgultFZKirGkFFtrMdbWYq2hlNZCKa2VlGJMLdXWYqy1YgxC5piUjDkpoZSWQimpVYxJ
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
AQAAAAAAAAf3gQHxgiHB
'@
$b64 = $b64 -replace '\s', ''
if ($b64.Length -ne 13120) { throw "base64 inesperado: $($b64.Length)" }
$p = 'internal/media/testdata/webm-audio.webm'
[IO.File]::WriteAllBytes((Join-Path (Get-Location) $p), [Convert]::FromBase64String($b64))
if ((Get-Item $p).Length -ne 9840) { throw "tamanho inesperado: $((Get-Item $p).Length)" }
if ((Get-FileHash $p -Algorithm SHA256).Hash -ne '24AA4E3864D18DA9E9B9D45252B03499C256EED4585ECF74DB7379DF49B7B71B') { throw 'sha256 inesperado' }
```

- [ ] **Step 2: Conferir tamanho e hash do arquivo gravado**

```powershell
$p = 'internal/media/testdata/webm-audio.webm'
if ((Get-Item $p).Length -ne 9840) { throw "tamanho inesperado: $((Get-Item $p).Length)" }
if ((Get-FileHash $p -Algorithm SHA256).Hash -ne '24AA4E3864D18DA9E9B9D45252B03499C256EED4585ECF74DB7379DF49B7B71B') { throw 'sha256 inesperado' }
```

Expected: exit 0. Reportar o resultado.

---

### Task 7: Fixture WebM vídeo real (`internal/media/testdata/webm-video.webm`)

**Depends on:** [1]

**Files:**
- Create: `internal/media/testdata/webm-video.webm`

**Verify:** escrever o arquivo a partir do base64 embutido e conferir tamanho e hash — Expected: exit 0 (185 bytes, SHA-256 `CB746951D6CF931399BC2603E50F47337FF6FB10A8D6343B675E16BC9779E40C`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (gate).
- Produces: fixture WebM real de vídeo (origem: `mathiasbynens/small` `webm.webm`, 185 bytes, EBML DocType `webm`, VP8 8×8 `TrackType=1`), usada pela Task 15 para provar a distinção áudio×vídeo WebM (achado 5).

- [ ] **Step 1: Gravar a fixture a partir do base64 embutido**

```powershell
New-Item -ItemType Directory -Force -Path 'internal/media/testdata' | Out-Null
$b64 = @'
GkXfo0AgQoaBAUL3gQFC8oEEQvOBCEKCQAR3ZWJtQoeBAkKFgQIYU4BnQI0VSalmQCgq17FAAw9CQE2AQAZ3aGFtbXlXQUAGd2hh
bW15RIlACECPQAAAAAAAFlSua0AxrkAu14EBY8WBAZyBACK1nEADdW5khkAFVl9WUDglhohAA1ZQOIOBAeBABrCBCLqBCB9DtnVA
IueBAKNAHIEAAIAwAQCdASoIAAgAAUAmJaQAA3AA/vz0AAA=
'@
$b64 = $b64 -replace '\s', ''
if ($b64.Length -ne 248) { throw "base64 inesperado: $($b64.Length)" }
$p = 'internal/media/testdata/webm-video.webm'
[IO.File]::WriteAllBytes((Join-Path (Get-Location) $p), [Convert]::FromBase64String($b64))
if ((Get-Item $p).Length -ne 185) { throw "tamanho inesperado: $((Get-Item $p).Length)" }
if ((Get-FileHash $p -Algorithm SHA256).Hash -ne 'CB746951D6CF931399BC2603E50F47337FF6FB10A8D6343B675E16BC9779E40C') { throw 'sha256 inesperado' }
```

- [ ] **Step 2: Conferir tamanho e hash do arquivo gravado**

```powershell
$p = 'internal/media/testdata/webm-video.webm'
if ((Get-Item $p).Length -ne 185) { throw "tamanho inesperado: $((Get-Item $p).Length)" }
if ((Get-FileHash $p -Algorithm SHA256).Hash -ne 'CB746951D6CF931399BC2603E50F47337FF6FB10A8D6343B675E16BC9779E40C') { throw 'sha256 inesperado' }
```

Expected: exit 0. Reportar o resultado.

---

### Task 8: Adicionar contrato aditivo de anexos em `service` (`ai_provider.go`)

**Depends on:** [1]

**Files:**
- Modify: `internal/application/service/ai_provider.go:16-49` — adicionar `MediaAttachment`, `OutputAttachmentIssue` e os campos `Message.Attachments`, `CompletionRequest.MessageID`, `CompletionResponse.Attachments`/`AttachmentIssues`, preservando todos os campos e comentários existentes.

**Verify:** `go build ./internal/application/service/...` — Expected: exit 0, sem saída (tags JSON e comportamento fixados pela Task 14).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (gate); `entity.Tool`/`entity.ToolCall` já importados.
- Produces: `service.MediaAttachment{ID, Type, MimeType, Filename, URL string; Data []byte \`json:"-"\`; SizeBytes int64}`; `service.OutputAttachmentIssue{Index int; Reason string}`; `Message.Attachments []MediaAttachment \`json:"attachments,omitempty"\``; `CompletionRequest.MessageID string \`json:"-"\``; `CompletionResponse.Attachments []MediaAttachment \`json:"attachments,omitempty"\``; `CompletionResponse.AttachmentIssues []OutputAttachmentIssue \`json:"-"\``.

- [ ] **Step 1: Substituir os blocos `Message`/`CompletionRequest`/`CompletionResponse` e adicionar os novos tipos**

Em `internal/application/service/ai_provider.go`, substituir as linhas 16–49 por:

```go
// MediaAttachment describes an input or output attachment of AI inference.
// Data is only used on output (inline bytes); input uses URL.
type MediaAttachment struct {
	ID        string `json:"id,omitempty"` // input attachment id (MessageAttachment.ID)
	Type      string `json:"type"`         // image | video | audio | document
	MimeType  string `json:"mime_type,omitempty"`
	Filename  string `json:"filename,omitempty"`
	URL       string `json:"url,omitempty"`
	Data      []byte `json:"-"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

// OutputAttachmentIssue reports an output media item discarded by structural
// validation/extraction (index is 1-based in response order).
type OutputAttachmentIssue struct {
	Index  int
	Reason string
}

// Message represents a message in the completion request
type Message struct {
	Role        string            `json:"role"` // system, user, assistant
	Content     string            `json:"content"`
	Attachments []MediaAttachment `json:"attachments,omitempty"`
}

// CompletionRequest represents a request for AI completion
type CompletionRequest struct {
	Messages     []Message      `json:"messages"`
	Model        string         `json:"model"`
	MaxTokens    int            `json:"max_tokens"`
	Temperature  float64        `json:"temperature"`
	SystemPrompt string         `json:"system_prompt,omitempty"`
	Tools        []*entity.Tool `json:"tools,omitempty"`       // Available tools for the AI
	ToolChoice   string         `json:"tool_choice,omitempty"` // auto, none, required, or specific tool name
	// MessageID correlates adapter logs with the triggering message; local only.
	MessageID string `json:"-"`

	// ConversationID is the stable id of the conversation driving this
	// completion (empty for conversation-less calls: bot test, intent/sentiment
	// analysis). Gateways that route by session (Opencode Go) consume it.
	ConversationID string `json:"conversation_id,omitempty"`
}

// CompletionResponse represents a response from AI completion
type CompletionResponse struct {
	Content          string                  `json:"content"`
	Model            string                  `json:"model"`
	TokensUsed       int                     `json:"tokens_used"`
	PromptTokens     int                     `json:"prompt_tokens"`
	CompTokens       int                     `json:"completion_tokens"`
	FinishReason     string                  `json:"finish_reason"` // stop, length, tool_calls, content_filter
	Confidence       float64                 `json:"confidence,omitempty"`
	LatencyMs        int64                   `json:"latency_ms"`
	ToolCalls        []*entity.ToolCall      `json:"tool_calls,omitempty"` // Tool calls made by the AI
	Attachments      []MediaAttachment       `json:"attachments,omitempty"`
	AttachmentIssues []OutputAttachmentIssue `json:"-"`
}
```

- [ ] **Step 2: Compilar o pacote e confirmar que os chamadores atuais seguem compilando**

Run: `go build ./internal/application/service/...`
Expected: exit 0, sem saída (todos os literais existentes usam campos nomeados; campos novos são aditivos). Reportar o resultado.

---

## Phase 3: Nível 3 do grafo — MIME/fetch e testes dos arquivos base

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 6 tasks, one subagent each, dispatched as they become available.

### Task 9: Implementar helpers MIME e política de saída (`internal/media/mime.go`)

**Depends on:** [1, 5]

**Files:**
- Create: `internal/media/mime.go`

**Verify:** `go build ./internal/media/` — Expected: exit 0, sem saída (comportamento fixado pela Task 15).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (gate); Task 5 (`webmMIME`, não exportado); `github.com/gabriel-vasile/mimetype` v1.4.2 (`mimetype.Detect`); `storage.AttachmentTypeFromMime`.
- Produces: `media.NormalizeMIME(m string) string`; `media.ExtensionForMIME(mimeType string) string`; `media.DetectMIME(data []byte) (string, bool)` (refina `video/webm` via `webmMIME`, podendo devolver `audio/webm`); `media.ResolveInlineMIME(declared string, data []byte) (string, bool)`; `media.TypeForMIME(mime, hint string) string`; `media.CanonicalType(mimeType string) string`; `media.ValidateOutputMedia(declared string, data []byte) (string, bool)`.

- [ ] **Step 1: Criar `internal/media/mime.go`**

```go
package media

import (
	"strings"

	"github.com/gabriel-vasile/mimetype"
	"github.com/msgfy/linktor/internal/infrastructure/storage"
)

// NormalizeMIME lowercases a MIME type, strips parameters and maps common
// aliases to one canonical form.
func NormalizeMIME(m string) string {
	m = strings.ToLower(strings.TrimSpace(m))
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = strings.TrimSpace(m[:i])
	}
	switch m {
	case "audio/mp3":
		return "audio/mpeg"
	case "audio/x-wav":
		return "audio/wav"
	case "image/jpg":
		return "image/jpeg"
	default:
		return m
	}
}

// ExtensionForMIME returns a deterministic file extension for known media types.
func ExtensionForMIME(mimeType string) string {
	switch NormalizeMIME(mimeType) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "audio/mpeg":
		return ".mp3"
	case "audio/wav":
		return ".wav"
	case "audio/ogg":
		return ".ogg"
	case "audio/mp4":
		return ".m4a"
	case "audio/webm":
		return ".webm"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	case "text/plain":
		return ".txt"
	case "application/pdf":
		return ".pdf"
	default:
		return ".bin"
	}
}

// DetectMIME returns the concrete MIME inferred from bytes. Generic
// application/octet-stream (unknown) is not a detectable MIME. WebM containers
// are refined by their Tracks element so audio-only WebM is audio/webm instead
// of the video/webm mimetype.Detect reports for every WebM.
func DetectMIME(data []byte) (string, bool) {
	if len(data) == 0 {
		return "", false
	}
	detected := NormalizeMIME(mimetype.Detect(data).String())
	if detected == "" || detected == "application/octet-stream" {
		return "", false
	}
	if detected == "video/webm" {
		if refined, ok := webmMIME(data); ok {
			detected = refined
		}
	}
	return detected, true
}

// ResolveInlineMIME is the shared validity rule for inline media bytes: a
// concrete detected MIME is required. A concrete declared MIME is metadata and
// is kept so callers can verify it against the bytes before upload.
func ResolveInlineMIME(declared string, data []byte) (string, bool) {
	detected, ok := DetectMIME(data)
	if !ok {
		return "", false
	}
	declared = NormalizeMIME(declared)
	if declared == "" || declared == "application/octet-stream" {
		return detected, true
	}
	return declared, true
}

// TypeForMIME derives the canonical attachment type from the MIME; an already
// canonical hint is preserved when there is no MIME (URL-only references).
func TypeForMIME(mime, hint string) string {
	if NormalizeMIME(mime) != "" {
		return CanonicalType(mime)
	}
	switch hint = strings.ToLower(strings.TrimSpace(hint)); hint {
	case "image", "video", "audio", "document":
		return hint
	}
	return ""
}

// CanonicalType derives image|video|audio|document from a MIME type or
// preserves a type that is already canonical.
func CanonicalType(mimeType string) string {
	m := NormalizeMIME(mimeType)
	switch m {
	case "image", "video", "audio", "document":
		return m
	}
	return storage.AttachmentTypeFromMime(m)
}

// ValidateOutputMedia detects the effective MIME from bytes and enforces the
// untrusted-output policy: concrete detected MIME, declared metadata must match
// when concrete, and only reviewed non-active MIME families are allowed inline.
func ValidateOutputMedia(declared string, data []byte) (string, bool) {
	detected, ok := DetectMIME(data)
	if !ok {
		return "", false
	}
	declared = NormalizeMIME(declared)
	if declared != "" && declared != "application/octet-stream" && declared != detected {
		return detected, false
	}
	switch detected {
	case "image/png", "image/jpeg", "image/gif", "image/webp",
		"audio/wav", "audio/mpeg", "audio/mp4", "audio/ogg", "audio/webm",
		"video/mp4", "video/webm", "video/quicktime", "text/plain":
		return detected, true
	default:
		return detected, false
	}
}
```

- [ ] **Step 2: Compilar**

Run: `go build ./internal/media/`
Expected: exit 0, sem saída. Reportar o resultado.

---

### Task 10: Implementar `FetchMedia`, `FetchMediaWithPolicy` e `ErrorReason` (`internal/media/fetch.go`)

**Depends on:** [1, 2]

**Files:**
- Create: `internal/media/fetch.go`

**Verify:** `go build ./internal/media/` — Expected: exit 0, sem saída (comportamento fixado pela Task 16).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 1 (gate); Task 2 (`MaxMediaBytes`); stdlib `context`, `errors`, `fmt`, `io`, `net/http`, `net/url`, `path`, `strings`, `time`; `egress.NewHTTPClient`/`egress.Policy` (`internal/egress/policy.go`).
- Produces: `media.ErrTooLarge`; `media.ErrInvalidURL`; `media.FetchMedia(ctx context.Context, mediaURL, fallbackName string) ([]byte, string, error)` (cliente legado sem política de egresso, teto 64 MiB, filename do fallback ou último segmento da URL); `media.FetchMediaWithPolicy(ctx context.Context, mediaURL, fallbackName string, policy egress.Policy) ([]byte, string, error)` (cliente de egresso com timeout de 60 s, honra `ctx`); `media.ErrorReason(err error) string` (`""`/`too_large`/`invalid_url`/`fetch_failed`, sem URL/credencial). Falha de transporte (`Do`) retorna a sentinela interna sanitizada `errFetchFailed` (`"media fetch failed"`) sem embrulhar `*url.Error` (que contém a URL e eventual query assinada `exp`/`sig`).

- [ ] **Step 1: Criar `internal/media/fetch.go`**

```go
package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/msgfy/linktor/internal/egress"
)

var (
	// ErrTooLarge marks a media response above MaxMediaBytes.
	ErrTooLarge = errors.New("media exceeds maximum size")
	// ErrInvalidURL marks a malformed or non-http(s) media URL.
	ErrInvalidURL = errors.New("invalid media URL")
	// errFetchFailed is the sanitized transport error: it never wraps
	// *url.Error (which embeds the URL and any query signature).
	errFetchFailed = errors.New("media fetch failed")
)

// fetchClient is the legacy sender client (no egress policy).
var fetchClient = &http.Client{Timeout: 60 * time.Second}

// FetchMedia preserves the legacy sender behavior: a simple HTTP client and the
// 64 MiB cap, used by channel senders for Linktor-hosted media.
func FetchMedia(ctx context.Context, mediaURL, fallbackName string) ([]byte, string, error) {
	req, err := newFetchRequest(ctx, mediaURL)
	if err != nil {
		return nil, "", err
	}
	resp, err := fetchClient.Do(req)
	if err != nil {
		return nil, "", errFetchFailed
	}
	return readMediaResponse(resp, mediaURL, fallbackName)
}

// FetchMediaWithPolicy downloads media through the egress policy client. The
// request honors ctx cancellation/deadline; the client timeout is only an
// upper bound for one request.
func FetchMediaWithPolicy(ctx context.Context, mediaURL, fallbackName string, policy egress.Policy) ([]byte, string, error) {
	req, err := newFetchRequest(ctx, mediaURL)
	if err != nil {
		return nil, "", err
	}
	client := egress.NewHTTPClient(policy, 60*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", errFetchFailed
	}
	return readMediaResponse(resp, mediaURL, fallbackName)
}

func newFetchRequest(ctx context.Context, mediaURL string) (*http.Request, error) {
	u, err := url.Parse(strings.TrimSpace(mediaURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, ErrInvalidURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrInvalidURL
	}
	return req, nil
}

func readMediaResponse(resp *http.Response, mediaURL, fallbackName string) ([]byte, string, error) {
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("media fetch returned %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxMediaBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("media read failed")
	}
	if len(data) > MaxMediaBytes {
		return nil, "", fmt.Errorf("%w: exceeds %d bytes", ErrTooLarge, MaxMediaBytes)
	}
	return data, mediaFilename(mediaURL, fallbackName), nil
}

func mediaFilename(mediaURL, fallbackName string) string {
	if fallbackName != "" {
		return fallbackName
	}
	if u, err := url.Parse(mediaURL); err == nil {
		if base := path.Base(u.Path); base != "" && base != "/" && base != "." {
			return base
		}
	}
	return "file"
}

// ErrorReason maps a fetch error to a bounded, URL-free reason for logs.
func ErrorReason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrTooLarge):
		return "too_large"
	case errors.Is(err, ErrInvalidURL):
		return "invalid_url"
	default:
		return "fetch_failed"
	}
}
```

- [ ] **Step 2: Compilar**

Run: `go build ./internal/media/`
Expected: exit 0, sem saída. Reportar o resultado.

---

### Task 11: Testes de data URL e limite de base64 (`internal/media/dataurl_test.go`)

**Depends on:** [2]

**Files:**
- Create: `internal/media/dataurl_test.go`

**Verify:** `go test ./internal/media/... -run 'TestMediaLimits|TestFitsBase64|TestDecodeBase64|TestParseBase64DataURL' -count=1 -v` — Expected: PASS (6 testes: `TestMediaLimits`, `TestFitsBase64`, `TestDecodeBase64`, `TestParseBase64DataURL`, `TestParseBase64DataURL_LimitBeforeDecode`, `TestParseBase64DataURL_ManySeparatorsNoProportionalAlloc`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 2 (`MaxMediaBytes`, `ResponsesAudioMaxBytes`, `FitsBase64`, `DecodeBase64`, `ParseBase64DataURL`).
- Produces: testes determinísticos dos valores dos tetos (`MaxMediaBytes == 64 << 20`, `ResponsesAudioMaxBytes == 50 << 20`), de canonicalidade/padding, rejeição de payload acima do limite antes do decode (orçamento de alocação por `runtime.MemStats` << tamanho do payload) e cabeçalho de data URL com 1 Mi separadores com alocação constante.

- [ ] **Step 1: Criar `internal/media/dataurl_test.go`**

```go
package media

import (
	"encoding/base64"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMediaLimits(t *testing.T) {
	require.Equal(t, 64<<20, MaxMediaBytes)
	require.Equal(t, 50<<20, ResponsesAudioMaxBytes)
}

func TestFitsBase64(t *testing.T) {
	require.True(t, FitsBase64("AAAA", 3))
	require.False(t, FitsBase64("AAAA", 2))
	require.False(t, FitsBase64("AAA", 3))
	require.False(t, FitsBase64("AA\r\nAA", 3))
	require.False(t, FitsBase64("", 3))
	require.False(t, FitsBase64("AA==", 0))
	require.True(t, FitsBase64("AA==", 1))
	require.True(t, FitsBase64("AAA=", 2))
	require.False(t, FitsBase64("AAA=", 1))
}

func TestDecodeBase64(t *testing.T) {
	data, ok := DecodeBase64("QUJD", 3)
	require.True(t, ok)
	require.Equal(t, []byte("ABC"), data)

	data, ok = DecodeBase64("QQ==", 1)
	require.True(t, ok)
	require.Equal(t, []byte("A"), data)

	_, ok = DecodeBase64("QUJD", 2)
	require.False(t, ok)
	_, ok = DecodeBase64("", 4)
	require.False(t, ok)
	_, ok = DecodeBase64("QU JD", 4)
	require.False(t, ok)
	_, ok = DecodeBase64("QUJ", 4)
	require.False(t, ok)
	_, ok = DecodeBase64("QR==", 1)
	require.False(t, ok)
}

func TestParseBase64DataURL(t *testing.T) {
	payload := base64.StdEncoding.EncodeToString([]byte("RIFF\x24\x00\x00\x00WAVEfmt data"))
	declared, data, ok := ParseBase64DataURL("data:audio/wav;codecs=1;base64,"+payload, 64)
	require.True(t, ok)
	require.Equal(t, "audio/wav", declared)
	require.Equal(t, []byte("RIFF\x24\x00\x00\x00WAVEfmt data"), data)

	declared, data, ok = ParseBase64DataURL("data:;base64,QUJD", 3)
	require.True(t, ok)
	require.Equal(t, "", declared)
	require.Equal(t, []byte("ABC"), data)

	_, _, ok = ParseBase64DataURL("data:audio/wav,raw", 64)
	require.False(t, ok)
	_, _, ok = ParseBase64DataURL("data:audio/wav;base64,!!", 64)
	require.False(t, ok)
	_, _, ok = ParseBase64DataURL("data:audio/wav;base64,"+payload, 4)
	require.False(t, ok)
	_, _, ok = ParseBase64DataURL("audio/wav;base64,"+payload, 64)
	require.False(t, ok)
	_, _, ok = ParseBase64DataURL("data:audio/wav;base64", 64)
	require.False(t, ok)
}

func TestParseBase64DataURL_LimitBeforeDecode(t *testing.T) {
	payload := base64.StdEncoding.EncodeToString(make([]byte, 8<<20))
	raw := "data:image/png;base64," + payload
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, _, ok := ParseBase64DataURL(raw, 4)
	runtime.ReadMemStats(&after)
	require.False(t, ok)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(512<<10))
}

func TestParseBase64DataURL_ManySeparatorsNoProportionalAlloc(t *testing.T) {
	payload := base64.StdEncoding.EncodeToString([]byte("RIFF\x24\x00\x00\x00WAVEfmt data"))
	raw := "data:audio/wav" + strings.Repeat(";x", 1<<20) + ";base64," + payload
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	declared, data, ok := ParseBase64DataURL(raw, 64)
	runtime.ReadMemStats(&after)
	require.True(t, ok)
	require.Equal(t, "audio/wav", declared)
	require.Equal(t, []byte("RIFF\x24\x00\x00\x00WAVEfmt data"), data)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<20))
}
```

- [ ] **Step 2: Rodar os testes**

Run: `go test ./internal/media/... -run 'TestMediaLimits|TestFitsBase64|TestDecodeBase64|TestParseBase64DataURL' -count=1 -v`
Expected: PASS. Reportar a saída.

---

### Task 12: Testes de `SafeFilename` (`internal/media/filename_test.go`)

**Depends on:** [3]

**Files:**
- Create: `internal/media/filename_test.go`

**Verify:** `go test ./internal/media/... -run TestSafeFilename -count=1 -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 3 (`SafeFilename`).
- Produces: testes de trim, substituição de CR/LF/controles C0/C1/aspas/`;`/`/`/`\` por `_`, vazio para `.`/`..`/só whitespace, preservação de extensão e limite de 120 runas (ASCII e Unicode).

- [ ] **Step 1: Criar `internal/media/filename_test.go`**

```go
package media

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSafeFilename(t *testing.T) {
	assert.Equal(t, "a.png", SafeFilename(" a.png "))
	assert.Equal(t, "a__b_c_.png", SafeFilename("a\r\nb/c\".png"))
	assert.Equal(t, "x_y_z", SafeFilename("x\\y;z"))
	assert.Equal(t, "", SafeFilename(" .. "))
	assert.Equal(t, "", SafeFilename("\r\n\t"))
	assert.Equal(t, "", SafeFilename("."))
	assert.Equal(t, "O_Brien.png", SafeFilename("O'Brien.png"))
	assert.Equal(t, "a_b", SafeFilename("a\u0085b"))
	assert.Equal(t, "img_1.png", SafeFilename("img\x001.png"))
	long := SafeFilename(strings.Repeat("x", 130))
	assert.Len(t, []rune(long), 120)
	unicode := SafeFilename(strings.Repeat("é", 130))
	assert.Len(t, []rune(unicode), 120)
}
```

- [ ] **Step 2: Rodar os testes**

Run: `go test ./internal/media/... -run TestSafeFilename -count=1 -v`
Expected: PASS. Reportar a saída.

---

### Task 13: Testes de `ProxyURL` e `ScopedInputURL` (`internal/media/urls_test.go`)

**Depends on:** [4]

**Files:**
- Create: `internal/media/urls_test.go`

**Verify:** `go test ./internal/media/... -run 'TestProxyURL|TestScopedInputURL' -count=1 -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 4 (`ProxyURL`, `ScopedInputURL`); `storage.NewLocalClient`, `storage.NewMediaSigner`, `storage.MediaKeyFromURL`.
- Produces: testes de canonicalização `/uploads/media/`→`/api/v1/media/` (LocalClient) com URL assinável/verificável, `attachments/<tenant>/...` canônico (query removida), `inbound/<tipo>/<canal>/...` e rejeição de host estranho, tenant/canal errado, `..`, `//`, userinfo, scheme inválido e base com path.

- [ ] **Step 1: Criar `internal/media/urls_test.go`**

```go
package media

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/infrastructure/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProxyURL(t *testing.T) {
	assert.Equal(t, "https://api.test/api/v1/media/attachments/t/a.png", ProxyURL("https://api.test/", "attachments/t/a.png"))
	assert.Equal(t, "https://api.test/api/v1/media/attachments/t/a%20b.png", ProxyURL("https://api.test", "attachments/t/a b.png"))
}

func TestScopedInputURLLocalClient(t *testing.T) {
	ctx := context.Background()
	store := storage.NewLocalClient(t.TempDir(), "/uploads/media")
	key := "inbound/webchat/ch-1/a.png"
	raw, err := store.Upload(ctx, key, []byte("fixture"), "image/png")
	require.NoError(t, err)
	durable, ok := ScopedInputURL(raw, "https://api.test", "tenant-1", "webchat", "ch-1")
	require.True(t, ok)
	require.Equal(t, "https://api.test/api/v1/media/"+key, durable)
	signer := storage.NewMediaSigner("secret", "https://api.test", time.Hour)
	u, err := url.Parse(signer.SignURL(durable))
	require.NoError(t, err)
	gotKey, ok := storage.MediaKeyFromURL(u.String())
	require.True(t, ok)
	require.Equal(t, key, gotKey)
	require.NoError(t, signer.Verify(gotKey, u.Query().Get("exp"), u.Query().Get("sig")))
	_, ok = ScopedInputURL(raw, "https://api.test", "tenant-1", "webchat", "other")
	require.False(t, ok)
}

func TestScopedInputURLAttachmentsTenantAndCanonical(t *testing.T) {
	signed := "https://api.test/api/v1/media/attachments/tenant-1/a.png?exp=1&sig=x"
	got, ok := ScopedInputURL(signed, "https://api.test", "tenant-1", "webchat", "ch-1")
	require.True(t, ok)
	assert.Equal(t, "https://api.test/api/v1/media/attachments/tenant-1/a.png", got)

	got, ok = ScopedInputURL("/api/v1/media/attachments/tenant-1/a.png", "https://api.test/", "tenant-1", "webchat", "ch-1")
	require.True(t, ok)
	assert.Equal(t, "https://api.test/api/v1/media/attachments/tenant-1/a.png", got)
}

func TestScopedInputURLRejectsOutsideScope(t *testing.T) {
	base := "https://api.test"
	for _, raw := range []string{
		"https://other.test/api/v1/media/attachments/tenant-1/a.png",
		"https://api.test/api/v1/media/attachments/other/a.png",
		"https://api.test/api/v1/media/attachments/tenant-1/../x.png",
		"//api.test/api/v1/media/attachments/tenant-1/a.png",
		"https://user@api.test/api/v1/media/attachments/tenant-1/a.png",
		"https://api.test/api/v1/media/inbound/webchat/other/a.png",
		"https://api.test/api/v1/media/other/tenant-1/a.png",
		"ftp://api.test/api/v1/media/attachments/tenant-1/a.png",
	} {
		_, ok := ScopedInputURL(raw, base, "tenant-1", "webchat", "ch-1")
		assert.False(t, ok, raw)
	}
	_, ok := ScopedInputURL("https://api.test/api/v1/media/attachments/tenant-1/a.png", "https://api.test/base", "tenant-1", "webchat", "ch-1")
	assert.False(t, ok, "base with path rejected")
}
```

- [ ] **Step 2: Rodar os testes**

Run: `go test ./internal/media/... -run 'TestProxyURL|TestScopedInputURL' -count=1 -v`
Expected: PASS. Reportar a saída.

---

### Task 14: Testes das tags JSON dos contratos `service` (`ai_provider_attachments_test.go`)

**Depends on:** [8]

**Files:**
- Create: `internal/application/service/ai_provider_attachments_test.go`

**Verify:** `go test ./internal/application/service/... -run 'TestMessage_WithAttachments|TestCompletionResponse_WithAttachments|TestCompletionRequest_MessageIDNotSerialized' -count=1 -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 8 (`MediaAttachment`, `OutputAttachmentIssue`, `Message.Attachments`, `CompletionRequest.MessageID`, `CompletionResponse.Attachments`/`AttachmentIssues`).
- Produces: testes que fixam o contrato real de tags: `MediaAttachment.Type` é sempre presente (`json:"type"`, sem `omitempty`) e `ID`/`MimeType`/`Filename`/`URL`/`SizeBytes` usam `omitempty` (omitidos quando zero); `Data` nunca serializado (`json:"-"`); `Message.Attachments`/`CompletionResponse.Attachments` com `omitempty`; `CompletionRequest.MessageID` e `CompletionResponse.AttachmentIssues` nunca serializados; igualdade exata do JSON texto-only (sem anexos).

- [ ] **Step 1: Criar `internal/application/service/ai_provider_attachments_test.go`**

```go
package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMessage_WithAttachments(t *testing.T) {
	msg := Message{
		Role:    "user",
		Content: "olha isso",
		Attachments: []MediaAttachment{{
			ID: "att-1", Type: "image", MimeType: "image/png", Filename: "a.png",
			URL: "https://cdn/a.png", SizeBytes: 100, Data: []byte{1, 2},
		}},
	}
	b, err := json.Marshal(msg)
	require.NoError(t, err)
	assert.Equal(t, `{"role":"user","content":"olha isso","attachments":[{"id":"att-1","type":"image","mime_type":"image/png","filename":"a.png","url":"https://cdn/a.png","size_bytes":100}]}`, string(b))
	assert.NotContains(t, string(b), `"data"`)

	var got Message
	require.NoError(t, json.Unmarshal(b, &got))
	msg.Attachments[0].Data = nil
	got.Attachments[0].Data = nil
	assert.Equal(t, msg, got)

	plain, err := json.Marshal(Message{Role: "user", Content: "x"})
	require.NoError(t, err)
	assert.Equal(t, `{"role":"user","content":"x"}`, string(plain))
	assert.NotContains(t, string(plain), `"attachments"`)

	minimal, err := json.Marshal(MediaAttachment{Type: "image"})
	require.NoError(t, err)
	assert.Equal(t, `{"type":"image"}`, string(minimal), "type é sempre presente; id/mime_type/filename/url/size_bytes usam omitempty")
}

func TestCompletionResponse_WithAttachments(t *testing.T) {
	resp := CompletionResponse{
		Content:          "ok",
		Attachments:      []MediaAttachment{{Type: "image", MimeType: "image/png", Data: []byte("img"), SizeBytes: 3}},
		AttachmentIssues: []OutputAttachmentIssue{{Index: 1, Reason: "invalid_media"}},
	}
	b, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.Equal(t, `{"content":"ok","model":"","tokens_used":0,"prompt_tokens":0,"completion_tokens":0,"finish_reason":"","latency_ms":0,"attachments":[{"type":"image","mime_type":"image/png","size_bytes":3}]}`, string(b))
	assert.NotContains(t, string(b), `"data"`)
	assert.NotContains(t, string(b), `"AttachmentIssues"`)

	plain, err := json.Marshal(CompletionResponse{Content: "ok"})
	require.NoError(t, err)
	assert.Equal(t, `{"content":"ok","model":"","tokens_used":0,"prompt_tokens":0,"completion_tokens":0,"finish_reason":"","latency_ms":0}`, string(plain))
	assert.NotContains(t, string(plain), `"attachments"`)
}

func TestCompletionRequest_MessageIDNotSerialized(t *testing.T) {
	req := CompletionRequest{Model: "m", MessageID: "msg-1", Messages: []Message{{Role: "user", Content: "hi"}}}
	b, err := json.Marshal(req)
	require.NoError(t, err)
	assert.Equal(t, `{"messages":[{"role":"user","content":"hi"}],"model":"m","max_tokens":0,"temperature":0}`, string(b))
	assert.NotContains(t, string(b), "message_id")
	assert.NotContains(t, string(b), "msg-1")
}
```

- [ ] **Step 2: Rodar os testes**

Run: `go test ./internal/application/service/... -run 'TestMessage_WithAttachments|TestCompletionResponse_WithAttachments|TestCompletionRequest_MessageIDNotSerialized' -count=1 -v`
Expected: PASS. Reportar a saída.

---

## Phase 4: Nível 4 do grafo — Testes MIME/WebM e fetch

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 15: Testes de MIME, política de saída e WebM áudio×vídeo (`internal/media/mime_test.go`)

**Depends on:** [6, 7, 9]

**Files:**
- Create: `internal/media/mime_test.go`

**Verify:** `go test ./internal/media/... -run 'TestMIMEHelpers|TestValidateOutputMedia|TestDetectMIME_WebMAudioVsVideo' -count=1 -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 9 (`NormalizeMIME`, `ExtensionForMIME`, `DetectMIME`, `ResolveInlineMIME`, `TypeForMIME`, `CanonicalType`, `ValidateOutputMedia`); fixtures das Tasks 6–7 (`testdata/webm-audio.webm`, `testdata/webm-video.webm`).
- Produces: testes determinísticos de normalização/aliases/extensões, `DetectMIME` rejeitando bytes nulos/octeto genérico, `ResolveInlineMIME`, `TypeForMIME`/`CanonicalType`, `ValidateOutputMedia` rejeitando HTML/SVG/PDF/divergente/sem MIME, e distinção verificável WebM áudio (`audio/webm`) × vídeo (`video/webm`) por fixtures reais, incluindo rejeição de MIME declarado divergente.

- [ ] **Step 1: Criar `internal/media/mime_test.go`**

```go
package media

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMIMEHelpers(t *testing.T) {
	assert.Equal(t, ".png", ExtensionForMIME("image/png"))
	assert.Equal(t, ".jpg", ExtensionForMIME("IMAGE/JPEG"))
	assert.Equal(t, ".wav", ExtensionForMIME("audio/x-wav"))
	assert.Equal(t, ".webm", ExtensionForMIME("video/webm"))
	assert.Equal(t, "audio/mpeg", NormalizeMIME("audio/mp3"))
	assert.Equal(t, "audio/mpeg", NormalizeMIME("Audio/MP3; charset=binary"))
	assert.Equal(t, "image/jpeg", NormalizeMIME("image/jpg"))
	assert.Equal(t, ".bin", ExtensionForMIME("application/x-unknown"))

	_, ok := DetectMIME(make([]byte, 32))
	require.False(t, ok, "zeros have no detectable MIME")
	m, ok := DetectMIME([]byte("\x89PNG\r\n\x1a\npngdata"))
	require.True(t, ok)
	assert.Equal(t, "image/png", m)

	declared, ok := ResolveInlineMIME("image/png", []byte("\x89PNG\r\n\x1a\npngdata"))
	require.True(t, ok)
	assert.Equal(t, "image/png", declared)
	detected, ok := ResolveInlineMIME("", []byte("\x89PNG\r\n\x1a\npngdata"))
	require.True(t, ok)
	assert.Equal(t, "image/png", detected)
	_, ok = ResolveInlineMIME("image/png", make([]byte, 32))
	require.False(t, ok)

	assert.Equal(t, "audio", TypeForMIME("audio/wav", ""))
	assert.Equal(t, "image", TypeForMIME("", "image"))
	assert.Equal(t, "video", TypeForMIME("", " Video "))
	assert.Equal(t, "document", TypeForMIME("application/pdf", ""))
	assert.Equal(t, "", TypeForMIME("", "unknown"))
	assert.Equal(t, "audio", CanonicalType("audio/x-wav"))
	assert.Equal(t, "image", CanonicalType("image"))
	assert.Equal(t, "document", CanonicalType("text/plain"))
}

func TestValidateOutputMedia(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	m, ok := ValidateOutputMedia("image/png", png)
	require.True(t, ok)
	assert.Equal(t, "image/png", m)

	_, ok = ValidateOutputMedia("image/jpeg", png)
	require.False(t, ok, "declared/detected mismatch")
	_, ok = ValidateOutputMedia("image/png", []byte("<html><script>alert(1)</script></html>"))
	require.False(t, ok, "active content")
	_, ok = ValidateOutputMedia("text/html", []byte("<html><script>alert(1)</script></html>"))
	require.False(t, ok, "declared HTML rejected")
	_, ok = ValidateOutputMedia("image/png", make([]byte, 32))
	require.False(t, ok, "undetectable bytes")
	_, ok = ValidateOutputMedia("", make([]byte, 32))
	require.False(t, ok, "undetectable bytes without declaration")
	_, ok = ValidateOutputMedia("application/pdf", []byte("%PDF-1.4 fake"))
	require.False(t, ok, "active document type")
	_, ok = ValidateOutputMedia("image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	require.False(t, ok, "SVG is active content")
	m, ok = ValidateOutputMedia("text/plain", []byte("hello world"))
	require.True(t, ok)
	assert.Equal(t, "text/plain", m)
	m, ok = ValidateOutputMedia("application/octet-stream", png)
	require.True(t, ok, "generic declared MIME falls back to detected")
	assert.Equal(t, "image/png", m)
}

func TestDetectMIME_WebMAudioVsVideo(t *testing.T) {
	audio, err := os.ReadFile("testdata/webm-audio.webm")
	require.NoError(t, err)
	video, err := os.ReadFile("testdata/webm-video.webm")
	require.NoError(t, err)

	resolved, ok := ResolveInlineMIME("audio/webm", audio)
	require.True(t, ok)
	assert.Equal(t, "audio/webm", resolved)
	resolved, ok = ResolveInlineMIME("", audio)
	require.True(t, ok)
	assert.Equal(t, "audio/webm", resolved)

	got, ok := DetectMIME(audio)
	require.True(t, ok)
	assert.Equal(t, "audio/webm", got)
	got, ok = DetectMIME(video)
	require.True(t, ok)
	assert.Equal(t, "video/webm", got)

	m, ok := ValidateOutputMedia("audio/webm", audio)
	require.True(t, ok)
	assert.Equal(t, "audio/webm", m)
	m, ok = ValidateOutputMedia("", audio)
	require.True(t, ok)
	assert.Equal(t, "audio/webm", m)
	_, ok = ValidateOutputMedia("video/webm", audio)
	require.False(t, ok, "declared video MIME diverges from audio tracks")

	m, ok = ValidateOutputMedia("video/webm", video)
	require.True(t, ok)
	assert.Equal(t, "video/webm", m)
	m, ok = ValidateOutputMedia("", video)
	require.True(t, ok)
	assert.Equal(t, "video/webm", m)
	_, ok = ValidateOutputMedia("audio/webm", video)
	require.False(t, ok, "declared audio MIME diverges from video tracks")

	assert.Equal(t, "audio", TypeForMIME("audio/webm", ""))
	assert.Equal(t, "audio", CanonicalType("audio/webm"))
	assert.Equal(t, ".webm", ExtensionForMIME("audio/webm"))
}
```

- [ ] **Step 2: Rodar os testes**

Run: `go test ./internal/media/... -run 'TestMIMEHelpers|TestValidateOutputMedia|TestDetectMIME_WebMAudioVsVideo' -count=1 -v`
Expected: PASS. Reportar a saída.

---

### Task 16: Testes de fetch e erro sanitizado (`internal/media/fetch_test.go`)

**Depends on:** [10]

**Files:**
- Create: `internal/media/fetch_test.go`

**Verify:** `go test ./internal/media/... -run 'TestFetchMedia|TestErrorReason' -count=1 -v` — Expected: PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: Task 10 (`FetchMedia`, `FetchMediaWithPolicy`, `ErrorReason`, `ErrTooLarge`, `ErrInvalidURL`); `egress.Policy`.
- Produces: testes de teto real 64 MiB (`ErrTooLarge`), bytes/filename (fallback e derivado da URL), non-2xx, URL inválida (`ErrInvalidURL`), política de egresso bloqueando/permitindo localhost, cancelamento de `ctx` em `FetchMediaWithPolicy`, erro de transporte sanitizado (`"media fetch failed"` sem URL/query assinada em `FetchMedia` e `FetchMediaWithPolicy`; `ErrorReason` = `fetch_failed`) e `ErrorReason` sanitizado (`too_large`/`invalid_url`/`fetch_failed`, sem URL).

- [ ] **Step 1: Criar `internal/media/fetch_test.go`**

```go
package media

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchMediaWithPolicy_ActualLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		block := strings.Repeat("x", 1<<20)
		for i := 0; i < 64; i++ {
			if _, err := io.WriteString(w, block); err != nil {
				return
			}
		}
		_, _ = io.WriteString(w, "x")
	}))
	t.Cleanup(srv.Close)
	_, _, err := FetchMediaWithPolicy(context.Background(), srv.URL, "", egress.Policy{AllowLocal: true})
	require.ErrorIs(t, err, ErrTooLarge)
}

func TestFetchMediaReturnsBytesAndFilename(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("PNGDATA"))
	}))
	defer srv.Close()

	data, name, err := FetchMedia(context.Background(), srv.URL+"/media/pic.png", "")
	require.NoError(t, err)
	assert.Equal(t, "PNGDATA", string(data))
	assert.Equal(t, "pic.png", name)

	_, name, err = FetchMedia(context.Background(), srv.URL+"/media/pic.png", "custom.bin")
	require.NoError(t, err)
	assert.Equal(t, "custom.bin", name)
}

func TestFetchMediaErrorsOnNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	_, _, err := FetchMedia(context.Background(), srv.URL, "")
	assert.Error(t, err)
}

func TestFetchMediaErrorsOnInvalidURL(t *testing.T) {
	_, _, err := FetchMedia(context.Background(), "ftp://example.com/a.png", "")
	assert.ErrorIs(t, err, ErrInvalidURL)
	assert.Equal(t, "invalid_url", ErrorReason(err))
}

func TestFetchMediaWithPolicy_BlocksLocal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	_, _, err := FetchMediaWithPolicy(context.Background(), srv.URL, "", egress.Policy{AllowLocal: false})
	assert.Error(t, err)
	assert.Equal(t, "fetch_failed", ErrorReason(err))
}

func TestFetchMediaWithPolicy_AllowsLocal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	data, _, err := FetchMediaWithPolicy(context.Background(), srv.URL, "", egress.Policy{AllowLocal: true})
	require.NoError(t, err)
	assert.Equal(t, "ok", string(data))
}

func TestFetchMedia_TransportErrorSanitized(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	closedURL := srv.URL + "/media/a.png?exp=1&sig=secret"
	srv.Close()

	for _, tc := range []struct {
		name string
		call func() error
	}{
		{"legacy", func() error {
			_, _, err := FetchMedia(context.Background(), closedURL, "")
			return err
		}},
		{"policy", func() error {
			_, _, err := FetchMediaWithPolicy(context.Background(), closedURL, "", egress.Policy{AllowLocal: true})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			require.Error(t, err)
			assert.Equal(t, "media fetch failed", err.Error())
			assert.NotContains(t, err.Error(), "secret")
			assert.Equal(t, "fetch_failed", ErrorReason(err))
		})
	}
}

func TestFetchMediaWithPolicy_ContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, _, err := FetchMediaWithPolicy(ctx, srv.URL, "", egress.Policy{AllowLocal: true})
	assert.Error(t, err)
}

func TestErrorReason(t *testing.T) {
	assert.Equal(t, "", ErrorReason(nil))
	assert.Equal(t, "too_large", ErrorReason(ErrTooLarge))
	assert.Equal(t, "invalid_url", ErrorReason(ErrInvalidURL))
	assert.Equal(t, "fetch_failed", ErrorReason(errors.New("boom https://secret.example/x")))
}
```

- [ ] **Step 2: Rodar os testes**

Run: `go test ./internal/media/... -run 'TestFetchMedia|TestErrorReason' -count=1 -v`
Expected: PASS. Reportar a saída.

---

## Critérios de aceite finais (verificação do controller após a Task 16)

- `go test ./internal/media/... ./internal/application/service/... -count=1` verde.
- `go build ./...` verde (payload texto-only inalterado: mudanças são aditivas com `omitempty`/`json:"-"`; nenhum adapter/use case/sender foi modificado).
- Gate #16 registrado (Task 1) com `sha16=52d4a65a02f828299eb1c7f9624a9e852a6bce04`, `origin/main`, `HEAD`, contratos no `HEAD`, build verde e suíte verde com `-timeout 5m -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory'` (os três testes pré-existentes de ambiente Windows registrados como baseline no Step 2 da Task 1); `go test ./...` sem filtro permanece requisito de CI/Linux.
- `internal/media` com testes determinísticos para cada função pública (valores dos tetos `MaxMediaBytes`/`ResponsesAudioMaxBytes`, limite antes do decode, canonicalidade, separadores sem alocação proporcional, escopo de URL, filename seguro, `ValidateOutputMedia` rejeitando ativo/divergente/sem MIME, WebM áudio×vídeo por fixtures reais, erro de transporte sanitizado sem URL/query assinada).
- `service` com teste de tags JSON: `Type` sempre presente e `id`/`mime_type`/`filename`/`url`/`size_bytes` com `omitempty`; sem anexos o campo não aparece; `Data` nunca serializa; `MessageID`/`AttachmentIssues` não serializam; JSON texto-only idêntico byte a byte.
