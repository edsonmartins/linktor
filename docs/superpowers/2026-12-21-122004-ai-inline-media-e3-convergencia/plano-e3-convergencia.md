# Convergência da suíte inline e limpeza do contrato (E3) — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fechar a suíte de contrato dos dois estilos no envio inline, remover o vocabulário de
recusa local (`unsupported_type`, `unsupported_mime`) de `input_media.go` e atualizar comentários
de contrato, deixando `go test ./internal/adapters/ai/openai/... -count=1` verde.

**Architecture:** E1 e E2 já entregaram o envio inline em `input_chat.go` e `input_responses.go`
(mergeados na base `e1ff738`); a E3 não reimplementa nada disso. A convergência é feita por
reescrita dirigida dos testes compartilhados que ainda esperam o contrato URL-based antigo
(`request_body_test.go`, `custom_wire_test.go`, `custom_retry_test.go`, `complete_dispatch_test.go`)
contra a implementação inline já existente, pela remoção de duas constantes e quatro ramos em
`input_media.go` (fechada por um teste negativo de vocabulário em `input_media_test.go`) e por
comentários de contrato nos quatro arquivos de produção do dispatch/request/retry.

**Tech Stack:** Go 1.26.0 (`go.mod:3`, toolchain local Go 1.27.4), biblioteca padrão
(`context`, `encoding/base64`, `encoding/json`, `net/http/httptest`), `github.com/stretchr/testify`
(`assert`/`require`), `github.com/msgfy/linktor/internal/media`.

Issue: https://github.com/LeonardoDiasRR/linktor/issues/35
Spec de origem: `docs/superpowers/2026-12-21-122004-ai-inline-media-e3-convergencia/spec-e3-convergencia.md`
Plano orquestrador: `docs/superpowers/2026-12-21-122003-inline-media-orchestrator/plano-orquestrador.md`
Branch/worktree: `feat/issue-35-e3-convergencia-inline` (base efetiva: `feat/issue-35-inline-media`,
`git merge-base` = `e1ff738`, merge da E2 sobre E0+E1)

## Global Constraints

- **Propriedade de arquivos (rígida — somente estes 10 arquivos, mais o plano):**
  - `internal/adapters/ai/openai/input_media.go` (remove vocabulário `unsupported_*`)
  - `internal/adapters/ai/openai/input_media_test.go` (teste negativo do vocabulário + nota com
    `too_large`; sanitização/LF/log mantidos)
  - `internal/adapters/ai/openai/request_body_test.go` (matriz inline dos dois estilos)
  - `internal/adapters/ai/openai/custom_wire_test.go` (`TestV6Wire/sem_ids_locais` inline e
    `TestV6InlineSize` substituindo `TestV6URLSize`)
  - `internal/adapters/ai/openai/custom_retry_test.go` (servidor serve anexos, GETs separados dos
    POSTs, matriz inline de retry/negativos/logs)
  - `internal/adapters/ai/openai/complete_dispatch_test.go` — **divergência declarada** (ver
    Assumption 1): fixture de imagem inline no dispatch; sem ele o gate da suíte completa não
    fecha porque `TestV6Dispatch` está vermelho desde a E1 e não está listado na spec.
  - Comentários (sem mudança funcional): `request_body.go`, `complete_chat.go`,
    `complete_responses.go`, `complete_dispatch.go`.
  - **NÃO tocar:** `input_chat.go`, `input_responses.go` (já inline; nenhum teste exigiu ajuste),
    `custom_types.go`, `inline_media.go`, `extract_*.go`, `client.go`, `retry.go`,
    `input_chat_test.go`, `input_responses_test.go`, `complete_chat_test.go`,
    `complete_responses_test.go` e os demais testes do pacote. Nenhum arquivo fora do worktree.
- **Gate final da spec:** `go test ./internal/adapters/ai/openai/... -count=1` VERDE (suíte completa
  do pacote — inclui E1/E2 e os demais testes, que devem continuar verdes) + lint formal
  (Procedimento de lint) + greps dos critérios de aceite. É a primeira vez na issue que a suíte
  completa deve ficar verde.
- **Vocabulário fechado (req. 1):** motivos válidos ficam `invalid_url`, `too_large`,
  `empty_download`, `fetch_failed`, `provider_rejected`. Remover `degradeUnsupportedType`,
  `degradeUnsupportedMIME` e seus ramos em `degradeReasonDetail`/`isClosedDegradeReason`; motivo
  fora do vocabulário continua caindo no detalhe genérico (`"anexo não suportado"`) e sendo omitido
  do log (`isClosedDegradeReason` falso).
- **Sem recusa local nova e sem código de produção fora de `input_media.go`/comentários** (req. 7).
- **Estado atual (baseline da branch `e1ff738`):** `go test ./internal/adapters/ai/openai/... -count=1`
  falha SOMENTE em:
  - `TestV6Bodies` (`matriz_chat`, `matriz_responses`, `somente_midia_chat`, `tudo_degradado_chat`,
    `somente_midia_responses`, `tudo_degradado_responses`) — `request_body_test.go` (Task 2);
  - `TestV6Dispatch` (`bloqueio_no_post_de_retry_exclui_provider`,
    `aquisicao_seguinte_apos_falha_no_segundo_post`) — `complete_dispatch_test.go` (Task 5);
  - `TestV6PublicRetry` — subtestes vermelhos: `/400_para_200_chat`, `/429_para_401_chat`,
    `/somente_midia_chat`, `/400_para_200_responses`, `/429_para_401_responses`,
    `/somente_midia_responses`, `/log_matriz`, `/negativos`, `/log_negativos`
    (`custom_retry_test.go`, Task 4); o subteste nativo `/nativo_400_com_anexos`
    (`custom_retry_test.go:643–669`) não depende do contrato inline e permanece verde;
  - `TestV6Wire/sem_ids_locais` e `TestV6URLSize` (6 subtestes) — `custom_wire_test.go` (Task 3);
  - `input_media_test.go` passa hoje, mas o novo subteste negativo do vocabulário (Task 1) é RED
    contra `input_media.go` atual até a Task 10.
  Os demais top-level do pacote (incluindo `TestV6ChatInput`, `TestV6CompleteChat`,
  `TestV6ResponsesInput`, `TestV6CompleteResponses`, `TestV6Retry`, `TestV6Budget`, etc.) já estão
  verdes e devem permanecer verdes.
- **TDD:** Task 1 escreve o teste negativo do vocabulário (RED: `unsupported_*` ainda aceitos) e a
  Task 10 fecha o GREEN. Tasks 2–5 fixam o contrato inline já implementado pela E1/E2 (PASS direto
  contra o código atual quando escritas; sem fase RED por desenho de convergência). Tasks 6–9 são
  comentários; Task 11 é o gate final sem diff.
- **Convenções (lições de E0–E2):**
  - Nomes de subtestes (`t.Run`) e casos novos em **INGLÊS** (gate `misspell`, locale US reprova
    `parametros`/`controles` etc.); comentários/mensagens seguem pt-BR.
  - Imports em 3 grupos separados por linha em branco, alfabéticos: 1) stdlib; 2) terceiros
    (`github.com/stretchr/testify/...`); 3) LOCAL `github.com/msgfy/linktor/...` por último
    (`goimports` com `local-prefixes: github.com/msgfy/linktor`). Reordenar o bloco de imports dos
    arquivos de teste tocados (Tasks 1, 2, 3, 4). No `input_media.go` (Task 10) **não** tocar no
    bloco de imports (fora do escopo da mudança; linhas inalteradas não entram no
    `--new-from-rev`).
  - **Implementer não commita e não roda lint.** O controller commita somente o arquivo da task,
    após aprovação do `revisor-pleno`, rodando `code-review-graph update` (ou `build` se o grafo
    estiver de outra branch) antes de cada commit (`AGENTS.md`). O plano aprovado é commitado pelo
    controller na etapa de plano (`docs(plano): ... (#35)`).
  - O implementer formata o arquivo da task com `gofmt -w` (sem rodar `golangci-lint`).
  - Nenhum literal `unsupported_type`/`unsupported_mime` fora de asserção negativa explícita em
    `input_media_test.go` (grep do critério de aceite).
- **Sem placeholders:** todo código e comando está escrito por extenso nas tasks abaixo. Os
  números de linha citados nas tasks referem-se ao arquivo no início da task; o texto antigo
  citado em cada passo é a âncora (blocos de import podem deslocar as linhas seguintes).

### Procedimento de lint (gate verificado — controller-only)

> **Nota do controller (herdada da E0/E1/E2):** o binário global `golangci-lint` v2.10.1 não
> typecheca este ambiente (Go 1.27.4): `export data version 5 is greater than maximum supported
> version 2`. O gate usa instalação isolada **v2.16.0** (x/tools v0.53.0) + config v2 espelho do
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

Gate (executado no worktree da branch **somente após commits que compilam**; executar após o commit
GREEN da Task 10 e na verificação final da Task 11 — não há estado não-compilante previsto, mas
não rodar lint sobre worktree com arquivo pela metade):

```powershell
$tmp = "$env:LOCALAPPDATA\Temp\opencode"
$cfg = "$tmp\linktor-golangci-v2.yml"
$lint = "$tmp\golintbin\golangci-lint.exe"
$repo = (git rev-parse --show-toplevel)
$head = (git rev-parse HEAD)
$base = (git merge-base feat/issue-35-inline-media HEAD)   # base efetiva da spec (e1ff738)
$check = Join-Path $tmp ("linktor-lint-" + [guid]::NewGuid())
git clone --quiet --no-checkout --no-hardlinks "$repo" "$check"
git -C $check -c core.autocrlf=false checkout --quiet --detach $head
Push-Location $check
try { & $lint run --config $cfg --new-from-rev $base ./internal/adapters/ai/openai/... }
finally { Pop-Location }
Remove-Item -LiteralPath $check -Recurse -Force
```

Expected: exit 0 (`0 issues.`). Aviso novo real (exit != 0 por finding) → corrigir o arquivo e
re-executar. O fallback CI-equivalente só é admitido por falha de infraestrutura do toolchain
(nunca por finding) e deve ser documentado no PR. O implementer não executa lint; formata apenas
com `gofmt -w` no arquivo da task e mantém os imports em 3 grupos.

### Contratos reais consumidos (confirmados no código)

```go
// internal/adapters/ai/openai/inline_media.go (E0, na base)
func resolveInlineMIME(att service.MediaAttachment, data []byte) string
func inlineDataURL(mimeType string, data []byte) string
func inlineAudioFormat(mimeType string) string
func inlineFilename(att service.MediaAttachment, mimeType string) string

// internal/adapters/ai/openai/input_media.go (após a Task 10)
const (
	degradeInvalidURL       = "invalid_url"
	degradeTooLarge         = "too_large"
	degradeEmptyDownload    = "empty_download"
	degradeFetchFailed      = "fetch_failed"
	degradeProviderRejected = "provider_rejected"
)
func (p *Provider) fetchAttachmentMedia(ctx context.Context, att service.MediaAttachment, remaining int) ([]byte, string)
// validMediaURL → invalid_url; SizeBytes > 0 && (SizeBytes > MaxMediaBytes || SizeBytes > remaining)
// → too_large pré-GET; GET via media.FetchMediaWithPolicy com egress.Policy{AllowLocal: allowLocal};
// erro → media.ErrorReason(err) (too_large|invalid_url|fetch_failed; HTTP 404 → fetch_failed);
// len(data)==0 → empty_download; len(data) > remaining → too_large.

// internal/adapters/ai/openai/input_chat.go (E1, já inline — NÃO alterar)
// image → customChatPart{Type:"image_url", ImageURL:&customImageURL{URL: inlineDataURL(mime,data)}}
// audio → customChatPart{Type:"input_audio", InputAudio:&customInputAudio{Data: base64 puro, Format: inlineAudioFormat(mime)}}
// default (document, video, "", desconhecido) → customChatPart{Type:"file", File:&customFile{FileData: inlineDataURL(mime,data), Filename: inlineFilename(att,mime)}}
// cost = len(data)

// internal/adapters/ai/openai/input_responses.go (E2, já inline — NÃO alterar)
// image → customResponsesPart{Type:"input_image", ImageURL: inlineDataURL(mime,data)}
// audio → customResponsesPart{Type:"input_audio", AudioURL: inlineDataURL(mime,data), Format:&customAudioFormat{Type: mime}} (teto de 50 MiB codificado)
// default → customResponsesPart{Type:"input_file", FileData: inlineDataURL(mime,data), Filename: inlineFilename(att,mime)}
// cost = len(data)

// internal/adapters/ai/openai/request_body.go
// mappedMessage{role, text, notes, retryNotes, parts}
// mapMessages: remaining começa em media.MaxMediaBytes; cada anexo chama o mapper do estilo;
// sucesso → append(part) + retryNotes(att) + count++ + remaining -= cost;
// falha → notas + logAttachmentDegraded; contexto cancelado → erro sem parte/nota/log.
// requestBody(msgs, model, maxTokens, temperature, responses, retry) → primeiro corpo ou rebuild texto-only
// (retry inclui notes + retryNotes; sem parts a mensagem vira content string).

// internal/adapters/ai/openai/retry.go
// postWithRetry: POST; 4xx com count > 0 → rebuild texto-only + log ai_multimodal_retry_text_only
// {message_id canônico?, status, attachment_count} e um retry único; 5xx/transporte/200 inválido não refaz.
```

### Assumptions e divergências spec × código real (resolvidas)

1. **`complete_dispatch_test.go` fora da lista de arquivos da spec, mas exigido pelo gate.**
   `TestV6Dispatch` está vermelho desde a E1: `v6cdImageReq()` usa
   `v6cdImageURL = "https://cdn.v14.example/foto.png?sig=v14_signed_query"` (host externo não
   baixável); com o contrato inline o GET falha (`fetch_failed`), a imagem vira nota, `count == 0`
   e o 415 não dispara retry (o teste trava esperando o POST de retry; o outro subteste falha com 1
   POST em vez de 2). A spec E3 omite esse arquivo, mas o gate exige a suíte completa verde e a
   matriz do orquestrador diz que os testes compartilhados fecham na E3. Decisão: Task 5 altera
   **somente** `complete_dispatch_test.go` (fixture servida por `newV6cdMediaServer`, que já existe
   no arquivo; `v6cdImageReq(imageURL string)`), sem tocar produção. Divergência declarada no PR;
   nenhum outro arquivo fora da spec foi necessário.
2. **Remover as constantes de `input_media.go` não quebra a compilação dos testes.** Os únicos usos
   atuais de `unsupported_type` em testes são literais string (`input_media_test.go:219` e
   `custom_retry_test.go:700`), não as constantes `degradeUnsupportedType`/`degradeUnsupportedMIME`.
   Portanto não há estado intermediário não-compilante; a Task 1 é RED apenas por asserção
   (o código atual aceita `unsupported_*` como motivo fechado e gera detalhe específico) e a
   Task 10 a fecha. Os símbolos de teste tocados (`v6im*`, `v6rb*`, `v6w*`, `v6pr*`, `v6cd*`) são
   locais a cada arquivo (confirmado por `git grep`), sem acoplamento entre Tasks 1–5.
3. **`input_chat.go`/`input_responses.go` não precisam de ajuste.** A revisão dos testes contra o
   código inline confirmou que o comportamento atual já satisfaz toda a matriz da spec (inclusive
   `video` como `file`/`input_file`, áudio Chat com base64 puro/`format` wav, áudio Responses com
   data URL/`format.type` MIME, teto 50 MiB, débito `len(data)`). Nenhuma alteração será feita nesses
   arquivos nem em `custom_types.go`.
4. **Baseline das reescritas:** as Tasks 2–5 substituem testes que já falham contra o código
   inline atual (contrato antigo URL-based). Ao serem reescritas contra o contrato inline da E1/E2,
   passam imediatamente (PASS de lock-in), sem fase RED; a evidência é o comando de verificação de
   cada task. Não há mudança de produção nelas.
5. **"tudo degradado sem retry" nos testes de mapeamento:** sem partes aceitas `count == 0` e
   `retryNotes` vazio; o teste prova isso com `count == 0`, `msgs[*].notes` com 2 notas
   `fetch_failed` (`"falha ao obter o arquivo"`), `parts`/`retryNotes` vazios, `2` GETs 404, e o
   `requestBody(..., retry=true)` idêntico ao texto-only (sem notas extras). Em `custom_retry_test.go`
   "sem retry" é provado por 1 POST e 2 GETs 404.
6. **`v6rbBudget` (64 MiB) já passa hoje** porque a E2 já inlinava áudio no Responses e o `v6rbBudget`
   já decodificava a parte inline; a Task 2 mantém a lógica e atualiza apenas o comentário para
   "sent inline". Dois áudios (30 MiB + 35 MiB) excedem 64 MiB: o segundo faz GET (SizeBytes 0) e
   degrada `too_large` por saldo; só o primeiro fica inline; 2 GETs.
7. **`v6rbAllDegraded` com `sticker`:** o tipo desconhecido segue indo para `fetchAttachmentMedia`
   (o fetch é uniforme para toda parte), então com URLs 404 gera `fetch_failed` e 2 GETs, como a
   spec pede ("2 notas `fetch_failed`, 2 GETs"). A nota usa `kind = "desconhecido"` e
   `name = "figura.bin"`.
8. **`custom_retry_test.go` — contagem de chamadas:** `v6prServer` passa a registrar apenas POSTs em
   `calls` (logo `all()`/`posts()` contam POSTs; todas as asserções existentes de `calls` continuam
   contando POSTs) e a contabilizar GETs em `gets`/`downloads()`/`downloadsPath()`. O construtor
   `newV6PRMediaServer` serve `/clip.mp4`, `/foto1.png`, `/foto2.png` com os payloads de fixture;
   `newV6PRServer` continua respondendo 404 a GET (negativos e nativo). `5xx`, `JSON inválido` e
   `transporte` usam o media server para continuar provando "sem retry mesmo com partes realmente
   enviadas" (3 GETs antes do POST). O teste de transporte substitui o `Transport` de
   `p.client.httpClient`; `media.FetchMediaWithPolicy` cria cliente próprio (confirmado em
   `internal/media/fetch.go:52`), então os GETs seguem funcionando.
9. **`log_matriz` (custom_retry_test.go) sem evento de degradação:** com o fixture 100% inline, os
   7 runs geram apenas 7 eventos `ai_multimodal_retry_text_only` com `attachment_count: 3`; os
   asserts de degradação (`degradations` de 7 eventos, `unsupported_type`, `type: video`) saem.
   `log_negativos` continua sem eventos de retry; os eventos `ai_attachment_degraded` do caso "tudo
   degradado" (404) não contêm nenhum item da lista proibida.
10. **Critério de aceite `rg unsupported_type|unsupported_mime`:** após a Task 10 não há ocorrência
    em produção. Em `input_media_test.go` restam ocorrências **apenas** como asserção negativa
    explícita (`unsupported_reason_rejected` prova `isClosedDegradeReason == false` e detalhe
    genérico; `log_matriz` prova omissão do log), permitidas pela spec.
11. **Comentários (req. 6):** os quatro arquivos não têm menções a URL de imagem/documento,
    PDF-only ou `unsupported_*` hoje (conferido por grep); as Tasks 6–9 adicionam a frase de
    contrato "toda mídia inline, sem recusa local por tipo/MIME; falha de fetch/limite degrada;
    rejeição do provedor segue retry texto-only" ao comentário principal de cada um, sem mudança
    funcional.
12. **Dependências:** Tasks 1–9 são independentes (arquivos distintos). Task 10 depende de 1 (fecha
    o RED do vocabulário). Task 11 depende de 1–10 (gate final). Nenhuma task escreve o mesmo
    arquivo de outra.
13. Comentários renomeados `cancelled`→`canceled` para passar no gate `misspell` (locale US) — decisão do gate, 2026-12-21.

### Cobertura da spec (requisitos 1–7 e critérios de aceite)

| Requisito / critério | Task(s) | Teste / verificação |
|---|---|---|
| 1. Remover `degradeUnsupportedType`/`degradeUnsupportedMIME` e ramos; vocabulário fechado com 5 motivos; fora do vocabulário → detalhe genérico e omitido do log | 1 (RED), 10 (GREEN) | `unsupported_reason_rejected`, `log_matriz` (omissão) |
| 2. `input_media_test.go`: nota sem tipo hostil com `too_large`; `unsupported_*` rejeitados; sanitização/LF/log mantidos | 1 | `TestV6Notes` |
| 3. `request_body_test.go`: fixtures servidas; `v6rbRequest` 3 partes inline/3 retryNotes/4 linhas/3 GETs/histórico não baixado/requisição intacta; `v6rbMediaOnly` 1 GET inline/retry não vazio; "tudo degradado" 404 `fetch_failed`/0 partes/2 notas/2 GETs/sem retry; orçamento 64 MiB; log 1 evento por falha sem duplicar | 2 | `TestV6Bodies` |
| 4. `custom_wire_test.go`: `TestV6Wire` congelado/nativo inalterados; `sem_ids_locais` bytes + 1 GET + sem URL/IDs; `TestV6InlineSize` (0 e 64 MiB inline com payload pequeno; 64 MiB+1 `too_large` sem GET + nota + texto; Chat/Responses × imagem/arquivo) | 3 | `TestV6Wire`, `TestV6InlineSize` |
| 5. `custom_retry_test.go`: servidor serve anexos, GETs separados; `v6prRequest` texto+3 partes/3 GETs/2 POSTs/retry 4 linhas sem mídia; `429→401` e somente mídia inline; negativos 404/degradado + 5xx/JSON/transporte/nativo; `log_matriz` sem degradação, `attachment_count: 3`; `log_negativos` sem retry/segredos | 4 | `TestV6PublicRetry` |
| 6. Comentários dos 4 arquivos de produção no contrato inline | 6, 7, 8, 9 | revisão do diff (`git diff -U0`) |
| 7. Nenhum código de produção fora de `input_media.go` e comentários muda | 10, 11 | `git diff --name-status` + revisão |
| Critério: `rg unsupported_type|unsupported_mime` só asserção negativa | 10, 11 | grep Step 3 da Task 11 |
| Critério: `rg image_url|file_url|audio_url` nos 3 testes compartilhados só inline/proibição; nenhum corpo com URL do Linktor | 2, 3, 4, 11 | greps + asserts `NotContains(body, url)` |
| Critério: `go test ./internal/adapters/ai/openai/... -count=1` verde | 1–10, 11 | Task 11 Step 1 |
| Critério: lint sem novos avisos | 11 | Procedimento de lint |
| Divergência: `TestV6Dispatch` verde | 5 | `go test -run '^TestV6Dispatch$'` |

---

## Phase 1: Nível 1 do grafo — testes de contrato, servidor de retry, gateway do dispatch e comentários

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 9 tasks, one subagent each, dispatched as they become available.

### Task 1: Teste negativo do vocabulário e nota com `too_large` (`input_media_test.go`)

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/input_media_test.go` — único arquivo desta task.

**Critério de aceite:** imports em 3 grupos; `nota_sem_tipo_hostil` usa motivo fechado ainda válido
(`too_large`) e confere o detalhe; novo subteste `unsupported_reason_rejected` prova que
`unsupported_type`/`unsupported_mime` não são motivo fechado nem geram detalhe específico; o
subprocesso de `log_matriz` registra chamadas com esses motivos e prova que eles são omitidos do
log; sanitização de filename, LF e log mantidos. RED apenas em asserções contra o código atual.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6Notes$' -count=1` — Expected: FAIL
(RED) em `unsupported_reason_rejected` (hoje `isClosedDegradeReason("unsupported_type")` é `true` e
`degradeReasonDetail` devolve `"tipo não suportado"`/`"MIME não suportado"`) e em `log_matriz`
(`"reason":"unsupported_type"` aparece na saída hoje); os demais subtests passam. Sem erro de
compilação.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/input_media_test.go` após o report do implementer e a
aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit).

**Interfaces:**
- Consumes: `attachmentNote`, `degradeReasonDetail`, `isClosedDegradeReason`,
  `logAttachmentDegraded`, `combineTextNotes` (`input_media.go`); `service.MediaAttachment`;
  `logger.Init`.
- Produces: cobertura negativa do vocabulário fechado que a Task 10 torna verde.

- [ ] **Step 1: Substituir o bloco `import (...)` pelo padrão de 3 grupos**

Substituir as linhas 3–19 por:

```go
import (
	"context"
	"encoding/json"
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
	"github.com/msgfy/linktor/pkg/logger"
)
```

- [ ] **Step 2: Trocar o motivo do teste `nota_sem_tipo_hostil` e adicionar `unsupported_reason_rejected`**

Substituir o bloco atual de `nota_sem_tipo_hostil` (linhas 212–225) por:

```go
	t.Run("nota_sem_tipo_hostil", func(t *testing.T) {
		att := service.MediaAttachment{
			Type:     "v6im_hostile_type",
			MimeType: "text_html; x_v6im_evil=1",
			Filename: "evil.html",
			URL:      "https://cdn.v6im.example/e.html?sig=v6im_signed_query",
		}
		note := attachmentNote(att, "too_large")
		require.NotEmpty(t, note)
		assert.Contains(t, note, "tamanho acima do limite", "nota usa o detalhe do motivo fechado")
		assert.NotContains(t, note, "v6im_hostile_type")
		assert.NotContains(t, note, "x_v6im_evil")
		assert.NotContains(t, note, "v6im_signed_query")
		assert.NotContains(t, note, "cdn.v6im.example")
		assert.NotContains(t, note, "unsupported", "motivo removido do vocabulário não vira detalhe")
	})

	t.Run("unsupported_reason_rejected", func(t *testing.T) {
		for _, reason := range []string{"unsupported_type", "unsupported_mime"} {
			assert.False(t, isClosedDegradeReason(reason),
				"motivo fora do vocabulário não é aceito: %q", reason)
			assert.Equal(t, "anexo não suportado", degradeReasonDetail(reason),
				"motivo fora do vocabulário cai no detalhe genérico: %q", reason)
		}
	})
```

- [ ] **Step 3: Provar a omissão dos motivos removidos no `log_matriz`**

No ramo pai (`V6_INPUT_MEDIA_LOG_CHILD != "1"`, que lê a saída do subprocesso filho), adicionar à
lista `forbidden` (`input_media_test.go:258–267`, após
`"v6im_hostile_type", "v6im_hostile_reason", "v6im_hostile_sig",`) a linha:

```go
				"unsupported_type", "unsupported_mime",
```

E, no ramo filho (execução do subprocesso com `V6_INPUT_MEDIA_LOG_CHILD == "1"`, após o `return`
do ramo pai, onde ficam as chamadas de `logAttachmentDegraded`), substituir o bloco
`// Tipo e motivo hostis não podem vazar.` por:

```go
		// Tipo e motivo hostis não podem vazar.
		req, att = base()
		att.Type = "v6im_hostile_type"
		logAttachmentDegraded(req, att, "v6im_hostile_reason?sig=v6im_hostile_sig")

		// Motivos removidos do vocabulário fechado são omitidos do log.
		req, att = base()
		logAttachmentDegraded(req, att, "unsupported_type")
		logAttachmentDegraded(req, att, "unsupported_mime")
	})
```

- [ ] **Step 4: Rodar o teste e registrar o baseline RED**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6Notes$' -count=1`
Expected: FAIL (RED) apenas em `unsupported_reason_rejected` e no `assert.NotContains` de
`log_matriz` para `unsupported_type`/`unsupported_mime`. Sem erro de compilação.

- [ ] **Step 5: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída do comando e confirmar que apenas
`internal/adapters/ai/openai/input_media_test.go` foi alterado.

---

### Task 2: Matriz inline dos dois estilos (`request_body_test.go`)

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/request_body_test.go` — único arquivo desta task.

**Critério de aceite:** o arquivo é substituído integralmente pelo conteúdo abaixo (imports em 3
grupos): fixtures `/foto.png`, `/clip.mp4`, `/audio.wav` servidas; `v6rbRequest` gera 3 partes
(imagem, vídeo como arquivo, áudio), sem nota, 3 `retryNotes`, primeiro body com texto+4 partes na
ordem recebida, retry texto+3 notas (4 linhas) sem mídia, 3 GETs, histórico não baixado, requisição
intacta; `v6rbMediaOnly` 1 GET inline, sem parte de texto vazia, retry não vazio; `v6rbAllDegraded`
com 404 → 0 partes, 2 notas `fetch_failed`, 2 GETs, content string, sem retry; `v6rbBudget`
(64 MiB) mantido; `v6rbLogPerDegradation` um evento `fetch_failed` por falha, sem duplicar no
retry, sem IDs proibidos. Comando de verificação PASS.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6Bodies$' -count=1` — Expected:
PASS (todos os subtestes; `matriz_*`, `somente_midia_*`, `tudo_degradado_*` saem do RED atual).

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/request_body_test.go` após o report do implementer e a
aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit).

**Interfaces:**
- Consumes: `mapMessages`, `requestBody`, `mappedMessage` (`request_body.go`);
  `customChatPart`/`customResponsesPart` via wire JSON; `media.MaxMediaBytes`,
  `media.ResponsesAudioMaxBytes`, `media.DetectMIME`; `logger.Init`.
- Produces: `TestV6Bodies` verde; helpers `v6rbDecodeDataURL`, `v6rbAssertImage`,
  `v6rbAssertFile`, `v6rbAssertAudio`, `v6rbAudioBytes`.

- [ ] **Step 1: Substituir todo o conteúdo de `internal/adapters/ai/openai/request_body_test.go` pelo código abaixo**

```go
package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
)

const (
	v6rbModel     = "v6rb-modelo"
	v6rbSystem    = "v6rb system"
	v6rbHistory   = "v6rb pergunta anterior"
	v6rbAssistant = "v6rb resposta anterior"
	v6rbQuestion  = "v6rb olá"

	// Canonical lowercase UUIDs: the degradation log may only carry message_id.
	v6rbMessageID = "6ba7b810-9dad-11d1-80b4-00c04fd430c8"
	v6rbConvID    = "6ba7b811-9dad-11d1-80b4-00c04fd430c8"
)

// v6rbPNGPayload, v6rbMP4Payload and v6rbWAVPayload are the fetchable fixtures
// served by the test server for the three attachments of v6rbRequest.
var (
	v6rbPNGPayload = []byte("\x89PNG\r\n\x1a\nv6rb-png")
	v6rbMP4Payload = []byte("\x00\x00\x00\x18ftypmp42v6rb-mp4")
	v6rbWAVPayload = []byte("RIFF\x18\x00\x00\x00WAVEv6rb-wav")
)

// v6rbWAVPayloadN builds n bytes of the same WAV-shaped audio for the budget
// fixtures: the RIFF/WAVE header that media.DetectMIME recognizes, plus padding.
func v6rbWAVPayloadN(n int) []byte {
	data := make([]byte, n)
	copy(data, v6rbWAVPayload)
	for i := len(v6rbWAVPayload); i < n; i++ {
		data[i] = byte('a' + i%26)
	}
	return data
}

// v6rbStyle selects the wire style under test and the wire type names it uses.
type v6rbStyle struct {
	name      string
	responses bool
	textType  string
	imageType string
	fileType  string
}

var v6rbStyles = []v6rbStyle{
	{name: "chat", textType: "text", imageType: "image_url", fileType: "file"},
	{name: "responses", responses: true, textType: "input_text", imageType: "input_image", fileType: "input_file"},
}

// v6rbServer answers each path with its fixed payload and counts every GET, so
// a test can prove which attachment was downloaded and how many times.
type v6rbServer struct {
	mu      sync.Mutex
	gets    map[string]int
	payload map[string][]byte
	srv     *httptest.Server
}

func newV6RBServer(t *testing.T, payloads map[string][]byte) *v6rbServer {
	t.Helper()
	s := &v6rbServer{gets: map[string]int{}, payload: payloads}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.gets[r.URL.Path]++
		body := s.payload[r.URL.Path]
		s.mu.Unlock()
		if body == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *v6rbServer) url(path string) string { return s.srv.URL + path }

func (s *v6rbServer) baseURL() string { return s.srv.URL + "/v1/" }

func (s *v6rbServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.gets {
		total += n
	}
	return total
}

func (s *v6rbServer) countPath(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets[path]
}

func v6rbProvider(baseURL string) *Provider {
	return NewProvider(&ProviderConfig{
		APIKey:              "sk-v6rb-credential",
		BaseURL:             baseURL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: true,
		RateLimit:           100000,
	})
}

// v6rbRequest builds the brief's request: system, history with an attachment
// that must never leave, and the current user message with text, image, video
// and WAV audio. The history attachment is an audio, so a stray mapping would
// also show up as an extra GET.
func v6rbRequest(srv *v6rbServer) *service.CompletionRequest {
	return &service.CompletionRequest{
		MessageID:      v6rbMessageID,
		ConversationID: v6rbConvID,
		Messages: []service.Message{
			{Role: "system", Content: v6rbSystem},
			{Role: "user", Content: v6rbHistory, Attachments: []service.MediaAttachment{{
				Type:     "audio",
				MimeType: "audio/wav",
				Filename: "historico.wav",
				URL:      srv.url("/historico.wav"),
			}}},
			{Role: "assistant", Content: v6rbAssistant},
			{Role: "user", Content: v6rbQuestion, Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "foto.png", URL: srv.url("/foto.png")},
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: srv.url("/clip.mp4")},
				{Type: "audio", MimeType: "audio/wav", Filename: "audio.wav", URL: srv.url("/audio.wav")},
			}},
		},
	}
}

// v6rbCopyRequest deep-copies the request so the test can prove the mapping
// left the original untouched (R5: the retry rebuilds from the same messages).
func v6rbCopyRequest(req *service.CompletionRequest) *service.CompletionRequest {
	out := *req
	out.Messages = append([]service.Message(nil), req.Messages...)
	for i, msg := range out.Messages {
		out.Messages[i].Attachments = append([]service.MediaAttachment(nil), msg.Attachments...)
		for j, att := range out.Messages[i].Attachments {
			out.Messages[i].Attachments[j].Data = append([]byte(nil), att.Data...)
		}
	}
	return &out
}

// v6rbEnvelope decodes a request body into the fields the test asserts: the
// model and, per message, the role and the raw content.
type v6rbEnvelope struct {
	model    string
	roles    []string
	contents []json.RawMessage
}

func v6rbDecode(t *testing.T, body []byte) v6rbEnvelope {
	t.Helper()
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &doc), string(body))
	env := v6rbEnvelope{}
	require.NoError(t, json.Unmarshal(doc["model"], &env.model), "model deve ser string")
	raw, ok := doc["messages"]
	if !ok {
		raw, ok = doc["input"]
	}
	require.True(t, ok, "o corpo deve traz messages ou input: %s", body)
	var msgs []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	require.NoError(t, json.Unmarshal(raw, &msgs), string(raw))
	for _, m := range msgs {
		env.roles = append(env.roles, m.Role)
		env.contents = append(env.contents, m.Content)
	}
	return env
}

// v6rbContentText decodes a string content.
func v6rbContentText(t *testing.T, content json.RawMessage) string {
	t.Helper()
	var s string
	require.NoError(t, json.Unmarshal(content, &s), "content deve ser string: %s", content)
	return s
}

// v6rbContentParts decodes a parts-array content.
func v6rbContentParts(t *testing.T, content json.RawMessage) []map[string]any {
	t.Helper()
	require.NotEmpty(t, content)
	require.Equal(t, byte('['), content[0], "content deve ser array de partes: %s", content)
	var parts []map[string]any
	require.NoError(t, json.Unmarshal(content, &parts), string(content))
	return parts
}

// v6rbPartString reads a string field of a decoded part.
func v6rbPartString(t *testing.T, part map[string]any, key string) string {
	t.Helper()
	s, ok := part[key].(string)
	require.True(t, ok, "campo %q deve ser string: %v", key, part)
	return s
}

// v6rbLineCount counts the non-empty lines of a text joined with LF.
func v6rbLineCount(text string) int {
	count := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}

// v6rbDecodeDataURL strips prefix and decodes the canonical base64 payload,
// rejecting line breaks.
func v6rbDecodeDataURL(t *testing.T, dataURL, prefix string) []byte {
	t.Helper()
	require.True(t, strings.HasPrefix(dataURL, prefix), "prefixo do data URL %q: %q", prefix, dataURL)
	require.NotContains(t, dataURL, "\n", "data URL não pode ter quebras de linha")
	require.NotContains(t, dataURL, "\r", "data URL não pode ter quebras de linha")
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(dataURL, prefix))
	require.NoError(t, err, "data URL deve ser base64 padrão")
	return decoded
}

// v6rbAssertImage checks the inline image part: chat carries the data URL in an
// object, responses as a plain string.
func v6rbAssertImage(t *testing.T, style v6rbStyle, part map[string]any, payload []byte) {
	t.Helper()
	const prefix = "data:image/png;base64,"
	var dataURL string
	if style.responses {
		dataURL = v6rbPartString(t, part, "image_url")
	} else {
		obj, ok := part["image_url"].(map[string]any)
		require.True(t, ok, "image_url deve ser objeto no chat: %v", part)
		got, ok := obj["url"].(string)
		require.True(t, ok, "image_url.url deve ser string: %v", obj)
		dataURL = got
	}
	assert.Equal(t, payload, v6rbDecodeDataURL(t, dataURL, prefix), "imagem inline decodifica para os bytes do GET")
}

// v6rbAssertFile checks the inline file part: chat wraps file_data and filename
// in a file object, responses carries them as plain fields.
func v6rbAssertFile(t *testing.T, style v6rbStyle, part map[string]any, prefix, filename string, payload []byte) {
	t.Helper()
	var dataURL, gotName string
	if style.responses {
		dataURL = v6rbPartString(t, part, "file_data")
		gotName = v6rbPartString(t, part, "filename")
	} else {
		obj, ok := part["file"].(map[string]any)
		require.True(t, ok, "file deve ser objeto no chat: %v", part)
		got, ok := obj["file_data"].(string)
		require.True(t, ok, "file.file_data deve ser string: %v", obj)
		dataURL = got
		name, ok := obj["filename"].(string)
		require.True(t, ok, "file.filename deve ser string: %v", obj)
		gotName = name
	}
	assert.Equal(t, filename, gotName)
	assert.Equal(t, payload, v6rbDecodeDataURL(t, dataURL, prefix), "arquivo inline decodifica para os bytes do GET")
}

// v6rbAssertAudio checks the audio part: chat inlines pure base64 with the
// canonical format, responses as a data URL with the format object (R4).
func v6rbAssertAudio(t *testing.T, style v6rbStyle, part map[string]any) {
	t.Helper()
	if style.responses {
		const prefix = "data:audio/wav;base64,"
		url := v6rbPartString(t, part, "audio_url")
		require.True(t, strings.HasPrefix(url, prefix), "prefixo data URL: %q", url)
		decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(url, prefix))
		require.NoError(t, err, "audio_url deve ser base64 padrão")
		assert.Equal(t, v6rbWAVPayload, decoded, "audio_url decodifica para os bytes do GET")
		format, ok := part["format"].(map[string]any)
		require.True(t, ok, "format deve ser objeto: %v", part)
		assert.Equal(t, "audio/wav", format["type"])
		return
	}
	obj, ok := part["input_audio"].(map[string]any)
	require.True(t, ok, "input_audio deve ser objeto: %v", part)
	assert.Equal(t, base64.StdEncoding.EncodeToString(v6rbWAVPayload), obj["data"])
	assert.Equal(t, "wav", obj["format"])
}

// v6rbAudioBytes extracts the inlined audio bytes of a mapped part, decoding the
// wire JSON: chat inlines base64 in input_audio.data, responses uses the
// audio_url data URL.
func v6rbAudioBytes(t *testing.T, style v6rbStyle, part any) []byte {
	t.Helper()
	raw, err := json.Marshal(part)
	require.NoError(t, err)
	var obj map[string]any
	require.NoError(t, json.Unmarshal(raw, &obj), string(raw))
	if style.responses {
		const prefix = "data:audio/wav;base64,"
		url, ok := obj["audio_url"].(string)
		require.True(t, ok, "audio_url deve ser string: %v", obj)
		require.True(t, strings.HasPrefix(url, prefix), "prefixo data URL: %q", url)
		decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(url, prefix))
		require.NoError(t, err, "audio_url deve ser base64 padrão")
		return decoded
	}
	inlined, ok := obj["input_audio"].(map[string]any)
	require.True(t, ok, "input_audio deve ser objeto: %v", obj)
	data, ok := inlined["data"].(string)
	require.True(t, ok, "input_audio.data deve ser string: %v", inlined)
	decoded, err := base64.StdEncoding.Strict().DecodeString(data)
	require.NoError(t, err, "input_audio.data deve ser base64 padrão")
	return decoded
}

// v6rbLogEvents returns the JSON log entries whose msg matches, in output order.
func v6rbLogEvents(t *testing.T, output, msg string) []map[string]any {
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

// TestV6Bodies pins the assembly and the reconstruction (R2–R5): mapMessages
// maps only the current user message's attachments inline, requestBody
// serializes the mapped messages for both styles, and the text-only retry
// reuses the same messages without downloading again.
func TestV6Bodies(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	t.Cleanup(cancel)

	for _, style := range v6rbStyles {
		t.Run("matriz_"+style.name, func(t *testing.T) { v6rbMatrix(t, ctx, style) })
	}
	for _, style := range v6rbStyles {
		t.Run("somente_midia_"+style.name, func(t *testing.T) { v6rbMediaOnly(t, ctx, style) })
		t.Run("tudo_degradado_"+style.name, func(t *testing.T) { v6rbAllDegraded(t, ctx, style) })
		t.Run("orcamento_64mib_"+style.name, func(t *testing.T) { v6rbBudget(t, ctx, style) })
	}
	t.Run("cancelamento", func(t *testing.T) { v6rbCancelled(t) })
	t.Run("cancelamento_durante_get", func(t *testing.T) { v6rbCancelledInFlight(t) })
	t.Run("log_um_por_degradacao", func(t *testing.T) { v6rbLogPerDegradation(t, ctx) })
}

// v6rbMatrix pins the main inline matrix: all three attachments are inline —
// text first with no degradation note, then image, video as file and audio in
// received order; the retry keeps model and history, carries three retry notes
// (four lines) without media, uses three GETs in total (history never
// downloaded) and leaves the request untouched.
func v6rbMatrix(t *testing.T, ctx context.Context, style v6rbStyle) {
	t.Helper()

	srv := newV6RBServer(t, map[string][]byte{
		"/foto.png":  v6rbPNGPayload,
		"/clip.mp4":  v6rbMP4Payload,
		"/audio.wav": v6rbWAVPayload,
	})
	p := v6rbProvider(srv.baseURL())
	req := v6rbRequest(srv)
	before := v6rbCopyRequest(req)

	msgs, count, err := p.mapMessages(ctx, req, style.responses)
	require.NoError(t, err)
	require.Len(t, msgs, 4)
	assert.Equal(t, 3, count, "imagem, vídeo e áudio são as três partes enviáveis")
	roles := make([]string, 0, len(msgs))
	for _, m := range msgs {
		roles = append(roles, m.role)
	}
	assert.Equal(t, []string{"system", "user", "assistant", "user"}, roles)
	assert.Equal(t, v6rbQuestion, msgs[3].text)
	assert.Empty(t, msgs[1].parts, "o anexo do histórico não vira parte")
	assert.Empty(t, msgs[3].notes, "nenhuma degradação no fixture inline")
	require.Len(t, msgs[3].retryNotes, 3, "uma retryNote por parte enviada")

	first, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, false)
	require.NoError(t, err)
	env := v6rbDecode(t, first)
	assert.Equal(t, v6rbModel, env.model)
	assert.Equal(t, []string{"system", "user", "assistant", "user"}, env.roles)
	assert.Equal(t, v6rbSystem, v6rbContentText(t, env.contents[0]))
	assert.Equal(t, v6rbHistory, v6rbContentText(t, env.contents[1]), "o anexo do histórico não sai no corpo")
	assert.Equal(t, v6rbAssistant, v6rbContentText(t, env.contents[2]), "o histórico inteiro é preservado")

	parts := v6rbContentParts(t, env.contents[3])
	require.Len(t, parts, 4, "texto + imagem + arquivo + áudio")
	assert.Equal(t, style.textType, v6rbPartString(t, parts[0], "type"))
	partText := v6rbPartString(t, parts[0], "text")
	assert.Equal(t, v6rbQuestion, partText, "texto original sem nota de degradação")
	for _, note := range msgs[3].retryNotes {
		assert.NotContains(t, partText, note, "retryNotes só pertencem ao corpo de retry")
	}

	assert.Equal(t, style.imageType, v6rbPartString(t, parts[1], "type"))
	assert.Equal(t, style.fileType, v6rbPartString(t, parts[2], "type"))
	assert.Equal(t, "input_audio", v6rbPartString(t, parts[3], "type"))
	v6rbAssertImage(t, style, parts[1], v6rbPNGPayload)
	v6rbAssertFile(t, style, parts[2], "data:video/mp4;base64,", "clip.mp4", v6rbMP4Payload)
	v6rbAssertAudio(t, style, parts[3])
	attURLs := []string{srv.url("/foto.png"), srv.url("/clip.mp4"), srv.url("/audio.wav")}
	for _, attURL := range attURLs {
		assert.NotContains(t, string(first), attURL, "primeiro corpo nunca leva URL do Linktor")
	}
	assert.NotContains(t, string(first), "file_url", "wire de entrada nunca emite file_url")

	retry, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, true)
	require.NoError(t, err)
	renv := v6rbDecode(t, retry)
	assert.Equal(t, v6rbModel, renv.model, "mesmo modelo")
	assert.Equal(t, env.roles, renv.roles, "mesmo histórico de papéis")
	for i := range env.contents[:3] {
		assert.Equal(t, v6rbContentText(t, env.contents[i]), v6rbContentText(t, renv.contents[i]), "histórico idêntico")
	}
	for i, content := range renv.contents {
		require.NotEmpty(t, content)
		assert.Equal(t, byte('"'), content[0], "mensagem %d com content string", i)
	}
	retryText := v6rbContentText(t, renv.contents[3])
	assert.True(t, strings.HasPrefix(retryText, v6rbQuestion), "texto preservado: %q", retryText)
	assert.Equal(t, 4, v6rbLineCount(retryText), "texto + três notas, cada uma uma vez")
	for _, note := range msgs[3].retryNotes {
		assert.Contains(t, retryText, note)
	}
	assert.NotContains(t, string(retry), "data:", "retry texto-only não leva mídia inline")
	for _, attURL := range attURLs {
		assert.NotContains(t, string(retry), attURL, "retry não leva URL do Linktor")
	}

	assert.Equal(t, 3, srv.count(), "três GETs no total")
	assert.Equal(t, 1, srv.countPath("/foto.png"))
	assert.Equal(t, 1, srv.countPath("/clip.mp4"))
	assert.Equal(t, 1, srv.countPath("/audio.wav"))
	assert.Zero(t, srv.countPath("/historico.wav"), "o anexo do histórico nunca é baixado")
	assert.Equal(t, before, req, "a requisição original fica intacta")
}

// v6rbMediaOnly pins the media-only message: the image is downloaded once and
// sent inline with no empty text part, and the retry is still non-empty.
func v6rbMediaOnly(t *testing.T, ctx context.Context, style v6rbStyle) {
	t.Helper()

	srv := newV6RBServer(t, map[string][]byte{"/foto.png": v6rbPNGPayload})
	p := v6rbProvider(srv.baseURL())
	req := &service.CompletionRequest{
		Messages: []service.Message{{
			Role: "user",
			Attachments: []service.MediaAttachment{{
				Type:     "image",
				MimeType: "image/png",
				Filename: "foto.png",
				URL:      srv.url("/foto.png"),
			}},
		}},
	}

	msgs, count, err := p.mapMessages(ctx, req, style.responses)
	require.NoError(t, err)
	assert.Equal(t, 1, count)
	require.Len(t, msgs, 1)
	assert.Empty(t, msgs[0].text, "a mensagem não tem texto")
	assert.Empty(t, msgs[0].notes)
	require.Len(t, msgs[0].retryNotes, 1)

	body, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, false)
	require.NoError(t, err)
	parts := v6rbContentParts(t, v6rbDecode(t, body).contents[0])
	require.Len(t, parts, 1, "sem parte de texto vazia")
	assert.Equal(t, style.imageType, v6rbPartString(t, parts[0], "type"))
	v6rbAssertImage(t, style, parts[0], v6rbPNGPayload)
	assert.NotContains(t, string(body), srv.url("/foto.png"), "o corpo não leva a URL do Linktor")

	retry, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, true)
	require.NoError(t, err)
	retryText := v6rbContentText(t, v6rbDecode(t, retry).contents[0])
	assert.NotEmpty(t, retryText, "o retry não pode ficar vazio")
	assert.NotContains(t, string(retry), "data:", "retry texto-only não leva mídia inline")

	assert.Equal(t, 1, srv.count(), "imagem inline baixada uma vez")
}

// v6rbAllDegraded pins the fully degraded message: 404 downloads degrade with
// fetch_failed, no part is sent, count zero means no retry, and the content is
// a string carrying the text plus one note per failed attachment.
func v6rbAllDegraded(t *testing.T, ctx context.Context, style v6rbStyle) {
	t.Helper()

	srv := newV6RBServer(t, nil)
	p := v6rbProvider(srv.baseURL())
	req := &service.CompletionRequest{
		Messages: []service.Message{{
			Role:    "user",
			Content: v6rbQuestion,
			Attachments: []service.MediaAttachment{
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: srv.url("/clip.mp4")},
				{Type: "sticker", Filename: "figura.bin", URL: srv.url("/figura.bin")},
			},
		}},
	}

	msgs, count, err := p.mapMessages(ctx, req, style.responses)
	require.NoError(t, err)
	assert.Zero(t, count, "nada é enviável")
	require.Len(t, msgs, 1)
	require.Len(t, msgs[0].notes, 2, "uma nota por falha de fetch")
	for _, note := range msgs[0].notes {
		assert.Contains(t, note, "falha ao obter o arquivo", "nota do motivo fetch_failed: %q", note)
	}
	assert.Empty(t, msgs[0].parts)
	assert.Empty(t, msgs[0].retryNotes, "sem parte enviada, sem nota de retirada")

	body, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, false)
	require.NoError(t, err)
	text := v6rbContentText(t, v6rbDecode(t, body).contents[0])
	assert.True(t, strings.HasPrefix(text, v6rbQuestion), "texto preservado: %q", text)
	assert.Equal(t, 3, v6rbLineCount(text), "texto + duas notas")
	for _, note := range msgs[0].notes {
		assert.Contains(t, text, note)
	}
	assert.NotContains(t, string(body), "data:", "nada inline quando tudo degrada")

	retry, err := requestBody(msgs, v6rbModel, 7, 0.4, style.responses, true)
	require.NoError(t, err)
	assert.Equal(t, text, v6rbContentText(t, v6rbDecode(t, retry).contents[0]),
		"sem parte enviada o retry seria o mesmo texto-only")
	assert.Equal(t, 2, srv.count(), "dois GETs 404")
}

// v6rbBudget pins the aggregate inline budget (R4): two downloads summing above
// media.MaxMediaBytes leave only the first one sent inline, and the survivor
// is the first payload — not the second, which the Responses 50 MiB encoded
// cap would also reject on its own.
func v6rbBudget(t *testing.T, ctx context.Context, style v6rbStyle) {
	t.Helper()

	first := v6rbWAVPayloadN(30 << 20)
	second := v6rbWAVPayloadN(35 << 20)
	// Cada áudio precisa caber no teto codificado do Responses (50 MiB, prefixo
	// incluso) para o veredito vir do orçamento agregado; a soma excede os
	// 64 MiB de media.MaxMediaBytes.
	require.Greater(t, len(first)+len(second), media.MaxMediaBytes, "a fixture precisa exceder o orçamento")
	for _, payload := range [][]byte{first, second} {
		require.Less(t, len("data:audio/wav;base64,")+base64.StdEncoding.EncodedLen(len(payload)),
			media.ResponsesAudioMaxBytes, "cada áudio precisa caber no teto codificado do Responses")
	}
	detected, ok := media.DetectMIME(first)
	require.True(t, ok, "a fixture precisa ser detectável")
	assert.Equal(t, "audio/wav", detected, "a fixture é áudio WAV")

	srv := newV6RBServer(t, map[string][]byte{
		"/a.wav": first,
		"/b.wav": second,
	})
	p := v6rbProvider(srv.baseURL())
	req := &service.CompletionRequest{
		Messages: []service.Message{{
			Role:    "user",
			Content: v6rbQuestion,
			Attachments: []service.MediaAttachment{
				{Type: "audio", MimeType: "audio/wav", Filename: "a.wav", URL: srv.url("/a.wav")},
				{Type: "audio", MimeType: "audio/wav", Filename: "b.wav", URL: srv.url("/b.wav")},
			},
		}},
	}

	msgs, count, err := p.mapMessages(ctx, req, style.responses)
	require.NoError(t, err)
	assert.Equal(t, 1, count, "só o primeiro cabe no orçamento")
	require.Len(t, msgs, 1)
	require.Len(t, msgs[0].parts, 1)
	assert.Len(t, msgs[0].notes, 1, "o segundo degrada por estourar o saldo")
	assert.Len(t, msgs[0].retryNotes, 1)
	assert.Contains(t, msgs[0].notes[0], "b.wav", "a nota identifica o anexo retirado")
	// A parte sobrevivente é a primeira: o áudio inlined decodifica para o
	// payload de /a.wav, não para o de /b.wav.
	assert.Equal(t, first, v6rbAudioBytes(t, style, msgs[0].parts[0]), "a parte que sobrou é a primeira")
	assert.Equal(t, 2, srv.count(), "os dois downloads acontecem")
	assert.Equal(t, 1, srv.countPath("/a.wav"))
	assert.Equal(t, 1, srv.countPath("/b.wav"))
}

// v6rbCancelled pins the cancellation: a cancelled context stops the mapping
// before any download and reports the context error.
func v6rbCancelled(t *testing.T) {
	t.Helper()

	srv := newV6RBServer(t, map[string][]byte{"/audio.wav": v6rbWAVPayload})
	p := v6rbProvider(srv.baseURL())
	cancelled, stop := context.WithCancel(context.Background())
	stop()

	msgs, count, err := p.mapMessages(cancelled, v6rbRequest(srv), false)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, msgs)
	assert.Zero(t, count)
	assert.Zero(t, srv.count(), "contexto cancelado não chega ao servidor")
}

// v6rbCancelledInFlight pins the cancellation with a GET in flight (R4: the
// context is checked after the download too). The cancelled attachment yields no
// part, no note and no degradation log: a transport failure caused by the
// cancellation is not a degradation.
func v6rbCancelledInFlight(t *testing.T) {
	t.Helper()

	const childEnv = "V6_RB_CANCEL_CHILD"
	if os.Getenv(childEnv) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestV6Bodies$/^cancelamento_durante_get$")
		cmd.Env = append(os.Environ(), childEnv+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		assert.NotContains(t, string(out), "ai_attachment_degraded",
			"cancelamento durante o GET não pode virar degradação logada")
		return
	}

	// O handler sinaliza que o GET está em voo e só então bloqueia até o
	// contexto do pedido morrer; uma goroutine cancela logo após o sinal.
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)

	base, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	ctx, cancel := context.WithCancel(base)
	defer cancel()

	go func() {
		<-started
		cancel()
	}()

	p := v6rbProvider(srv.URL + "/v1/")
	req := &service.CompletionRequest{
		Messages: []service.Message{{
			Role:    "user",
			Content: v6rbQuestion,
			Attachments: []service.MediaAttachment{{
				Type:     "audio",
				MimeType: "audio/wav",
				Filename: "audio.wav",
				URL:      srv.URL + "/audio.wav",
			}},
		}},
	}

	msgs, count, err := p.mapMessages(ctx, req, false)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled, "cancelar durante o GET é erro de contexto")
	assert.Empty(t, msgs, "nenhuma mensagem com parte ou nota do anexo cancelado")
	assert.Zero(t, count)
}

// v6rbLogPerDegradation pins the degradation log (R4/R9): one
// ai_attachment_degraded event per fetch_failed attachment, and the text-only
// retry does not log it again.
func v6rbLogPerDegradation(t *testing.T, ctx context.Context) {
	t.Helper()

	const childEnv = "V6_RB_LOG_CHILD"
	if os.Getenv(childEnv) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestV6Bodies$/^log_um_por_degradacao$")
		cmd.Env = append(os.Environ(), childEnv+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)

		events := v6rbLogEvents(t, string(out), "ai_attachment_degraded")
		require.Len(t, events, 2, "um evento por falha de fetch, sem duplicar no retry")
		for _, entry := range events {
			assert.Equal(t, "fetch_failed", entry["reason"], "a degradação registra o motivo fechado")
			_, hasConversation := entry["conversation_id"]
			assert.False(t, hasConversation, "conversation_id nunca entra no log do adapter")
			_, hasAttachment := entry["attachment_id"]
			assert.False(t, hasAttachment, "attachment_id nunca entra no log do adapter")
		}
		for _, forbidden := range []string{"127.0.0.1", "clip.mp4", "figura.bin", "video/mp4"} {
			assert.NotContains(t, string(out), forbidden, "log sem URL, filename ou MIME bruto")
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	srv := newV6RBServer(t, nil)
	p := v6rbProvider(srv.baseURL())
	// Duas falhas de fetch 404 na mesma mensagem: o contador só prova "um log
	// por degradação" quando há mais de uma.
	req := &service.CompletionRequest{
		Messages: []service.Message{{
			Role:    "user",
			Content: v6rbQuestion,
			Attachments: []service.MediaAttachment{
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: srv.url("/clip.mp4")},
				{Type: "sticker", Filename: "figura.bin", URL: srv.url("/figura.bin")},
			},
		}},
	}

	msgs, _, err := p.mapMessages(ctx, req, false)
	require.NoError(t, err)
	require.Len(t, msgs[0].notes, 2, "as duas falhas geram nota")
	_, err = requestBody(msgs, v6rbModel, 7, 0.4, false, false)
	require.NoError(t, err)
	_, err = requestBody(msgs, v6rbModel, 7, 0.4, false, true)
	require.NoError(t, err)
}
```

- [ ] **Step 2: Rodar o teste e confirmar PASS**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6Bodies$' -count=1`
Expected: PASS em todos os subtestes (`matriz_chat`, `matriz_responses`, `somente_midia_*`,
`tudo_degradado_*`, `orcamento_64mib_*`, `cancelamento*`, `log_um_por_degradacao`).

- [ ] **Step 3: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída do comando e confirmar que apenas
`internal/adapters/ai/openai/request_body_test.go` foi alterado.

---

### Task 3: Wire inline e teto de tamanho sem alocar 64 MiB (`custom_wire_test.go`)

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/custom_wire_test.go` — único arquivo desta task.

**Critério de aceite:** imports em 3 grupos; `TestV6Wire` (texto congelado/nativo) inalterados;
`sem_ids_locais` serve bytes e prova 1 GET, decodificação inline e ausência de URL/IDs no corpo;
`TestV6URLSize` substituído por `TestV6InlineSize` sem alocar 64 MiB (payload pequeno): `SizeBytes`
0 e exatamente 64 MiB → 1 GET, parte inline decodificando para o payload, zero URL do Linktor;
`SizeBytes` 64 MiB+1 → `too_large` sem GET, nota de tamanho e texto preservado; cobre Chat e
Responses × imagem e arquivo. Verificação PASS.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6(Wire|InlineSize)$' -count=1` —
Expected: PASS. `git grep -n "TestV6URLSize" -- internal/adapters/ai/openai` — Expected: sem
saída.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/custom_wire_test.go` após o report do implementer e a
aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit).

**Interfaces:**
- Consumes: `p.Complete` (caminho custom/nativo); `v6wComplete`, `v6wLastContent`, `v6wParts`,
  `v6wFindPart`, `v6wField`; `entity.CustomAPIStyleResponses`.
- Produces: `v6wFixturePNG`, `v6wDownloadServer(t, payload)`,
  `v6wAssertInlineDataURL(t, raw, prefix, payload)`, `TestV6InlineSize`.

- [ ] **Step 1: Reordenar o bloco `import (...)` para 3 grupos e adicionar `encoding/base64`**

Substituir as linhas 3–18 por:

```go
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
```

- [ ] **Step 2: Substituir `v6wDownloadServer` por servidor que serve o payload e adicionar o helper de data URL**

Substituir o bloco atual de `v6wDownloadServer` (linhas 57–75) por:

```go
// v6wFixturePNG é o payload servido no GET do anexo de imagem inline.
var v6wFixturePNG = []byte("\x89PNG\r\n\x1a\nv6w-png")

// v6wDownloadServer serves payload for any request and counts arrivals: the
// count proves one inline download or zero downloads. The URL carries a signed
// query that no request body may echo.
func v6wDownloadServer(t *testing.T, payload []byte) (string, func() int) {
	t.Helper()
	var mu sync.Mutex
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gets++
		mu.Unlock()
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/media?sig=v6w_signed_query", func() int {
		mu.Lock()
		defer mu.Unlock()
		return gets
	}
}

// v6wAssertInlineDataURL checks that raw is a canonical base64 data URL with
// the expected prefix decoding to payload.
func v6wAssertInlineDataURL(t *testing.T, raw, prefix string, payload []byte) {
	t.Helper()
	require.True(t, strings.HasPrefix(raw, prefix), "prefixo do data URL %q: %q", prefix, raw)
	require.NotContains(t, raw, "\n", "data URL não pode ter quebras de linha")
	require.NotContains(t, raw, "\r", "data URL não pode ter quebras de linha")
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(raw, prefix))
	require.NoError(t, err, "data URL deve ser base64 padrão")
	assert.Equal(t, payload, decoded, "data URL inline decodifica para o payload servido")
}
```

- [ ] **Step 3: Reescrever o subteste `sem_ids_locais`**

Substituir o bloco atual de `t.Run("sem_ids_locais", ...)` (linhas 334–354) por:

```go
	t.Run("sem_ids_locais", func(t *testing.T) {
		attURL, downloads := v6wDownloadServer(t, v6wFixturePNG)
		req := &service.CompletionRequest{
			Model:          "modelo-1",
			MessageID:      "v6w-msg-id-sentinel",
			ConversationID: "v6w-conv-id-sentinel",
			Messages: []service.Message{{
				Role:    "user",
				Content: "olha",
				Attachments: []service.MediaAttachment{{
					ID: "v6w-att-id-sentinel", Type: "image",
					MimeType: "image/png", Filename: "foto.png", URL: attURL,
				}},
			}},
		}
		got := v6wComplete(t, true, "", req)
		for _, sentinel := range []string{"v6w-msg-id-sentinel", "v6w-conv-id-sentinel", "v6w-att-id-sentinel"} {
			assert.NotContains(t, string(got.body), sentinel, "IDs locais nunca podem ir para o wire")
		}
		assert.Equal(t, 1, downloads(), "a imagem inline é baixada uma vez")
		assert.NotContains(t, string(got.body), attURL, "o corpo não leva a URL do Linktor")
		assert.NotContains(t, string(got.body), "127.0.0.1", "o corpo não leva o host do Linktor")

		parts := v6wParts(t, v6wLastContent(t, got.body))
		part := v6wFindPart(t, parts, "image_url")
		var imageURL struct {
			URL string `json:"url"`
		}
		require.NoError(t, json.Unmarshal(v6wField(t, part, "image_url"), &imageURL))
		v6wAssertInlineDataURL(t, imageURL.URL, "data:image/png;base64,", v6wFixturePNG)
	})
```

- [ ] **Step 4: Atualizar a chamada no subteste nativo**

Em `t.Run("nativo_estilo_responses_com_anexo_mantem_chat_textual", ...)`, trocar:

```go
		attURL, downloads := v6wDownloadServer(t)
```

por:

```go
		attURL, downloads := v6wDownloadServer(t, v6wFixturePNG)
```

O restante do subteste (corpo Chat congelado, `assert.Zero(t, downloads())`) fica inalterado.

- [ ] **Step 5: Substituir `TestV6URLSize` (linhas 385–478) por `TestV6InlineSize`**

Substituir todo o bloco atual de `TestV6URLSize` (comentário e função) por:

```go
// TestV6InlineSize pins the 64 MiB media cap through the declared SizeBytes
// without allocating 64 MiB: a small payload served locally inlines for
// SizeBytes 0 and up to 64 MiB (data URL decodes to the payload, zero Linktor
// URL in the body) across both styles and both image and file; SizeBytes
// 64 MiB+1 degrades as too_large before any GET, with a size note and the
// original text preserved.
func TestV6InlineSize(t *testing.T) {
	const limit = int64(64) * 1024 * 1024
	const msgText = "olha o anexo"

	pngPayload := []byte("\x89PNG\r\n\x1a\nv6w-png")
	pdfPayload := []byte("%PDF-1.4\nv6w-pdf\n")

	cases := []struct {
		name     string
		style    string
		attType  string
		mimeType string
		filename string
		payload  []byte
		size     int64
	}{
		{"chat_image_0", "", "image", "image/png", "foto.png", pngPayload, 0},
		{"chat_image_64mib", "", "image", "image/png", "foto.png", pngPayload, limit},
		{"chat_image_64mib_plus_1", "", "image", "image/png", "foto.png", pngPayload, limit + 1},
		{"responses_image_0", entity.CustomAPIStyleResponses, "image", "image/png", "foto.png", pngPayload, 0},
		{"responses_image_64mib", entity.CustomAPIStyleResponses, "image", "image/png", "foto.png", pngPayload, limit},
		{"responses_image_64mib_plus_1", entity.CustomAPIStyleResponses, "image", "image/png", "foto.png", pngPayload, limit + 1},
		{"chat_file_0", "", "document", "application/pdf", "doc.pdf", pdfPayload, 0},
		{"chat_file_64mib", "", "document", "application/pdf", "doc.pdf", pdfPayload, limit},
		{"chat_file_64mib_plus_1", "", "document", "application/pdf", "doc.pdf", pdfPayload, limit + 1},
		{"responses_file_0", entity.CustomAPIStyleResponses, "document", "application/pdf", "doc.pdf", pdfPayload, 0},
		{"responses_file_64mib", entity.CustomAPIStyleResponses, "document", "application/pdf", "doc.pdf", pdfPayload, limit},
		{"responses_file_64mib_plus_1", entity.CustomAPIStyleResponses, "document", "application/pdf", "doc.pdf", pdfPayload, limit + 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			attURL, downloads := v6wDownloadServer(t, tc.payload)
			req := &service.CompletionRequest{
				Model:          "modelo-1",
				MessageID:      "v6w-msg-id-sentinel",
				ConversationID: "v6w-conv-id-sentinel",
				Messages: []service.Message{{
					Role:    "user",
					Content: msgText,
					Attachments: []service.MediaAttachment{{
						ID: "v6w-att-id-sentinel", Type: tc.attType,
						MimeType: tc.mimeType, Filename: tc.filename,
						URL: attURL, SizeBytes: tc.size,
					}},
				}},
			}
			got := v6wComplete(t, true, tc.style, req)
			if tc.style == entity.CustomAPIStyleResponses {
				assert.Equal(t, "/v1/responses", got.path)
			} else {
				assert.Equal(t, "/v1/chat/completions", got.path)
			}
			body := got.body
			for _, sentinel := range []string{"v6w-msg-id-sentinel", "v6w-conv-id-sentinel", "v6w-att-id-sentinel"} {
				assert.NotContains(t, string(body), sentinel, "IDs locais nunca podem ir para o wire")
			}
			assert.NotContains(t, string(body), attURL, "o corpo nunca leva a URL do Linktor")
			assert.NotContains(t, string(body), "file_url", "wire de entrada nunca emite file_url")

			parts := v6wParts(t, v6wLastContent(t, body))
			if tc.size > limit {
				assert.Empty(t, parts, "anexo acima do teto não pode virar parte: %s", body)
				assert.Zero(t, downloads(), "acima do teto é recusado antes do GET")
				assert.NotContains(t, string(body), "data:", "degradado não leva mídia inline")
				assert.Contains(t, string(body), tc.filename, "nota de tamanho deve identificar o anexo")
				assert.Contains(t, string(body), "tamanho acima do limite", "nota de tamanho")
				assert.Contains(t, string(body), msgText, "texto original deve ser preservado junto da nota")
				return
			}

			assert.Equal(t, 1, downloads(), "anexo inline baixado uma vez")
			require.NotEmpty(t, parts, "anexo dentro do teto deve virar parte no content: %s", body)
			prefix := "data:" + tc.mimeType + ";base64,"
			switch {
			case tc.attType == "image" && tc.style == entity.CustomAPIStyleResponses:
				part := v6wFindPart(t, parts, "input_image")
				var imageURL string
				require.NoError(t, json.Unmarshal(v6wField(t, part, "image_url"), &imageURL))
				v6wAssertInlineDataURL(t, imageURL, prefix, tc.payload)
			case tc.attType == "image":
				part := v6wFindPart(t, parts, "image_url")
				var imageURL struct {
					URL string `json:"url"`
				}
				require.NoError(t, json.Unmarshal(v6wField(t, part, "image_url"), &imageURL))
				v6wAssertInlineDataURL(t, imageURL.URL, prefix, tc.payload)
			case tc.style == entity.CustomAPIStyleResponses:
				part := v6wFindPart(t, parts, "input_file")
				var fileData, filename string
				require.NoError(t, json.Unmarshal(v6wField(t, part, "file_data"), &fileData))
				require.NoError(t, json.Unmarshal(v6wField(t, part, "filename"), &filename))
				v6wAssertInlineDataURL(t, fileData, prefix, tc.payload)
				assert.Equal(t, tc.filename, filename)
			default: // arquivo no Chat
				part := v6wFindPart(t, parts, "file")
				var file struct {
					FileData string `json:"file_data"`
					Filename string `json:"filename"`
				}
				require.NoError(t, json.Unmarshal(v6wField(t, part, "file"), &file))
				v6wAssertInlineDataURL(t, file.FileData, prefix, tc.payload)
				assert.Equal(t, tc.filename, file.Filename)
			}
		})
	}
}
```

- [ ] **Step 6: Rodar o teste e confirmar PASS**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6(Wire|InlineSize)$' -count=1`
Expected: PASS.

Run: `git grep -n "TestV6URLSize" -- internal/adapters/ai/openai`
Expected: sem saída (exit 1).

- [ ] **Step 7: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída dos comandos e confirmar que apenas
`internal/adapters/ai/openai/custom_wire_test.go` foi alterado.

---

### Task 4: Retry público inline, negativos e logs (`custom_retry_test.go`)

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/custom_retry_test.go` — único arquivo desta task.

**Critério de aceite:** imports em 3 grupos; `v6prServer` serve fixtures em GET
(`newV6PRMediaServer`) e conta GETs separadamente dos POSTs (`calls` só POST; `downloads()`/
`downloadsPath()` contam GETs); `v6prRequest` inline: primeiro body texto+3 partes (vídeo como
arquivo, 2 imagens) sem nota, 3 GETs, 2 POSTs; retry texto+3 notas (4 linhas), sem `data:`/partes/
URL; `429→401` e somente mídia inline; negativos: textual 4xx sem retry, tudo degradado com 404
(`fetch_failed`, 0 partes, sem retry, content string com notas, 2 GETs), 5xx/JSON inválido/
transporte com partes realmente enviadas sem retry, nativo sem retry; `log_matriz` sem evento de
degradação, `attachment_count: 3`, matriz de IDs/segredos mantida; `log_negativos` sem log de
retry e sem segredos. Comando de verificação PASS.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6PublicRetry$' -count=1` —
Expected: PASS em todos os subtestes.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/custom_retry_test.go` após o report do implementer e a
aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit).

**Interfaces:**
- Consumes: `v6prDecode`, `v6prPartsOf`, `v6prLines`, `v6prLogEvents`, `v6prAssertMessageID`,
  `v6prAssertIDKeys`, `v6prAssertNoEcho`, `v6prRoundTripper`, `v6prProvider`.
- Produces: `v6prClipPayload`/`v6prFoto1Payload`/`v6prFoto2Payload`, `newV6PRMediaServer`,
  `(*v6prServer).downloadsPath`, helpers `v6prDecodeDataURL`,
  `v6prAssertImagePart(part, payload, responses)`,
  `v6prAssertFilePart(part, filename, payload, responses)`,
  `v6prAssertFirstBody(env, body, srv, responses)`.

- [ ] **Step 1: Reordenar o bloco `import (...)` para 3 grupos e adicionar `encoding/base64`**

Substituir as linhas 3–22 por:

```go
import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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
	"github.com/msgfy/linktor/pkg/logger"
)
```

- [ ] **Step 2: Adicionar os payloads de fixture depois do bloco `const`**

Após o fechamento do bloco `const` (linha 61, logo depois de `v6prNativeFailBody`), inserir:

```go
// Fixture payloads served on GET by newV6PRMediaServer: the video as file part
// and the two images, all sent inline.
var (
	v6prClipPayload  = []byte("\x00\x00\x00\x18ftypmp42v6pr-mp4")
	v6prFoto1Payload = []byte("\x89PNG\r\n\x1a\nv6pr-png-1")
	v6prFoto2Payload = []byte("\x89PNG\r\n\x1a\nv6pr-png-2")
)
```

- [ ] **Step 3: Atualizar o comentário de `v6prCall` e reescrever `v6prServer`/construtores**

Substituir `// v6prCall records one request that reached the server.` por:

```go
// v6prCall records one POST request that reached the server.
```

Substituir o bloco do struct `v6prServer` e `newV6PRServer` (linhas 76–117) por:

```go
// v6prServer answers each POST with the next scripted reply (the last repeats)
// and records every POST; GET requests (attachment downloads) are served from
// the optional media map and counted separately, answering 404 when the path
// is absent, so a test can prove which attachments were fetched and how many
// times.
type v6prServer struct {
	mu        sync.Mutex
	calls     []v6prCall
	replies   []v6prReply
	postCount int
	media     map[string][]byte
	gets      map[string]int
	srv       *httptest.Server
}

func newV6PRServer(t *testing.T, replies ...v6prReply) *v6prServer {
	t.Helper()
	return newV6PRServerWithMedia(t, nil, replies...)
}

// newV6PRMediaServer serves the fixture attachments on GET.
func newV6PRMediaServer(t *testing.T, replies ...v6prReply) *v6prServer {
	t.Helper()
	return newV6PRServerWithMedia(t, map[string][]byte{
		"/clip.mp4":  v6prClipPayload,
		"/foto1.png": v6prFoto1Payload,
		"/foto2.png": v6prFoto2Payload,
	}, replies...)
}

func newV6PRServerWithMedia(t *testing.T, media map[string][]byte, replies ...v6prReply) *v6prServer {
	t.Helper()
	s := &v6prServer{replies: replies, media: media, gets: map[string]int{}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			s.mu.Lock()
			payload, ok := s.media[r.URL.Path]
			s.gets[r.URL.Path]++
			s.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(payload)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body, _ := io.ReadAll(r.Body)

		s.mu.Lock()
		s.calls = append(s.calls, v6prCall{method: r.Method, path: r.URL.Path, body: string(body)})
		index := s.postCount
		s.postCount++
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
	t.Cleanup(s.srv.Close)
	return s
}
```

- [ ] **Step 4: Trocar `downloads()` por contagem de GETs e adicionar `downloadsPath`**

Substituir a função `downloads()` (linhas 127–137) por:

```go
func (s *v6prServer) downloads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.gets {
		total += n
	}
	return total
}

func (s *v6prServer) downloadsPath(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets[path]
}
```

- [ ] **Step 5: Atualizar o comentário de `v6prRequest`**

Substituir as linhas 157–160 por:

```go
// v6prRequest is the brief's fixture: system prompt, history and the current
// user message with text, one video and two images. Every attachment is inline
// (video as file part, two image parts), so three parts are really sent and
// the retry must carry three notes (one removed part each).
```

- [ ] **Step 6: Reescrever os helpers de asserção de partes e primeiro body**

Substituir o bloco de `v6prAssertImagePart` (linhas 236–249) por:

```go
// v6prDecodeDataURL checks a canonical base64 data URL with prefix and returns
// the decoded bytes.
func v6prDecodeDataURL(t *testing.T, dataURL, prefix string) []byte {
	t.Helper()
	require.True(t, strings.HasPrefix(dataURL, prefix), "prefixo do data URL %q: %q", prefix, dataURL)
	require.NotContains(t, dataURL, "\n", "data URL não pode ter quebras de linha")
	require.NotContains(t, dataURL, "\r", "data URL não pode ter quebras de linha")
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(dataURL, prefix))
	require.NoError(t, err, "data URL deve ser base64 padrão")
	return decoded
}

// v6prAssertImagePart checks the inline image part: chat wraps the data URL in
// an object, responses carries it as a plain string.
func v6prAssertImagePart(t *testing.T, part map[string]any, payload []byte, responses bool) {
	t.Helper()
	const prefix = "data:image/png;base64,"
	var dataURL string
	if responses {
		assert.Equal(t, "input_image", part["type"])
		got, ok := part["image_url"].(string)
		require.True(t, ok, "image_url deve ser string no responses: %v", part)
		dataURL = got
	} else {
		assert.Equal(t, "image_url", part["type"])
		obj, ok := part["image_url"].(map[string]any)
		require.True(t, ok, "image_url deve ser objeto no chat: %v", part)
		got, ok := obj["url"].(string)
		require.True(t, ok, "image_url.url deve ser string: %v", obj)
		dataURL = got
	}
	assert.Equal(t, payload, v6prDecodeDataURL(t, dataURL, prefix), "imagem inline decodifica para os bytes do GET")
}

// v6prAssertFilePart checks the inline video file part: chat wraps file_data
// and filename in a file object, responses carries them as plain fields.
func v6prAssertFilePart(t *testing.T, part map[string]any, filename string, payload []byte, responses bool) {
	t.Helper()
	const prefix = "data:video/mp4;base64,"
	var dataURL, gotName string
	if responses {
		assert.Equal(t, "input_file", part["type"])
		got, ok := part["file_data"].(string)
		require.True(t, ok, "file_data deve ser string no responses: %v", part)
		dataURL = got
		name, ok := part["filename"].(string)
		require.True(t, ok, "filename deve ser string no responses: %v", part)
		gotName = name
	} else {
		assert.Equal(t, "file", part["type"])
		obj, ok := part["file"].(map[string]any)
		require.True(t, ok, "file deve ser objeto no chat: %v", part)
		got, ok := obj["file_data"].(string)
		require.True(t, ok, "file.file_data deve ser string: %v", obj)
		dataURL = got
		name, ok := obj["filename"].(string)
		require.True(t, ok, "file.filename deve ser string: %v", obj)
		gotName = name
	}
	assert.Equal(t, filename, gotName)
	assert.Equal(t, payload, v6prDecodeDataURL(t, dataURL, prefix), "arquivo inline decodifica para os bytes do GET")
}
```

Substituir o bloco de `v6prAssertFirstBody` (linhas 251–270) por:

```go
// v6prAssertFirstBody pins the multimodal first attempt: text first with no
// degradation note, then the inline video file part and the two inline image
// parts in received order; no Linktor URL or file_url reaches the body.
func v6prAssertFirstBody(t *testing.T, env v6prEnvelope, body string, srv *v6prServer, responses bool) {
	t.Helper()
	last := env.contents[len(env.contents)-1]
	require.NotEmpty(t, last)
	require.Equal(t, byte('['), last[0], "com anexos o content é array de partes")
	parts := v6prPartsOf(t, last)
	require.Len(t, parts, 4, "texto + vídeo + duas imagens")

	text, ok := parts[0]["text"].(string)
	require.True(t, ok, "a primeira parte é a de texto: %v", parts[0])
	assert.Equal(t, v6prQuestion, text, "texto original sem nota de degradação")

	v6prAssertFilePart(t, parts[1], "clip.mp4", v6prClipPayload, responses)
	v6prAssertImagePart(t, parts[2], v6prFoto1Payload, responses)
	v6prAssertImagePart(t, parts[3], v6prFoto2Payload, responses)

	for _, attURL := range []string{srv.url("/clip.mp4"), srv.url("/foto1.png"), srv.url("/foto2.png")} {
		assert.NotContains(t, body, attURL, "primeiro POST nunca leva URL do Linktor")
	}
	assert.NotContains(t, body, "file_url", "wire de entrada nunca emite file_url")
	assert.NotContains(t, body, "127.0.0.1", "primeiro POST nunca leva host do Linktor")
}
```

Atualizar o comentário de `v6prAssertRetryBody` (linhas 272–274) para:

```go
// v6prAssertRetryBody pins the text-only retry: same model, options and
// history, string content with the original text first and three retry notes
// (one per removed part), each once.
```

Substituir o bloco de `v6prAssertNoMedia` (linhas 308–320) por:

```go
// v6prAssertNoMedia pins that the retry body carries no media and no URL:
// neither the attachment URLs nor the local ID of a sent image nor media part
// keys.
func v6prAssertNoMedia(t *testing.T, body string, srv *v6prServer) {
	t.Helper()
	for _, forbidden := range []string{
		srv.url("/clip.mp4"), srv.url("/foto1.png"), srv.url("/foto2.png"),
		v6prAttachID, "127.0.0.1",
		"image_url", "input_image", "file_url", "file_data", "input_file",
		"audio_url", "input_audio", "data:",
	} {
		assert.NotContains(t, body, forbidden, "retry sem mídia nem URL")
	}
}
```

- [ ] **Step 7: Atualizar `v6prRetryTo200`**

Substituir a função inteira (linhas 419–458) por:

```go
// v6prRetryTo200 pins the positive: a 400 with parts really sent produces
// exactly one text-only retry and the 200 completes the call.
func v6prRetryTo200(t *testing.T, ctx context.Context, style string) {
	t.Helper()
	responses := style == entity.CustomAPIStyleResponses
	okBody := v6prChatOK
	if responses {
		okBody = v6prResponsesOK
	}

	srv := newV6PRMediaServer(t,
		v6prReply{http.StatusBadRequest, v6prFailBody},
		v6prReply{http.StatusOK, okBody},
	)
	p := v6prProvider(srv.srv.URL, style, true)

	resp, err := p.Complete(ctx, v6prRequest(srv))

	calls := srv.all()
	require.Len(t, calls, 2, "400 com parte enviada exige dois POSTs")
	require.NoError(t, err)
	assert.Equal(t, 2, srv.posts())
	for _, call := range calls {
		assert.Equal(t, http.MethodPost, call.method)
		if responses {
			assert.Equal(t, "/v1/responses", call.path)
		} else {
			assert.Equal(t, "/v1/chat/completions", call.path)
		}
	}
	assert.Equal(t, 3, srv.downloads(), "vídeo e duas imagens inline: três GETs")
	assert.Equal(t, 1, srv.downloadsPath("/clip.mp4"))
	assert.Equal(t, 1, srv.downloadsPath("/foto1.png"))
	assert.Equal(t, 1, srv.downloadsPath("/foto2.png"))

	first := v6prDecode(t, calls[0].body)
	second := v6prDecode(t, calls[1].body)
	v6prAssertFirstBody(t, first, calls[0].body, srv, responses)
	v6prAssertRetryBody(t, first, second, responses)
	v6prAssertNoMedia(t, calls[1].body, srv)

	require.NotNil(t, resp)
	assert.Equal(t, "ok", resp.Content)
}
```

- [ ] **Step 8: Atualizar `v6prRetryTo401`**

Substituir a função inteira (linhas 460–498) por:

```go
// v6prRetryTo401 pins the second positive: the retry still happens, but the
// second attempt fails with 401 and the final error reports only that status,
// sanitized.
func v6prRetryTo401(t *testing.T, ctx context.Context, style string) {
	t.Helper()
	responses := style == entity.CustomAPIStyleResponses

	srv := newV6PRMediaServer(t,
		v6prReply{http.StatusTooManyRequests, v6prFailBody},
		v6prReply{http.StatusUnauthorized, v6prFailBody},
	)
	p := v6prProvider(srv.srv.URL, style, true)

	resp, err := p.Complete(ctx, v6prRequest(srv))

	calls := srv.all()
	require.Len(t, calls, 2, "429 com parte enviada permite o retry único; o segundo 401 encerra")
	require.Error(t, err)
	assert.Equal(t, 2, srv.posts())
	assert.Nil(t, resp)
	assert.EqualError(t, err, "OpenAI completion failed: API error (401)", "o erro final é o do segundo status, sanitizado")
	for _, forbidden := range []string{v6prSecret, v6prKey, "429", "127.0.0.1"} {
		assert.NotContains(t, err.Error(), forbidden, "erro final sem eco de corpo, credencial, primeiro status ou URL (R9)")
	}
	for _, call := range calls {
		assert.Equal(t, http.MethodPost, call.method)
		if responses {
			assert.Equal(t, "/v1/responses", call.path)
		} else {
			assert.Equal(t, "/v1/chat/completions", call.path)
		}
	}
	assert.Equal(t, 3, srv.downloads(), "vídeo e duas imagens inline: três GETs")

	first := v6prDecode(t, calls[0].body)
	second := v6prDecode(t, calls[1].body)
	v6prAssertFirstBody(t, first, calls[0].body, srv, responses)
	v6prAssertRetryBody(t, first, second, responses)
	v6prAssertNoMedia(t, calls[1].body, srv)
}
```

- [ ] **Step 9: Atualizar `v6prMediaOnlyRetry`**

Substituir a função inteira (linhas 500–558) por:

```go
// v6prMediaOnlyRetry pins the media-only input: with no text the first body
// carries only the inline image parts (no empty text part) and the retry is
// still a non-empty text-only body.
func v6prMediaOnlyRetry(t *testing.T, ctx context.Context, style string) {
	t.Helper()
	responses := style == entity.CustomAPIStyleResponses
	okBody := v6prChatOK
	if responses {
		okBody = v6prResponsesOK
	}

	srv := newV6PRMediaServer(t,
		v6prReply{http.StatusBadRequest, v6prFailBody},
		v6prReply{http.StatusOK, okBody},
	)
	p := v6prProvider(srv.srv.URL, style, true)
	req := &service.CompletionRequest{
		Model: v6prModel,
		Messages: []service.Message{{
			Role: "user",
			Attachments: []service.MediaAttachment{
				{Type: "image", MimeType: "image/png", Filename: "foto1.png", URL: srv.url("/foto1.png")},
				{Type: "image", MimeType: "image/png", Filename: "foto2.png", URL: srv.url("/foto2.png")},
			},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	}

	resp, err := p.Complete(ctx, req)

	calls := srv.all()
	require.Len(t, calls, 2, "apenas mídia também gera o retry único")
	require.NoError(t, err)
	assert.Equal(t, 2, srv.posts())
	assert.Equal(t, 2, srv.downloads(), "duas imagens inline: dois GETs")

	first := v6prDecode(t, calls[0].body)
	require.Len(t, first.contents, 1)
	last := first.contents[0]
	require.NotEmpty(t, last)
	require.Equal(t, byte('['), last[0], "sem texto não há parte de texto vazia: só as partes de imagem")
	parts := v6prPartsOf(t, last)
	require.Len(t, parts, 2)
	v6prAssertImagePart(t, parts[0], v6prFoto1Payload, responses)
	v6prAssertImagePart(t, parts[1], v6prFoto2Payload, responses)
	assert.NotContains(t, calls[0].body, "127.0.0.1", "primeiro POST nunca leva host do Linktor")

	second := v6prDecode(t, calls[1].body)
	require.Len(t, second.contents, 1)
	retryContent := second.contents[0]
	require.NotEmpty(t, retryContent)
	require.Equal(t, byte('"'), retryContent[0], "retry é texto-only: content string")
	var text string
	require.NoError(t, json.Unmarshal(retryContent, &text), string(retryContent))
	assert.NotEmpty(t, text, "apenas mídia gera retry não vazio")
	assert.NotContains(t, calls[1].body, "data:", "retry texto-only não leva mídia inline")
	v6prAssertNoMedia(t, calls[1].body, srv)

	require.NotNil(t, resp)
	assert.Equal(t, "ok", resp.Content)
}
```

- [ ] **Step 10: Atualizar `v6prNegatives`**

Substituir a função inteira (linhas 560–639) por:

```go
// v6prNegatives pins the negatives: none of them may retry, and the final
// errors stay sanitized (R9).
func v6prNegatives(t *testing.T, ctx context.Context) {
	t.Helper()

	// Textual 4xx: no part really sent, the 400 stands.
	srv := newV6PRServer(t, v6prReply{http.StatusBadRequest, v6prFailBody})
	p := v6prProvider(srv.srv.URL, "", true)
	_, err := p.Complete(ctx, &service.CompletionRequest{
		Model:    v6prModel,
		Messages: []service.Message{{Role: "user", Content: v6prQuestion}},
	})
	require.Error(t, err)
	assert.Equal(t, 1, srv.posts(), "4xx textual sem parte enviada não refaz")
	assert.Zero(t, srv.downloads())
	assert.EqualError(t, err, "OpenAI completion failed: API error (400)")
	v6prAssertNoEcho(t, err)

	// Fully degraded input: 404 attachments fail to fetch, zero parts, no retry.
	srvDeg := newV6PRServer(t, v6prReply{http.StatusBadRequest, v6prFailBody})
	pDeg := v6prProvider(srvDeg.srv.URL, "", true)
	_, err = pDeg.Complete(ctx, &service.CompletionRequest{
		Model: v6prModel,
		Messages: []service.Message{{
			Role:    "user",
			Content: v6prQuestion,
			Attachments: []service.MediaAttachment{
				{Type: "video", MimeType: "video/mp4", Filename: "clip.mp4", URL: srvDeg.url("/clip.mp4")},
				{Type: "sticker", Filename: "figura.bin", URL: srvDeg.url("/figura.bin")},
			},
		}},
		MaxTokens:   3,
		Temperature: 0.9,
	})
	require.Error(t, err)
	calls := srvDeg.all()
	require.Len(t, calls, 1, "tudo degradado não tem parte enviada: nenhum retry")
	assert.Equal(t, 1, srvDeg.posts())
	assert.Equal(t, 2, srvDeg.downloads(), "os dois anexos 404 são buscados")
	assert.EqualError(t, err, "OpenAI completion failed: API error (400)")
	deg := v6prDecode(t, calls[0].body)
	degLast := deg.contents[len(deg.contents)-1]
	require.Equal(t, byte('"'), degLast[0], "tudo degradado mantém content string")
	var degText string
	require.NoError(t, json.Unmarshal(degLast, &degText), string(degLast))
	assert.True(t, strings.HasPrefix(degText, v6prQuestion), "texto preservado: %q", degText)
	assert.Len(t, v6prLines(degText), 3, "texto + duas notas fetch_failed")
	assert.Contains(t, degText, "falha ao obter o arquivo", "nota do motivo fetch_failed")
	assert.NotContains(t, calls[0].body, srvDeg.url("/clip.mp4"), "URL do vídeo não vai quando degradado")
	assert.NotContains(t, calls[0].body, srvDeg.url("/figura.bin"), "URL do anexo não vai quando degradado")
	assert.NotContains(t, calls[0].body, "data:", "tudo degradado não leva mídia inline")

	// 5xx: no retry even with parts really sent.
	srv5 := newV6PRMediaServer(t, v6prReply{http.StatusInternalServerError, v6prFailBody})
	p5 := v6prProvider(srv5.srv.URL, "", true)
	_, err = p5.Complete(ctx, v6prRequest(srv5))
	require.Error(t, err)
	assert.Equal(t, 1, srv5.posts(), "5xx não permite retry mesmo com parte enviada")
	assert.Equal(t, 3, srv5.downloads(), "as três partes inline são buscadas antes do POST")
	assert.EqualError(t, err, "OpenAI completion failed: API error (500)")
	v6prAssertNoEcho(t, err)

	// Invalid JSON in a 200: decode failure never redoes the POST.
	srvBad := newV6PRMediaServer(t, v6prReply{http.StatusOK, v6prBrokenBody})
	pBad := v6prProvider(srvBad.srv.URL, "", true)
	_, err = pBad.Complete(ctx, v6prRequest(srvBad))
	require.Error(t, err)
	assert.Equal(t, 1, srvBad.posts(), "200 com JSON inválido nunca refaz")
	assert.Equal(t, 3, srvBad.downloads(), "as três partes inline são buscadas antes do POST")
	assert.EqualError(t, err, "OpenAI completion failed: invalid custom OpenAI response")
	assert.NotContains(t, err.Error(), v6prSecret, "erro sem eco do corpo inválido")

	// Transport failure: the local RoundTripper counts and fails with a sentinel
	// URL; the attempt is never repeated and the error stays sanitized.
	srvT := newV6PRMediaServer(t, v6prReply{http.StatusOK, v6prChatOK})
	pT := v6prProvider(srvT.srv.URL, "", true)
	rt := &v6prRoundTripper{}
	pT.client.httpClient.Transport = rt
	_, err = pT.Complete(ctx, v6prRequest(srvT))
	require.Error(t, err)
	assert.Equal(t, 1, rt.count(), "erro de transporte não permite retry")
	assert.Zero(t, srvT.posts(), "a falha acontece antes do servidor")
	assert.Equal(t, 3, srvT.downloads(), "as três partes inline são buscadas antes do POST")
	for _, forbidden := range []string{v6prTransportHost, "dial", "127.0.0.1"} {
		assert.NotContains(t, err.Error(), forbidden, "erro de transporte sanitizado (R9)")
	}
}
```

- [ ] **Step 11: Atualizar `v6prLogMatrix`**

Substituir o comentário e a função inteiros (linhas 671–758) por:

```go
// v6prLogMatrix applies the revision-2 ID matrix through the public Complete:
// the control case carries three canonical UUIDs (including the ID of a sent
// image) and each ID field separately receives a signed URL and a Bearer
// credential with distinct sentinels. The inline fixture degrades nothing, so
// no degradation event is emitted; the retry event JSON must carry only
// status, attachment count (three) and the canonical message_id.
func v6prLogMatrix(t *testing.T, ctx context.Context) {
	t.Helper()
	if os.Getenv(v6prLogChild) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestV6PublicRetry$/^log_matriz$")
		cmd.Env = append(os.Environ(), v6prLogChild+"=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)

		retries := v6prLogEvents(t, text, v6prRetryLog)
		require.Len(t, retries, 7, "um evento de retry por execução: controle + 6 mutações")
		assert.Empty(t, v6prLogEvents(t, text, v6prDegradedLog),
			"o fixture inline não degrada mais: nenhum evento de degradação")

		for i := range retries {
			// Runs 1 and 2 mutate req.MessageID: the field must be omitted.
			v6prAssertMessageID(t, retries[i], i != 1 && i != 2, "retry")
			v6prAssertIDKeys(t, retries[i], "retry")
			assert.EqualValues(t, http.StatusBadRequest, retries[i]["status"], "retry %d: status da primeira tentativa", i)
			assert.EqualValues(t, 3, retries[i]["attachment_count"], "retry %d: três partes enviadas", i)
		}
		assert.Contains(t, text, `"message_id":"`+v6prMessageID+`"`)

		for _, forbidden := range []string{
			"conversation_id", "attachment_id", v6prConvID, v6prAttachID,
			"v6pr_msg_sig", "v6pr_msg_token",
			"v6pr_conv_sig", "v6pr_conv_token",
			"v6pr_att_sig", "v6pr_att_token",
			"cdn.v6pr.example", "https://",
			v6prKey, v6prSecret, "127.0.0.1",
			"image/png", "video/mp4",
			"foto1.png", "foto2.png", "clip.mp4",
		} {
			assert.NotContains(t, text, forbidden, "log sem IDs proibidos, sentinelas, MIME ou credencial (R9)")
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	run := func(mutate func(*service.CompletionRequest)) {
		srv := newV6PRMediaServer(t,
			v6prReply{http.StatusBadRequest, v6prFailBody},
			v6prReply{http.StatusOK, v6prChatOK},
		)
		p := v6prProvider(srv.srv.URL, entity.CustomAPIStyleChatCompletions, true)
		req := v6prRequest(srv)
		if mutate != nil {
			mutate(req)
		}
		_, err := p.Complete(ctx, req)
		require.NoError(t, err, "400 com partes permite o retry; depois 200")
		require.Equal(t, 2, srv.posts(), "dois POSTs por execução")
		require.Equal(t, 3, srv.downloads(), "três GETs por execução")
	}

	run(nil) // controle: três UUIDs canônicos, incluindo o ID da imagem enviada
	for _, mutate := range []func(*service.CompletionRequest){
		func(r *service.CompletionRequest) {
			r.MessageID = "https://cdn.v6pr.example/a.png?sig=v6pr_msg_sig"
		},
		func(r *service.CompletionRequest) {
			r.MessageID = "Bearer v6pr_msg_token"
		},
		func(r *service.CompletionRequest) {
			r.ConversationID = "https://cdn.v6pr.example/a.png?sig=v6pr_conv_sig"
		},
		func(r *service.CompletionRequest) {
			r.ConversationID = "Bearer v6pr_conv_token"
		},
		func(r *service.CompletionRequest) {
			r.Messages[2].Attachments[1].ID = "https://cdn.v6pr.example/a.png?sig=v6pr_att_sig"
		},
		func(r *service.CompletionRequest) {
			r.Messages[2].Attachments[1].ID = "Bearer v6pr_att_token"
		},
	} {
		run(mutate)
	}
}
```

`v6prNegativeLogs` e `v6prNativeNoRetry` permanecem inalterados.

- [ ] **Step 12: Rodar o teste e confirmar PASS**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6PublicRetry$' -count=1`
Expected: PASS em todos os subtestes (`400_para_200_*`, `429_para_401_*`, `somente_midia_*`,
`log_matriz`, `negativos`, `nativo_400_com_anexos`, `log_negativos`).

- [ ] **Step 13: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída do comando e confirmar que apenas
`internal/adapters/ai/openai/custom_retry_test.go` foi alterado.

---

### Task 5: Fixture inline no dispatch (`complete_dispatch_test.go` — divergência declarada)

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/complete_dispatch_test.go` — único arquivo desta task.
  Divergência da lista da spec (ver Assumption 1): sem esta correção `TestV6Dispatch` permanece
  vermelho e o gate da suíte completa não fecha.

**Critério de aceite:** o fixture de imagem do dispatch passa a ser servido por
`newV6cdMediaServer` (helper já existente no arquivo) em vez do host externo `cdn.v14.example`;
`v6cdImageReq(imageURL string)` recebe a URL do servidor de teste; os dois subtestes que dependem
de partes realmente enviadas (`bloqueio_no_post_de_retry_exclui_provider`,
`aquisicao_seguinte_apos_falha_no_segundo_post`) passam a usar essa URL, provam o GET único e o
retry texto-only sem mídia; o restante do arquivo fica inalterado.

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6Dispatch$' -count=1` —
Expected: PASS em todos os subtestes.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/complete_dispatch_test.go` após o report do implementer e a
aprovação do `revisor-pleno` na task (com `code-review-graph update` antes do commit).

**Interfaces:**
- Consumes: `newV6cdMediaServer(t, payload, arrived, gate)` e `v6cdMediaServer.srv`/`count()`
  (já existentes no arquivo); `v6cdImageReq`.
- Produces: `v6cdPNGPayload`; `v6cdImageReq(imageURL string)`.

- [ ] **Step 1: Remover a constante `v6cdImageURL` e adicionar o payload PNG**

Remover as linhas 26–28 (comentário + `v6cdImageURL`):

```go
	// v6cdImageURL é o anexo imagem por URL: externa, sem GET (imagem por URL
	// não é baixada) e com query assinada que nenhum corpo pode levar.
	v6cdImageURL = "https://cdn.v14.example/foto.png?sig=v14_signed_query"
```

E, após `var v6cdWAVPayload = ...` (linha 60), adicionar:

```go
// v6cdPNGPayload é o payload PNG servido no GET do anexo de imagem inline.
var v6cdPNGPayload = []byte("\x89PNG\r\n\x1a\nv6cd-png")
```

- [ ] **Step 2: Atualizar `v6cdImageReq` para receber a URL do servidor de teste**

Substituir o comentário e a função (linhas 213–231) por:

```go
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
```

- [ ] **Step 3: Atualizar `bloqueio_no_post_de_retry_exclui_provider`**

Substituir o subteste (linhas 365–409) por:

```go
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
```

- [ ] **Step 4: Atualizar `aquisicao_seguinte_apos_falha_no_segundo_post`**

Substituir o subteste (linhas 473–489) por:

```go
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
```

- [ ] **Step 5: Rodar o teste e confirmar PASS**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6Dispatch$' -count=1`
Expected: PASS em todos os subtestes (em especial
`bloqueio_no_post_de_retry_exclui_provider` e `aquisicao_seguinte_apos_falha_no_segundo_post`).

- [ ] **Step 6: Reportar o resultado e deixar o arquivo sem commit**

Reportar a saída do comando, declarar a divergência (arquivo fora da lista da spec), e confirmar
que apenas `internal/adapters/ai/openai/complete_dispatch_test.go` foi alterado.

---

### Task 6: Comentário de contrato em `request_body.go`

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/request_body.go` — único arquivo desta task (somente
  comentário).

**Critério de aceite:** o comentário de `mapMessages` passa a declarar "toda mídia inline, sem
recusa local por tipo/MIME; falha de fetch/limite degrada; rejeição do provedor segue retry
texto-only"; nenhuma linha de código muda; `gofmt` limpo.

**Verify:** `gofmt -l internal/adapters/ai/openai/request_body.go` — Expected: sem saída.
`go build ./internal/adapters/ai/openai` — Expected: PASS.
`git diff --name-only -- internal/adapters/ai/openai/request_body.go` — Expected: somente
`internal/adapters/ai/openai/request_body.go`. Revisar
`git diff -- internal/adapters/ai/openai/request_body.go` e confirmar que só há comentários
alterados.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/request_body.go` após o report do implementer e a aprovação do
`revisor-pleno` na task.

**Interfaces:**
- Consumes: comentário existente de `mapMessages` (linhas 20–28).
- Produces: comentário de contrato inline no arquivo.

- [ ] **Step 1: Substituir o comentário de `mapMessages` (linhas 20–28) por**

```go
// mapMessages maps the service request onto the intermediate messages of the
// custom wire: history keeps role and text untouched, and only the current
// (last) message maps its attachments, in received order, against the
// aggregate media balance starting at media.MaxMediaBytes (R1/R4). Every
// attachment is sent inline — there is no local refusal by type or MIME; a
// fetch or size failure degrades locally, while a provider rejection follows
// the text-only retry. Each accepted part adds the part, its retryNote and the
// cost debit; each local failure adds a note and exactly one
// ai_attachment_degraded log. A canceled context aborts the mapping with no
// part, note or log for the canceled attachment: the context is checked on
// entry and again after every mapping, including after a download (R4).
```

- [ ] **Step 2: Verificar formatação, build e diff**

Run: `gofmt -l internal/adapters/ai/openai/request_body.go`
Expected: sem saída.

Run: `go build ./internal/adapters/ai/openai`
Expected: PASS.

Run: `git diff -- internal/adapters/ai/openai/request_body.go`
Expected: apenas linhas de comentário alteradas; nenhum código.

- [ ] **Step 3: Reportar o resultado e deixar o arquivo sem commit**

Confirmar que apenas `internal/adapters/ai/openai/request_body.go` foi alterado.

---

### Task 7: Comentário de contrato em `complete_chat.go`

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/complete_chat.go` — único arquivo desta task (somente
  comentário).

**Critério de aceite:** o comentário de `completeCustomChat` declara "toda mídia inline, sem
recusa local por tipo/MIME; falha de fetch/limite degrada; rejeição do provedor segue retry
texto-only"; nenhuma linha de código muda; `gofmt` limpo.

**Verify:** `gofmt -l internal/adapters/ai/openai/complete_chat.go` — Expected: sem saída.
`go build ./internal/adapters/ai/openai` — Expected: PASS.
`git diff --name-only -- internal/adapters/ai/openai/complete_chat.go` — Expected: somente
`internal/adapters/ai/openai/complete_chat.go`. Revisar
`git diff -- internal/adapters/ai/openai/complete_chat.go` e confirmar que só há comentários
alterados.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/complete_chat.go` após o report do implementer e a aprovação
do `revisor-pleno` na task.

**Interfaces:**
- Consumes: comentário existente de `completeCustomChat` (linhas 12–22).
- Produces: comentário de contrato inline no arquivo.

- [ ] **Step 1: Substituir o comentário de `completeCustomChat` (linhas 12–22) por**

```go
// completeCustomChat runs one custom Chat Completions completion (R3–R6/R8/R9 ->
// A1–A3): every input attachment is sent inline — there is no local refusal by
// type or MIME; a fetch or size failure degrades locally, while a provider
// rejection follows the text-only retry. completionBodies maps the request once
// into the first body and the text-only rebuild closure of R5; the first body
// goes to /chat/completions through the completion transport with the
// completion scanner in non-strict mode and a raw destination, and the single
// retry is postWithRetry's text-only rebuild gated on the sent-part count.
// After a successful 200 the raw body is extracted exactly once by extractChat
// against the normalized client credential — no decode or validation retry —
// and every failure leaves the function exactly once through the shared
// "OpenAI completion failed: " wrapper, preserving errors.As (R9). LatencyMs
// covers the whole call, including wait, download and retry.
```

- [ ] **Step 2: Verificar formatação, build e diff**

Run: `gofmt -l internal/adapters/ai/openai/complete_chat.go`
Expected: sem saída.

Run: `go build ./internal/adapters/ai/openai`
Expected: PASS.

Run: `git diff -- internal/adapters/ai/openai/complete_chat.go`
Expected: apenas linhas de comentário alteradas; nenhum código.

- [ ] **Step 3: Reportar o resultado e deixar o arquivo sem commit**

Confirmar que apenas `internal/adapters/ai/openai/complete_chat.go` foi alterado.

---

### Task 8: Comentário de contrato em `complete_responses.go`

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/complete_responses.go` — único arquivo desta task (somente
  comentário).

**Critério de aceite:** o comentário de `completeCustomResponses` declara "toda mídia inline, sem
recusa local por tipo/MIME; falha de fetch/limite degrada; rejeição do provedor segue retry
texto-only"; nenhuma linha de código muda; `gofmt` limpo.

**Verify:** `gofmt -l internal/adapters/ai/openai/complete_responses.go` — Expected: sem saída.
`go build ./internal/adapters/ai/openai` — Expected: PASS.
`git diff --name-only -- internal/adapters/ai/openai/complete_responses.go` — Expected: somente
`internal/adapters/ai/openai/complete_responses.go`. Revisar
`git diff -- internal/adapters/ai/openai/complete_responses.go` e confirmar que só há comentários
alterados.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/complete_responses.go` após o report do implementer e a
aprovação do `revisor-pleno` na task.

**Interfaces:**
- Consumes: comentário existente de `completeCustomResponses` (linhas 12–22).
- Produces: comentário de contrato inline no arquivo.

- [ ] **Step 1: Substituir o comentário de `completeCustomResponses` (linhas 12–22) por**

```go
// completeCustomResponses runs one completion against the custom Responses
// endpoint: every input attachment is sent inline — there is no local refusal
// by type or MIME; a fetch or size failure (or the 50 MiB encoded audio cap)
// degrades locally, while a provider rejection follows the text-only retry.
// completionBodies prepares the first body and the text-only retry closure
// once, the POST to /responses goes through postWithRetry with the completion
// scanner in strict mode, and the decoded body is validated once by
// ValidateResponsesAndMedia — never through CreateResponse, ValidateResponses
// or a second decode. The discards become 1-based issues: on failure they are
// logged before the error is returned, on success they travel to V4 through
// the response, and the attachment names number the accepted media in order,
// so discarded candidates never consume a name number. Every error leaves
// under the single completion prefix, wrapped once, keeping errors.As/Is
// intact.
```

- [ ] **Step 2: Verificar formatação, build e diff**

Run: `gofmt -l internal/adapters/ai/openai/complete_responses.go`
Expected: sem saída.

Run: `go build ./internal/adapters/ai/openai`
Expected: PASS.

Run: `git diff -- internal/adapters/ai/openai/complete_responses.go`
Expected: apenas linhas de comentário alteradas; nenhum código.

- [ ] **Step 3: Reportar o resultado e deixar o arquivo sem commit**

Confirmar que apenas `internal/adapters/ai/openai/complete_responses.go` foi alterado.

---

### Task 9: Comentário de contrato em `complete_dispatch.go`

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/complete_dispatch.go` — único arquivo desta task (somente
  comentário).

**Critério de aceite:** o comentário de `completeCustomMultimodal` declara "toda mídia inline,
sem recusa local por tipo/MIME; falha de fetch/limite degrada; rejeição do provedor segue retry
texto-only"; nenhuma linha de código muda; `gofmt` limpo.

**Verify:** `gofmt -l internal/adapters/ai/openai/complete_dispatch.go` — Expected: sem saída.
`go build ./internal/adapters/ai/openai` — Expected: PASS.
`git diff --name-only -- internal/adapters/ai/openai/complete_dispatch.go` — Expected: somente
`internal/adapters/ai/openai/complete_dispatch.go`. Revisar
`git diff -- internal/adapters/ai/openai/complete_dispatch.go` e confirmar que só há comentários
alterados.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/complete_dispatch.go` após o report do implementer e a
aprovação do `revisor-pleno` na task.

**Interfaces:**
- Consumes: comentário existente de `completeCustomMultimodal` (linhas 11–20).
- Produces: comentário de contrato inline no arquivo.

- [ ] **Step 1: Substituir o comentário de `completeCustomMultimodal` (linhas 11–20) por**

```go
// completeCustomMultimodal scopes one whole custom completion — input GET,
// POST and the single text-only retry — with the process-wide slot (R7 -> A4):
// the slot is acquired before any preparation, so no other custom provider
// touches the network while a completion holds it, the error is propagated
// as-is (errors.Is identifies context deadlines), and the release is
// registered with defer immediately after success, freeing the slot on every
// exit including errors and cancellation. Input media is always inline for
// both styles — there is no local refusal by type or MIME; a fetch or size
// failure degrades locally, while a provider rejection follows the text-only
// retry that lives inside each style's postWithRetry and never re-acquires the
// slot. Style selection ignores attachments (finding 7): only
// entity.CustomAPIStyleResponses goes to Responses; empty and every other
// style follow Chat.
```

- [ ] **Step 2: Verificar formatação, build e diff**

Run: `gofmt -l internal/adapters/ai/openai/complete_dispatch.go`
Expected: sem saída.

Run: `go build ./internal/adapters/ai/openai`
Expected: PASS.

Run: `git diff -- internal/adapters/ai/openai/complete_dispatch.go`
Expected: apenas linhas de comentário alteradas; nenhum código.

- [ ] **Step 3: Reportar o resultado e deixar o arquivo sem commit**

Confirmar que apenas `internal/adapters/ai/openai/complete_dispatch.go` foi alterado.

---

## Phase 2: Nível 2 do grafo — remoção do vocabulário `unsupported_*` em produção (GREEN)

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as Task 1 is approved and committed.

### Task 10: Remover o vocabulário `unsupported_*` de `input_media.go`

**Depends on:** [1] — fecha o RED de `input_media_test.go` (Task 1).

**Files:**
- Modify: `internal/adapters/ai/openai/input_media.go` — único arquivo desta task.

**Critério de aceite:** `degradeUnsupportedType`/`degradeUnsupportedMIME` e seus ramos somem;
ficam `invalid_url`, `too_large`, `empty_download`, `fetch_failed`, `provider_rejected`; motivo
fora do vocabulário cai em `default` (`"anexo não suportado"`) e `isClosedDegradeReason` devolve
`false`; nenhuma outra linha do arquivo muda (imports intocados).

**Verify:** `go test ./internal/adapters/ai/openai -run '^TestV6(Notes|Fetch)$' -count=1` —
Expected: PASS. `git grep -n -E 'degradeUnsupported|unsupported_type|unsupported_mime' -- internal/adapters/ai/openai/input_media.go`
— Expected: sem saída (exit 1). `go build ./internal/adapters/ai/openai` — Expected: PASS.

**Commit (controller only):** o implementer deixa o arquivo sem commit; o controller commita
apenas `internal/adapters/ai/openai/input_media.go` após o report do implementer e a aprovação do
`revisor-pleno` na task (com `code-review-graph update` antes do commit). Após este commit GREEN,
o controller executa o "Procedimento de lint".

**Interfaces:**
- Consumes: contrato negativo fixado pela Task 1.
- Produces: vocabulário fechado com 5 motivos (`degradeInvalidURL`, `degradeTooLarge`,
  `degradeEmptyDownload`, `degradeFetchFailed`, `degradeProviderRejected`).

- [ ] **Step 1: Confirmar o baseline RED da Task 1**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6Notes$' -count=1`
Expected: FAIL (RED) em `unsupported_reason_rejected`/`log_matriz` (Task 1 já commitada).

- [ ] **Step 2: Remover as duas constantes do bloco `const`**

Substituir o bloco `const (...)` (`input_media.go:16-28`) por:

```go
// Closed degradation vocabulary (R4): the only reason values allowed in notes
// and in the ai_attachment_degraded log. Anything outside this set is omitted
// from logs and described generically in notes, so a hostile type/MIME/reason
// can never leak (R9).
const (
	degradeInvalidURL       = "invalid_url"
	degradeTooLarge         = "too_large"
	degradeEmptyDownload    = "empty_download"
	degradeFetchFailed      = "fetch_failed"
	degradeProviderRejected = "provider_rejected"
)
```

- [ ] **Step 3: Remover os dois ramos de `degradeReasonDetail`**

Substituir a função (`input_media.go:99-118`) por:

```go
func degradeReasonDetail(reason string) string {
	switch reason {
	case degradeInvalidURL:
		return "URL inválida"
	case degradeTooLarge:
		return "tamanho acima do limite"
	case degradeEmptyDownload:
		return "arquivo vazio"
	case degradeFetchFailed:
		return "falha ao obter o arquivo"
	case degradeProviderRejected:
		return "o provedor rejeitou a solicitação com mídia"
	default:
		return "anexo não suportado"
	}
}
```

- [ ] **Step 4: Remover os dois motivos de `isClosedDegradeReason`**

Substituir a função (`input_media.go:154-163`) por:

```go
func isClosedDegradeReason(reason string) bool {
	switch reason {
	case degradeInvalidURL, degradeTooLarge, degradeEmptyDownload,
		degradeFetchFailed, degradeProviderRejected:
		return true
	default:
		return false
	}
}
```

- [ ] **Step 5: Rodar o teste e confirmar GREEN e o grep do vocabulário**

Run: `go test ./internal/adapters/ai/openai -run '^TestV6(Notes|Fetch)$' -count=1`
Expected: PASS.

Run: `git grep -n -E 'degradeUnsupported|unsupported_type|unsupported_mime' -- internal/adapters/ai/openai/input_media.go`
Expected: sem saída (exit 1).

Run: `go build ./internal/adapters/ai/openai`
Expected: PASS.

- [ ] **Step 6: Reportar o resultado e deixar o arquivo sem commit**

Reportar as saídas dos comandos e confirmar que apenas
`internal/adapters/ai/openai/input_media.go` foi alterado.

---

## Phase 3: Nível 3 do grafo — gate final da E3

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as all tasks 1–10 are approved and committed.

### Task 11: Gate final da E3 (suíte completa, lint, greps e matriz de propriedade)

**Depends on:** [1, 2, 3, 4, 5, 6, 7, 8, 9, 10] — Tasks 1–10 aprovadas e commitadas.

**Files:**
- Nenhum arquivo (task de verificação sem diff, mesma exceção do gate da E0/E2). Não commitar.

**Critério de aceite:** `go test ./internal/adapters/ai/openai/... -count=1` verde; lint do
procedimento sem avisos; greps dos critérios de aceite conformes; diff contra a base efetiva
contendo somente o plano aprovado + os 10 arquivos da E3 (9 da spec + `complete_dispatch_test.go`
da divergência); nenhum código de produção fora de `input_media.go` e comentários alterado;
`input_chat.go`, `input_responses.go` e `custom_types.go` intocados; worktree limpo.

**Verify:** os comandos dos Steps 1–5 abaixo no worktree da branch
`feat/issue-35-e3-convergencia-inline`.

**Commit (controller only):** sem commit (verificação sem diff). Registrar no relatório do
controller as saídas dos comandos para o PR.

**Interfaces:**
- Consumes: os arquivos commitados nas Tasks 1–10 e o plano aprovado
  `docs/superpowers/2026-12-21-122004-ai-inline-media-e3-convergencia/plano-e3-convergencia.md`.
- Produces: evidência do gate final da spec E3 para o PR da branch.

- [ ] **Step 1: Rodar a suíte COMPLETA do pacote**

Run: `go test ./internal/adapters/ai/openai/... -count=1`
Expected: PASS (todos os top-level do pacote, incluindo `TestV6Bodies`, `TestV6Dispatch`,
`TestV6PublicRetry`, `TestV6Wire`, `TestV6InlineSize`, além de `TestV6ChatInput`,
`TestV6CompleteChat`, `TestV6ResponsesInput`, `TestV6CompleteResponses`, `TestV6Retry`,
`TestV6Budget` e demais).

- [ ] **Step 2: Rodar o gate de lint**

Run: procedimento da seção "Procedimento de lint" (cópia LF do HEAD + binário isolado v2.16.0 +
config v2 + `--new-from-rev $(git merge-base feat/issue-35-inline-media HEAD)`), no worktree da
branch.
Expected: exit 0 (`0 issues.`), sem avisos novos nos arquivos da E3 (incluindo `misspell`,
`goimports`/`gofmt`, `unused`, `unconvert`).

- [ ] **Step 3: Rodar os greps dos critérios de aceite**

```powershell
rg -n "unsupported_type|unsupported_mime" internal/adapters/ai/openai
rg -n "unsupported_type|unsupported_mime" internal/adapters/ai/openai --glob '!*_test.go'
rg -n "image_url|file_url|audio_url" internal/adapters/ai/openai/request_body_test.go internal/adapters/ai/openai/custom_wire_test.go internal/adapters/ai/openai/custom_retry_test.go
git grep -n "file_url" -- internal/adapters/ai/openai/request_body_test.go internal/adapters/ai/openai/custom_wire_test.go internal/adapters/ai/openai/custom_retry_test.go
```

Expected:
- 1º grep: apenas ocorrências em `internal/adapters/ai/openai/input_media_test.go` como usos
  negativos explícitos: a asserção de rejeição em `unsupported_reason_rejected`, a lista
  `forbidden` do ramo pai de `log_matriz` e as chamadas negativas
  `logAttachmentDegraded(req, att, "unsupported_type")`/`"unsupported_mime"` no ramo filho, que
  provam a omissão desses motivos do log; nenhuma ocorrência em produção;
- 2º grep (produção): vazio (exit 1);
- 3º grep: somente usos inline nas asserções (`image_url` objeto/string de data URL no Chat e no
  Responses; `audio_url` data URL inline no Responses) e usos negativos de `file_url`
  (`assert.NotContains` em `v6rbRequest`, `TestV6InlineSize` e `v6prAssertFirstBody`; comentário
  de `v6prAssertFirstBody`; item da lista `forbidden` de `v6prAssertNoMedia`);
- 4º grep: somente usos negativos de `file_url`: `assert.NotContains(..., "file_url", ...)` em
  `request_body_test.go`, `custom_wire_test.go` e `custom_retry_test.go`, o comentário de
  `v6prAssertFirstBody` e o item `"file_url"` da lista `forbidden` de `v6prAssertNoMedia`;
  nenhuma leitura/emissão de `file_url` em produção ou no wire de entrada.

- [ ] **Step 4: Conferir a matriz de propriedade de arquivos e o escopo de produção**

```powershell
$base = (git merge-base HEAD feat/issue-35-inline-media).Trim()
git diff --name-status $base HEAD
git diff --name-status $base HEAD -- internal/adapters/ai/openai/input_chat.go internal/adapters/ai/openai/input_responses.go internal/adapters/ai/openai/custom_types.go internal/adapters/ai/openai/inline_media.go
git diff --name-status $base HEAD --diff-filter=D
git diff $base HEAD -- internal/adapters/ai/openai/request_body.go internal/adapters/ai/openai/complete_chat.go internal/adapters/ai/openai/complete_responses.go internal/adapters/ai/openai/complete_dispatch.go
git status --porcelain
```

Expected:
- `git diff --name-status $base HEAD` lista somente:
  - `A docs/superpowers/2026-12-21-122004-ai-inline-media-e3-convergencia/plano-e3-convergencia.md`
  - `M internal/adapters/ai/openai/input_media.go`
  - `M internal/adapters/ai/openai/input_media_test.go`
  - `M internal/adapters/ai/openai/request_body_test.go`
  - `M internal/adapters/ai/openai/custom_wire_test.go`
  - `M internal/adapters/ai/openai/custom_retry_test.go`
  - `M internal/adapters/ai/openai/complete_dispatch_test.go` (divergência declarada)
  - `M internal/adapters/ai/openai/request_body.go`
  - `M internal/adapters/ai/openai/complete_chat.go`
  - `M internal/adapters/ai/openai/complete_responses.go`
  - `M internal/adapters/ai/openai/complete_dispatch.go`
- segundo comando (E1/E2/base): vazio;
- terceiro (deletados): vazio;
- quarto: diff dos 4 arquivos de produção contém somente linhas de comentário (nenhuma linha de
  código);
- `git status --porcelain` vazio (exceto os não rastreados pré-existentes
  `web/admin/AGENTS.md`/`web/admin/CLAUDE.md`, fora do escopo e de qualquer commit).

- [ ] **Step 5: Reportar o resultado do gate final (sem commit)**

Registrar as saídas de testes, lint, greps, diff e `git status` no relatório do controller para o
PR.
