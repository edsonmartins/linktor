# Plano — PR 9: Inferência multimodal de entrada para todos os provedores

Branch: `feat/ai-multimodal-all-providers-upstream` (posição 8 da cadeia) · Issue upstream: **#169** · Origem: pick único do merge commit do fork PR #56 (branch `feat/issue-46-multimodal-all-providers`, feature inteira — 88 arquivos; no branch, commit sobre a base do PR 8, branch `fix/bot-test-response-upstream`, 90 caminhos por 2 renames `openai/inline_media*.go` → `mediamap/inline*.go`; 0 arquivos em `web/admin`)

## Por quê

Só o provedor Custom processava mídia de entrada: `openai` (caminho nativo), `anthropic`,
`openrouter`, `ollama` e `opencode-go`/`opencode-zen` descartavam silenciosamente os anexos da
mensagem no `Complete` — um bot com qualquer provedor não-Custom ignorava imagens/áudio/vídeo
anexados, enquanto o mesmo bot com endpoint Custom processava. A issue #169 pede estender a
inferência multimodal de entrada (imagem, áudio, arquivo/vídeo) a todos os provedores,
reaproveitando a infraestrutura existente (fetch/validação, tetos, degradação local para
text-only e retry único).

## O que muda

1. **Fundação `mediamap`** (`internal/adapters/ai/mediamap/`), extraída do caminho custom sem
   alterar um byte do wire: `FetchWithBudget` (teto por mídia e agregado de 64 MiB por mensagem,
   política de egresso como parâmetro), preparação/degradação com vocabulário fechado
   (`invalid_url`, `too_large`, `empty_download`, `fetch_failed`, `provider_rejected`,
   `unsupported_media`), notas + logs sanitizados (`ai_attachment_degraded`), helpers inline
   (`InlineDataURL`, `InlineAudioFormat`, `InlineFilename`), `ChatPart` + subtipos, admissão de
   mídia process-wide (`AdmissionLimit = 2`, adquirida antes do primeiro GET e mantida até o fim
   do retry, cancelável via ctx; texto-only nunca adquire) e política de retry
   (`RetryEligible`/`LogRetryTextOnly`: 4xx reconhecido com anexos enviados > 0 e ctx vivo → um
   único retry texto-only; 4xx sem anexos, 5xx, timeout e cancelamento não repetem).
2. **Adapters por provedor** (P1–P5, abaixo): cada um prepara uma única vez os anexos da mensagem
   atual (a última), converte no formato nativo do provedor e aplica a política de degradação.
3. **Gate de anexos e wiring**: remove o gate `Provider == custom` do use case
   (`multimodal_input.go`) e do caminho legado (`service/bot.go`), estendendo notas de rejeição
   (mensagem não vinculada, mídia fora de escopo) a todos os provedores e removendo o log
   `ai_attachment_not_forwarded_non_custom`; `EscalateReason` deixa de anexar `err.Error()` (sem
   vazar URL/credencial/mídia). `cmd/server/main.go:2616` (`registerAIProviderBuilders`) propaga
   `AllowLocalEndpoints` aos seis builders nativos; testes de integração não-Custom em
   `cmd/server/`.

### Matriz de capacidades por provedor (specs F0/P1–P5)

| Provedor (spec) | Predicado | Imagem | Áudio | Arquivo (inclui vídeo) | Degradação local |
|---|---|---|---|---|---|
| OpenAI nativo (`P1`) | `mediamap.SupportsAll` | parte `image_url` (data URL) | parte `input_audio` (base64 + `format`) | parte `file` (`file_data` data URL + filename sanitizado) — vídeo e não-PDF incluídos | Só falha de URL/tamanho/GET (`invalid_url`, `too_large`, `empty_download`, `fetch_failed`); **sem** `unsupported_media` — tipo sem slot no provedor vira rejeição → retry único |
| OpenRouter (`P2`) | `mediamap.SupportsAll` | `image_url` (data URL) | `input_audio` | parte `file` (vídeo incluído) | Idem P1 (sem `unsupported_media`); na rejeição, classifica erro estruturado in-band (HTTP 200 com código) antes do retry |
| OpenCode Go/Zen (`P5`) | `mediamap.SupportsAll` | `image_url` (data URL) | `input_audio` | parte `file` (vídeo incluído) | Idem P1 (sem `unsupported_media`); mensagem de entrada (`Content any`) separada da de resposta (`Content string`) |
| Anthropic (`P3`) | `mediamap.SupportsAnthropic` | bloco `image` base64 **apenas** `image/jpeg`, `image/png`, `image/gif`, `image/webp` | sem slot | bloco `document` base64 **apenas** `application/pdf` | Imagem fora da whitelist (ex.: `image/bmp`), áudio, vídeo, `application/zip` e demais → nota + log `unsupported_media`, **sem GET** |
| Ollama (`P4`) | `mediamap.SupportsOllama` | `messages[i].images` base64 **sem** prefixo `data:` (somente `kind == image`, qualquer MIME; o modelo decide) | sem slot | sem slot | Áudio, vídeo, `document` e tipo desconhecido → nota + log `unsupported_media`, **sem GET** |

Regras comuns:

- **Falha de fetch/validação** degrada localmente para text-only com nota no prompt + log de
  motivo fechado, **sem nova chamada**: a única chamada ao provedor já sai texto-only.
- **Retry único**: só quando houve anexos efetivamente enviados (`sent > 0`), erro com status 4xx
  reconhecido (no OpenRouter também 4xx embutido em 200) e contexto não cancelado; a reconstrução
  texto-only reutiliza a preparação em memória (nenhum GET novo), acrescenta
  `RetryAttachmentNote` por anexo enviado e loga `ai_multimodal_retry_text_only`. Demais casos
  propagam sem retry e sem corpo/texto upstream.
- **Regressão texto-only** byte-idêntica: `content` string em OpenAI/OpenRouter/OpenCode/Ollama
  (Ollama omite `images`); Anthropic mantém o array de `ContentBlock` (system prompt intacto).
  Nenhuma parte vazia é materializada.
- **Contenção de memória**: `mediamap.DefaultAdmission` (`AdmissionLimit = 2`) é adquirida antes
  do primeiro GET e mantida até o fim do retry; `TestWorstCaseWirePeakMemory` mede o pico de
  completion de pior caso (anexo de 64 MiB → corpo ≥ 89.478.488 B) contra o teto de 640 MiB que
  sustenta o limite (pico medido no fork/port: 512,2 MiB).

## Critérios de aceite da issue #169 (mapeamento explícito)

- [x] **Anexos de mídia são enviados aos provedores nativos (OpenAI, Anthropic, OpenRouter,
  Ollama, OpenCode Go/Zen) em vez de descartados.** → Matriz acima (P1–P5) e testes de payload
  por tipo/Golden em cada adapter; gate `Provider == custom` removido do use case e do legado.
- [x] **Falha de fetch/validação de mídia degrada localmente para text-only, sem repetir a
  chamada (mesma política do caminho Custom).** → `mediamap.Prepare` gera nota + log fechado com
  `unsupported_media` sem GET para tipos sem slot (Anthropic/Ollama) e `invalid_url`/`too_large`/
  `empty_download`/`fetch_failed` para falhas de fetch; a chamada única já sai texto-only
  (nenhum POST adicional). Rejeição do provedor é o único caso de retry (um único texto-only).
- [x] **Regressão de payload texto-only garantida para todos os provedores (nenhuma parte vazia
  materializada).** → Testes de regressão byte-idêntica por provedor (`TestNativeMultimodalWireTextOnly`,
  `TestOpenRouterProvider_TextOnlyPayloadByteIdentical`, `TestProviderTextOnlyRepresentation`,
  `TestProvider_TextOnlyBodyUnchanged`, `TestOpencodeMultimodalTextOnlyByteIdentical`) + golden
  custom (`TestWireGolden`, `TestV6Wire`).
- [x] **Testes de integração por provider cobrindo sucesso com mídia e degradação.** → Tabela
  "Por provedor" abaixo e `TestGenerateAIResponse_NonCustomIntegration` em `cmd/server/`
  (sucesso com mídia, degradação de fetch e retry falho sem vazamento).
- [x] **`go vet ./...` e `go build ./...` passam (checks locais aprovados).** → `go vet ./...` e
  `go build ./...` limpos; `go test ./... -count=1` verde com os 3 skips pré-existentes de Windows
  (confirmados na baseline `upstream/main`).
- [ ] **`make test` / suíte integral (gate de CI) — execução integral pendente.** → `make test`
  (`go test -v ./...`, sem `-race`, só local) não passa neste Windows pelos 3 testes
  pré-existentes; o CI **não** roda `make test`: o job `backend` (`.github/workflows/ci.yml`)
  roda `go test -race -count=1 ./...` em Ubuntu (suíte integral, sem `-skip`; testes NATS-dependentes fazem `t.Skip` (o CI não provisiona NATS); em `cmd/server`, só `TestGenerateAIResponse_IntegrationSameConversationBurst` faz `t.Skip` e `TestGenerateAIResponse_Integration` roda via callback direto), disparado apenas
  **após a abertura do PR** (`pull_request` para `main`) — verificar antes do merge/aprovação
  (ver "Suíte completa e baseline Windows").

## Adaptações e resoluções de conflito

- **`cmd/server/main.go:2616` (`registerAIProviderBuilders`) — não é só auto-merge de rotas:**
  o commit adapta os **seis** builders nativos para propagar `in.Env.AllowLocalEndpoints` ao
  respectivo `ProviderConfig` (OpenAI `:2622`, Anthropic `:2629`, Ollama `:2637`, OpenRouter
  `:2646`, OpenCode Go `:2653`, OpenCode Zen `:2660`; 22 inserções/16 remoções). É o wiring de
  egress da spec G (requisito 3/M2), consumido pelos adapters P1–P5 via `egress.Policy`; com o
  snapshot ausente o default permanece restritivo (`false`). Verificação dedicada:
  `TestNativeProviderBuilders_ForwardAllowLocalEndpoints` (`cmd/server/native_egress_wiring_test.go:41`).
- **F0 no pacote `openai`**: extração para `mediamap` (renames `openai/inline_media.go` →
  `mediamap/inline.go` e `openai/inline_media_test.go` → `mediamap/inline_test.go`; remoção de
  `openai/input_chat.go`, `openai/input_media.go` e testes; split `ChatMessage` de entrada
  (`Content any`) vs `ChatResponseMessage` de resposta (`Content string`); erro tipado sem texto
  upstream; `RestrictRedirects: !config.CustomEndpoint` no caminho nativo). Wire do caminho
  custom byte-idêntico (golden).
- **F0 em `internal/api/handlers/bot.go`**: `probeCustomEndpoint` passa a decodificar `message`
  em `*openai.ChatResponseMessage` (split do F0; diff do fork `:28445-28459`). Gate do fork após a
  adaptação: `go test ./internal/api/handlers -run 'TestProbeCustomEndpoint|TestValidate' -count=1`
  (testes em `bot_custom_style_probe_test.go:82` e `ai_validate_style_test.go:239-245`) — incluído
  na verificação específica abaixo.
- **G no use case/legado**: remoção das condições `bot.Provider == entity.AIProviderCustom` em
  `usecase/multimodal_input.go` e `service/bot.go`; remoção do log
  `ai_attachment_not_forwarded_non_custom` (zero ocorrências em `*.go`); `EscalateReason` literal
  `"AI generation failed"` (sem `err.Error()`).
- **Admin intocado** (0 arquivos em `web/admin`); sem revert de #146/#160/#161 e sem reintroduzir conflito com #159.

## Verificação (específica)

Build/vet (todo o repositório):
- `go build ./...` → exit 0.
- `go vet ./...` → exit 0.

Testes por pacote (todos `-count=1`; **Expected: `PASS`/`ok`**):
- `go test ./internal/adapters/ai/mediamap/... -count=1`
- `go test ./internal/adapters/ai/openai/... -count=1`
- `go test ./internal/adapters/ai/openrouter/... ./internal/adapters/ai/upstreamerr/... -count=1`
- `go test ./internal/adapters/ai/anthropic/... -count=1`
- `go test ./internal/adapters/ai/ollama/... -count=1`
- `go test ./internal/adapters/ai/opencode/... -count=1`
- `go test ./internal/api/handlers/... -count=1` (probe/validação após a adaptação de
  `probeCustomEndpoint`: `TestProbeCustomEndpoint`, `TestValidate*`)
- `go test ./internal/application/usecase/... ./internal/application/service/... -count=1`
- `go test ./cmd/server/... -count=1 -run '^TestNativeProviderBuilders_ForwardAllowLocalEndpoints$|^TestGenerateAIResponse_NonCustomIntegration$'`
  → PASS (os dois testes rodam em processo filho para isolar `http.DefaultTransport`).

### Por provedor: sucesso, degradação sem nova chamada, texto-only, retry único, memória

| Provedor | Sucesso com mídia (payload/GET único/débito real) | Degradação local sem nova chamada | Regressão texto-only | Retry único | Admissão (contenção de memória) |
|---|---|---|---|---|---|
| OpenAI nativo | `TestNativeMultimodalMappingParts`, `TestNativeMultimodalWirePayload` (imagem `image_url` data URL, áudio `input_audio`, arquivo/vídeo `file`) | `TestNativeMultimodalWireDegrade`, `TestNativeMultimodalWireAllDegraded`, `TestNativeMultimodalDegradeLog`, `TestNativeMultimodalMappingDegradation` (1 POST texto-only com nota + log fechado) | `TestNativeMultimodalWireTextOnly`, `TestNativeMultimodalMappingTextOnly` (content string byte-idêntico) | `TestNativeRetry`, `TestNativeRetryLog` (4xx+anexos → 2 POSTs e 1 GET; 4xx sem anexos/5xx/cancelado → sem retry) | `TestNativeAdmissionBeyondLimitBlocks`, `TestNativeAdmissionCancelWhileWaiting`, `TestNativeAdmissionHeldThroughRetry`, `TestNativeAdmissionTextOnlyNeverAcquires`, `TestNativeAdmissionTwoConversationsCompete` |
| OpenRouter | `TestOpenRouterMultimodalPayloadByType`, `TestOpenRouterMultimodalMediaOnlyOmitsTextPart`, `TestOpenRouterMultimodalRealDebit` | `TestOpenRouterMultimodalDegradationReasons`, `TestOpenRouterMultimodalEgressDefaultRestrictive` | `TestOpenRouterProvider_TextOnlyPayloadByteIdentical` | `TestOpenRouterMultimodalRetryReal4xxTextOnlyOnce`, `TestOpenRouterMultimodalRetryMatrixWithoutRetry`, `TestOpenRouterMultimodalRetryInBandTopLevel`, `TestOpenRouterMultimodalRetryInBandChoice`, `TestOpenRouterMultimodalRetryPreservesNotesAndNoRedownload`, `TestOpenRouterMultimodalRetrySecondFailurePropagates`, `TestOpenRouterMultimodalRetryCanceledContextPropagates`, `TestOpenRouterMultimodalRetryLogOnlyCanonicalMessageID` | `TestOpenRouterMultimodalAdmission`, `TestOpenRouterMultimodalAdmissionHeldThroughRetry` |
| Anthropic | `TestProviderMultimodalBlocks` (blocos `image`/`document` base64), `TestContentBlock_WireShape` | `TestProviderMultimodalUnsupportedMedia`, `TestProviderMultimodalPartialDegradation` (`unsupported_media` sem GET para bmp/áudio/vídeo/zip) | `TestProviderTextOnlyRepresentation` (array de `ContentBlock`, system intacto) | `TestProviderRetryTextOnly`, `TestProviderRetryFailureSanitizedAndReleasesAdmission` | `TestProviderAdmissionLimitAndCancellation`, `TestProviderAdmissionHeldUntilRetryEnds` |
| Ollama | `TestProvider_MultimodalImages` (`messages[i].images` sem `data:`), `TestProvider_ImageMIMENotWhitelistedLocally`, `TestOllamaImagePartBudgetDebitsRealSize` | `TestProvider_UnsupportedMediaDegradesLocally`, `TestOllamaDegradedLog`, `TestProvider_MediaFetchRespectsEgressPolicy` | `TestProvider_TextOnlyBodyUnchanged` (`images` omitido, corpo idêntico) | `TestProvider_RetryTextOnly`, `TestProvider_RetryFailureDoesNotLeakUpstream`, `TestOllamaRetryLog` | `TestProvider_AdmissionLimitBlocksBeforeGet`, `TestProvider_AdmissionCanceledContext`, `TestProvider_AdmissionHeldThroughRetryAndReleased` |
| OpenCode Go/Zen | `TestOpencodeMultimodalPayloadByType`, `TestOpencodeMultimodalMediaOnlyOmitsTextPart`, `TestOpencodeMultimodalDebitReal`, `TestOpencodeMultimodalSessionHeaders` | `TestOpencodeMultimodalDegradation`, `TestOpencodeMultimodalEgressPolicy` | `TestOpencodeMultimodalTextOnlyByteIdentical`, `TestChatContractResponseStrictText` | `TestOpencodeMultimodalRetryTextOnlyOnce`, `TestOpencodeMultimodalRetryMatrixWithoutRetry`, `TestOpencodeMultimodalRetrySecondFailurePropagates`, `TestOpencodeMultimodalRetryTruncated`, `TestOpencodeMultimodalRetryCanceledAfterRead`, `TestOpencodeMultimodalRetryNoRetryBodyReadFailure` | `TestOpencodeAdmissionBlocksBeyondLimitAndCancelsViaContext`, `TestOpencodeAdmissionTextOnlyNeverAcquires`, `TestOpencodeAdmissionTwoConversationsMediaConcurrent`, `TestOpencodeMultimodalAdmissionHeldThroughRetry` |

Contenção de memória (mediamap, compartilhada):
- `go test ./internal/adapters/ai/mediamap/... -count=1 -run 'TestAdmission|TestWorstCaseWirePeakMemory|TestRetryEligible|TestPrepare|TestSupportsPredicates'`
  → PASS. `TestAdmission*` cobre limite, cancelamento via ctx, release único/idempotente e
  `AdmissionLimit = 2`; `TestWorstCaseWirePeakMemory` exige 1 GET + 1 POST, corpo ≥ 89.478.488 B
  e pico de HeapAlloc ≤ 640 MiB (medido 512,2 MiB); se exceder, reavaliar o limite.
- Erros/redirects hostis: `TestNativeRedirectRejectsCrossHost`, `TestNativeRedirectAllowsSameOrigin`,
  `TestClient_RestrictRedirects_CrossOrigin`, `TestClient_RestrictRedirects_AllowsSameOrigin`
  (OpenAI); `TestOpenRouterMultimodalHostileResponsesOmitUpstreamBody`,
  `TestOpenRouterProvider_BlocksCrossOriginRedirect`; `TestAPIStatusError_NoUpstreamContent`,
  `TestClient_CreateMessage_ExternalRedirectBlocked`, `TestClient_CreateMessage_HostileSuccessResponse`
  (Anthropic); `TestClient_Chat_RedirectPolicy`, `TestClient_Chat_SanitizedErrors` (Ollama);
  `TestOpencodeMultimodalHostileEchoDoesNotLeak`,
  `TestOpencodeMultimodalRedirectBlocksExternalHost` → PASS (sem vazamento de host/corpo/mídia).

### Gate, legado, escalonamento e integração não-Custom

- `go test ./internal/application/usecase/... ./internal/application/service/... -count=1 -run 'Multimodal|HostileMessageIDNotLogged'`
  → PASS:
  - `TestGenerateAIResponse_MultimodalInput_ForwardsAttachmentsToAllNonCustomProviders` — para os
    6 provedores não-Custom, a última mensagem recebe o anexo assinado (URL com `sig`/`exp`),
    o histórico não carrega anexos e a auditoria guarda a URL durável sem `sig`/`exp`.
  - `TestGenerateAIResponse_MultimodalInput_RejectedNotesExtendedToNonCustom` — 3 casos
    (conversa estrangeira, mídia fora de escopo, mensagem ausente) × 6 provedores: anexo não é
    encaminhado e a nota esperada aparece no conteúdo.
  - `TestGenerateAIResponse_MultimodalInput_Logs`, `TestGenerateAIResponse_HostileMessageIDNotLogged`
    — `ai_attachment_not_forwarded_non_custom` ausente; `ai_attachment_degraded` com id do anexo.
  - `TestGenerateAIResponse_MultimodalInput_LookupFailureScopeAndNonCustom`,
    `TestGenerateAIResponse_MultimodalInput_UnlinkedDoesNotRevealAttachments`,
    `TestGenerateAIResponse_MultimodalInput_UnlinkedSkipsAudit`,
    `TestGenerateAIResponse_MultimodalInput_OwnershipAndSigning` — escopo/assinatura/unlinked.
  - `TestProcessAIMessage_Multimodal_LegacyNonCustomForwards`,
    `TestProcessAIMessage_Multimodal_LegacyNonCustomOutOfScopeDegrades`,
    `TestProcessAIMessage_Multimodal_LegacyNonCustomUnlinkedConversationDegrades`,
    `TestProcessAIMessage_Multimodal_TextOnlyPayloadByteIdentical` — mesmo contrato no legado.
  - `TestGenerateAIResponse_MultimodalEscalationDoesNotLeakProviderError`,
    `TestProcessAIMessage_Multimodal_EscalationDoesNotLeakProviderError`,
    `TestProcessAIMessage_Multimodal_LegacyRetryFailed` — falha do adapter (inclusive após
    retry) não vaza URL/credencial/mídia/base64 no escalonamento.
- `go test ./cmd/server/... -count=1 -run '^TestGenerateAIResponse_NonCustomIntegration$'` → PASS
  (4 subtestes: `success_with_media` — 1 GET, 1 POST com `data:image/png;base64`, sem
  `sig`/`exp`/URL/`127.0.0.1`, resposta persistida/entregue e auditoria com URL durável;
  `fetch_degradation_keeps_text_only_with_note` — 1 GET, 1 POST com `content` string + nota, sem
  `data:`/base64; `retry_failed_escalation_does_not_leak` e
  `legacy_retry_failed_escalation_does_not_leak` — 2 POSTs, 1 GET, escalonamento `fallback` +
  `"AI generation failed"` sem segredo/URL/mídia).
- `go test ./cmd/server/... -count=1 -run '^TestNativeProviderBuilders_ForwardAllowLocalEndpoints$'`
  → PASS: para cada um dos 6 provedores × `AllowLocalEndpoints` `false`/`true`, o builder de
  produção encaminha a política ao adapter (0 GET de mídia com `false`; 1 GET com `true`).
- `git grep -n 'ai_attachment_not_forwarded_non_custom' -- '*.go'` → **zero ocorrências** em
  código/testes (menções históricas em `docs/superpowers/**` não contam).

### Suíte completa e baseline Windows

- `go test ./... -count=1 -skip 'TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType/\.aac_extension|TestLocalClient_Upload_InvalidDirectory'`
  → **verde** (o `-skip` exclui somente os 3 testes pré-existentes de ambiente Windows, fora do
  escopo, não tocados por este PR e reproduzidos idênticos na baseline `upstream/main`):
  1. `TestAdapterTestSuite/TestDescarteSaiNoLog` (`internal/adapters/whatsapp/adapter_test.go:804-844`)
     — aponta `os.Stderr` para pipe e chama `logger.Sync()`; no Windows `FlushFileBuffers`
     bloqueia até o timeout do pacote (não é regressão).
  2. `TestInferMimeType/.aac_extension` (`internal/adapters/whatsapp_official/media_test.go:124` (`TestInferMimeType` começa em `:106`; `:131` é o caso `no extension`)
     — registro MIME do Windows devolve `audio/vnd.dlna.adts` para `.aac`, fora da lista aceita.
  3. `TestLocalClient_Upload_InvalidDirectory` (`internal/infrastructure/storage/storage_test.go:117-123`)
     — `/dev/null/impossible` é um path criável no Windows e o teste segue para nil pointer.
- `make test` (`go test -v ./...`, sem `-race`, só local): no Windows trava/falha nos 3 testes
  acima — **não declarar "make test passa" localmente**. O CI **não** roda `make test`: o job
  `backend` (`.github/workflows/ci.yml`) roda `go test -race -count=1 ./...` em Ubuntu (suíte
  integral, sem `-skip`; testes NATS-dependentes fazem `t.Skip` (o CI não provisiona NATS); em `cmd/server`, só `TestGenerateAIResponse_IntegrationSameConversationBurst` faz `t.Skip` e `TestGenerateAIResponse_Integration` roda via callback direto), e o gatilho é `pull_request` para `main` — o CI roda **após** a abertura
  do PR (não é pré-condição da F4). Status: **pendente** de verificação no CI antes do
  merge/aprovação.
- Integração no CI: o job `migrations` (`.github/workflows/ci.yml`) roda apenas
  `go test -tags=integration -count=1 ./internal/infrastructure/database/...`; testes com build
  tag `integration` em `cmd/server` **não** estão no CI e têm requisitos DIFERENTES:
  `TestPlatformHTTP` exige **Postgres** descartável (faz `DROP SCHEMA public CASCADE`,
  `platform_integration_test.go:40-62`); `TestTenantWebhookChain` exige **Redis** via
  `TRACK_C_REDIS_PORT` (`tenant_webhooks_test.go:68-72`) e usa repositórios mock (sem Postgres).
  Comando local: `go test -tags=integration -count=1 ./cmd/server/...` com banco descartável E
  `TRACK_C_REDIS_PORT` apontando para um Redis local (sem o Redis, o teste de webhooks falha).
  Este PR não os
  altera: `TestGenerateAIResponse_NonCustomIntegration` e
  `TestNativeProviderBuilders_ForwardAllowLocalEndpoints` não têm build tag nem usam banco
  (`httptest`/mocks) e rodam no `go test ./...` local e no job `backend` do CI.
- `npx tsc --noEmit`: N/A — nenhum arquivo de `web/admin` alterado (o CI do admin roda
  `npx tsc --noEmit` + `npx playwright test`, sem `npm run build`; sem mudança no admin, nenhum
  build local é exigido).

## Dependências (alinhadas ao body `pr-09.md`)

Cadeia do port (ordem de merge): PR 1 → PR 2 → PR 3 → PR 4 → PR 6 → PR 7 → PR 8 → **PR 9** →
PR 10 → PR 11 → PR 12 → PR 13 → PR 14; **PR 5 no topo** (depois do PR 14). Este PR é a posição 8;
sua base git é o PR 8 (branch `fix/bot-test-response-upstream`).

- **Depende dos PRs 1–4 e 6–8, mergeados antes:** PR 1 (issue #163 — núcleo de múltiplos anexos;
  branch `feat/multi-attachments-upstream`), PR 2 (issue #165 — inferência multimodal custom;
  branch `feat/ai-multimodal-custom-upstream`), PR 3 (issue #162 — inline media custom; branch
  `feat/ai-inline-media-upstream`), PR 4 (issue #164 — super admin/tenants; branch
  `feat/super-admin-tenants-upstream`), PR 6 (issue #168 — defaults de saída; branch
  `feat/bot-output-defaults-upstream`), PR 7 (issue #167 — detalhe de erro custom; branch
  `fix/custom-endpoint-error-detail-upstream`) e PR 8 (issue #158 — modal de teste; branch
  `fix/bot-test-response-upstream`, base imediata).
- **Dependência funcional direta:** PR 1, PR 2, PR 3 e PR 6 (issues #163, #165, #162 e #168) — o
  `mediamap` extrai a infraestrutura do caminho custom (PR 2/3), que opera sobre os anexos
  encaminhados pelo PR 1; o PR 6 compartilha `internal/adapters/ai/{anthropic,ollama,openai,
  opencode,openrouter}/provider.go` (e `openai/provider_test.go`, `openai/custom_wire_test.go`,
  `ollama/provider_test.go`) e `internal/application/usecase/generate_ai_response.go`;
  `internal/api/handlers/bot.go` é compartilhado com o **PR 7** (`fetchCustomModels`).
- **Issues ≠ PRs:** #162, #163, #165 e #168 (bem como #164 e #167) são **issues ABERTAS** no
  repositório pai (`edsonmartins/linktor`), **não PRs mesclados**; #158 é a issue existente
  fechada NOT_PLANNED, reproposta pelo PR 8. Os PRs correspondentes (PR 1, 2, 3, 4, 6, 7, 8)
  ainda serão abertos na F4 e mesclados antes do PR 9 na ordem acima — "mergeados antes" vale
  para os PRs, não para as issues.

## Pendente

- Pass de docs: commit deste plano como
  `docs/superpowers/2026-12-21-184923-ai-multimodal-all-orchestrator/plano-port-ai-multimodal-all-providers.md`
  na branch (F3a) — caminho único e nome distinto, preservando `plano-orquestrador.md` e os
  `spec/plano` originais do fork (F0, P1–P5 e G) — e criação do PR (F4).
- **Backend puro — sem print** (0 arquivos em `web/admin`; nenhuma evidência visual exigida).
- Specs/planos de origem no branch:
  `docs/superpowers/2026-12-21-184923-ai-multimodal-all-f0-fundacao/{spec-f0-fundacao.md,plano-f0-fundacao.md}`,
  `...-p1-openai/`, `...-p2-openrouter/`, `...-p3-anthropic/`, `...-p4-ollama/`,
  `...-p5-opencode/`, `...-g-gate/`, `...-orchestrator/plano-orquestrador.md`.
- Spec do fluxo (cópia acessível):
  `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md`.

## PR

Body: `pr-bodies/pr-09.md` (checklist corrigido para registrar o resultado real dos testes).
