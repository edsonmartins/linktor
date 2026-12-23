# Plano — PR 2: Inferência multimodal de entrada e saída para bots custom

Branch: `feat/ai-multimodal-custom-upstream` (posição 2; empilhado sobre
`feat/multi-attachments-upstream`) · Issue upstream: **#165** · Origem: fork PR #17
(feature `ai-multimodal-attachments`; PRs #19–#31 do fork) + teste de integração de retry 4xx
(AC3), ambos já no branch

## Por quê
Bots custom ignoravam os anexos da mensagem na inferência: a API de IA não aceitava múltiplos
anexos e respostas da inferência com anexos (ex.: imagem gerada) não eram entregues ao contato.
A issue #165 pede encaminhar múltiplos anexos (imagem, áudio, vídeo, documento) no formato
multimodal dos dois estilos de API do provedor custom (`custom_api_style`: Chat Completions e
Responses), entregar respostas com anexos pelo pipeline padrão de saída e tornar visível a
degradação de tipo não suportado, sem descarte silencioso. Multimodal em provedores não-custom
fica fora de escopo (PR 9, issue #169).

## O que muda (diff vs `main` do pai)
Tamanho verificado no branch: `git diff upstream/main...feat/ai-multimodal-custom-upstream` →
**249 arquivos, +57.902/−1.010** (inclui o PR 1 empilhado, issue #163, até o merge). Delta próprio
do PR 2 sobre a base de código do PR 1: **143 arquivos, +41.787/−370** = **124 arquivos de
código/config/testes** (+18.188/−370) + **19 docs do fork** (+23.599) em `docs/superpowers/`
(45 em `internal/adapters`, 40 em `internal/application`, 13 em `internal/media`, 10 em
`internal/infrastructure`, 8 em `internal/api`, 6 em `cmd/server`, 2 em `internal/outbound`).
**0 arquivos em `web/admin`**, sem migration, sem variável de ambiente nova/README e **sem print**
(backend puro).

1. **Contrato canônico e entrada multimodal** (`internal/application/service/ai_provider.go`:
   `MediaAttachment`, `Message.Attachments`, `CompletionResponse.Attachments`,
   `CompletionRequest.MessageID`/`AttachmentIssues`; `internal/application/usecase/
   multimodal_input.go`, `generate_ai_response.go`, `multimodal_slot.go`; caminho legado em
   `internal/application/service/bot.go`):
   - só a **mensagem atual** leva anexos (histórico continua texto); anexos são carregados por
     `MessageID` com verificação de vínculo/tenant/escopo e assinatura; auditoria guarda
     metadados/URLs duráveis sem `Data` nem assinatura;
   - bot `custom` encaminha anexos nos dois estilos (`custom_api_style`, preservado de #159);
     demais provedores logam `ai_attachment_not_forwarded_non_custom` e seguem text-only;
   - **Chat Completions**: partes `text`, `image_url` (URL), `input_audio` base64 (`wav`/`mp3`),
     `file` PDF inline (`file_data` + filename); vídeo e MIME não suportado degradam com nota;
   - **Responses**: itens `input_text`, `input_image` (URL), `input_audio` data URL ≤ 50 MiB
     (`wav`/`mpeg`/`mp4`/`webm`/`ogg`), `input_file` (URL); vídeo degrada com nota;
   - ordem: texto (quando houver) + anexos na ordem persistida; sem anexos o payload texto-only
     fica **byte a byte idêntico** ao atual; tetos 64 MiB binários por mídia/agregado, 88 MiB de
     corpo JSON agregado nas completions custom e 50 MiB para `audio_url`; um slot de completion
     por processo (`completion_slot.go`);
   - degradação visível: nota no prompt + log estruturado `ai_attachment_degraded` (motivos
     fechados; sem URL/credencial/bytes) para tipo/MIME não suportado, URL inválida, falha de
     download ou excesso de tamanho.
2. **Retry texto-only e extração de saída** (`internal/adapters/ai/openai/`: `input_chat.go`,
   `input_responses.go`, `input_media.go`, `request_body.go`, `complete_chat.go`,
   `complete_responses.go`, `complete_dispatch.go`, `retry.go`, `custom_types.go`,
   `extract_chat.go`, `extract_media.go`; `internal/adapters/ai/custombody/`: `custombody.go`,
   `media.go`):
   - HTTP 4xx do endpoint custom com mídia enviada dispara **um único retry texto-only** com
     notas por parte removida e log `ai_multimodal_retry_text_only`; transporte/5xx e 4xx sem
     mídia não repetem; falha no retry segue fallback/escalonamento do bot;
   - extração por MIME nos dois estilos, em ordem: `image_generation_call` (só `completed` com
     `result`), `message.audio`, `message.images`, partes `image_url`/`file`/áudio/vídeo;
     citações/anotações não viram anexo; item inválido é descartado individualmente com motivo;
     `ValidateResponses` delega a `ValidateResponsesAndMedia` e aceita resposta só de mídia;
     `ScanCompletionJSON` limita a completion a 32.768 tokens JSON.
3. **Saída, entrega e HTTP** (`internal/application/usecase/{output_candidates,output_upload,
   http_output}.go`, `generate_ai_response.go`, `send_message.go`;
   `internal/api/handlers/{ai,ai_http_budget}.go`):
   - anexos gerados são validados (`media.ValidateOutputMedia`/MIME detectado, filename
     sanitizado `media.SafeFilename`) e contra a capability do canal
     (`plugin.DeliveryCapabilitiesFor`/`ValidateAttachment`) antes do upload; persistem em
     `attachments/<tenantID>/ai/` só para resultado não escalado; incompatíveis/falhas são
     descartados individualmente com log (`ai_output_attachment_skipped`/
     `ai_output_attachment_rejected`) + nota ao contato; objetos já gravados são limpos com
     contexto limitado; válidos seguem pelo pipeline outbound multi-anexo (entrega adaptativa do
     PR 1);
   - `GenerateAIResponseOutput.Attachments`; `POST /ai/generate` devolve anexos assinados via
     `HTTPOutput`; auditoria registra `promptData["output_attachments"]` (sem bytes);
     escalonamento não grava objetos nem referencia `output_attachments`;
   - prazos/orçamento: callback NATS com prazo total de 50 s (< `AckWait` 60 s), wrapper
     `WithAIGenerateWriteBudget` em `newHTTPServer`, corte de leitura do body e timeout no
     handler.
4. **Infra compartilhada**:
   - `internal/media` (novo): `FetchMedia` extraído de `internal/outbound/fetch.go` (opção de
     política de egresso), `SafeFilename`, classificação/detecção MIME, parse de data URL com
     teto antes do decode, WebM áudio×vídeo; senders/outbound migrados (`email`, `mattermost`,
     `slack`, `webchat`); e-mail sanitiza filename nos cabeçalhos MIME;
   - NATS (`internal/infrastructure/nats/ai_consumer.go`): `bot.response` com workers
     concorrentes e FIFO por conversa+tenant (slots), orçamento de entrega derivado de `AckWait`;
     análise e escalonamento seguem seriais; só `bot.response` usa concorrência;
   - wiring (`cmd/server/main.go`): `SetMultimodalDeps`/`SetMediaSigner`, `botResponseCallback`
     (prazo total de 50 s) + `botResponseSendInput` (texto e/ou só anexos), `registerAIRoutes`
     com escopo `ai:use`, `newHTTPServer` com `WithAIGenerateWriteBudget`; nova consulta
     `FindMessageConversationID` em `internal/infrastructure/database/message_repo.go`.
5. **Docs preservados**: os 19 arquivos do fork em `docs/superpowers/` (spec/plano monolitos em
   `2026-12-18-231859-ai-multimodal-attachments/`, plano orquestrador e specs/planos `F0`/`V1`–
   `V7` em `2026-12-19-0548*`) permanecem com os nomes originais; este plano de port é
   adicionado na pasta do fork com nome distinto (`plano-port-ai-multimodal-custom.md`).

## Critérios de aceite da issue #165 (mapeamento explícito)
- [x] **Anexos da mensagem chegam à inferência no formato multimodal de cada API (Chat
      Completions e Responses).** Contrato canônico + `prepareInputMessages`/`processAIMessage`
      + mapeamento em `input_chat.go`/`input_responses.go`/`request_body.go` só para `custom`, nos
      dois estilos, com a matriz acima (imagem por URL nos dois; áudio inline base64; PDF inline
      no Chat e por URL no Responses; vídeo/MIME não suportado degrada com nota). Testes locais
      (`-count=1`, PASS): `internal/adapters/ai/openai` (`TestV6ChatInput`,
      `TestV6ResponsesInput`, `TestV6Bodies`, `TestV6Wire`, `TestV6URLSize`, `TestV6CompleteChat`,
      `TestV6CompleteResponses`, `TestV6Dispatch`), `internal/application/service`
      (`TestProcessAIMessage_Multimodal_*`, `TestMessage_WithAttachments`,
      `TestCompletionResponse_WithAttachments`), `internal/application/usecase` (entrada só da
      mensagem atual, vínculo/escopo/assinatura, não-custom) e regressão texto-only byte a byte
      (`TestV6Wire`, `TestProcessAIMessage_Multimodal_TextOnlyPayloadByteIdentical`,
      `TestOpenRouterProvider_TextOnlyPayloadByteIdentical`).
- [x] **Respostas da inferência com anexos saem pelo pipeline de entrega padrão.** Extração por
      MIME nos dois estilos (`extract_chat.go`/`extract_media.go`/
      `custombody.ValidateResponsesAndMedia`), validação de canal + upload em
      `attachments/<tenantID>/ai/` + envio via `SendMessageUseCase`/outbound multi-anexo. Testes
      locais: `internal/adapters/ai/openai` (`TestV6ExtractChat`, `TestV6Media`, `TestV6Content`),
      `internal/adapters/ai/custombody` (`TestValidateResponsesAndMedia_*`),
      `internal/application/usecase` (`generate_ai_response_output_*`,
      `generate_ai_response_multimodal_*`, `generate_ai_response_audit_failure_*`,
      `send_message_attachment_input_test.go`), `internal/api/handlers`
      (`ai_generate_attachments_test.go`) e `cmd/server`
      (`TestGenerateAIResponse_Integration` nos dois estilos, `TestBotResponseCallback_*`,
      `TestBotResponseSendInput`).
- [x] **Degradação de tipo não suportado é visível, sem descarte silencioso.** Notas no
      prompt/texto + logs fechados `ai_attachment_degraded`, `ai_output_attachment_skipped`,
      `ai_output_attachment_rejected`, `ai_attachment_not_forwarded_non_custom` e
      `ai_multimodal_retry_text_only`; retry único 4xx com mídia e falha do retry →
      fallback/escalonamento cobertos também pelo teste de integração AC3
      `TestGenerateAIResponse_IntegrationRetryFailureEscalation`
      (`cmd/server/multimodal_integration_test.go`: dois 4xx consecutivos → 2 POSTs, zero
      upload/outbound, auditoria sem `output_attachments`, `ShouldEscalate` + `FallbackMessage`).
      Testes de unidade: `TestV6Retry`, `TestV6PublicRetry`, `TestV6Notes`, `TestV6Fetch`,
      `TestV6Bodies/log_um_por_degradacao`, `TestV6Budget`.
- [ ] **`go vet ./...`, `go build ./...` e `make test` passam.** `go vet ./...` e `go build ./...`
      → exit 0 (re-verificados localmente; ver Verificação). `go test ./...` local verde com os 3
      skips pré-existentes de Windows (`TestDescarteSaiNoLog`, `TestInferMimeType`,
      `TestLocalClient_Upload_InvalidDirectory`; baseline `upstream/main`) + flake intermitente
      pré-existente documentado/excluído (`TestHandleClientMessage_SameSessionKeepsOneConversation`,
      `webchat`; reproduz na baseline `upstream/main`, exceção explícita do main) → 63 pacotes
      `ok`, 0 `FAIL` (registrado no body/implementação). **Pendente**: `make test` (`go test -v
      ./...`, sem `-race`) é alvo local e não passa neste Windows pelas 3 falhas pré-existentes; o
      CI **não** roda `make test` — o job `backend` roda `go test -race -count=1 ./...` em Linux,
      sem `-skip` (testes NATS-dependentes fazem `t.Skip`), após a abertura do PR (`pull_request`
      para `main`); `golangci-lint run` (spec do fork AC8) pendente em ambiente compatível (sem
      job de lint no CI; binário local incompatível com Go 1.27.4 — `staticcheck -checks=U1000`
      executado: mesmos 4 achados pré-existentes, zero novos).

## Adaptações e resoluções de conflito (port)
- **Base `upstream/main` (main do pai)** já contém #146/#159/#160/#161; nada foi revertido. O
  branch preserva o estilo custom (`CustomAPIStyle: bot.Config.EffectiveCustomAPIStyle()` em
  `buildCustomAIProvider`), os testes/arquivos desses commits
  (`cmd/server/custom_provider_style_test.go`, `internal/application/service/channel_media_test.go`,
  `internal/outbound/dead_letter_test.go`, `internal/api/handlers/message_direct_test.go`) e o
  `SetRehost` de inbound media (#161) em `cmd/server/main.go`.
- `cmd/server/main.go`: wiring adaptado sobre a main do pai — `registerAIRoutes` mantém o gate
  `ai:use` (`RequireScope(middleware.ScopeAiUse)`); `newHTTPServer` preserva `ReadTimeout` 15 s,
  `WriteTimeout` 15 s e `IdleTimeout` 60 s, envolvendo o router com `WithAIGenerateWriteBudget`;
  callback com prazo total de 50 s (< `AckWait` 60 s).
- `internal/outbound/fetch.go`/`fetch_test.go` removidos e `FetchMedia` movido para
  `internal/media`, com chamadores migrados (`email`, `mattermost`, `slack`, `webchat`); e-mail
  ganha sanitização de filename nos cabeçalhos MIME.
- Docs/specs originais do fork preservados (19 arquivos em `docs/superpowers/`) sem sobrescrita;
  este plano de port usa nome distinto na pasta `2026-12-18-231859-ai-multimodal-attachments/`.
- **Admin intocado** (0 arquivos em `web/admin`); sem migration e sem variável de ambiente nova.

## Verificação (checks)
Registrado na implementação (body `pr-02.md`, execuções locais `-count=1`):
- `go vet ./...` e `go build ./...` limpos.
- `go test ./internal/adapters/ai/openai/... ./internal/adapters/ai/custombody/...
  ./internal/adapters/ai/openrouter/...` — entrada nos dois estilos, extração, degradação/notas,
  retry 4xx, orçamentos/slot/HTTP e regressão OpenRouter byte a byte (`TestV6*`,
  `TestValidateResponsesAndMedia_*`, `TestOpenRouterProvider_TextOnlyPayloadByteIdentical`).
- `go test ./internal/application/usecase/... ./internal/application/service/...` — entrada
  (titularidade/escopo/assinatura, só mensagem atual, não-custom, logs sem segredo), saída
  (capability/canal, descarte com nota, limpeza de objetos, filename, egress, escalonamento sem
  upload/objeto/entrega, prazos/cancelamento, `POST /ai/generate`) e caminho legado
  (`TestProcessAIMessage_Multimodal_*`, payload texto-only idêntico).
- `go test ./internal/media/... ./internal/adapters/email/... ./internal/api/handlers/...
  ./internal/outbound/...` — fetch/egress/teto 64 MiB, data URL limitado, `SafeFilename`/
  `ValidateOutputMedia`/`ScopedInputURL`, filename do e-mail, anexos assinados no
  `POST /ai/generate`, orçamento HTTP e plano/worker outbound multi-anexo.
- `go test ./internal/infrastructure/nats ./cmd/server` com NATS JetStream descartável
  (`nats-server -js`; `AI_MULTIMODAL_TEST_NATS_URL=nats://127.0.0.1:14222`) — burst/FIFO por
  conversa (`TestAIConsumerBurst`, `TestBotResponseFIFOPendingDeliveries`,
  `TestBotResponseSlots*`), integração ponta a ponta nos dois estilos
  (`TestGenerateAIResponse_Integration`, `TestGenerateAIResponse_IntegrationEscalation`, burst
  `TestGenerateAIResponse_IntegrationSameConversationBurst` — PASS local sem SKIP com a
  variável), callback (`TestBotResponseCallback_*`, `TestBotResponseSendInput`) e wiring
  (`TestPublishedAIRoute_GenerateResponseAndNoAlias`,
  `TestNewHTTPServer_PreservesTimeoutsAndWrapsRouter`).
- `go test ./...` local: verde com os 3 skips pré-existentes de Windows (baseline
  `upstream/main`) + flake `TestHandleClientMessage_SameSessionKeepsOneConversation`
  documentado/excluído (exceção explícita do main, não é regressão do PR 2; 63 pacotes `ok`,
  0 `FAIL`). `make test` é local (`go test -v ./...`, sem `-race`) e não roda no CI; o CI
  (`backend`) roda `go test -race -count=1 ./...` em Linux — **pendente** após a abertura do PR.

Re-verificado nesta passagem do plano (branch `feat/ai-multimodal-custom-upstream`):
- `go vet ./...` → exit 0; `go build ./...` → exit 0.
- `go test ./cmd/server -run '^TestGenerateAIResponse_IntegrationRetryFailureEscalation$'
  -count=1 -v` → PASS (2,01 s; log `ai_multimodal_retry_text_only`, dois POSTs e falha do retry
  escalando com `FallbackMessage`).
- `go test ./cmd/server -run '^TestGenerateAIResponse_Integration' -count=1` → 5 testes
  passando no pacote (inclui `TestGenerateAIResponse_IntegrationRetryFailureEscalation`).
- `npx tsc --noEmit` → **N/A**: nenhum arquivo de `web/admin` alterado (não exige build/Playwright
  locais; o job `admin` do CI roda tsc + Playwright após a abertura do PR).

Pendências de verificação:
- Suíte integral no CI: job `backend` (`go test -race -count=1 ./...`, Linux, sem `-skip`; testes
  NATS-dependentes fazem `t.Skip`, pois o CI não provisiona NATS) — `[ ]` após abertura do PR.
- `golangci-lint run` em ambiente compatível (spec do fork AC8) — sem job de lint no CI;
  `staticcheck -checks=U1000` registrou os mesmos 4 achados pré-existentes, zero novos.
- Este PR não tem migration nem alteração de schema (o job `migrations` do CI não é gate
  específico deste PR).

## Dependências (alinhadas ao body `pr-02.md`)
Cadeia do port (ordem de merge): PR 1 → **PR 2** → PR 3 → PR 4 → PR 6 → PR 7 → PR 8 → PR 9 →
PR 10 → PR 11 → PR 12 → PR 13 → PR 14; **PR 5 no topo** (depois do PR 14).
- **Depende de**: PR 1 — issue #163, núcleo de múltiplos anexos — branch
  `feat/multi-attachments-upstream` — **merge antes** (stack da cadeia; base `main` do pai). Este
  branch está empilhado sobre a base de código do PR 1; o rebase em cascata da F3a o alinha ao
  branch do PR 1 com os commits de docs do PR 1.
- **Destrava**: PR 3 — issue #162, envio inline de mídia nos provedores custom OpenAI — branch
  `feat/ai-inline-media-upstream`, que depende deste PR e do PR 1; e os PRs acima da cadeia
  (3→4→6→…→14; PR 5 no topo).
- Issues (`#162`, `#163`, `#165`, …) são issues abertas no repositório pai, não PRs mesclados;
  os PRs serão abertos na F4 (`base main`, `head` do fork) e mesclados em ordem.

## Já feito no branch
- Feature portada e commitada em `feat/ai-multimodal-custom-upstream` (squash do port dos PRs
  #19–#31 do fork: 124 arquivos de código/config/testes + 19 docs originais preservados; sem
  alteração de `web/admin`).
- Teste de integração AC3 já adicionado no branch em `cmd/server/multimodal_integration_test.go`
  (`TestGenerateAIResponse_IntegrationRetryFailureEscalation`), com PASS local verificado
  (acima).
- Checks locais registrados (`go vet`, `go build`, pacotes específicos e `go test ./...` com os
  skips/flake documentados); `go vet`/`go build` re-verificados nesta passagem.
- Este plano de port adicionado em
  `docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/plano-port-ai-multimodal-custom.md`
  (nome distinto, preservando `plano-ai-multimodal-attachments.md` e
  `spec-ai-multimodal-attachments.md`).

## Pendente
- Atualizar `pr-bodies/pr-02.md` antes da F4: o body ainda lista o teste de integração AC3 como
  agendado para a F3b (checkbox desmarcado) — o teste já está commitado e passou localmente;
  refletir isso no checklist e nas pendências.
- Suíte integral no CI (job `backend`, `go test -race -count=1 ./...` em Linux, sem `-skip`;
  NATS-dependentes fazem `t.Skip`) após a abertura do PR; `golangci-lint run` em ambiente
  compatível (sem job de lint no CI). `make test` é alvo local e não roda no CI.
- Push/cascata da F3a (o commit deste plano entra no force-push único da cadeia) e criação do PR
  na F4 (`gh pr create --repo edsonmartins/linktor --base main --head
  LeonardoDiasRR:feat/ai-multimodal-custom-upstream`).
- **Backend puro — sem print** (0 arquivos em `web/admin`; nenhuma evidência visual exigida).

## PR
Body: `pr-bodies/pr-02.md` · Spec/plano original do fork (no branch):
`docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/spec-ai-multimodal-attachments.md` e
`.../plano-ai-multimodal-attachments.md` · Decomposição do fork preservada no branch:
`docs/superpowers/2026-12-19-054854-ai-multimodal-orchestrator/plano-orquestrador.md` e
`docs/superpowers/2026-12-19-0548*-ai-multimodal-*` · Plano de port (no branch):
`docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/plano-port-ai-multimodal-custom.md`
· Spec do fluxo: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md`.
