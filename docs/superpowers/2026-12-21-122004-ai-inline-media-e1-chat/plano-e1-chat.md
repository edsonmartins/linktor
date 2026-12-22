# Chat Completions com envio inline de todas as mídias (E1) — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** No caminho `CustomEndpoint == true` com estilo Chat Completions, baixar todo anexo e
enviá-lo inline (data URL ou base64 conforme a parte), sem nenhuma recusa local por tipo ou MIME,
reutilizando os helpers da E0.

**Architecture:** `mapChatAttachment` passa a chamar `fetchAttachmentMedia` uma única vez para
toda parte, resolver o MIME com `resolveInlineMIME` e despachar por `inputKind`: `"image"` monta
`image_url` com data URL, `"audio"` monta `input_audio` com base64 padrão puro e `format` de
`inlineAudioFormat`, e qualquer outro valor monta `file` com data URL e `inlineFilename`. A
função `chatAudioFormat`, as recusas por tipo/MIME e o ramo `unsupported_type` são removidos.
Os testes focados da spec (`TestV6ChatInput` e `TestV6CompleteChat`) são reescritos primeiro (RED)
e a implementação única de `input_chat.go` fecha ambos (GREEN).

**Tech Stack:** Go 1.26.0 (`go.mod:3`, toolchain local Go 1.27.4), biblioteca padrão
(`context`, `encoding/base64`), helpers da E0 em `internal/adapters/ai/openai/inline_media.go`,
`internal/media` (`MaxMediaBytes`), `github.com/stretchr/testify/assert` e `require`.

Issue: https://github.com/LeonardoDiasRR/linktor/issues/35
Spec de origem: `docs/superpowers/2026-12-21-122004-ai-inline-media-e1-chat/spec-e1-chat.md`
Plano orquestrador: `docs/superpowers/2026-12-21-122003-inline-media-orchestrator/plano-orquestrador.md`
Branch/worktree: `feat/issue-35-e1-chat-inline` (base efetiva: `feat/issue-35-inline-media`, já com a E0 mergeada em `853ecdd`)

## Global Constraints

- **Propriedade de arquivos (rígida):** alterar SOMENTE
  `internal/adapters/ai/openai/input_chat.go`,
  `internal/adapters/ai/openai/input_chat_test.go` e
  `internal/adapters/ai/openai/complete_chat_test.go`. NÃO tocar `input_responses.go`,
  `custom_types.go`, `input_media.go`, `request_body.go`, `complete_chat.go`, `retry.go`, nem os
  testes compartilhados `request_body_test.go`, `custom_wire_test.go`, `custom_retry_test.go`
  (pertencem à E2/E3). Nenhum arquivo fora do worktree. Nenhuma dependência nova no `go.mod`.
- **Gate da spec:** `go test ./internal/adapters/ai/openai -run '^(TestV6ChatInput|TestV6CompleteChat)$' -count=1` verde.
- **Nota visível — suíte compartilhada vermelha por desenho:** a suíte completa do pacote
  (`go test ./internal/adapters/ai/openai` sem `-run`) PODE e DEVE permanecer vermelha nesta
  branch até a E3. `request_body_test.go` e `custom_retry_test.go` ainda esperam imagem Chat por
  URL sem GET e o vocabulário `unsupported_*` (E3 atualiza). Não perseguir esses testes nesta
  branch e não rodar o pacote inteiro sem `-run` (os testes antigos podem tentar baixar URLs
  fictícias). O gate é exclusivamente o comando focado acima.
- **Contrato inline (spec):** toda parte baixa via `fetchAttachmentMedia`, mantendo URL válida,
  `SizeBytes` declarado contra teto/saldo antes do GET, política de egresso, `empty_download`,
  saldo agregado de 64 MiB e débito dos bytes reais; MIME via `resolveInlineMIME`;
  imagem `image_url.url` data URL; áudio `input_audio.data` base64 padrão puro + `format` =
  `inlineAudioFormat(mime)`; arquivo `file.file_data` data URL + `filename` =
  `inlineFilename(att, mime)`; `cost = len(data)` para toda parte aceita; remover
  `chatAudioFormat`, as recusas por PDF/MIME não wav/mp3 e o ramo `unsupported_type`; nenhuma
  referência nova a `degradeUnsupportedType`/`degradeUnsupportedMIME` nos arquivos da E1;
  nenhuma URL do Linktor (`att.URL`) no corpo; comentários de `input_chat.go` descrevem o
  contrato inline (sem "imagem por URL", "somente PDF", "wav/mp3 only").
- **TDD:** Tasks 1 e 2 são testes (arquivos independentes, cada uma RED contra a implementação
  atual); Task 3 é a implementação única que torna ambas verdes; Task 4 é o gate final sem
  arquivo. O controller commita apenas o arquivo da task, após aprovação do `revisor-pleno`,
  rodando `code-review-graph update` (ou `build`) antes de cada commit (`AGENTS.md`).
  Implementers não fazem commit e não rodam lint.
- **Lint:** sem novos avisos em relação à base, medidos pelo gate verificado na seção
  "Procedimento de lint" (binário isolado v2.16.0 + config v2 espelho do `.golangci.yml` + cópia
  LF do HEAD commitado + `--new-from-rev` com base `feat/issue-35-inline-media`), executado
  SOMENTE após os commits GREEN (Task 3 / Task 4). O binário global `golangci-lint` v2.10.1 é
  incompatível com o Go 1.27.4 do ambiente e NÃO deve ser usado.
- **Lições da E0 aplicadas:** nomes de casos de teste em INGLÊS (gate `misspell` locale US reprova
  `parametros`/`controles` etc.); imports em 3 grupos separados por linha em branco — grupo 1
  stdlib, grupo 2 terceiros (`github.com/stretchr/testify/...`), grupo 3 LOCAL
  `github.com/msgfy/linktor/...` por último (`goimports` com `local-prefixes:
  github.com/msgfy/linktor`) e ordem alfabética dentro de cada grupo; o bloco de imports de
  `complete_chat_test.go` é reordenado para o padrão de 3 grupos na task que edita o arquivo.
- **Sem literais `unsupported_type`/`unsupported_mime`** nos três arquivos da E1 após a mudança
  (inclusive em comentários de teste), para o grep do gate final ficar vazio.
- **Estilo de teste:** `package openai`, testify `assert`/`require`, `t.Run` por caso, fixtures
  locais à função de teste; nenhum símbolo novo fora dos prefixos `v6ci`/`v6cc` já usados nos
  respectivos arquivos.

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

Gate (executado no worktree da spec SOMENTE após o commit GREEN da Task 3 e na verificação final
da Task 4; não roda após os commits RED das Tasks 1–2, que são entregáveis vermelhos por
construção):

```powershell
$tmp = "$env:LOCALAPPDATA\Temp\opencode"
$cfg = "$tmp\linktor-golangci-v2.yml"
$lint = "$tmp\golintbin\golangci-lint.exe"
$repo = (git rev-parse --show-toplevel)
$head = (git rev-parse HEAD)
$base = (git merge-base feat/issue-35-inline-media HEAD)   # base efetiva da spec (pós-E0)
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
finding) e deve ser documentado no PR. O implementer não executa lint; formata apenas com
`gofmt -w` no arquivo da task e mantém os imports em 3 grupos.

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

// internal/adapters/ai/openai/inline_media.go:19-63 (E0, consumidos sem alteração)
func resolveInlineMIME(att service.MediaAttachment, data []byte) string
func inlineDataURL(mimeType string, data []byte) string
func inlineAudioFormat(mimeType string) string
func inlineFilename(att service.MediaAttachment, mimeType string) string

// internal/adapters/ai/openai/input_media.go:45-54
func inputKind(att service.MediaAttachment) string
// image|audio|video|document declarado são preservados; Type vazio deriva de
// media.TypeForMIME(att.MimeType, ""); Type explícito desconhecido (ex.: "sticker") → "".

// internal/adapters/ai/openai/input_media.go:61-79
func (p *Provider) fetchAttachmentMedia(ctx context.Context, att service.MediaAttachment, remaining int) ([]byte, string)
// validMediaURL → degradeInvalidURL sem GET; SizeBytes > 0 && (SizeBytes > MaxMediaBytes ||
// SizeBytes > remaining) → degradeTooLarge sem GET; GET via media.FetchMediaWithPolicy com
// egress.Policy{AllowLocal: p.client.allowLocal}; erro → media.ErrorReason(err)
// (too_large|invalid_url|fetch_failed); len(data)==0 → degradeEmptyDownload;
// len(data) > remaining → degradeTooLarge.

// internal/adapters/ai/openai/custom_types.go:59-95
type customChatPart struct {
	Type       string            `json:"type"`
	Text       string            `json:"text"`
	ImageURL   *customImageURL   `json:"image_url,omitempty"`
	InputAudio *customInputAudio `json:"input_audio,omitempty"`
	File       *customFile       `json:"file,omitempty"`
}
type customImageURL struct{ URL string `json:"url"` }
type customInputAudio struct {
	Data   string `json:"data"`
	Format string `json:"format"`
}
type customFile struct {
	FileData string `json:"file_data"`
	Filename string `json:"filename,omitempty"`
}

// internal/adapters/ai/openai/request_body.go:42-64
// mapMessages: remaining começa em media.MaxMediaBytes; cada anexo chama
// p.mapChatAttachment(ctx, req, att, remaining); sucesso → append(part) + count++ +
// remaining -= cost; falha → nota + logAttachmentDegraded, sem débito.

// internal/adapters/ai/openai/complete_chat.go:23-38 + retry.go:18-50
// completionBodies mapeia uma vez; postWithRetry faz POST /chat/completions e, em 4xx com
// count > 0, reconstrói o corpo texto-only (rebuild) e tenta uma única vez.
```

### Assumptions e divergências spec × código real (resolvidas)

1. **`inputKind` real (conferido):** `Type: "image"`/`"audio"`/`"video"`/`"document"` são
   preservados; `Type` vazio deriva do MIME via `media.TypeForMIME` →
   `storage.AttachmentTypeFromMime` (`image*`→image, `video*`→video, `audio*`→audio, resto →
   document; MIME vazio → `""`); `Type` explícito desconhecido (`"sticker"`) devolve `""` mesmo
   com `MimeType: "image/png"`. Consequência da spec (req. 1): `"document"`, `"video"`, `""` e
   desconhecidos viram parte `file`; o teste fixa `sticker` + `image/png` como `file` (não
   `image_url`).
2. **`fetchAttachmentMedia` já contém todas as pré-condições:** não há perda ao remover de
   `mapChatAttachment` os checks locais `validMediaURL`/`SizeBytes > MaxMediaBytes` do ramo de
   imagem — a checagem de URL inválida, o teto/saldo declarado antes do GET, o egresso
   (`AllowLocal: p.client.allowLocal`), `empty_download` e o saldo real pós-GET continuam
   aplicados em um único ponto, agora para toda parte. `SizeBytes == 0` significa tamanho
   desconhecido: o GET ocorre e o saldo é conferido pelo `len(data)` real (negativo de saldo
   insuficiente faz 1 GET; declarado acima do teto faz 0 GET).
3. **Helpers da E0 (conferidos no código):** `resolveInlineMIME` devolve o MIME declarado
   normalizado quando não vazio (inclusive `image/jpg`→`image/jpeg`, `audio/x-wav`→`audio/wav`,
   `audio/mp3`→`audio/mpeg`, `application/octet-stream`), e com declarado vazio detecta dos
   bytes (`media.DetectMIME`) caindo para `application/octet-stream`. `inlineAudioFormat` colapsa
   `audio/wav`→`wav` e `audio/mpeg`→`mp3`, mantém outros `audio/<subtipo>` (`ogg`, `opus`, ...)
   e devolve `bin` para o resto. `inlineFilename` sanitiza com `media.SafeFilename` ou devolve
   `"document"+media.ExtensionForMIME(mime)` (`document.pdf`, `document.bin`).
   `inlineDataURL` usa `base64.StdEncoding` canônico (sem quebras de linha).
4. **Divergência de fixture (spec × código de teste):** o teste de imagem com alias usa bytes
   PNG com MIME declarado `image/jpg` propositalmente: declarado vence a detecção (contrato E0),
   então o data URL sai `data:image/jpeg;base64,...`; o caso de MIME vazio usa os mesmos bytes
   PNG para provar a detecção `image/png`. O fixture WAV tem `RIFF` + `WAVE` e >12 bytes
   (`magic.Wav`); ZIP usa `PK\x03\x04`; PNG usa a assinatura de 8 bytes; zeros de 32 bytes são
   indetectáveis (confirmados em `internal/media` / E0).
5. **Assinatura preservada:** `mapChatAttachment(ctx, req, att, remaining) (any, int, string)`
   não muda (contrato da spec); o parâmetro `req` permanece sem uso, como já era, e
   `request_body.go:50` continua sendo o único chamador. Nenhuma alteração em `request_body.go`.
6. **`filename` de fallback para não-PDF:** o código antigo fixava `document.pdf` no ramo de
   documento; agora `inlineFilename(att, mime)` gera `document.pdf` para PDF e `document.bin`
   para zip/`application/octet-stream`/desconhecido. O teste fixa `document.bin` no sticker
   opaco sem MIME e sem nome.
7. **Custo e saldo:** `cost` passa a ser `len(data)` também para imagem (antes era 0 por URL);
   `mapMessages` debita `remaining -= cost` sem alteração. O teste do saldo agregado de 64 MiB
   entre múltiplos anexos vive na suíte compartilhada (E3); os testes focados usam
   `balance = media.MaxMediaBytes` e cobrem os negativos de saldo.
8. **`complete_chat_test.go` (spec req. 8):** o `v6ccServer` atual contabiliza todo request como
   POST roteirizado (`calls`/`replies`); a mudança passa a servir `GET /foto.png` com
   `v6ccImagePayload` e contar esses GETs em `mediaGets` (método `mediaCount()`), sem entrar em
   `calls` nem consumir o índice de `replies` — assim os dois POSTs continuam sendo
   `/v1/chat/completions` e o 415/200 segue roteirizado. A URL do anexo passa de const fixa
   (`v6ccImageURL`) para `srv.srv.URL + v6ccMediaPath + "?sig=" + v6ccSignedQuery`, e
   `v6ccImageReq` ganha o parâmetro `mediaURL`; `v6ccProvider` já configura
   `AllowLocalEndpoints: true` (egresso permite loopback). Primeiro POST: data URL
   `data:image/png;base64,` decodificando para `v6ccImagePayload`, sem URL/query/host; retry:
   sem mídia, sem URL/query, sem `data:` e sem `image_url`.
9. **Suíte compartilhada permanece vermelha (confirmado):** `request_body_test.go` (espera
   `image_url` com URL e áudio Chat apenas wav) e `custom_retry_test.go` (espera imagem por URL
   e `unsupported_type` em degradação) são donos da E3. `go test` focado não os executa.
10. **Nomes de caso em inglês e imports em 3 grupos:** todos os `t.Run` dos arquivos reescritos
    usam snake_case em inglês (ex.: `image_inline_declared_alias`, `audio_empty_mime_detects_wav`,
    `unknown_type_sticker_fallback`, `negative_declared_size_above_cap`), evitando os termos que
    o `misspell` US reprova. O bloco de imports de `complete_chat_test.go` é reordenado
    (stdlib / testify / LOCAL) na Task 2.
11. **Sem `unsupported_type`/`unsupported_mime` literais** em `input_chat.go`,
    `input_chat_test.go` e `complete_chat_test.go`; comentários falam em "unsupported-kind or
    unsupported-MIME refusal" para o grep do gate final ficar vazio.

### Cobertura da spec (requisitos 1–8 e critérios de aceite)

| Requisito / critério | Task(s) | Teste / verificação |
|---|---|---|
| 1. classificação por `inputKind` (image, audio, resto → file) | 1, 3 | matriz de `TestV6ChatInput` (inclui `sticker` + `image/png` como `file`) |
| 2. fetch para toda parte (URL válida, SizeBytes, egresso, vazio, saldo, débito real, sem GET nos negativos de URL/teto) | 1, 3 | subtests positivos (GET 1, `used == len`) + `negative_*` |
| 3. MIME via `resolveInlineMIME` e wire por tipo (data URL / base64 puro + format / file + filename) | 1, 3 | asserts de wire exato + decode de data URL/base64 |
| 4. `cost = len(data)` para imagem, áudio e arquivo | 1, 3 | `assert.Equal(t, len(tc.payload), used)` em toda a matriz |
| 5. remover `chatAudioFormat`, recusas por MIME/PDF e ramo `unsupported_type`; sem refs novas a `degradeUnsupported*` | 3, 4 | diff de `input_chat.go` + grep do gate final |
| 6. nenhuma URL do Linktor no corpo | 1, 3 | `assert.NotContains` de `att.URL` nos 3 tipos + asserts de `complete_chat_test` |
| 7. comentários de `input_chat.go` no contrato inline | 3, 4 | revisão + grep de frases antigas |
| 8. `complete_chat_test.go`: fixture servido e baixado 1x, data URL decodifica, retry sem mídia/URL/`data:` | 2, 3 | `TestV6CompleteChat/retry_415_to_200` |
| Critério: gate focado verde | 3, 4 | `go test ./internal/adapters/ai/openai -run '^(TestV6ChatInput|TestV6CompleteChat)$' -count=1` |
| Critério: lint sem novos avisos nos arquivos da spec | 4 | Procedimento de lint com base `feat/issue-35-inline-media` |
| Critério: propriedade de arquivos | 4 | `git diff --name-status` contra a base |

---

## Phase 1: Nível 1 do grafo — contrato de testes (RED)

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched immediately (arquivos distintos, sem símbolos compartilhados).

### Task 1: Reescrever os testes unitários do Chat inline (`input_chat_test.go`)

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/input_chat_test.go` — único arquivo desta task (substituir o conteúdo completo).

**Critério de aceite:** o arquivo existe com `TestV6ChatInput` cobrindo toda a matriz da spec
(imagem com alias `image/jpg`→`image/jpeg` e MIME vazio detectado PNG; áudio wav/x-wav/mpeg/mp3
mantidos + `audio/ogg`/`audio/opus` + MIME vazio detectado WAV; arquivo PDF/zip declarado e
detectado/vídeo/`sticker` como `file` inline com filename sanitizado/fallback; negativos de URL
inválida, download vazio, saldo e `SizeBytes` acima do teto), nomes de casos em inglês, sem
literais `unsupported_type`/`unsupported_mime`, e o comando de verificação falha nas asserções
da implementação atual (RED), sem erro de sintaxe/import.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6ChatInput$' -count=1`
— Expected: FAIL (build OK): imagem falha em `srv.count()`/`used == len`/data URL (código atual
manda `att.URL` sem GET); `audio_ogg`, `audio_opus` e `audio_empty_mime_detects_wav` falham em
`require.NotNil(part)` (código atual recusa por MIME); `zip_*`, `video_type_inline` e
`unknown_type_sticker_*` falham em `require.NotNil(part)` (código atual recusa tipo/não-PDF). Os
negativos já passam porque `fetchAttachmentMedia`/os checks atuais preservam o motivo fechado.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/input_chat_test.go` após o report do implementer e a
aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit).

**Interfaces:**
- Consumes: contrato da spec E1; `service.MediaAttachment`; `media.MaxMediaBytes`;
  `mapChatAttachment(ctx, req, att, remaining) (any, int, string)` (assinatura atual e final);
  constantes fechadas `degradeInvalidURL`, `degradeEmptyDownload`, `degradeTooLarge`
  (`input_media.go`).
- Produces: `TestV6ChatInput` (único símbolo de teste novo); helpers locais `v6ciJSON`,
  `v6ciDataURL`; payloads `v6ciPNGPayload`, `v6ciOGGPayload`, `v6ciOPUSPayload`,
  `v6ciMP4Payload`, `v6ciOpaquePayload` (além dos já existentes `v6ciWAVPayload`,
  `v6ciMP3Payload`, `v6ciPDFPayload`); todos restritos a este arquivo (prefixo `v6ci` sem
  colisão no pacote).

- [ ] **Step 1: Escrever `internal/adapters/ai/openai/input_chat_test.go` com o código completo**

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

// v6ciServer serves one fixed status/body and counts every GET that arrives,
// so the test can prove each attachment performs exactly one GET.
type v6ciServer struct {
	mu   sync.Mutex
	gets int
	srv  *httptest.Server
}

func newV6CIServer(t *testing.T, status int, body []byte) *v6ciServer {
	t.Helper()
	s := &v6ciServer{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.mu.Lock()
			s.gets++
			s.mu.Unlock()
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *v6ciServer) baseURL() string { return s.srv.URL + "/v1/" }

func (s *v6ciServer) url(path string) string { return s.srv.URL + path }

func (s *v6ciServer) host() string { return strings.TrimPrefix(s.srv.URL, "http://") }

func (s *v6ciServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}

func newV6CIProvider(baseURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              "sk-v6ci-credential",
		BaseURL:             baseURL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
	})
}

func v6ciCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// v6ciRequest puts the attachment on the current (last) user message, the only
// place mapMessages maps attachments from.
func v6ciRequest(att service.MediaAttachment) *service.CompletionRequest {
	return &service.CompletionRequest{
		MessageID: "3f2504e0-4f89-11d3-9a0c-0305e82c3828",
		Messages: []service.Message{{
			Role:        "user",
			Content:     "olá",
			Attachments: []service.MediaAttachment{att},
		}},
	}
}

// v6ciJSON marshals a mapped part so assertions stay on the wire shape and can
// also prove the original attachment URL never appears in the body.
func v6ciJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return string(raw)
}

// v6ciPart decodes the mapped part through JSON, so the assertions stay on the
// wire shape and never on the concrete Go type. Chat media parts omit the text
// key; only the text part carries it, always present even empty (Task 1
// contract in custom_types_test.go).
func v6ciPart(t *testing.T, part any) map[string]any {
	t.Helper()
	raw := v6ciJSON(t, part)
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &got), raw)
	return got
}

// v6ciDataURL decodes a standard base64 data URL into its MIME and bytes,
// rejecting line breaks so the wire carries canonical base64.
func v6ciDataURL(t *testing.T, raw string) (string, []byte) {
	t.Helper()
	assert.NotContains(t, raw, "\n", "data URL não pode ter quebras de linha")
	assert.NotContains(t, raw, "\r", "data URL não pode ter quebras de linha")
	prefix, encoded, ok := strings.Cut(raw, ",")
	require.True(t, ok, "data URL deve conter vírgula: %q", raw)
	const scheme = "data:"
	const suffix = ";base64"
	require.True(t, strings.HasPrefix(prefix, scheme), "data URL deve começar com data:: %q", prefix)
	require.True(t, strings.HasSuffix(prefix, suffix), "data URL deve usar base64: %q", prefix)
	data, err := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, err, "data URL deve carregar base64 padrão: %q", raw)
	return strings.TrimSuffix(strings.TrimPrefix(prefix, scheme), suffix), data
}

// TestV6ChatInput pins the Chat inline contract: every attachment kind is
// downloaded once, debited by its real size and sent inline — image as a data
// URL, audio as pure standard base64 with the format from inlineAudioFormat,
// and any other kind as a file data URL with a filename from inlineFilename.
// Local failures keep degrading to a nil part with zero debit and a closed
// reason; no unsupported-kind or unsupported-MIME refusal remains on the send
// path.
func TestV6ChatInput(t *testing.T) {
	balance := media.MaxMediaBytes

	// mapAtt maps one attachment through a provider whose BaseURL points at the
	// test server, so any GET the mapping performs is observable.
	mapAtt := func(t *testing.T, baseURL string, att service.MediaAttachment, left int) (any, int, string) {
		t.Helper()
		p := newV6CIProvider(baseURL)
		return p.mapChatAttachment(v6ciCtx(t), v6ciRequest(att), att, left)
	}

	for _, tc := range []struct {
		name    string
		mime    string
		payload []byte
		want    string
	}{
		{"image_inline_declared_alias", "image/jpg", v6ciPNGPayload, "image/jpeg"},
		{"image_inline_empty_mime_detects_png", "", v6ciPNGPayload, "image/png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newV6CIServer(t, http.StatusOK, tc.payload)
			att := service.MediaAttachment{
				Type:     "image",
				MimeType: tc.mime,
				Filename: "foto.png",
				URL:      srv.url("/foto.png?sig=v6ci_signed_query"),
			}
			part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
			require.NotNil(t, part)
			assert.Empty(t, reason)
			assert.Equal(t, 1, srv.count(), "imagem é baixada uma vez")
			assert.Equal(t, len(tc.payload), used, "inline debita o tamanho real baixado")
			wire := v6ciPart(t, part)
			assert.Equal(t, map[string]any{
				"type":      "image_url",
				"image_url": map[string]any{"url": "data:" + tc.want + ";base64," + base64.StdEncoding.EncodeToString(tc.payload)},
			}, wire, "imagem inline como data URL com o MIME resolvido")
			obj, ok := wire["image_url"].(map[string]any)
			require.True(t, ok, "image_url deve ser objeto no Chat: %v", wire)
			rawURL, ok := obj["url"].(string)
			require.True(t, ok, "image_url.url deve ser string: %v", obj)
			mime, data := v6ciDataURL(t, rawURL)
			assert.Equal(t, tc.want, mime, "MIME resolvido no data URL")
			assert.Equal(t, tc.payload, data, "data URL decodifica para os bytes do GET")
			assert.NotContains(t, v6ciJSON(t, part), att.URL, "a URL do anexo não vai no corpo")
		})
	}

	for _, tc := range []struct {
		name    string
		mime    string
		format  string
		payload []byte
	}{
		{"wav", "audio/wav", "wav", v6ciWAVPayload},
		{"x_wav_alias", "audio/x-wav", "wav", v6ciWAVPayload},
		{"mpeg", "audio/mpeg", "mp3", v6ciMP3Payload},
		{"mp3_alias", "audio/mp3", "mp3", v6ciMP3Payload},
		{"ogg", "audio/ogg", "ogg", v6ciOGGPayload},
		{"opus", "audio/opus", "opus", v6ciOPUSPayload},
		{"empty_mime_detects_wav", "", "wav", v6ciWAVPayload},
	} {
		t.Run("audio_"+tc.name, func(t *testing.T) {
			srv := newV6CIServer(t, http.StatusOK, tc.payload)
			att := service.MediaAttachment{
				Type:     "audio",
				MimeType: tc.mime,
				Filename: "audio.bin",
				URL:      srv.url("/audio"),
			}
			part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
			require.NotNil(t, part)
			assert.Empty(t, reason)
			assert.Equal(t, 1, srv.count(), "áudio é baixado uma vez")
			assert.Equal(t, len(tc.payload), used, "inline debita o tamanho real baixado")
			wire := v6ciPart(t, part)
			assert.Equal(t, map[string]any{
				"type": "input_audio",
				"input_audio": map[string]any{
					"data":   base64.StdEncoding.EncodeToString(tc.payload),
					"format": tc.format,
				},
			}, wire, "áudio inline com format de inlineAudioFormat e base64 padrão puro")
			obj, ok := wire["input_audio"].(map[string]any)
			require.True(t, ok, "input_audio deve ser objeto: %v", wire)
			dataField, ok := obj["data"].(string)
			require.True(t, ok, "input_audio.data deve ser string: %v", obj)
			decoded, err := base64.StdEncoding.DecodeString(dataField)
			require.NoError(t, err, "input_audio.data deve ser base64 padrão puro")
			assert.Equal(t, tc.payload, decoded, "data decodifica para os bytes do GET")
			assert.NotContains(t, v6ciJSON(t, part), att.URL, "a URL do anexo não vai no corpo")
		})
	}

	for _, tc := range []struct {
		name     string
		kind     string
		mime     string
		filename string
		payload  []byte
		wantMIME string
		wantName string
	}{
		{"pdf_sanitized_name", "document", "application/pdf", "rel/a'b.pdf", v6ciPDFPayload, "application/pdf", "rel_a_b.pdf"},
		{"pdf_fallback_name", "document", "application/pdf", "", v6ciPDFPayload, "application/pdf", "document.pdf"},
		{"zip_non_pdf_inline", "document", "application/zip", "arquivo.zip", v6ciZIPPayload, "application/zip", "arquivo.zip"},
		{"zip_empty_mime_detects_zip", "document", "", "arquivo.zip", v6ciZIPPayload, "application/zip", "arquivo.zip"},
		{"video_type_inline", "video", "video/mp4", "clip.mp4", v6ciMP4Payload, "video/mp4", "clip.mp4"},
		{"unknown_type_sticker_file", "sticker", "image/png", "fig/ura.png", v6ciPNGPayload, "image/png", "fig_ura.png"},
		{"unknown_type_sticker_fallback", "sticker", "", "", v6ciOpaquePayload, "application/octet-stream", "document.bin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newV6CIServer(t, http.StatusOK, tc.payload)
			att := service.MediaAttachment{
				Type:     tc.kind,
				MimeType: tc.mime,
				Filename: tc.filename,
				URL:      srv.url("/doc"),
			}
			part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
			require.NotNil(t, part)
			assert.Empty(t, reason)
			assert.Equal(t, 1, srv.count(), "arquivo é baixado uma vez")
			assert.Equal(t, len(tc.payload), used, "inline debita o tamanho real baixado")
			wire := v6ciPart(t, part)
			assert.Equal(t, map[string]any{
				"type": "file",
				"file": map[string]any{
					"file_data": "data:" + tc.wantMIME + ";base64," + base64.StdEncoding.EncodeToString(tc.payload),
					"filename":  tc.wantName,
				},
			}, wire, "arquivo inline como data URL com filename resolvido")
			obj, ok := wire["file"].(map[string]any)
			require.True(t, ok, "file deve ser objeto no Chat: %v", wire)
			rawData, ok := obj["file_data"].(string)
			require.True(t, ok, "file.file_data deve ser string: %v", obj)
			mime, data := v6ciDataURL(t, rawData)
			assert.Equal(t, tc.wantMIME, mime, "MIME resolvido no data URL")
			assert.Equal(t, tc.payload, data, "data URL decodifica para os bytes do GET")
			assert.NotContains(t, v6ciJSON(t, part), att.URL, "a URL do anexo não vai no corpo")
		})
	}

	t.Run("negative_invalid_url", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, v6ciPNGPayload)
		att := service.MediaAttachment{
			Type:     "image",
			MimeType: "image/png",
			Filename: "foto.png",
			URL:      "http://v6ci_user:v6ci_pass@" + srv.host() + "/foto.png",
		}
		part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
		assert.Nil(t, part)
		assert.Zero(t, used)
		assert.Equal(t, degradeInvalidURL, reason)
		assert.Zero(t, srv.count(), "URL com credencial não chega ao servidor")
	})

	t.Run("negative_empty_download", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, nil)
		att := service.MediaAttachment{
			Type:     "audio",
			MimeType: "audio/wav",
			Filename: "audio.wav",
			URL:      srv.url("/audio.wav"),
		}
		part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
		assert.Nil(t, part)
		assert.Zero(t, used)
		assert.Equal(t, degradeEmptyDownload, reason)
		assert.Equal(t, 1, srv.count(), "download vazio vem de um GET com corpo vazio")
	})

	t.Run("negative_over_balance", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, v6ciWAVPayload)
		att := service.MediaAttachment{
			Type:     "audio",
			MimeType: "audio/wav",
			Filename: "audio.wav",
			URL:      srv.url("/audio.wav"),
		}
		part, used, reason := mapAtt(t, srv.baseURL(), att, len(v6ciWAVPayload)-1)
		assert.Nil(t, part, "corpo acima do saldo não produz parte")
		assert.Zero(t, used, "corpo acima do saldo não consome saldo")
		assert.Equal(t, degradeTooLarge, reason)
		assert.Equal(t, 1, srv.count(), "saldo real só é conhecido depois do GET")
	})

	t.Run("negative_declared_size_above_cap", func(t *testing.T) {
		srv := newV6CIServer(t, http.StatusOK, v6ciPNGPayload)
		att := service.MediaAttachment{
			Type:      "image",
			MimeType:  "image/png",
			Filename:  "foto.png",
			URL:       srv.url("/foto.png"),
			SizeBytes: media.MaxMediaBytes + 1,
		}
		part, used, reason := mapAtt(t, srv.baseURL(), att, balance)
		assert.Nil(t, part)
		assert.Zero(t, used)
		assert.Equal(t, degradeTooLarge, reason)
		assert.Zero(t, srv.count(), "SizeBytes acima do teto não faz GET")
	})
}

// Payloads are fetchable bytes; declared MIME wins when present, so only the
// empty-MIME cases depend on byte detection (PNG, WAV, ZIP and opaque zeros).
var (
	v6ciWAVPayload    = []byte("RIFF\x18\x00\x00\x00WAVEv6ci-wav")
	v6ciMP3Payload    = []byte("ID3\x03\x00\x00\x00\x00\x00\x00v6ci-mp3")
	v6ciPDFPayload    = []byte("%PDF-1.4\nv6ci-pdf\n")
	v6ciPNGPayload    = []byte("\x89PNG\r\n\x1a\nv6ci-png")
	v6ciZIPPayload    = []byte("PK\x03\x04v6ci-zip")
	v6ciOGGPayload    = []byte("OggS\x00\x02v6ci-ogg")
	v6ciOPUSPayload   = []byte("OggS\x00\x02OpusHeadv6ci")
	v6ciMP4Payload    = []byte("\x00\x00\x00\x18ftypisomv6ci-mp4")
	v6ciOpaquePayload = make([]byte, 32)
)
```

- [ ] **Step 2: Formatar e conferir imports**

Run: `gofmt -w internal/adapters/ai/openai/input_chat_test.go` (formatação apenas; NÃO rodar lint)
Expected: o arquivo permanece com imports em 3 grupos (stdlib / testify / LOCAL) e nenhum erro
de compilação.

- [ ] **Step 3: Rodar o teste focado e registrar o baseline RED**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6ChatInput$' -count=1`
Expected: FAIL no runtime (build OK), com falhas em `image_inline_declared_alias`,
`image_inline_empty_mime_detects_png`, `audio_ogg`, `audio_opus`,
`audio_empty_mime_detects_wav` e nos casos de arquivo não-PDF/vídeo/sticker; os `negative_*`
passam. Não deve haver erro de sintaxe, import não usado ou colisão de símbolo.

- [ ] **Step 4: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída do comando e confirmar que apenas
`internal/adapters/ai/openai/input_chat_test.go` foi modificado nesta task.

---

### Task 2: Atualizar o teste de execução Chat para imagem inline (`complete_chat_test.go`)

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/complete_chat_test.go` — único arquivo desta task (substituir o conteúdo completo).

**Critério de aceite:** o arquivo existe com o servidor de teste servindo o fixture de imagem em
`GET /foto.png` e contando esses GETs em `mediaGets` (`mediaCount()`), `v6ccImageReq(mediaURL)`,
o primeiro POST de `TestV6CompleteChat/retry_415_to_200` conferindo data URL
`data:image/png;base64,` decodificando para `v6ccImagePayload` e ausência de URL/query/host, o
retry texto-only inalterado e sem URL/query/`data:`/`image_url`, imports em 3 grupos e o comando
de verificação falhando nas asserções da implementação atual (RED), sem erro de compilação.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6CompleteChat$' -count=1`
— Expected: FAIL apenas em `retry_415_to_200`: `mediaCount()` é 0 (código atual não baixa a
imagem) e o `require.True(t, found)` do `strings.Cut(rawURL, ",")` falha porque o primeiro POST
leva a `mediaURL` (não a data URL). Os demais subtests (`empty_no_media_no_new_post`,
`text_only_mixed_with_discard`, `final_http_error_no_echo`) passam.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/complete_chat_test.go` após o report do implementer e a
aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit).

**Interfaces:**
- Consumes: `completeCustomChat(ctx, req, model, maxTokens, temperature, startTime)`;
  `postWithRetry` (fluxo 415 → retry texto-only); `v6ccServer`/`newV6CCServer` já existentes;
  `service.MediaAttachment`; `entity.CustomAPIStyleChatCompletions`.
- Produces: `v6ccServer.mediaGets`/`mediaCount()`, `v6ccMediaPath`, `v6ccImagePayload`,
  `v6ccImageReq(mediaURL string)` e `TestV6CompleteChat` atualizado (todos restritos a este
  arquivo, prefixo `v6cc` sem colisão no pacote).

- [ ] **Step 1: Escrever `internal/adapters/ai/openai/complete_chat_test.go` com o código completo**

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

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
)

const (
	v6ccKey   = "sk-v12-key"
	v6ccModel = "v12-modelo"

	// v6ccRespModel é o modelo devolvido nos corpos 200: diferente do
	// modelo pedido, para provar que a execução propaga o modelo retornado.
	v6ccRespModel = "v12-modelo-resposta"

	// v6ccMediaPath é o caminho do anexo de imagem servido pelo servidor de
	// teste; v6ccSignedQuery é a query assinada que nenhum corpo do POST pode
	// carregar.
	v6ccMediaPath   = "/foto.png"
	v6ccSignedQuery = "v12_signed_query"

	// v6ccOutputImageURL e v6ccOKImageURL são as imagens de resposta por URL.
	v6ccOutputImageURL = "https://cdn.v12.example/gerada.png"
	v6ccOKImageURL     = "https://cdn.v12.example/ok.png"

	// v6ccEchoSecret é a sentinela do corpo do 415: o erro final nunca a
	// ecoa (R9).
	v6ccEchoSecret = "v12-corpo-segredo"

	// v6ccOKBody é o 200 rico após o retry: content string e imagem via
	// message.images (alias pinado na Task 10), usage 3/2/5.
	v6ccOKBody = `{"id":"chatcmpl-v12","object":"chat.completion","created":1,"model":"` + v6ccRespModel + `","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"ola resposta","images":[{"image_url":"` + v6ccOutputImageURL + `","filename":"gerada.png"}]}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`

	// v6ccEmptyBody não tem texto nem mídia: o decoder rejeita a resposta
	// inteira e a execução não pode fazer um novo POST.
	v6ccEmptyBody = `{"model":"` + v6ccRespModel + `","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":""}}],"usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}`

	// v6ccMixedBody é o 200 misto: texto, imagem por URL e áudio com base64
	// inválido. Só mídia conta como candidato: a imagem é 1 e o áudio é 2,
	// logo o descarte é {2, invalid_media} e o texto não é candidato.
	v6ccMixedBody = `{"model":"` + v6ccRespModel + `","choices":[{"finish_reason":"stop","message":{"role":"assistant","content":[` +
		`{"type":"text","text":"ola"},` +
		`{"type":"image_url","image_url":{"url":"` + v6ccOKImageURL + `"},"filename":"ok.png"},` +
		`{"type":"audio","data":"!!not-base64!!"}` +
		`]}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`

	// v6ccFailBody é o corpo do 415 com a sentinela de eco.
	v6ccFailBody = `{"error":{"message":"` + v6ccEchoSecret + `"}}`
)

// v6ccImagePayload é o payload PNG servido no GET do anexo de imagem.
var v6ccImagePayload = []byte("\x89PNG\r\n\x1a\nv6cc-png")

// v6ccCall registra uma requisição POST que chegou ao servidor.
type v6ccCall struct {
	method string
	path   string
	body   string
}

// v6ccReply é uma resposta roteirizada por índice de chegada.
type v6ccReply struct {
	status int
	body   string
}

// v6ccServer responde cada POST com a próxima resposta da lista (a última
// repete), registra os POSTs para o teste contar tentativas e comparar os
// corpos enviados, e serve o anexo de imagem em v6ccMediaPath contando os GETs
// de mídia à parte.
type v6ccServer struct {
	mu        sync.Mutex
	calls     []v6ccCall
	mediaGets int
	replies   []v6ccReply
	srv       *httptest.Server
}

func newV6CCServer(replies ...v6ccReply) *v6ccServer {
	s := &v6ccServer{replies: replies}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == v6ccMediaPath {
			s.mu.Lock()
			s.mediaGets++
			s.mu.Unlock()
			_, _ = w.Write(v6ccImagePayload)
			return
		}
		body, _ := io.ReadAll(r.Body)

		s.mu.Lock()
		index := len(s.calls)
		s.calls = append(s.calls, v6ccCall{method: r.Method, path: r.URL.Path, body: string(body)})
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

func (s *v6ccServer) close() { s.srv.Close() }

func (s *v6ccServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *v6ccServer) mediaCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mediaGets
}

func (s *v6ccServer) all() []v6ccCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]v6ccCall(nil), s.calls...)
}

func v6ccProvider(serverURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              v6ccKey,
		BaseURL:             serverURL + "/v1/",
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
		Timeout:             30 * time.Second,
		CustomAPIStyle:      entity.CustomAPIStyleChatCompletions,
	})
}

func v6ccCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// v6ccTextReq é a entrada textual dos cenários de falha: sem anexos não há
// parte enviada, logo nenhum retry é possível.
func v6ccTextReq() *service.CompletionRequest {
	return &service.CompletionRequest{
		Model:    v6ccModel,
		Messages: []service.Message{{Role: "user", Content: "ola"}},
	}
}

// v6ccImageReq é a entrada com um anexo imagem servido pelo servidor de teste:
// a primeira tentativa baixa a imagem e envia a parte inline, e o 415 autoriza
// o único retry texto-only.
func v6ccImageReq(mediaURL string) *service.CompletionRequest {
	return &service.CompletionRequest{
		Model: v6ccModel,
		Messages: []service.Message{{
			Role:    "user",
			Content: "ola",
			Attachments: []service.MediaAttachment{{
				Type:     "image",
				MimeType: "image/png",
				Filename: "foto.png",
				URL:      mediaURL,
			}},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	}
}

// v6ccWire decodifica o corpo capturado como mapa cru: max_tokens e
// temperatura são conferidos como bytes originais, sem reserializar.
func v6ccWire(t *testing.T, body string) map[string]json.RawMessage {
	t.Helper()
	var wire map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(body), &wire), body)
	return wire
}

// v6ccMessage é uma mensagem do corpo capturado, com o content cru.
type v6ccMessage struct {
	Role    string
	Content json.RawMessage
}

// v6ccMessages decodifica as mensagens (papel + content cru) do corpo.
func v6ccMessages(t *testing.T, body string) []v6ccMessage {
	t.Helper()
	var env struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &env), body)
	msgs := make([]v6ccMessage, 0, len(env.Messages))
	for _, m := range env.Messages {
		msgs = append(msgs, v6ccMessage{Role: m.Role, Content: m.Content})
	}
	return msgs
}

// v6ccFailSingle conduz uma chamada textual contra uma única resposta e exige
// o erro exato e um POST único: corpo falho nunca é refeito. Devolve o erro
// para conferências adicionais.
func v6ccFailSingle(t *testing.T, reply v6ccReply, wantErr string) error {
	t.Helper()
	srv := newV6CCServer(reply)
	defer srv.close()
	p := v6ccProvider(srv.srv.URL)

	_, err := p.completeCustomChat(v6ccCtx(t), v6ccTextReq(), v6ccModel, 3, 0.9, time.Now())
	require.EqualError(t, err, wantErr)
	assert.Equal(t, 1, srv.count(), "falha nunca refaz o POST")
	return err
}

// TestV6CompleteChat fixa a execução da completion custom Chat
// (R3–R6/R9 → A1–A3): POST /v1/chat/completions com max_tokens 3 (sem
// clamp) e temperatura; partes texto+imagem com a imagem inline em data URL
// baixada uma vez; um único retry texto-only com nota em 415 com parte
// enviada, sem URL nem data:; content string e extração de message.images;
// 200 sem conteúdo nem mídia é erro sem novo POST; array misto preserva
// texto/mídia/issue; erro HTTP final com o prefixo "OpenAI completion
// failed: " e sem eco. GREEN: task 27.
func TestV6CompleteChat(t *testing.T) {
	t.Run("retry_415_to_200", func(t *testing.T) {
		srv := newV6CCServer(
			v6ccReply{http.StatusUnsupportedMediaType, v6ccFailBody},
			v6ccReply{http.StatusOK, v6ccOKBody},
		)
		defer srv.close()
		p := v6ccProvider(srv.srv.URL)
		mediaURL := srv.srv.URL + v6ccMediaPath + "?sig=" + v6ccSignedQuery

		start := time.Now()
		resp, err := p.completeCustomChat(v6ccCtx(t), v6ccImageReq(mediaURL), v6ccModel, 3, 0.9, start)
		require.NoError(t, err)
		assert.Equal(t, 1, srv.mediaCount(), "imagem é baixada uma vez")

		calls := srv.all()
		require.Len(t, calls, 2, "415 com parte enviada permite um retry; depois 200")
		for _, call := range calls {
			assert.Equal(t, http.MethodPost, call.method)
			assert.Equal(t, "/v1/chat/completions", call.path)
		}

		// Corpo 1: multimodal. max_tokens=3 sem clamp, temperatura presente
		// e texto antes da parte de imagem inline (data URL).
		wire1 := v6ccWire(t, calls[0].body)
		assert.Equal(t, `"v12-modelo"`, string(wire1["model"]))
		assert.Equal(t, "3", string(wire1["max_tokens"]), "Chat não aplica clamp")
		assert.Equal(t, "0.9", string(wire1["temperature"]))

		msgs1 := v6ccMessages(t, calls[0].body)
		require.Len(t, msgs1, 1)
		assert.Equal(t, "user", msgs1[0].Role)
		content := msgs1[0].Content
		require.NotEmpty(t, content)
		require.Equal(t, byte('['), content[0], "com anexo o content é array de partes")
		var parts []map[string]any
		require.NoError(t, json.Unmarshal(content, &parts))
		require.Len(t, parts, 2, "texto + imagem")
		assert.Equal(t, "text", parts[0]["type"])
		assert.Equal(t, "ola", parts[0]["text"])
		assert.Equal(t, "image_url", parts[1]["type"])
		imageObj, ok := parts[1]["image_url"].(map[string]any)
		require.True(t, ok, "image_url deve ser objeto no Chat: %v", parts[1])
		rawURL, ok := imageObj["url"].(string)
		require.True(t, ok, "image_url.url deve ser string: %v", imageObj)
		prefix, encoded, found := strings.Cut(rawURL, ",")
		require.True(t, found, "data URL deve conter vírgula: %q", rawURL)
		assert.Equal(t, "data:image/png;base64", prefix)
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		require.NoError(t, err, "data URL deve carregar base64 padrão")
		assert.Equal(t, v6ccImagePayload, decoded, "data URL decodifica para o payload do GET")
		assert.False(t, strings.Contains(calls[0].body, mediaURL), "primeiro POST não leva a URL do anexo")
		assert.False(t, strings.Contains(calls[0].body, v6ccSignedQuery), "primeiro POST não leva a query assinada")
		assert.False(t, strings.Contains(calls[0].body, "127.0.0.1"), "primeiro POST não leva a URL do servidor")

		// Corpo 2: retry texto-only com nota por parte retirada, história
		// preservada e sem URL/query assinada do anexo nem data URL.
		wire2 := v6ccWire(t, calls[1].body)
		assert.Equal(t, `"v12-modelo"`, string(wire2["model"]))
		msgs2 := v6ccMessages(t, calls[1].body)
		require.Len(t, msgs2, 1)
		retryContent := msgs2[0].Content
		require.NotEmpty(t, retryContent)
		require.Equal(t, byte('"'), retryContent[0], "retry é texto-only: content string")
		var retryText string
		require.NoError(t, json.Unmarshal(retryContent, &retryText))
		assert.True(t, strings.HasPrefix(retryText, "ola"), "história preservada no retry: %q", retryText)
		assert.NotEqual(t, "ola", retryText, "nota por parte retirada")
		assert.False(t, strings.Contains(calls[1].body, mediaURL), "retry não leva URL do anexo")
		assert.False(t, strings.Contains(calls[1].body, v6ccSignedQuery), "retry não leva query assinada")
		assert.False(t, strings.Contains(calls[1].body, "data:"), "retry texto-only não leva mídia inline")
		assert.False(t, strings.Contains(calls[1].body, "image_url"), "retry texto-only não leva parte de mídia")

		// Mapeamento do 200: content string, imagem via message.images,
		// modelo retornado, usage 3/2/5, finish_reason e latência não
		// negativa.
		assert.Equal(t, "ola resposta", resp.Content)
		assert.Equal(t, v6ccRespModel, resp.Model, "modelo retornado")
		assert.Equal(t, "stop", resp.FinishReason)
		assert.Equal(t, 3, resp.PromptTokens)
		assert.Equal(t, 2, resp.CompTokens)
		assert.Equal(t, 5, resp.TokensUsed)
		assert.GreaterOrEqual(t, resp.LatencyMs, int64(0))
		assert.Equal(t,
			[]service.MediaAttachment{{Type: "image", Filename: "gerada.png", URL: v6ccOutputImageURL}},
			resp.Attachments, "imagem extraída de message.images")
		assert.Empty(t, resp.AttachmentIssues)
	})

	t.Run("empty_no_media_no_new_post", func(t *testing.T) {
		v6ccFailSingle(t,
			v6ccReply{http.StatusOK, v6ccEmptyBody},
			"OpenAI completion failed: invalid custom OpenAI response")
	})

	t.Run("text_only_mixed_with_discard", func(t *testing.T) {
		srv := newV6CCServer(v6ccReply{http.StatusOK, v6ccMixedBody})
		defer srv.close()
		p := v6ccProvider(srv.srv.URL)

		resp, err := p.completeCustomChat(v6ccCtx(t), v6ccTextReq(), v6ccModel, 3, 0.9, time.Now())
		require.NoError(t, err)
		assert.Equal(t, "ola", resp.Content, "texto preservado")
		require.Len(t, resp.Attachments, 1, "a mídia válida sobrevive ao descarte")
		assert.Equal(t,
			service.MediaAttachment{Type: "image", Filename: "ok.png", URL: v6ccOKImageURL},
			resp.Attachments[0])
		assert.Equal(t,
			[]service.OutputAttachmentIssue{{Index: 2, Reason: "invalid_media"}},
			resp.AttachmentIssues, "descarte 1-based contando só candidatos de mídia")
	})

	t.Run("final_http_error_no_echo", func(t *testing.T) {
		// 4xx sem parte enviada não faz retry: o erro final é só do status,
		// com o prefixo "OpenAI completion failed: " e sem eco de corpo,
		// credencial ou URL (R9).
		err := v6ccFailSingle(t,
			v6ccReply{http.StatusUnsupportedMediaType, v6ccFailBody},
			"OpenAI completion failed: API error (415)")
		for _, forbidden := range []string{v6ccEchoSecret, v6ccKey, "127.0.0.1"} {
			assert.NotContains(t, err.Error(), forbidden, "erro sem eco de corpo, credencial ou URL (R9)")
		}
	})
}
```

- [ ] **Step 2: Formatar e conferir imports**

Run: `gofmt -w internal/adapters/ai/openai/complete_chat_test.go` (formatação apenas; NÃO rodar lint)
Expected: o arquivo permanece com imports em 3 grupos (stdlib / testify / LOCAL) e nenhum erro
de compilação.

- [ ] **Step 3: Rodar o teste focado e registrar o baseline RED**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6CompleteChat$' -count=1`
Expected: FAIL apenas em `retry_415_to_200` (mediaCount 0 ≠ 1; primeiro POST sem data URL);
demais subtests passam. Não deve haver erro de sintaxe, import não usado ou colisão de símbolo.

- [ ] **Step 4: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída do comando e confirmar que apenas
`internal/adapters/ai/openai/complete_chat_test.go` foi modificado nesta task.

---

## Phase 2: Nível 2 do grafo — implementação inline (GREEN)

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as Tasks 1 and 2 are approved and committed.

### Task 3: Implementar o envio inline no Chat (`input_chat.go`)

**Depends on:** [1, 2] — os dois arquivos de teste fixam o contrato RED; esta task é a única implementação que fecha os dois.

**Files:**
- Modify: `internal/adapters/ai/openai/input_chat.go` — único arquivo desta task (substituir o conteúdo completo).

**Critério de aceite:** `mapChatAttachment` chama `fetchAttachmentMedia` uma vez para toda parte,
resolve o MIME com `resolveInlineMIME` e monta `image_url` (data URL), `input_audio` (base64
padrão puro + `inlineAudioFormat`) ou `file` (data URL + `inlineFilename`) por `inputKind`, com
`cost = len(data)` e o motivo fechado do fetch em falha; `chatAudioFormat`, `media` import,
recusas por MIME/PDF e o ramo `unsupported_type` removidos; comentários descrevem o contrato
inline; o gate focado combinado passa (GREEN).

**Verify:** `go test ./internal/adapters/ai/openai -run '^(TestV6ChatInput|TestV6CompleteChat)$' -count=1`
— Expected: PASS (todos os subtests de `TestV6ChatInput` e `TestV6CompleteChat`). O lint formal é
gate do controller pós-commit (seção "Procedimento de lint"); o implementer não executa lint.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/input_chat.go` após o report do implementer e a aprovação do
`revisor-pleno` na task (com `code-review-graph update` antes do commit). Em seguida o controller
executa o procedimento de lint (GREEN).

**Interfaces:**
- Consumes: `fetchAttachmentMedia(ctx, att, remaining) ([]byte, string)` e `inputKind(att)`
  (`input_media.go`); `resolveInlineMIME`, `inlineDataURL`, `inlineAudioFormat`, `inlineFilename`
  (`inline_media.go`, E0); `customChatPart`, `customImageURL`, `customInputAudio`, `customFile`
  (`custom_types.go`); `base64.StdEncoding`.
- Produces: `func (p *Provider) mapChatAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string)` com o comportamento inline (assinatura inalterada, consumida por `request_body.go:50`).

- [ ] **Step 1: Confirmar o baseline RED das Tasks 1 e 2**

Run: `go test ./internal/adapters/ai/openai -run '^(TestV6ChatInput|TestV6CompleteChat)$' -count=1`
Expected: FAIL (build OK; falhas de asserção nos casos inline de ambos os testes, Tasks 1 e 2 já
commitadas pelo controller).

- [ ] **Step 2: Escrever `internal/adapters/ai/openai/input_chat.go` com o código completo**

```go
package openai

import (
	"context"
	"encoding/base64"

	"github.com/msgfy/linktor/internal/application/service"
)

// mapChatAttachment maps one input attachment onto its Chat Completions part
// (R4) with inline media: every attachment is downloaded through the endpoint
// egress policy, then image is a data URL in image_url, audio is pure standard
// base64 with the format from inlineAudioFormat, and any other kind
// (document, video, empty or unknown type) is a file data URL with the
// filename from inlineFilename. The MIME is resolved by resolveInlineMIME and
// no attachment URL ever enters the body. It returns the part, the bytes
// debited (the real downloaded size) and the closed degradation reason (empty
// on success). The URL, declared size and egress checks live in
// fetchAttachmentMedia, so a failed fetch debits nothing and remains a closed
// reason; no log is emitted here: the caller logs ai_attachment_degraded once
// per refusal (R9).
func (p *Provider) mapChatAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string) {
	data, reason := p.fetchAttachmentMedia(ctx, att, remaining)
	if reason != "" {
		return nil, 0, reason
	}
	mime := resolveInlineMIME(att, data)
	switch inputKind(att) {
	case "image":
		return customChatPart{
			Type:     "image_url",
			ImageURL: &customImageURL{URL: inlineDataURL(mime, data)},
		}, len(data), ""
	case "audio":
		return customChatPart{
			Type: "input_audio",
			InputAudio: &customInputAudio{
				Data:   base64.StdEncoding.EncodeToString(data),
				Format: inlineAudioFormat(mime),
			},
		}, len(data), ""
	default:
		return customChatPart{
			Type: "file",
			File: &customFile{
				FileData: inlineDataURL(mime, data),
				Filename: inlineFilename(att, mime),
			},
		}, len(data), ""
	}
}
```

- [ ] **Step 3: Formatar e rodar o gate focado combinado**

Run: `gofmt -w internal/adapters/ai/openai/input_chat.go` (formatação apenas; NÃO rodar lint)
Run: `go test ./internal/adapters/ai/openai -run '^(TestV6ChatInput|TestV6CompleteChat)$' -count=1`
Expected: PASS (todos os subtests verdes; `chatAudioFormat` ausente e sem referência a
`degradeUnsupportedType`/`degradeUnsupportedMIME` no arquivo).

- [ ] **Step 4: Lint — gate do controller (pós-commit)**

O lint formal é executado pelo controller após o commit, pela seção "Procedimento de lint"
(cópia LF do HEAD + binário isolado v2.16.0 + config v2 + `--new-from-rev` com base
`feat/issue-35-inline-media`). O implementer não executa lint; escreve o código em estilo
gofmt/goimports padrão do pacote.

- [ ] **Step 5: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída dos comandos e confirmar que apenas
`internal/adapters/ai/openai/input_chat.go` foi modificado nesta task, sem novos símbolos além
da remoção de `chatAudioFormat`.

---

## Phase 3: Nível 3 do grafo — gate final da spec e conformidade de escopo

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as Task 3 is approved and committed.

### Task 4: Gate final da E1 e conformidade com a matriz de propriedade

**Depends on:** [3]

**Files:**
- Nenhum arquivo (task de verificação sem diff; exceção do contrato para gates de verificação, como no plano E0). Não commitar.

**Critério de aceite:** o gate de testes focado da spec passa; o lint do pacote não tem novos
avisos; `input_chat.go` não contém `chatAudioFormat` nem `degradeUnsupportedType`/
`degradeUnsupportedMIME`; os três arquivos da E1 não contêm literais `unsupported_type`/
`unsupported_mime`; o diff contra a base (`feat/issue-35-inline-media`) contém apenas o plano
aprovado e os três arquivos da spec; worktree limpo.

**Verify:** os comandos dos Steps 1–4 abaixo, no worktree da branch `feat/issue-35-e1-chat-inline`
— Expected: teste PASS, lint exit 0 (`0 issues.`) no Step 2 executado pelo controller, diff
listando somente os quatro caminhos esperados, greps vazios e `git status --porcelain` vazio.

**Commit (controller only):** sem commit (verificação sem diff). Registrar no relatório do
controller as saídas dos comandos.

**Interfaces:**
- Consumes: `input_chat.go`, `input_chat_test.go` e `complete_chat_test.go` commitados nas Tasks 1–3; plano aprovado `docs/superpowers/2026-12-21-122004-ai-inline-media-e1-chat/plano-e1-chat.md`.
- Produces: evidência do gate final da spec E1 (testes focados, lint e matriz de propriedade) para o PR da branch.

- [ ] **Step 1: Rodar o gate de testes exato da spec**

Run: `go test ./internal/adapters/ai/openai -run '^(TestV6ChatInput|TestV6CompleteChat)$' -count=1`
Expected: PASS. (Nota: a suíte completa do pacote continua vermelha por desenho até a E3; não
rodar `go test ./internal/adapters/ai/openai` sem `-run` nesta branch.)

- [ ] **Step 2: Gate de lint — executado pelo controller (o implementer apenas registra a evidência)**

Controller only: executar o procedimento da seção "Procedimento de lint" (cópia LF do HEAD +
binário isolado v2.16.0 + config v2 + `--new-from-rev <git merge-base
feat/issue-35-inline-media HEAD>`), no worktree da branch. O implementer da Task 4 não executa
lint: registra no relatório a evidência recebida do controller (exit 0 / `0 issues.`).
Expected: exit 0 (`0 issues.`), sem novos avisos (incluindo `unused`, `misspell` e formatters
`gofmt`/`goimports`) nos três arquivos da spec.

- [ ] **Step 3: Conferir remoções, contrato inline e conformidade com a matriz de propriedade**

Run:

```powershell
$base = (git merge-base HEAD feat/issue-35-inline-media).Trim()
git diff --name-status $base HEAD
git status --porcelain
git grep -n -E 'chatAudioFormat|degradeUnsupportedType|degradeUnsupportedMIME' HEAD -- internal/adapters/ai/openai/input_chat.go
git grep -n -E 'unsupported_type|unsupported_mime' HEAD -- internal/adapters/ai/openai/input_chat.go internal/adapters/ai/openai/input_chat_test.go internal/adapters/ai/openai/complete_chat_test.go
git grep -n -E 'chatAudioFormat' HEAD -- internal/adapters/ai/openai
git grep -n -i -E 'travels by URL|wav/mp3 only|PDF is inlined|only PDF' HEAD -- internal/adapters/ai/openai/input_chat.go
```

Expected:
- `git diff --name-status $base HEAD` lista somente:
  - `A docs/superpowers/2026-12-21-122004-ai-inline-media-e1-chat/plano-e1-chat.md`
  - `M internal/adapters/ai/openai/complete_chat_test.go`
  - `M internal/adapters/ai/openai/input_chat.go`
  - `M internal/adapters/ai/openai/input_chat_test.go`
- `git status --porcelain` vazio. Se aparecerem os não rastreados pré-existentes
  `web/admin/AGENTS.md`/`web/admin/CLAUDE.md`, ficam fora do escopo e não entram em nenhum commit.
- os quatro `git grep` seguintes sem saída: nenhuma referência a `chatAudioFormat`/
  `degradeUnsupported*` em `input_chat.go`, nenhum literal `unsupported_type`/`unsupported_mime`
  nos três arquivos da E1, `chatAudioFormat` ausente do pacote, e nenhum resquício das frases do
  contrato antigo no comentário de `input_chat.go`.

- [ ] **Step 4: Reportar o resultado do gate final (sem commit)**

Reportar as saídas dos Steps 1–3 ao controller, registrando a evidência de lint recebida do
controller (Step 2), incluindo a nota de que a suíte compartilhada permanece vermelha por desenho
até a E3.
