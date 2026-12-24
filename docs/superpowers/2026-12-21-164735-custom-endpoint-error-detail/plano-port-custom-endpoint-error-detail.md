# Plano — PR 7: Detalhe sanitizado do erro do endpoint custom

Branch: `fix/custom-endpoint-error-detail-upstream` (posição 6; empilhado sobre `feat/bot-output-defaults-upstream`; commit `5d7ccd62` apenas como ID histórico de evidência local) · Issue upstream: **#167** · Origem: squash `b2135494` (fork PR #45)

## O que muda
1. **`internal/api/handlers/bot.go`** — branch `resp.StatusCode != http.StatusOK` de
   `fetchCustomModels` (usado por `BotHandler.CustomModels` em `bot.go:815` e, no caminho
   `custom`, por `AIHandler.ValidateProviderModels` em `internal/api/handlers/ai.go:588`)
   passa a compor `custom endpoint returned HTTP <status>[: <detalhe sanitizado>]` em vez da
   mensagem fixa `custom endpoint returned an unexpected response`. Status HTTP e código de
   erro continuam **502 / `BAD_GATEWAY`**.
   - `customEndpointErrorDetail(resp, apiKey)` (`bot.go:1034`): lê até
     `upstreamerr.MaxErrorBodyBytes` (8 KiB); devolve `""` (omite o detalhe) em erro de
     leitura, corpo vazio/branco, corpo que atinge o limite (`len(raw) >= 8192`), detalhe
     ausente, token residual detectado após `Redact` (texto inteiro, sem truncar) ou no
     resultado final, ou detalhe final com UTF-8 inválido.
   - `jsonErrorDetail` / `jsonStringValue` (`bot.go:1228`/`1254`): extrai `error.message`
     (envelope OpenAI), `error` quando string, `message` ou `detail` de forma independente
     (campo irmão de tipo incompatível não descarta os demais); JSON sem esses campos ou
     corpo não-JSON caem no corpo cru com `TrimSpace`.
   - `containsTokenVariant` (`bot.go:1196`): falha fechado via `upstreamerr.ContainsKey`
     sobre BFS limitado (dedupe, teto de 64 variantes) de `decodeJSONEscapes`
     (`bot.go:1057`: `\" \\ \/ \b \f \n \r \t`, `\uXXXX`, pares UTF-16 válidos; escapes
     inválidos preservados literalmente), `lenientPercentDecode` (`bot.go:1124`: `%XX` e
     `%uXXXX`/`%UXXXX`, pares UTF-16, `%` inválido preservado) e `html.UnescapeString`.
2. **`internal/adapters/ai/upstreamerr/upstreamerr.go`** — `Redact(text, apiKey)` é extraído
   de `sanitize` (mesma redação — formas crua, JSON-escaped e URL-encoded, mais corte de
   sufixo de chave truncada — **sem** truncar). `New(...).Body` continua
   `sanitize` = `Redact` + corte em `MaxDiagnosticRunes` (512 runas), comportamento
   inalterado. O handler usa `Redact` para verificar (`containsTokenVariant`) o texto
   inteiro já redigido antes do corte e depois `upstreamerr.New(resp.StatusCode, detail,
   apiKey).Body` para o valor final (novo contrato: a omissão do detalhe é verificada no
   texto inteiro, inclusive token após o ponto de corte).
3. **Testes** — `internal/api/handlers/bot_custom_models_test.go` (expectativa antiga
   atualizada + tabela e casos dedicados, ver abaixo) e
   `internal/adapters/ai/upstreamerr/upstreamerr_test.go`
   (`TestUpstreamError_Redact_DoesNotTruncate`).
4. **Docs do fork preservados** no branch: `docs/superpowers/2026-12-21-164735-custom-endpoint-error-detail/spec-custom-endpoint-error-detail.md`
   e `plano-custom-endpoint-error-detail.md` (originais do fork intactos). O plano de port
   será gravado na mesma pasta com nome distinto: `plano-port-custom-endpoint-error-detail.md`
   (F3a).

## Contrato de sanitização (issue #167, linhas 7–16) — mapeamento ponto a ponto
- **Formato da mensagem**: `custom endpoint returned HTTP <status>: <detalhe sanitizado>`
  (ex.: `custom endpoint returned HTTP 401: Invalid API key provided.`); sem detalhe →
  `custom endpoint returned HTTP <status>`. Status/código permanecem 502 / `BAD_GATEWAY`.
  Implementado em `bot.go:991-996` (`fetchCustomModels`).
- **Extração dos campos**: JSON extrai `error.message`, `error` (string), `message` ou
  `detail`, **de forma independente** (ordem: `error` string / `error.message` → `message`
  → `detail`); corpo não-JSON ou JSON sem esses campos → corpo cru trim. Implementado em
  `jsonErrorDetail`/`jsonStringValue` (`bot.go:1228-1263`: `jsonErrorDetail` 1228-1250, `jsonStringValue` 1254-1263); campos irmãos incompatíveis não
  descartam a mensagem válida.
- **Proteção do token, inclusive codificado**: sanitização com
  `upstreamerr.New(statusCode, detail, apiKey).Body` (redige token efetivo cru,
  JSON-escaped e URL-encoded) e **omissão do detalhe** (fail-closed) quando
  `containsTokenVariant` (que usa `upstreamerr.ContainsKey`) ainda detecta o token efetivo
  no texto **após** `Redact`, inclusive após composições de escapes JSON
  (`\uXXXX`, pares UTF-16, `\/`) e percent-decoding leniente (`%XX`, `%uXXXX`/`%UXXXX`,
  dupla codificação, `%` inválido misturado); o handler também decodifica entidades HTML
  (`containsTokenVariant`, BFS limitado, `bot.go:1196-1221`). A detecção do token **não**
  roda sobre o detalhe cru: roda após `Redact` no texto inteiro ainda sem truncar
  (`bot.go:1043-1046`) e novamente no resultado final já sanitizado/truncado
  (`bot.go:1047-1049`). Assim, o token cru é redigido para `[redacted]` e o detalhe é
  preservado (`bad key [redacted]`, asserção em `bot_custom_models_test.go:121`); o detalhe é omitido quando uma
  forma residual do token sobrevive a `Redact` (percent-encoded, `%uXXXX`, entidade HTML,
  composições de escapes), quando o token só aparece após o ponto de corte, ou quando o
  resultado tem UTF-8 inválido.
- **Limite de leitura de 8 KiB**: lê no máximo `upstreamerr.MaxErrorBodyBytes` (`8*1024`);
  corpo que atinge o limite (`>= 8192`, possivelmente truncado), vazio, em branco ou
  ilegível omite o detalhe e publica apenas o status.
- **Limite de exibição de 512 runas**: `upstreamerr.New(...).Body` aplica
  `MaxDiagnosticRunes = 512` runas **após** a redação (truncamento por runas, não bytes).
- **Comportamentos inalterados**: `probeCustomEndpoint` (`bot.go:1272`) não muda;
  respostas 200 (inclusive erros in-band do probe), falhas de transporte, provedores
  não-custom, mensagens de outros caminhos e o frontend (admin já exibe `error.message` no
  toast) ficam inalterados. `TestValidate_CustomProbeFailureIs502` permanece verde.

## Critérios de aceite da issue #167 (mapeamento explícito)
- [ ] **Non-200 de `/models` em endpoint custom devolve status + detalhe sanitizado (ex.:
      `HTTP 401: Invalid API key provided.`).** `TestBotHandler_CustomModels_ErrorDetail`
      subteste `upstream invalid API key message` espera
      `custom endpoint returned HTTP 401: Invalid API key provided.`;
      `TestBotHandler_CustomModels_UpstreamErrorDoesNotReflectToken` espera
      `custom endpoint returned HTTP 401: bad key [redacted]` (status 502 no corpo).
- [ ] **Token nunca vaza no detalhe (inclusive em escapes JSON alternativos).**
      `TestBotHandler_CustomModels_ErrorDetail` (subtestes de token URL-encoded, `%uXXXX`,
      entidade HTML, `%5CuXXXX` e dupla URL, `%` inválido misturado, escapes `\uXXXX` em
      fallback JSON válido/inválido, substituto inválido antes do token, token após o ponto
      de corte, corpo > 8 KiB com token escapado) + `TestBotHandler_CustomModels_ErrorDetailSurrogatePair`,
      `TestBotHandler_CustomModels_ErrorDetailPartiallyEscapedSlash`,
      `TestBotHandler_CustomModels_ErrorDetailTokenAfterTruncation`,
      `TestBotHandler_CustomModels_ErrorDetailInvalidUTF8WithoutTruncation` — todos
      asseguram `NotContains(secret)` e as variantes proibidas, e esperam apenas
      `custom endpoint returned HTTP 401` quando aplicável.
- [ ] **Limites de leitura (8 KiB) e de exibição (512 runas) respeitados.**
      Subtestes `body over 8 KiB without token`, `body exactly 8 KiB without token` e
      `body over 8 KiB with escaped token` (detalhe omitido);
      `non-JSON body is redacted and truncated` espera `token [redacted] ` + 495 `x`
      (= 512 runas); `TestUpstreamError_New_TruncatesBody`,
      `TestUpstreamError_New_TruncatesMultibyteByRunes` e
      `TestUpstreamError_Redact_DoesNotTruncate`.
- [ ] **Testes de tabela cobrindo os formatos de corpo + casos de redação do token.**
      `TestBotHandler_CustomModels_ErrorDetail` (tabela com 23 casos) e
      `TestLenientPercentDecode_UnicodeEscapes` (tabela de 6 casos do decodificador).
- [x] **`go vet ./...` e `go build ./...` passam.** Local, exit 0 (ver "Verificação").
- [ ] **Suíte completa passa (local com skips de ambiente + equivalente integral no CI).**
      Local: `go test ./... -count=1` falha apenas nas 3 falhas pré-existentes de Windows
      (listadas em "Verificação"); com esses 3 skips
      (`go test ./... -count=1 -timeout 5m -skip "TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory"`,
      exit 0) fica verde. O equivalente integral no CI é o job `backend`
      (`.github/workflows/ci.yml:31-32`: `go test -race -count=1 ./...`, Linux, sem `-skip`; testes NATS-dependentes (burst/JetStream de `cmd/server`) fazem `t.Skip` — o CI não provisiona NATS),
      disparado após a abertura do PR contra `main` — **execução no CI pendente `[ ]`**.

## Testes de tabela e atualização de expectativas antigas
- **Tabela principal**: `TestBotHandler_CustomModels_ErrorDetail`
  (`internal/api/handlers/bot_custom_models_test.go:125-318`), 23 subtestes:
  `upstream invalid API key message`, `trims trailing token prefix only once`,
  `error string`, `top-level message`, `top-level detail`,
  `incompatible sibling field does not discard error message`,
  `json without message fields uses raw body`, `empty body shows only status`,
  `blank body shows only status`, `non-JSON body is redacted and truncated`,
  `URL-encoded token in message omits detail`,
  `URL-encoded token after truncation point omits detail`,
  `percent-u encoded token omits detail`, `HTML entity encoded token omits detail`,
  `URL-encoded JSON unicode escape omits detail`,
  `double URL-encoded JSON unicode escape omits detail`,
  `invalid percent sign with URL-encoded JSON unicode escape omits detail`,
  `escaped token in complete JSON fallback omits detail`,
  `escaped token in invalid JSON fallback omits detail`,
  `invalid high surrogate before escaped token omits detail`,
  `body over 8 KiB with escaped token omits detail`,
  `body over 8 KiB without token omits detail`,
  `body exactly 8 KiB without token omits detail`.
- **Tabela auxiliar**: `TestLenientPercentDecode_UnicodeEscapes` (`:362`), mapa input→want
  cobre `%73k`, `%u0073k`, `%U0073k`, par substituto `%uD83D%uDE00x`, `%u00zz` inválido e
  substituto isolado.
- **Casos dedicados**: `TestBotHandler_CustomModels_UpstreamErrorDoesNotReflectToken`
  (`:96`), `TestBotHandler_CustomModels_ErrorDetailTokenAfterTruncation` (`:320`),
  `TestBotHandler_CustomModels_ErrorDetailInvalidUTF8WithoutTruncation` (`:325`),
  `TestBotHandler_CustomModels_ErrorDetailSurrogatePair` (`:376`, `sk-😀x` — `sk-😀` tem
  7 bytes e é rejeitado por `ValidateCustomAPIKeyInput`, mínimo 8 bytes, antes do upstream),
  `TestBotHandler_CustomModels_ErrorDetailPartiallyEscapedSlash` (`:409`, `sk-ab\/cd/ef`);
  em `upstreamerr_test.go`: `TestUpstreamError_Redact_DoesNotTruncate`.
- **Expectativas antigas atualizadas** (`bot_custom_models_test.go`, baseline linhas
  119–122): `require.Equal(t, "custom endpoint returned an unexpected response", ...)`
  → linha 121 do branch `require.Equal(t, "custom endpoint returned HTTP 401: bad key
  [redacted]", resp.Error.Message)`; `assert.NotContains(..., secret)` mantido (linha 122);
  removidos `assert.NotContains(..., "401")` e `assert.NotContains(..., "bad key")` (linhas
  121–122 antigas), que contradiziam o novo contrato de exibir status e mensagem redigida.

## Adaptações e resoluções de conflito
- Sem conflitos: port do PR #45 do fork (squash `b2135494`) rebaseado sobre a main do pai;
  o branch está empilhado sobre o PR 6 (branch `feat/bot-output-defaults-upstream`, HEAD
  local de evidência `5cccc393`).
- `internal/adapters/ai/upstreamerr/upstreamerr.go`: `sanitize` privado foi separado em
  `Redact` exportado + `sanitize` (redação + truncamento); `New(...).Body` não mudou. Isso
  é necessário para o handler detectar token após o ponto de truncamento sem alterar o
  contrato dos demais adapters.
- `docs/superpowers/2026-12-21-164735-custom-endpoint-error-detail/`: spec e plano
  originais do fork preservados (precedente PRs #139 e #152); o plano de port deste PR
  fica na mesma pasta como `plano-port-custom-endpoint-error-detail.md` (F3a), sem
  sobrescrever o `plano-custom-endpoint-error-detail.md` do fork.

## Verificação (comandos e resultados reais — branch `fix/custom-endpoint-error-detail-upstream`, HEAD local de evidência `5d7ccd62`; ambiente Windows/`go1.27.4`, 2026-12-22)
- `go vet ./...` → **exit 0** (limpo).
- `go build ./...` → **exit 0** (limpo).
- `go test ./internal/api/handlers -run "TestBotHandler_CustomModels_(UpstreamErrorDoesNotReflectToken|ErrorDetail)" -count=1 -v`
  → **PASS**: `TestBotHandler_CustomModels_UpstreamErrorDoesNotReflectToken`,
  `TestBotHandler_CustomModels_ErrorDetail` (23/23 subtestes) e os casos
  `ErrorDetailTokenAfterTruncation`, `ErrorDetailInvalidUTF8WithoutTruncation`,
  `ErrorDetailSurrogatePair`, `ErrorDetailPartiallyEscapedSlash` (o regex casa por
  prefixo). `TestLenientPercentDecode_UnicodeEscapes` (tabela auxiliar de 6 casos) **não**
  casa com esse `-run`; roda no pacote `internal/api/handlers` na suíte completa
  (`go test ./... -count=1`).
- `go test ./internal/api/handlers -run "TestValidate_CustomProbeFailureIs502|TestBotHandler_CustomModels" -count=1`
  → **ok** (caminho de probe inalterado; todos os testes de `CustomModels` verdes).
- `go test ./internal/adapters/ai/upstreamerr -count=1` → **ok** (inclui
  `TestUpstreamError_Redact_DoesNotTruncate`, `TestUpstreamError_New_TruncatesBody`,
  `TestUpstreamError_New_TruncatesMultibyteByRunes`).
- `go test ./... -count=1` → todos os pacotes verdes **exceto as 3 falhas pré-existentes de
  Windows**, idênticas na baseline `upstream/main` (`673fa89f`) e:
  1. `TestAdapterTestSuite/TestDescarteSaiNoLog` (`internal/adapters/whatsapp`) — trava em
     `FlushFileBuffers` (`logger.Sync()` com `os.Stderr` em pipe) até o timeout de 10 min do
     pacote;
  2. `TestInferMimeType/.aac_extension` (`internal/adapters/whatsapp_official`) — registro
     MIME do Windows devolve `audio/vnd.dlna.adts` para `.aac`;
  3. `TestLocalClient_Upload_InvalidDirectory` (`internal/infrastructure/storage`) — path
     `/dev/null/impossible` vira criável no Windows e segue para nil pointer.
- `go test ./... -count=1 -timeout 5m -skip "TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory"`
  → **exit 0**, suíte inteira verde com os 3 skips pré-existentes.
- **`make test`** = `go test -v ./...` (`Makefile:30-31`): **só local**; no Windows carrega
  as mesmas 3 falhas de ambiente e **não** deve ser declarado verde irrestrito. O
  equivalente integral no CI é o job `backend` (`.github/workflows/ci.yml:31-32`:
  `go test -race -count=1 ./...`, Linux, sem `-skip`; testes NATS-dependentes (burst/JetStream de `cmd/server`) fazem `t.Skip` — o CI não provisiona NATS), que dispara **após** a abertura do PR
  contra `main` (`ci.yml:7-8`) — execução pendente `[ ]` até a abertura.
- **Admin**: N/A — nenhum arquivo do admin/frontend alterado (`npx tsc --noEmit` não se
  aplica).

## Evidência visual
**Sem print** — PR de backend puro (CONTRIBUTING.md:76 exige print para mudança visual no
admin; aqui nenhum arquivo do admin é alterado — o toast existente já exibe
`error.message`).

## Dependências (alinhadas ao body `pr-07.md`)
- **Depende de**: PR 6 (issue **#168** — defaults de saída; branch
  `feat/bot-output-defaults-upstream`, HEAD local de evidência `5cccc393`) — **mergeado
  antes**; o branch deste PR é empilhado sobre o commit do PR 6. PRs 1–4 (#163, #165, #162, #164) também
  mergeados antes (cadeia empilhada `1→2→3→4→6→7→8→9→10→11→12→13→14`, PR 5 no topo; base
  `main`).
- **Ordem de integração**: PR 1 `feat/multi-attachments-upstream` → PR 2
  `feat/ai-multimodal-custom-upstream` → PR 3 `feat/ai-inline-media-upstream` → PR 4
  `feat/super-admin-tenants-upstream` → PR 6 `feat/bot-output-defaults-upstream` → **PR 7
  `fix/custom-endpoint-error-detail-upstream`** → PR 8 (`fix/bot-test-response-upstream`,
  issue #158) → PRs 9–14; PR 5 por último. Dependência é de stack (linhagem); **não** há
  overlap de arquivos de produção com o PR 6 (o PR 6 toca `internal/domain/entity/bot.go`,
  adapters e admin/docs; este PR toca `internal/api/handlers/bot.go`,
  `internal/adapters/ai/upstreamerr/upstreamerr.go` e testes) — a nota antiga "overlaps em
  `handlers/bot.go`" no body foi corrigida.
- Referências: issues #162–#174 estão abertas no repositório pai; os PRs da cadeia serão
  abertos em ordem (F4) e referenciam essas issues; o PR 7 não depende de nenhum PR
  mergeado de terceiros.

## Pendente
- F3a: gravar este plano no branch como
  `docs/superpowers/2026-12-21-164735-custom-endpoint-error-detail/plano-port-custom-endpoint-error-detail.md`
  (nome distinto; **preservar** o `plano-custom-endpoint-error-detail.md` original do fork,
  já presente junto com a spec; sem print).
- F4: criação do PR 7 com o body `pr-bodies/pr-07.md`.
- CI: job `backend` (`go test -race -count=1 ./...`, Linux, suíte integral) e demais jobs
  disparam só após a abertura do PR (`pull_request` → `main`, `ci.yml:7-8`) — conferir
  depois da abertura, antes do merge/aprovação.

## PR
Body: `pr-bodies/pr-07.md` · Spec do fork (no branch):
`docs/superpowers/2026-12-21-164735-custom-endpoint-error-detail/spec-custom-endpoint-error-detail.md` ·
Spec do fluxo: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md`.
