# Plano — PR 1: Múltiplos anexos em mensagens de saída

Branch: `feat/multi-attachments-upstream` (posição 1; base da cadeia; `8899ceda` é só ID histórico da evidência local) · Issue upstream: **#163** · Origem: fork (PR #14, issue fork #9; evidência histórica `c7801ed7`)

## Por quê
O webhook `linktor-channel-v1` entregava `content.media` como objeto único: uma mensagem lógica com
vários anexos de tipos diferentes se perdia, cada canal improvisava a entrega e não havia ordem nem
progresso de entrega persistidos. Issue: #163 (reproposta da PR #150, fechada sem issue dedicada).

## Escopo entregue (issue #163 + spec/plano original do fork)
Spec e plano originais preservados no branch, em
`docs/superpowers/2026-12-17-113431-multi-attachments-core/spec-multi-attachments-core.md` e
`plano-multi-attachments-core.md` (port do PR #14 do fork; recorte 1 de 3 — inbound em grupos e IA
multimodal ficam fora). Entregas deste PR:

1. **Domínio/schema e migration `00022`** (`internal/domain/entity/message.go`,
   `internal/infrastructure/database/migrations/00022_message_attachments_multi.sql`):
   `message_attachments` ganha `position` (0-based, `NOT NULL DEFAULT 0`), `delivery_status`
   (`pending|sent|failed`, default `pending`), `delivery_external_id`, `delivery_error`; `messages`
   ganha `outbound_prelude` (JSONB, progresso durável da unidade inicial sem anexo); backfill
   determinístico `ROW_NUMBER() OVER (PARTITION BY message_id ORDER BY created_at, id) - 1`; índice
   `(message_id, position, created_at, id)`. `CreateAttachment` grava os campos novos;
   `FindAttachmentsByMessage`/listagem ordenam por `position, created_at, id`; os pontos de criação
   (`MessageService.Send`, `SendMessageUseCase.Execute`, `MessageNormalizer.normalizeAttachments`)
   preenchem `Position` e o ID do anexo no payload NATS. `proto/message/message.proto`:
   `Attachment.position = 9` (aditivo).
2. **Progresso durável de entrega** (`internal/infrastructure/database/message_delivery.go`,
   `internal/outbound/worker.go`, `cmd/server/main.go`): `DeliveryTracker` com
   `MarkAttachmentsDelivered`, `MarkAttachmentsFailed` (idempotentes: só atualizam linhas `pending`
   do `message_id`) e `AttachmentDeliveryProgress` (ordem persistida, incluindo a linha sintética
   `OutboundPreludeID = "prelude"` lida de `messages.outbound_prelude`). Tracker nil continua válido
   (campanhas/testes legados); injeção no composition root (`SetDeliveryTracker(messageRepo)`);
   redelivery do NATS recalcula o plano só com o que falta; falha permanente marca a unidade e
   continua as demais; status agregado `sent`/`failed`; consumer outbound mantém `InProgress()`
   durante handler lento sem alterar backoff/retry.
3. **Webhook — quebra de contrato deliberada** (`internal/infrastructure/webhook/envelope.go`,
   `dispatcher.go`, `internal/application/usecase/receive_message.go`): `content.media` (e
   `MediaPayload`) removidos; `content.attachments[]` ordenado por `position` com `url` obrigatório e
   `type`/`mimeType`/`filename`/`size` opcionais (`omitempty`); sem anexos o campo é omitido; o
   payload do outbox inclui `type` e percorre os anexos em ordem. Guia de migração publicado em
   `docs/migrations/2026-12-17-webhook-content-attachments.md`; docs públicas atualizadas
   (`web/docs/docs/api/{receber-eventos,midia}.md`, guias de canais, README do SDK Go linkando o guia).
4. **Contratos REST/SDK/MCP/CLI** (`internal/api/handlers/{message,message_direct,attachment}.go`,
   `sdks/go/types/{conversation,message_send}.go`, `sdks/go/{linktor.go,README.md}`,
   `mcp/linktor-mcp-server/src/api/types.ts`, `web/admin/src/types/index.ts`): shape REST mantido
   (`attachments[]` no request; `entity.Message.Attachments` ordenado com `position`/`delivery_*` na
   resposta); SDK Go `MessageContent` troca `Media` por `Attachments []AttachmentContent` e
   `SendMessageInput`/`DirectSendInput` aceitam `attachments[]`; MCP `MessageAttachment` alinhado à
   entidade (`size_bytes`, `thumbnail_url`, `position`, `delivery_*`); CLI sem mudança funcional.
5. **Capacidades centralizadas e validação síncrona** (`pkg/plugin/{capabilities,validate,types,grpc}.go`,
   `internal/adapters/*/adapter.go`, `internal/api/handlers/attachment.go`): `ChannelCapabilities`
   estendido com `MediaRules`, `MaxTotalMediaSize` e `MediaGroupRules`; `CapabilitiesFor(channelType)`
   cobre todos os canais da tabela da spec (inclui `slack`, `teams`, `mattermost`, `direto`,
   `whatsapp_unofficial`); adapters de plugin referenciam a definição central; gRPC mapeia os campos
   novos de forma aditiva. Validação síncrona em `MessageService.Send`, `SendMessageUseCase.Execute`,
   `SendDirect` e `AttachmentHandler.Upload` (upload resolve capability do canal, remove teto fixo de
   25 MiB, limite global 64 MiB, detecta MIME por conteúdo/DOCX): tipo/MIME inválido → 400; tamanho →
   400/413 com mensagem com arquivo/limite/canal (ex.: `"foto.png" (7,2 MB) excede o limite de 5 MB
   para imagens no canal WhatsApp Official`), sem persistir nem publicar.
6. **Entrega adaptativa no funil único** (`internal/outbound/{plan,message,worker,plugin_sender}.go`,
   `internal/infrastructure/nats/producer.go`, senders e adapters): `outbound.MediaGroup` + `planDelivery`
   cria unidades ordenadas (`Media`/`MediaGroup`) por capabilities — individual (`MaxAttachments <= 1`:
   WhatsApp/RCS/Direto etc.), lote combinado (`MaxAttachments > 1` sem regras: e-mail/webchat/teams/
   slack/mattermost/sms, quebrando em `MaxAttachments`/`MaxTotalMediaSize`), álbum/grupo por trechos
   **contíguos** compatíveis (Telegram 2–10; Facebook/Instagram lote de imagens); caption/corpo só na
   primeira unidade; nunca reordena nem descarta; revalida capability no worker (defesa em
   profundidade). Senders batcháveis tratam `MediaGroup`: Telegram `sendMediaGroup`; e-mail baixa cada
   URL e anexa todas (falha de fetch vira link no corpo sem descartar as demais); webchat/plugin
   sender repassa todos os anexos em ordem; Teams activity com array de attachments; Slack upload +
   `completeUploadExternal` com `file_ids`; Mattermost `CreatePostWithFiles`; SMS múltiplas `MediaUrl`;
   Facebook/Instagram array de anexos.
7. **Observabilidade** (`internal/infrastructure/metrics/metrics.go`): log estruturado + `logActivity`
   quando a mensagem vira >1 unidade; métrica
   `linktor_outbound_adaptive_delivery_total{channel_type,mode}` com
   `mode ∈ {single,combined,grouped,split}` e sem label de tenant (INV-014/INV-021).
8. **Admin UI** (`web/admin/src/app/(dashboard)/conversations/chat-view.tsx`): envio só limpa
   rascunho/anexos em sucesso (preserva edições feitas em voo quando o envio falha) e o toast global
   do React Query exibe `error.message` da API; e2e `web/admin/e2e/attachments.spec.ts` cobre toast de
   limite + rascunho/anexo preservados e edições durante envio em andamento.

## Critérios de aceite da issue #163 (mapeamento explícito)
- [ ] **Uma mensagem lógica carrega N anexos de tipos diferentes, com ordem persistida.**
      Atendido por: `position` 0-based na entidade/migration `00022`, backfill determinístico dos
      legados (empate por `created_at, id`), gravação/leitura ordenada por `position, created_at, id`
      no repositório e preenchimento de `Position` nos três pontos de criação. Testes:
      `TestMigration00022_BackfillsPositionDeterministically` (aplica até 00020, insere legados com
      empate e `size_bytes NULL`, aplica 00022 e lê pelo repositório), `TestAttachments_PositionAndDeliveryRoundTrip`
      (insere posições 2,0,1 e lê 0,1,2; `FindByID` e `FindByConversation` leem anexo legado com `size_bytes NULL` como 0),
      `TestMessageService_Send_SetsAttachmentPositionsAndOutboundIDs`,
      `TestSendMessageUseCase_AttachmentsPositionsAndOutboundIDs`,
      `TestReceiveMessage_PersistsAttachmentPositionsAndOutboxPayloadOrder`,
      `TestMessageNormalizer_NormalizeAttachments`.
- [ ] **Cada canal entrega todos os anexos conforme suas capacidades, sem descarte.**
      Atendido por: `CapabilitiesFor`/tabela central (spec §3), `planDelivery` (ordem, agrupamento só
      contíguo, `MaxAttachments`/`MaxTotalMediaSize`, caption na primeira unidade), worker que executa
      unidade a unidade com progresso durável, e sender de cada canal batchável (Telegram, e-mail,
      webchat, Teams, Slack, Mattermost, SMS, Facebook, Instagram) tratando `MediaGroup`. Testes:
      `pkg/plugin/capabilities_test.go` (tabela fixada + limites por regra + regras de grupo + MIME +
      bridge + unknown), `pkg/plugin/validate_test.go`, `internal/outbound/plan_test.go` (17 testes:
      individual, combinado, quebra por `MaxAttachments`, orçamento e-mail/SMS, Telegram contíguo/limite
      de 10/barreira por resolvido, lote Meta, validação vira unidade falha, caption/estruturado, legado),
      `internal/outbound/worker_attachments_test.go` (15 testes: WhatsApp multi-anexo, e-mail combinado,
      álbum Telegram, falha permanente continua, retry, prelude, campanha, bridge, desconhecido),
      `TestToPluginMessageMediaGroupKeepsAllAttachmentsInOrder` e testes de sender
      (`TestSenderMediaGroupSendsAlbumWithCaptionOnFirst`,
      `TestBuildOutboundEmail_MediaGroupFetchesAllAndFallsBackToLink`,
      `TestBuildOutboundActivityMediaGroup`, `TestSenderMediaGroupUploadsAllFilesInOneExternalComplete`,
      `TestSenderMediaGroupUploadsAllFilesAndPostsIDs`, `TestSMSBodyMediaGroup`,
      `TestSendMediaGroupSendsAttachmentsArrayInOrder` em Facebook/Instagram) + testes de adapter que
      fixam limites por canal (e-mail 18 MiB, Instagram 25 MiB, RCS 64 MiB, Telegram 20 MiB,
      WhatsApp/WhatsApp Official 64 MiB).
- [ ] **Webhook entrega `content.attachments[]` ordenado, com guia de migração publicado.**
      Atendido por: `MessageContent{Text, Attachments []AttachmentPayload}` (sem `Media`/`MediaPayload`),
      `attachmentsPayload` com `type` em ordem de `message.Attachments`, dispatcher montando todos os
      anexos, omissão quando vazio. Testes: `TestInboundEnvelopeWithAttachments`,
      `TestInboundEnvelopeWithoutAttachmentsOmitsAttachments`,
      `TestDispatcherInboundCarriesAllAttachmentsInOrderWithoutMedia`,
      `TestDispatcherInboundWithoutAttachmentsOmitsAttachments`. Guia publicado:
      `docs/migrations/2026-12-17-webhook-content-attachments.md` (destacado no body do PR como quebra
      deliberada para VendaX/DeskLenz e integrações externas); docs públicas atualizadas.
- [ ] **Bots enviam e recebem múltiplos anexos sem conhecer as particularidades dos canais.**
      Atendido por: contrato REST inalterado no request e resposta ordenada com `position`/`delivery_*`;
      SDK Go com `MessageContent.Attachments`/`AttachmentContent` (sem `Media`) e `attachments[]` nos
      envios; MCP `MessageAttachment` alinhado; proto com `position`; entrega adaptativa centraliza a
      escolha de agrupamento/dividir por canal (bots só enviam lista ordenada). Testes:
      `TestMessageSendAndGet_AttachmentsRoundTripWithPositions`,
      `TestDirectSend_RejectsAttachmentOverChannelLimit`,
      `sdks/go/types/attachments_test.go` (`TestMessageContentUnmarshalsAttachmentsInOrder`,
      `TestSendInputsMarshalAttachments`) e `sdks/go/messages_test.go` (envio REST com anexos/envelope
      `{success,data}`); `npm --prefix mcp\linktor-mcp-server run typecheck`.
- [ ] **`go vet ./...`, `go build ./...` e `make test` passam.**
      Atendido por: `go vet ./...` e `go build ./...` limpos; localmente `go test ./...` verde exceto
      as 3 falhas pré-existentes de Windows (baseline `upstream/main`, abaixo), com os skips
      documentados. `make test` (`Makefile:30-31` = `go test -v ./...`, sem `-race`) é alvo local,
      **não** o que o CI roda; o equivalente integral no CI é o job `backend`
      (`.github/workflows/ci.yml:31-32` = `go test -race -count=1 ./...`, Linux). Execução da suíte
      integral pendente (`[ ]`): conferir após a abertura do PR (ver Verificação).

## Critérios da spec do fork (§8 Testes e AC1–AC8)
- **AC1** (migração/backfill/ordem determinística): `TestMigrations_FreshAndIdempotent`,
  `TestMigrations_Rollback`, `TestMigration00022_BackfillsPositionDeterministically`,
  `TestAttachments_PositionAndDeliveryRoundTrip` — ver comando de integração abaixo.
- **AC2** (webhook sem `media`; SDK/MCP refletem o contrato): testes de envelope/dispatcher/receive
  acima + `sdks/go` + typecheck MCP.
- **AC3** (`CapabilitiesFor` cobre a tabela; adapters iguais; testes fixam tabela):
  `TestCapabilitiesFor_CoversAllTableChannels`, `TestCapabilitiesFor_MediaRuleLimitsPinTable`,
  `TestCapabilitiesFor_RuleCountsAndSummaries`, `TestCapabilitiesFor_MediaGroupRulesAndMimeTables`,
  `TestCapabilitiesFor_UnknownReturnsNil`, `TestBridgeCapabilitiesKnownButOutsideStaticTable`,
  `TestGRPCGetChannelInfoMapsExtendedCapabilities` e testes de adapter.
- **AC4** (individual/combinado/álbum Telegram; caption na primeira): `plan_test.go` +
  `worker_attachments_test.go` + testes de sender.
- **AC5** (falha permanente continua; retry não reenvia `sent`): `TestWorker_PermanentFailureContinuesAndAggregates`,
  `TestWorker_RetryAfterPermanentAndTransientKeepsFailedOutcome`,
  `TestWorker_RetryKeepsOriginalFirstExternalIDAndCaption`,
  `TestWorker_StatusPublishFailureRetriesWithoutResending`, `TestWorker_PreludeOutcomeAndHTMLSurviveRetry`,
  `TestWorker_ProgressWriteFailureDoesNotAck` + idempotência de `MarkAttachments*` no round-trip.
- **AC6** (rejeição síncrona 400/413 com mensagem clara, nada persiste/publica; toast + rascunho no
  admin): `TestSendMessageUseCase_RejectsUnsupportedAttachment`,
  `TestMessageService_Send_RejectsUnsupportedAttachment`,
  `TestMessageService_SendDirect_RejectsAttachmentBeforePersisting`,
  `TestDirectSend_RejectsAttachmentOverChannelLimit`, `TestAttachmentUpload_*` (7 testes: capability,
  413/400 com mensagem, acima de 25 MiB dentro do limite, DOCX por conteúdo, filename em erro de
  MaxBytes, outro tenant 404) e Playwright `web/admin/e2e/attachments.spec.ts` (2 testes).
- **AC7** (worker revalida e nunca descarta em silêncio; log + métrica): `TestPlanDelivery_ValidationErrorsBecomeFailedUnits`,
  `TestWorker_InvalidAttachmentFailsOnlyThatUnit`, `TestWorker_UnknownChannelKeepsLegacyFallbackWithoutMarkingSent`,
  `TestWorker_TelegramAlbumsGroupedAndLogsSingleUnitGroup`; métrica
  `linktor_outbound_adaptive_delivery_total{channel_type,mode}` (sem tenant).
- **AC8** (`go test ./...` verde nos pacotes afetados; `golangci-lint run` limpo; round-trip de banco
  verde): seção Verificação (comandos, resultados e pendências de CI).
- **§8** também exige: testes de repositório (round-trip/backfill), `planDelivery` unitário, worker,
  senders `MediaGroup` com cliente fake, service/handlers, contratos e admin e2e — todos listados
  acima por arquivo/teste.

## Adaptações e resoluções de conflito (port)
- **Migration renumerada**: o fork/spec/plano originais citam `00021_message_attachments_multi.sql` e
  `TestMigration00021_...`; o pai já usa `00021_ai_provider_credentials.sql` (PR #159), então o arquivo
  no branch é `00022_message_attachments_multi.sql` e o teste é
  `TestMigration00022_BackfillsPositionDeterministically`. A spec/plano preservados do fork mantêm a
  numeração antiga; vale o arquivo `00022` do branch.
- **Integração com #160** (`fix(envio): canal desconectado responde 409 e mensagem esgotada vira failed`):
  `HandleDeadLetter` mantém o ramo de campanha retornando o erro de `recordFailure`
  (`return w.recordFailure(ctx, &raw, msg, reason, "", "")`) — a revisão `revisor-pleno` inicial
  apontou que o erro era descartado nesse ramo; corrigido com 2 testes
  (`TestHandleDeadLetter_CampaignRecipientUpdateErrorIsRetried`,
  `TestHandleDeadLetter_CampaignRecipientMarkedFailed`). Preservados também os fixes de #160 (409 de
  canal desconectado, status consumer com retry: `TestHandleMessageStatusUpdateRetriesDatabaseFailure`,
  `TestHandleMessageStatusUpdateIgnoresNotFound`).
- **#161 preservado** (`fix(whatsapp): arquivo grande recebido não derruba a mensagem`): sem revert;
  mudanças de rehost/tamanho em `cmd/server/main.go` e `service/channel.go` coexistem com o wiring
  deste PR.
- Spec, plano e docs do fork preservados em `docs/superpowers/` (precedente dos PRs #139 e #152);
  guia de migração e docs públicas atualizados no branch.

## Verificação (comandos, cobertura, resultado e pendências de CI)
**Resultados registrados localmente na implementação da branch:**
- `go vet ./...` → limpo.
- `go build ./...` → limpo.
- `go test ./...` → verde **exceto as 3 falhas pré-existentes de Windows**:
  `TestDescarteSaiNoLog` (hang em `internal/adapters/whatsapp`),
  `TestInferMimeType` (portabilidade de `mime.TypeByExtension` em `internal/adapters/whatsapp_official`),
  `TestLocalClient_Upload_InvalidDirectory` (panic em `internal/infrastructure/storage`); reproduzidas
  idênticas na baseline `upstream/main`. Com os skips:
  `go test -skip "TestDescarteSaiNoLog|TestInferMimeType|TestLocalClient_Upload_InvalidDirectory" -timeout 600s ./...`
  → verde. `make test` (`go test -v ./...`, sem `-race`) é só local e **não** é o que o CI roda; o
  equivalente integral no CI é o job `backend` (`.github/workflows/ci.yml:31-32`), que executa
  `go test -race -count=1 ./...` em Linux — **`[ ]` pendente** (o CI roda após a abertura do PR,
  gatilho `pull_request` para `main`).
- `npx tsc --noEmit` em `web/admin` → limpo.

**Comandos específicos por área (spec §8 / AC1–AC8) e o que cobrem:**
- `go test ./pkg/plugin ./internal/outbound -count=1` — capabilities (tabela/limites/grupos/MIME/gRPC),
  validação compartilhada, `planDelivery`, worker adaptativo/retry/progresso/campanha, `MediaGroup` no
  plugin sender, dead-letter de campanha (fix da revisão).
- `go test ./internal/infrastructure/webhook ./internal/application/usecase ./internal/application/service -count=1`
  — envelope `content.attachments[]`, dispatcher, posição/outbox do receive, validação síncrona e
  posição/IDs em service/use case.
- `go test ./internal/api/handlers -count=1` — round-trip REST com `position`, upload por capability
  (400/413), rejeição no envio direto e 409 de canal desconectado.
- `go test ./internal/adapters/email ./internal/adapters/facebook ./internal/adapters/instagram ./internal/adapters/slack ./internal/adapters/teams ./internal/adapters/mattermost ./internal/adapters/sms ./internal/adapters/telegram ./internal/adapters/webchat -count=1`
  e, para os adapters tocados com a falha Windows pré-existente,
  `go test -skip TestInferMimeType ./internal/adapters/whatsapp_official -count=1` /
  `go test -skip TestDescarteSaiNoLog ./internal/adapters/whatsapp -count=1` — senders `MediaGroup`,
  adapters com capabilities centralizadas.
- `go test ./internal/infrastructure/nats ./cmd/server -count=1` — `InProgress`/`AckWait`/fetch do
  consumer outbound e retry do status consumer.
- **Integração de banco + round-trip (spec §8/AC1/AC8)** — banco PostgreSQL descartável pré-criado
  (os testes executam `DROP SCHEMA public CASCADE`; nunca usar banco compartilhado):
  `$env:LINKTOR_DATABASE_DATABASE="linktor_test_<runid>"; go test -tags=integration -p 1 ./internal/infrastructure/database/ -run 'TestMigrations|TestMigration00022_BackfillsPositionDeterministically|TestAttachments' -v`
  — migrations fresh/idempotent/rollback, backfill determinístico da 00022 (empates de `created_at`,
  `size_bytes NULL`), round-trip `position`/`delivery_*`/idempotência de `MarkAttachments*`
  (`TestAttachments_PositionAndDeliveryRoundTrip`) e progresso durável do prelude
  (`TestAttachments_PreludeProgressRoundTrip`). **Pendente**: não executado localmente na
  implementação (o body antigo o tratava como opcional; a spec exige); coberto no CI pelo job
  `migrations` (`pgvector/pgvector:pg16`, `go test -tags=integration -count=1 ./internal/infrastructure/database/...`).
- **SDK Go**: `go -C sdks/go test ./...` — contrato de `MessageContent`/`attachments[]` e envio HTTP
  (módulo separado; sem job de CI). **Pendente de execução/registro antes do merge.**
- **MCP**: `npm --prefix mcp\linktor-mcp-server run typecheck` — `MessageAttachment` alinhado.
  **Pendente de execução/registro antes do merge** (sem job de CI).
- **Admin**: `Push-Location web\admin; npx tsc --noEmit --incremental false -p tsconfig.json; Pop-Location`
  (evita artefato incremental na worktree) → limpo. **Pendente local antes da F4**: `npm run build`
  em `web/admin` (o CI **não** builda o admin: o job `admin` roda só `npx tsc --noEmit` +
  `npx playwright test`, `.github/workflows/ci.yml:71-106`) e Playwright
  `npx playwright test e2e/attachments.spec.ts` (em cópia descartável se rodar servidor Next local;
  nunca `npm run dev` na worktree compartilhada), que cobre toast de limite + rascunho/anexos
  preservados e edição em voo. O CI roda após a abertura do PR (`pull_request` para `main`) e refaz
  tsc + Playwright; não é pré-condição da F4.
- **Docs**: `npm --prefix web/docs run build` valida só links/âncoras internos do Docusaurus —
  **não** comprova disponibilidade de URL externa. O link do guia de migração em
  `web/docs/docs/api/receber-eventos.md:222` aponta para o `main` do fork
  (`https://github.com/LeonardoDiasRR/linktor/blob/main/docs/migrations/2026-12-17-webhook-content-attachments.md`),
  que não é o destino após o merge no pai (`edsonmartins/linktor`): **corrigir o destino do link**
  (URL do `main` do pai ou link relativo ao arquivo no repo) e **verificar explicitamente o destino**
  (ex.: `gh api`/`curl -sI` confirmando o arquivo presente e HTTP 200 no `main` do pai após o merge;
  antes do merge, conferir que a correção está no branch). **Pendente antes do merge**; o build dos
  docs roda no CI (job `docs`) só após a abertura do PR e cobre apenas links internos.
- **Lint (spec AC8)**: `golangci-lint run` (ou `make lint`, config `.golangci.yml`) — **pendente**:
  não há registro de execução local na implementação e não existe job de lint no `.github/workflows/ci.yml`;
  executar localmente e registrar a saída antes do merge.
- **Build do servidor**: `go build ./...` já limpo; equivalente de binário
  `go build -o "$env:TEMP\linktor-server.exe" ./cmd/server` (sem artefato na worktree).

**Revisão de código (execução):** `revisor-pleno` REJECTED inicial (erro descartado no ramo de
campanha de `HandleDeadLetter`) → corrigido (`return w.recordFailure(...)` + 2 testes) → **APROVADO**.

## Dependências (alinhadas ao body pr-01.md)
**Nenhuma** — base da cadeia (1→2→3→4→6→7→8→9→10→11→12→13→14, PR 5 no topo). Body: `**Depende de**: nenhuma (base da cadeia).`

## Pendente
- Pass de docs: commitar este plano em
  `docs/superpowers/2026-12-17-113431-multi-attachments-core/plano-port-multi-attachments-core.md`
  no branch (F3a) — nome distinto para preservar `plano-multi-attachments-core.md` e
  `spec-multi-attachments-core.md` do fork — e criar o PR (F4).
- **Sem print** — PR de backend; a mudança no admin (`chat-view.tsx`) é comportamento de erro
  (toast + rascunho preservado), coberta pela e2e `attachments.spec.ts`, sem nova tela/elemento
  visual. Os prints do port ficam nos PRs visuais (5, 10–14).
- Executar/registrar as pendências de verificação: integração (round-trip/migrations), `golangci-lint
  run`, `sdks/go`, typecheck MCP, `npm run build` + Playwright locais em `web/admin` antes da F4,
  suíte Go integral (`go test -race -count=1 ./...`, job `backend`) após a abertura do PR, e
  corrigir/verificar o destino do link do guia em `web/docs/docs/api/receber-eventos.md:222`.

## PR
Body: `pr-bodies/pr-01.md` · Plano/spec de origem (fork):
`docs/superpowers/2026-12-17-113431-multi-attachments-core/` no branch
`feat/multi-attachments-upstream` (`8899ceda` só como ID histórico da evidência local) · Plano de
port (F3a): `docs/superpowers/2026-12-17-113431-multi-attachments-core/plano-port-multi-attachments-core.md`
· Spec do fluxo: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md`
(cópia acessível) · Guia de migração: `docs/migrations/2026-12-17-webhook-content-attachments.md`.
