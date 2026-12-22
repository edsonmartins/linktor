# Fundação dos helpers de mídia inline (E0) — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Adicionar, sem alterar comportamento existente, os quatro helpers privados de mídia inline
(`resolveInlineMIME`, `inlineDataURL`, `inlineAudioFormat`, `inlineFilename`) em
`internal/adapters/ai/openai/inline_media.go`, com testes unitários em
`internal/adapters/ai/openai/inline_media_test.go`, prontos para consumo pelas ondas E1/E2.

**Architecture:** Um único arquivo novo de produção (`inline_media.go`, `package openai`) expõe
somente funções privadas puras (sem rede, sem egresso, sem mutação, sem retorno de erro) que compõem
os primitivos já existentes de `internal/media` (`NormalizeMIME`, `DetectMIME`, `SafeFilename`,
`ExtensionForMIME`) e o tipo `service.MediaAttachment`. Um único arquivo novo de testes
(`inline_media_test.go`, `package openai`) fixa o contrato em quatro testes de tabela com os nomes
exatos exigidos pela spec. Nenhum arquivo pré-existente é tocado.

**Tech Stack:** Go 1.26.0 (`go.mod:3`), biblioteca padrão (`encoding/base64`, `strings`),
`github.com/msgfy/linktor/internal/media`, `github.com/msgfy/linktor/internal/application/service`,
`github.com/stretchr/testify/assert`.

Issue: https://github.com/LeonardoDiasRR/linktor/issues/35
Spec de origem: `docs/superpowers/2026-12-21-122004-ai-inline-media-e0-fundacao/spec-e0-fundacao.md`
Branch/worktree: `feat/issue-35-e0-fundacao-inline`

## Global Constraints

- **Escopo de arquivos (matriz de propriedade — E0):** criar SOMENTE
  `internal/adapters/ai/openai/inline_media.go` e
  `internal/adapters/ai/openai/inline_media_test.go`. Nenhum arquivo pré-existente pode ser alterado
  (nem `input_chat.go`, `input_responses.go`, `input_media.go`, `custom_types.go`, testes existentes,
  nem qualquer arquivo de `internal/media`); nenhuma dependência nova no `go.mod`.
- **Assinaturas exatas (privadas, `package openai`):**
  ```go
  func resolveInlineMIME(att service.MediaAttachment, data []byte) string
  func inlineDataURL(mimeType string, data []byte) string
  func inlineAudioFormat(mimeType string) string
  func inlineFilename(att service.MediaAttachment, mimeType string) string
  ```
- **Helpers puros:** sem rede/egresso (`net/http`, `internal/egress` proibidos), sem mutação do
  `MediaAttachment` (recebido por valor), sem relógio/estado global. Nunca devolvem erro nem recusam
  um anexo (todos os caminhos têm valor de retorno definido).
- **Regras da spec (resumo vinculante):**
  1. `resolveInlineMIME`: normaliza `att.MimeType` com `media.NormalizeMIME`; declarado não vazio
     vence e é devolvido normalizado (inclusive `application/octet-stream` ou fora de whitelist);
     declarado vazio tenta `media.DetectMIME(data)` e devolve o detectado normalizado; indetectável →
     `application/octet-stream`.
  2. `inlineDataURL`: normaliza `mimeType`; vazio → `application/octet-stream`; devolve
     `data:<mime>;base64,<base64 padrão canônico>` com padding e sem quebras de linha.
  3. `inlineAudioFormat`: normaliza o MIME; `audio/wav` (alias `audio/x-wav`) → `wav`;
     `audio/mpeg` (alias `audio/mp3`) → `mp3`; demais `audio/<subtipo>` → `<subtipo>`;
     qualquer outro valor → `bin`.
  4. `inlineFilename`: `media.SafeFilename(att.Filename)` quando houver nome utilizável; senão
     `"document" + media.ExtensionForMIME(mimeType)`.
- **TDD:** a task de teste vem primeiro e é o entregável RED (build falha com helpers indefinidos);
  a task de implementação depende dela e entrega GREEN. O controller commita apenas o arquivo da
  task, após aprovação, atualizando o code graph antes de cada commit (`AGENTS.md`). Implementers
  não fazem commit.
- **Nomes de teste fixos:** `TestInlineMediaMIME`, `TestInlineMediaDataURL`,
  `TestInlineMediaAudioFormat`, `TestInlineMediaFilename` (gate:
  `go test ./internal/adapters/ai/openai -run '^TestInlineMedia(MIME|DataURL|AudioFormat|Filename)$' -count=1`).
- **Lint:** sem novos avisos em relação à base, medidos pelo gate verificado descrito na seção
  "Procedimento de lint" (binário isolado v2.16.0 + config v2 espelho do `.golangci.yml` + cópia
  LF do HEAD + `--new-from-rev`), executado SOMENTE após o commit da Task 2 e na verificação final
  da Task 3 (o commit RED da Task 1 não typecheca por construção). O binário global
  `golangci-lint` v2.10.1 é incompatível com o Go 1.27.4 do ambiente (typechecking falha em
  qualquer pacote) e NÃO deve ser usado. Imports no estilo imposto pelo gate (`goimports` com
  `local-prefixes: github.com/msgfy/linktor`): grupo 1 stdlib; grupo 2 terceiros (ex.:
  `github.com/stretchr/testify/...`); grupo 3 LOCAL `github.com/msgfy/linktor/...` por último;
  grupos separados por linha em branco e ordem alfabética dentro de cada grupo.
- **Estilo de teste:** `package openai`, testify `assert` (e `require` se necessário), `t.Run` por
  caso, nomes de caso em snake_case ASCII, fixtures locais à função de teste (sem novos símbolos de
  pacote que possam colidir com testes existentes).

### Procedimento de lint (gate verificado — controller-only)

> **Nota do controller (2026-12-21, decisão `dev-senior` em consulta registrada):** o binário
> global `golangci-lint` v2.10.1 não typecheca este ambiente (Go 1.27.4):
> `export data version 5 is greater than maximum supported version 2` em qualquer pacote. O gate
> usa instalação isolada **v2.16.0** (x/tools v0.53.0) + config v2 espelho do `.golangci.yml` +
> cópia LF do HEAD commitado + `--new-from-rev`. O `.golangci.yml` do repo e o binário global
> NÃO são alterados.

Artefatos (fora do repo):

- Binário: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\golintbin\golangci-lint.exe`
  (v2.16.0; se reinstalar, fixar `@v2.16.0`).
- Config: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\linktor-golangci-v2.yml`
  (version "2"; espelha o `.golangci.yml`: errcheck, govet+shadow, ineffassign, staticcheck,
  unused, misspell, unconvert, bodyclose, nilerr, nilnil, noctx, prealloc, predeclared,
  whitespace; formatters gofmt+goimports com `local-prefixes: github.com/msgfy/linktor`;
  exclusões `_test.go` (errcheck, govet) e `internal/grpc/gen/`; `relative-path-mode: gomod`).

Gate (executado no worktree da spec SOMENTE após o commit da Task 2 — GREEN, helpers definidos e
pacote typecheckando — e na verificação final da Task 3; não roda após o commit RED da Task 1,
cujos `undefined: resolveInlineMIME` etc. falhariam por construção no typechecking do lint):

```powershell
$tmp = "$env:LOCALAPPDATA\Temp\opencode"
$cfg = "$tmp\linktor-golangci-v2.yml"
$lint = "$tmp\golintbin\golangci-lint.exe"
$repo = (git rev-parse --show-toplevel)
$head = (git rev-parse HEAD)
$base = (git merge-base feat/issue-35-inline-media HEAD)   # base efetiva da spec
$check = Join-Path $tmp ("linktor-lint-" + [guid]::NewGuid())
git clone --quiet --no-checkout --no-hardlinks "$repo" "$check"
git -C $check -c core.autocrlf=false checkout --quiet --detach $head
Push-Location $check
try { & $lint run --config $cfg --new-from-rev $base ./internal/adapters/ai/openai/... }
finally { Pop-Location }
Remove-Item -LiteralPath $check -Recurse -Force
```

Expected: exit 0 (`0 issues.`). Aviso novo real (exit != 0 por finding) → corrigir o código; o
fallback CI-equivalente só é admitido por falha de infraestrutura do toolchain (nunca por
finding) e deve ser documentado no PR.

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

// internal/media/mime.go
func NormalizeMIME(m string) string
func ExtensionForMIME(mimeType string) string
func DetectMIME(data []byte) (string, bool)

// internal/media/filename.go
func SafeFilename(name string) string
```

### Assumptions e divergências spec × código real (resolvidas)

1. **`media.ResolveInlineMIME` NÃO é usado por `resolveInlineMIME`.** O código real
   (`internal/media/mime.go:88-98`) rejeita bytes indetectáveis (`return "", false`) e trata
   `application/octet-stream` declarado como ausente (cai para o detectado). A spec E0 exige o
   contrário: nunca recusar, declarado não vazio vence sempre (inclusive
   `application/octet-stream`) e indetectável com declarado vazio devolve
   `application/octet-stream`. Decisão: compor `media.NormalizeMIME` + `media.DetectMIME`
   diretamente, exatamente como a spec descreve; os testes fixam a divergência (declarado
   `application/octet-stream` com bytes PDF → `application/octet-stream`; bytes indetectáveis →
   `application/octet-stream`).
2. **`media.NormalizeMIME` real:** `ToLower` + `TrimSpace`, corta em `;`, mapeia
   `audio/mp3`→`audio/mpeg`, `audio/x-wav`→`audio/wav`, `image/jpg`→`image/jpeg` (`mime.go:12-27`).
   Os casos de caixa/parâmetros/aliases do plano usam esses aliases reais.
3. **`media.DetectMIME` real:** vazio → `("", false)`; `application/octet-stream` → `("", false)`;
   devolve MIME já normalizado; WebM é refinado por faixas. Fixtures confirmadas no repositório:
   PNG `\x89PNG\r\n\x1a\npngdata` (`media/mime_test.go:23`), WAV
   `RIFF\x24\x00\x00\x00WAVEfmt data` (`media/dataurl_test.go:52`; `magic.Wav` exige `RIFF` + `WAVE`
   com >12 bytes), PDF `%PDF-1.4\n...` (`media/mime_test.go:62`), ZIP `PK\x03\x04...`
   (`magic.Zip` do `mimetype v1.4.2` aceita a assinatura de 4 bytes) e zeros `make([]byte, 32)`
   indetectáveis (`media/mime_test.go:21`).
4. **`media.SafeFilename` real:** retorna `""` quando nada utilizável resta; substitui controles,
   `"`, `'`, `\`, `/`, `;` por `_`; faz trim de espaços/pontos; limita a 120 runas
   (`filename.go`). **`media.ExtensionForMIME` real:** `application/pdf`→`.pdf`,
   `application/octet-stream`/desconhecido/`""`→`.bin`; normaliza o MIME internamente
   (`mime.go:30-63`). Fallbacks `document.pdf`/`document.bin` saem diretamente dessa composição.
5. **Assumption (ponto não listado na spec):** `inlineAudioFormat("audio/")` (prefixo `audio/` sem
   subtipo) → `"bin"`, para nunca devolver string vazia e respeitar "qualquer outro valor → `bin`".
   `inlineFilename` não renormaliza `mimeType` porque `ExtensionForMIME` já normaliza.
6. **Base64:** `base64.StdEncoding.EncodeToString` (alfabeto padrão, padding `=`, nunca insere
   quebras de linha). Payload de 62 bytes usado no teste:
   `"0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"` → base64 de 84 caracteres
   terminado em `=`.
7. **Task 3 sem arquivo:** task de verificação sem diff (mesma exceção documentada no plano F0); o
   único commit além dos dois arquivos novos é o próprio plano aprovado
   (`plano-e0-fundacao.md`), commitado pelo controller na etapa de plano.
8. **Nomes de caso:** `declarado_caixa_parameters`, `wav_caixa_parameters` e `sanitiza_controls`
   (renomeados para inglês para passar no gate `misspell`, locale US — decisão do gate, 2026-12-21).

### Cobertura da spec (requisitos 1–5 e critérios de aceite)

| Requisito / critério | Task(s) | Teste |
|---|---|---|
| 1. `resolveInlineMIME` (caixa/params/aliases, fora de whitelist, declarado vence, detecção PNG/WAV/PDF/zip, indetectável → octet-stream) | 2 | `TestInlineMediaMIME` (Task 1) |
| 2. `inlineDataURL` (exato, padding 62 bytes, MIME vazio, sem quebras de linha) | 2 | `TestInlineMediaDataURL` (Task 1) |
| 3. `inlineAudioFormat` (matriz wav/x-wav/mpeg/mp3/ogg/opus/mp4/webm/`Audio/Wav; codecs=PCM`/vazio/octet-stream/fora de audio) | 2 | `TestInlineMediaAudioFormat` (Task 1) |
| 4. `inlineFilename` (sanitizado, fallback `document.pdf`/`document.bin`, sem vazamento de path/aspas) | 2 | `TestInlineMediaFilename` (Task 1) |
| 5. pureza: sem rede/egresso, sem mutação, sem erro/recusa | 2 | assinaturas + revisão; helpers sem `net/http`/`egress` e por valor |
| Critério: nenhum arquivo pré-existente alterado | 3 | checagem `git diff --name-status` |
| Critério: gate de testes e lint | 2, 3 | comandos exatos |

---

## Phase 1: Nível 1 do grafo — contrato de testes (RED)

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched immediately.

### Task 1: Testes unitários dos helpers inline (`inline_media_test.go`)

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/openai/inline_media_test.go` — único arquivo desta task.

**Critério de aceite:** o arquivo existe com os quatro testes de nomes exatos
(`TestInlineMediaMIME`, `TestInlineMediaDataURL`, `TestInlineMediaAudioFormat`,
`TestInlineMediaFilename`), cobre todos os casos dos critérios de aceite da spec, e o comando de
verificação falha em build por helpers indefinidos (RED), sem erro de sintaxe ou de import.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestInlineMedia(MIME|DataURL|AudioFormat|Filename)$' -count=1`
— Expected: FAIL no build do pacote de teste com `undefined: resolveInlineMIME`, `undefined: inlineDataURL`, `undefined: inlineAudioFormat`, `undefined: inlineFilename` (a Task 2 define os quatro).

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita apenas `internal/adapters/ai/openai/inline_media_test.go` após o report do implementer e a aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit).

**Interfaces:**
- Consumes: contrato da spec (assinaturas exatas dos quatro helpers que a Task 2 implementa); `service.MediaAttachment` (`internal/application/service/ai_provider.go:18`); `github.com/stretchr/testify/assert`.
- Produces: os testes `TestInlineMediaMIME`, `TestInlineMediaDataURL`, `TestInlineMediaAudioFormat`, `TestInlineMediaFilename` (únicos símbolos de pacote novos, sem colisão), que a Task 2 e a Task 3 executam.

- [ ] **Step 1: Criar `internal/adapters/ai/openai/inline_media_test.go` com o código completo**

```go
package openai

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/msgfy/linktor/internal/application/service"
)

func TestInlineMediaMIME(t *testing.T) {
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
			assert.Equal(t, tc.want, resolveInlineMIME(tc.att, tc.data))
		})
	}
}

func TestInlineMediaDataURL(t *testing.T) {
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
			got := inlineDataURL(tc.mimeType, tc.data)
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, "\n", "base64 padrão não pode ter quebras de linha")
			assert.NotContains(t, got, "\r", "base64 padrão não pode ter quebras de linha")
		})
	}
}

func TestInlineMediaAudioFormat(t *testing.T) {
	cases := []struct {
		name     string
		mimeType string
		want     string
	}{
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
			assert.Equal(t, tc.want, inlineAudioFormat(tc.mimeType))
		})
	}
}

func TestInlineMediaFilename(t *testing.T) {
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
			got := inlineFilename(tc.att, tc.mimeType)
			assert.Equal(t, tc.want, got)
			for _, bad := range []string{"/", `\`, `"`, "'", "\r", "\n"} {
				assert.NotContains(t, got, bad, "filename não pode conter %q", bad)
			}
		})
	}
}
```

- [ ] **Step 2: Rodar o teste e registrar o baseline RED**

Run: `go test ./internal/adapters/ai/openai -run '^TestInlineMedia(MIME|DataURL|AudioFormat|Filename)$' -count=1`
Expected: FAIL no build do pacote de teste com `undefined: resolveInlineMIME`, `undefined: inlineDataURL`, `undefined: inlineAudioFormat`, `undefined: inlineFilename`. Não deve haver erro de sintaxe, import não usado ou colisão de símbolo.

- [ ] **Step 3: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída do comando e confirmar que apenas `internal/adapters/ai/openai/inline_media_test.go` foi criado.

---

## Phase 2: Nível 2 do grafo — implementação dos helpers (GREEN)

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as Task 1 is approved and committed.

### Task 2: Helpers inline (`inline_media.go`)

**Depends on:** [1] — o teste da Task 1 define o contrato e é o RED desta task.

**Files:**
- Create: `internal/adapters/ai/openai/inline_media.go` — único arquivo desta task.

**Critério de aceite:** os quatro helpers privados existem com as assinaturas exatas, compõem apenas
`media.NormalizeMIME`, `media.DetectMIME`, `media.SafeFilename` e `media.ExtensionForMIME`, não
importam rede/egresso, não mutam o anexo e não devolvem erro; o comando de teste do gate passa
(4 funções, todos os subtests verdes) e o lint do pacote não reporta avisos nos arquivos novos.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestInlineMedia(MIME|DataURL|AudioFormat|Filename)$' -count=1`
— Expected: PASS. O lint formal é gate do controller pós-commit (seção "Procedimento de lint");
o implementer escreve código em estilo gofmt/goimports padrão do pacote.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita apenas `internal/adapters/ai/openai/inline_media.go` após o report do implementer e a aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit).

**Interfaces:**
- Consumes: contrato fixado pela Task 1 (`inline_media_test.go`); `service.MediaAttachment` (`MimeType`, `Filename`); `media.NormalizeMIME`, `media.DetectMIME`, `media.SafeFilename`, `media.ExtensionForMIME`.
- Produces: as funções privadas `resolveInlineMIME(att service.MediaAttachment, data []byte) string`, `inlineDataURL(mimeType string, data []byte) string`, `inlineAudioFormat(mimeType string) string`, `inlineFilename(att service.MediaAttachment, mimeType string) string` (consumidas por E1/E2 e pelo gate da Task 3).

- [ ] **Step 1: Confirmar o baseline RED da Task 1**

Run: `go test ./internal/adapters/ai/openai -run '^TestInlineMedia(MIME|DataURL|AudioFormat|Filename)$' -count=1`
Expected: FAIL no build com os quatro `undefined: ...` (Task 1 já commitada pelo controller).

- [ ] **Step 2: Criar `internal/adapters/ai/openai/inline_media.go` com o código completo**

```go
package openai

import (
	"encoding/base64"
	"strings"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

// inlineOctetStreamMIME é o fallback quando o anexo não declara MIME e os
// bytes não são detectáveis.
const inlineOctetStreamMIME = "application/octet-stream"

// resolveInlineMIME devolve o MIME declarado normalizado quando não vazio,
// inclusive application/octet-stream ou valor fora de whitelist. Declarado
// vazio tenta detectar dos bytes e cai para application/octet-stream. Nunca
// recusa o anexo.
func resolveInlineMIME(att service.MediaAttachment, data []byte) string {
	if declared := media.NormalizeMIME(att.MimeType); declared != "" {
		return declared
	}
	if detected, ok := media.DetectMIME(data); ok {
		return detected
	}
	return inlineOctetStreamMIME
}

// inlineDataURL monta o data URL com base64 padrão canônico (sem quebras de
// linha); MIME normalizado vazio cai para application/octet-stream.
func inlineDataURL(mimeType string, data []byte) string {
	mimeType = media.NormalizeMIME(mimeType)
	if mimeType == "" {
		mimeType = inlineOctetStreamMIME
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// inlineAudioFormat mapeia o MIME para o campo format do input_audio do Chat
// Completions: wav/mp3 canônicos colapsam, outros audio/<subtipo> preservam o
// subtipo e qualquer outro valor vira "bin".
func inlineAudioFormat(mimeType string) string {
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

// inlineFilename devolve o filename sanitizado; sem nome utilizável usa
// "document" mais a extensão derivada do MIME.
func inlineFilename(att service.MediaAttachment, mimeType string) string {
	if name := media.SafeFilename(att.Filename); name != "" {
		return name
	}
	return "document" + media.ExtensionForMIME(mimeType)
}
```

- [ ] **Step 3: Rodar o gate de testes e confirmar GREEN**

Run: `go test ./internal/adapters/ai/openai -run '^TestInlineMedia(MIME|DataURL|AudioFormat|Filename)$' -count=1`
Expected: PASS (todos os subtests de `TestInlineMediaMIME`, `TestInlineMediaDataURL`, `TestInlineMediaAudioFormat` e `TestInlineMediaFilename`).

- [ ] **Step 4: Lint — gate do controller (pós-commit)**

O lint formal é executado pelo controller após o commit, pela seção "Procedimento de lint"
(cópia LF do HEAD + binário isolado v2.16.0 + config v2 + `--new-from-rev`). O implementer não
executa lint (o binário global é incompatível com o ambiente); escreve o código em estilo
gofmt/goimports padrão do pacote.

- [ ] **Step 5: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída dos comandos e confirmar que apenas `internal/adapters/ai/openai/inline_media.go` foi criado nesta task.

---

## Phase 3: Nível 3 do grafo — gate final da spec e conformidade de escopo

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as Task 2 is approved and committed.

### Task 3: Gate final da E0 e conformidade com a matriz de propriedade

**Depends on:** [2]

**Files:**
- Nenhum arquivo (task de verificação sem diff; exceção do contrato apenas para gates de verificação, como no plano F0). Não commitar.

**Critério de aceite:** o gate de testes da spec passa, o lint do pacote não tem novos avisos, as
quatro assinaturas existem exatamente, e o diff da branch contra a base contém apenas o plano
aprovado e os dois arquivos novos (nenhum `M`, `D` ou `R` em arquivo pré-existente; nenhuma alteração
fora do escopo pendente no worktree).

**Verify:** os comandos dos Steps 1–4 abaixo, no worktree da branch `feat/issue-35-e0-fundacao-inline` — Expected: teste PASS, lint exit 0 sem avisos nos arquivos novos, `git diff --name-status` listando somente o plano e os dois arquivos novos, filtro de modificados/deletados/renomeados vazio, `git status --porcelain` vazio e quatro assinaturas encontradas.

**Commit (controller only):** sem commit (verificação sem diff). Registrar no relatório do controller as saídas dos comandos.

**Interfaces:**
- Consumes: `internal/adapters/ai/openai/inline_media.go` e `inline_media_test.go` commitados nas Tasks 1–2; plano aprovado `docs/superpowers/2026-12-21-122004-ai-inline-media-e0-fundacao/plano-e0-fundacao.md`.
- Produces: evidência do gate final da spec E0 (testes, lint, assinaturas e matriz de propriedade) para o PR da branch.

- [ ] **Step 1: Rodar o gate de testes exato da spec**

Run: `go test ./internal/adapters/ai/openai -run '^TestInlineMedia(MIME|DataURL|AudioFormat|Filename)$' -count=1`
Expected: PASS.

- [ ] **Step 2: Rodar o gate de lint**

Run: procedimento da seção "Procedimento de lint" (cópia LF do HEAD + binário isolado v2.16.0 +
config v2 + `--new-from-rev <merge-base com a base efetiva>`), no worktree da branch.
Expected: exit 0, sem novos avisos (incluindo `unused`); nenhuma ocorrência apontando
`inline_media.go` ou `inline_media_test.go`.

- [ ] **Step 3: Conferir assinaturas e conformidade com a matriz de propriedade**

Run:

```powershell
git grep -n -E '^func (resolveInlineMIME|inlineDataURL|inlineAudioFormat|inlineFilename)\(' HEAD -- internal/adapters/ai/openai/inline_media.go
$base = (git merge-base HEAD feat/issue-35-inline-media).Trim()
git diff --name-status $base HEAD
git diff --name-status $base HEAD --diff-filter=MDR
git status --porcelain
```

Expected:
- quatro linhas `func ...` com as assinaturas exatas da spec;
- `git diff --name-status $base HEAD` lista somente:
  - `A docs/superpowers/2026-12-21-122004-ai-inline-media-e0-fundacao/plano-e0-fundacao.md`
  - `A internal/adapters/ai/openai/inline_media.go`
  - `A internal/adapters/ai/openai/inline_media_test.go`
- `git diff --name-status $base HEAD --diff-filter=MDR` vazio (nenhum arquivo pré-existente alterado, deletado ou renomeado);
- `git status --porcelain` vazio. Se aparecerem os não rastreados pré-existentes `web/admin/AGENTS.md`/`web/admin/CLAUDE.md`, eles ficam fora do escopo e não entram em nenhum commit.

- [ ] **Step 4: Reportar o resultado do gate final (sem commit)**
