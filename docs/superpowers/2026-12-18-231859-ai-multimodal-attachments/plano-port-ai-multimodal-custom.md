# Plano — PR 2: Inferência multimodal de entrada/saída para bots custom

Branch: `feat/ai-multimodal-custom-upstream` (posição 2; empilhado sobre `feat/multi-attachments-upstream`, PR 1 da cadeia) · Issue upstream: **#165** · Origem: fork `LeonardoDiasRR/linktor`, PRs #19–#31 (issue fork #17, decomposição da #9; série empilhada; merge final = feature inteira + docs)

## Por quê
Bots custom ignoravam os anexos da mensagem na inferência: a API de IA não aceitava múltiplos
anexos e respostas da inferência com anexos (ex.: imagem gerada) não eram entregues ao contato.
Issue: #165.

## Escopo entregue (issue #165 + spec/plano original do fork)
Spec e plano originais preservados no branch, em
`docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/spec-ai-multimodal-attachments.md` e
`plano-ai-multimodal-attachments.md` (port dos PRs #19–#31 do fork; recorte 2 de 3 — inbound em
grupos e demais provedores ficam fora). Entregas deste PR:

1. **Contrato canônico** (`internal/application/service/ai_provider.go`): `MediaAttachment{ID, Type,
   MimeType, Filename, URL, Data json:"-", SizeBytes}`; `Message.Attachments` e
   `CompletionResponse.Attachments` (`omitempty`; sem anexos o payload texto-only é byte a byte
   igual ao atual); `CompletionRequest.MessageID` (`json:"-"`); `CompletionResponse.AttachmentIssues`
   (descartes estruturais para o use case). Tipo canônico derivado do MIME
   (`image/*`→image, `audio/*`→audio, `video/*`→video, demais→document).
2. **Adapter custom OpenAI** (`internal/adapters/ai/openai/{input_chat,input_responses,input_media,
   request_body,extract_chat,extract_media,custom_types,complete_chat,complete_responses,
   complete_dispatch,retry,completion_slot,provider,client}.go`), somente com
   `CustomEndpoint == true`:
   - **Chat Completions (entrada)**: `content` vira array — `text` (conteúdo + notas), `image_url`
     (URL http(s)), `input_audio` (wav/mp3 em base64 via fetch), `file` (somente PDF inline +
     filename); vídeo, áudio não wav/mp3 e documento não-PDF degradam com nota.
   - **Responses (entrada)**: `input[]` — `input_text`, `input_image` (URL), `input_audio` (data
     URL ≤ 50 MiB), `input_file` (URL); vídeo degrada.
   - **Regras comuns**: ordem (texto primeiro, anexos na ordem persistida); nota por degradação
     (`[anexo não suportado pela API: ...]`); teto 64 MiB binário/agregado; 50 MiB para `audio_url`;
     88 MiB de corpo JSON por direção nas completions custom; partes por URL com `SizeBytes` > 64 MiB
     degradam sem download; URL ausente/inválida, download vazio/falha, tipo/MIME não suportado →
     nota no prompt + log estruturado `ai_attachment_degraded` (sem URL/credencial).
   - **Retry 4xx**: client expõe status HTTP em erro tipado (`errors.As`, sem corpo/credencial); se
     havia partes de anexo e o endpoint responde 4xx, `Provider.Complete` refaz **uma vez** o request
     texto-only preservando histórico/notas e gerando nota por parte removida, com log
     `ai_multimodal_retry_text_only`; 5xx/transporte/4xx sem anexos não fazem retry; erro de
     validação em HTTP 200 não faz retry.
   - **Extração (saída)**: Chat `content` string/array decodificado por item (`image_url`, `audio`/
     `input_audio`/`output_audio`, `file`/`input_file`/`output_file`, `video`/`video_url`/
     `output_video`, parte genérica por MIME, `message.audio`, `message.images`, alternativas
     tentadas até uma válida); Responses `output[]`/`content[]` (partes de mídia conhecidas,
     `video_url`, `image_generation_call` apenas `completed` com `result`); citações/anotações nunca
     viram anexos; bytes inline exigem MIME detectável; item inválido é descartado isoladamente com
     motivo/log; `ValidateResponses` aceita resposta válida só de mídia; sem texto nem mídia válida
     → `ErrInvalidResponse`.
   - **Concorrência/orçamento**: um slot por processo para `Provider.Complete` custom (espera
     cancelável); scanner limita a completion a 32.768 tokens JSON.
3. **custombody** (`internal/adapters/ai/custombody/{custombody,media}.go`): `ValidateResponsesAndMedia`
   (delegado por `ValidateResponses`), decodificação isolada por item/parte, `URLValue`/`FormatMIME`/
   `Status`/`Result`/`VideoURL`, MIME por sniff, teto de data URL de áudio e scan de credencial
   preservado.
4. **Helper compartilhado de mídia** (`internal/media/{fetch,dataurl,filename,mime,urls,webm}.go`):
   `FetchMedia` extraído de `internal/outbound/fetch.go` (chamadores mattermost/email/slack migrados)
   + variante com política de egresso; `SafeFilename`, `ValidateOutputMedia`, `DetectMIME`/
   `ResolveInlineMIME`, `FitsBase64`/`DecodeBase64`/`ParseBase64DataURL` (limite antes do decode, sem
   alocação proporcional a separadores), `ScopedInputURL`/`ProxyURL`. Sender de e-mail re-sanitiza o
   filename antes dos cabeçalhos MIME.
5. **Use case** (`internal/application/usecase/{multimodal_input,output_candidates,output_upload,
   multimodal_slot,http_output,generate_ai_response}.go`): `SetMultimodalDeps`; carrega anexos só da
   mensagem atual, valida titularidade/vínculo e escopo (`attachments/<tenantID>/...` ou
   `inbound/<tipo>/<canal>/...`), assina a URL apenas na requisição/projeção HTTP/outbound (auditoria
   guarda URL durável); saída: `ValidateOutputMedia` (rejeita ativos HTML/SVG/PDF e MIME não
   detectável), filename sanitizado, capability do canal (`plugin.ValidateAttachment` + `BodyBytes`
   do primeiro restante), upload em `attachments/<tenantID>/ai/<uuid><ext>`, nota ao contato por
   descarte, limpeza de objetos em descarte tardio, escalonamento não grava objeto nem entrega
   (auditoria registrada sem `output_attachments`); prazos de 45 s/50 s
   com reserva; `POST /ai/generate` devolve anexos assinados; auditoria registra
   `output_attachments` (metadados/URL durável, sem bytes).
6. **Caminho legado** (`internal/application/service/bot.go`): `processAIMessage` aplica as mesmas
   regras de escopo/assinatura no provider custom; não-custom segue texto-only com log
   `ai_attachment_not_forwarded_non_custom`.
7. **Concorrência NATS** (`internal/infrastructure/nats/{ai_consumer,consumer}.go`): `bot.response`
   com workers concorrentes e FIFO por conversa/tenant; excedente permanece no JetStream;
   análise/escalonamento continuam seriais; espera por slot conta no prazo de entrega de 50 s
   (`AckWait` 60 s).
8. **HTTP/wiring** (`internal/api/handlers/{ai,ai_http_budget}.go`, `cmd/server/main.go`):
   `botResponseCallback`/`botResponseSendInput` (prazo total 50 s; envia texto e/ou anexos via
   `sendMessageUC.Execute`; escalado/vazio não envia), `registerAIRoutes`, `newHTTPServer` com
   `WithAIGenerateWriteBudget`, `SetMultimodalDeps`/`SetMediaSigner` no boot,
   `buildCustomAIProvider` com `CustomAPIStyle` efetivo; upload do webchat gravado em
   `inbound/webchat/<channelID>/...` para cair no escopo de entrada.

## Critérios de aceite da issue #165 (mapeamento explícito)
- [ ] **Anexos da mensagem chegam à inferência no formato multimodal de cada API (Chat Completions e
      Responses).**
      Atendido por: `input_chat.go`/`input_responses.go`/`input_media.go`/`request_body.go` para os
      dois estilos, com URL/base64 conforme a matriz e payload texto-only inalterado; uso no adapter
      custom e no caminho legado (`bot.go`). Testes: `TestV6ChatInput` (imagem URL sem GET, áudio
      base64, PDF inline + filename sanitizado, negativos de MIME/tipo/URL/download/saldo),
      `TestV6ResponsesInput` (imagem/documento por URL sem GET, matriz de áudio, limite 50 MiB,
      vídeo degradado, MIME de áudio não aceito, download vazio), `TestV6Bodies`, `TestV6Wire`,
      `TestV6URLSize`, `TestV6CompleteChat`, `TestV6CompleteResponses`, `TestV6Dispatch` (inclui
      `estilos_sem_anexos`), `TestProcessAIMessage_Multimodal_LegacyCustomGetsSignedAttachments`,
      `TestGenerateAIResponse_Integration` (subtestes `chat_completions` e `responses`, HTTP real e
      body capturado).
- [ ] **Respostas da inferência com anexos saem pelo pipeline de entrega padrão.**
      Atendido por: extração nos dois estilos (`extract_chat.go`, `extract_media.go`, `custombody`),
      processamento no use case (validação/persistência/notas) e callback NATS → `SendMessageUseCase`
      (pipeline outbound multi-anexo do core). Testes: `TestV6ExtractChat`, `TestV6Media`,
      `TestValidateResponsesAndMedia_*`, `TestGenerateAIResponse_OutputLifecycle`,
      `TestGenerateAIResponse_OutputChannelBudget`, `TestGenerateAIResponse_Integration` (publica
      outbound com URL durável sem assinatura, persiste mensagem/anexo e referencia
      `output_attachments` na auditoria), `TestGenerateAIResponse_IntegrationEscalation`,
      `TestBotResponseSendInput`, `TestBotResponseCallback_*`,
      `TestAIHandler_GenerateResponse_ExposesAttachments`.
- [ ] **Degradação de tipo não suportado é visível, sem descarte silencioso.**
      Atendido por: notas no prompt (entrada) e no texto final ao contato (saída) + logs estruturados
      `ai_attachment_degraded`, `ai_output_attachment_skipped`, `ai_output_attachment_rejected`,
      `ai_multimodal_retry_text_only`, `ai_attachment_not_forwarded_non_custom`. Testes: `TestV6Notes`
      (`nota_nome_sanitize`, `nota_sem_tipo_hostil`, `juncao_lf`, `log_matriz`),
      `TestV6ChatInput/neg_*`, `TestV6ResponsesInput` (`video_sem_debito`,
      `mime_audio_nao_aceito`, `audio_limite_50mib`, `download_vazio`), `TestV6Bodies`
      (`tudo_degradado_*`, `log_um_por_degradacao`), `TestV6PublicRetry` (`400_para_200_*`,
      `429_para_401_*`, `somente_midia_*`, `log_matriz`, `negativos`, `log_negativos`),
      `TestGenerateAIResponse_OutputLogFields`,
      `TestGenerateAIResponse_OutputLogHostileDeclaredMetadata`,
      `TestGenerateAIResponse_OutputIssueReasonClosedSet`,
      `TestGenerateAIResponse_OutputChannelBudget` (`channel_rejection_individual`,
      `first_remaining_budget_uses_final_body`, `late_budget_rejection_removes_uploaded_object`,
      `aggregate_output_limit_skips_excess`), `TestGenerateAIResponse_OutputSecurityAndFilename`.
- [ ] **`go vet ./...`, `go build ./...` e `make test` passam.**
      Atendido por: `go vet ./...` e `go build ./...` limpos. `make test` (`go test -v ./...`, sem
      `-race`) é alvo **local** e não roda no CI; o CI (job `backend` de `ci.yml`, ubuntu-latest`)
      roda `go test -race -count=1 ./...` (suíte integral, **sem `-skip`**; o CI não provisiona NATS — testes dependentes de NATS fazem `t.Skip` lá) **após a abertura do PR**
      (gatilho `pull_request` para `main`). Check local verde: `go test ./...` com os 3 skips
      pré-existentes de Windows (baseline `upstream/main`, ver Verificação) **mais** o flake
      intermitente pré-existente `TestHandleClientMessage_SameSessionKeepsOneConversation`
      documentado/excluído (exceção explícita concedida pelo main; reproduz na baseline
      `upstream/main`; não é regressão do PR 2). O CI integral está **pendente de execução**.

## Critérios de aceite da spec do fork (`spec-ai-multimodal-attachments.md:454-472`, AC1–AC8)
- **AC1** (request multimodal ordenado no estilo escolhido, URL/base64 conforme a matriz; sem anexos
  payload idêntico): `TestV6ChatInput`, `TestV6ResponsesInput`, `TestV6Bodies`, `TestV6Wire`,
  `TestV6URLSize`, `TestV6CompleteChat`, `TestV6CompleteResponses`, `TestV6Dispatch`,
  `TestMessage_WithAttachments`, `TestCompletionRequest_MessageIDNotSerialized`.
- **AC2** (tipo/MIME não suportado, URL inválida, falha de download ou excesso de tamanho nunca são
  descartados em silêncio: nota no prompt + log estruturado): `TestV6Notes`, `TestV6ChatInput/neg_*`,
  `TestV6ResponsesInput` (degradação), `TestV6Bodies` (`tudo_degradado_*`, `log_um_por_degradacao`),
  `TestV6Media` (`bytes_genericos_undetectable`, `sem_candidato_invalid_media`),
  `TestV6ExtractChat` (`log_descarte_sanitizado`), `TestGenerateAIResponse_OutputLogFields`,
  `TestGenerateAIResponse_OutputLogHostileDeclaredMetadata`,
  `TestGenerateAIResponse_OutputIssueReasonClosedSet`,
  `TestGenerateAIResponse_OutputChannelBudget`, `TestGenerateAIResponse_OutputSecurityAndFilename`.
- **AC3** (4xx com mídia → um único retry texto-only com notas/log; falha no retry segue o
  fallback/escalonamento): primeira parte coberta por `TestV6Retry`
  (`400_then_200_retries_once`, `499_then_200_retries_once`, `second_422_ends_with_second_status` —
  dois 4xx consecutivos, 2 POSTs, erro final do 2º status —, `rebuild_failure_makes_no_second_post`,
  `status_399_without_redirect_does_not_rebuild`, `status_500_does_not_rebuild`,
  `zero_parts_does_not_rebuild`, `cancelled_context_does_not_rebuild`, `log_matriz`),
  `TestV6PublicRetry` (`400_para_200_*`, `429_para_401_*` — dois 4xx consecutivos, 2 POSTs, erro
  final sanitizado —, `somente_midia_*`, `log_matriz`, `negativos`, `nativo_400_com_anexos`,
  `log_negativos`), `TestV6CompleteChat` (`retry_415_para_200`), `TestV6CompleteResponses`
  (`retry_422_para_200`).
  **AC3 coberto em unidade agora; integração agendada para a F3b (pendente antes do merge, não
  bloqueadora do plano):** `TestGenerateAIResponse_IntegrationEscalation` cobre apenas escalonamento
  por baixa confiança (`ConfidenceThreshold` 0.99 > confiança 0.85), não falha do retry; nenhum
  teste atual leva dois erros HTTP 4xx consecutivos (retry texto-only falhando) até o
  fallback/escalonamento do use case/callback. **Agendado para a F3b (antes do merge):** acrescentar
  teste de integração `TestGenerateAIResponse_IntegrationRetryFailureEscalation` em
  `cmd/server/multimodal_integration_test.go` com anexo de entrada e servidor respondendo 4xx nos
  dois POSTs, confirmando exatamente 2 requisições, `ShouldEscalate`/mensagem de fallback, zero
  upload/outbound/mensagens persistidas e auditoria existente sem `output_attachments`. A parte
  unitária do AC3 já está coberta por `TestV6Retry`/`TestV6PublicRetry`.
- **AC4** (respostas dos dois estilos com partes multimídia, inclusive `image_generation_call`,
  `message.audio`, `message.images`, extraídas por MIME e em ordem; `ValidateResponses` aceita
  resposta válida só de mídia; citações não viram anexos): `TestV6ExtractChat`, `TestV6Media`,
  `TestV6Content`, `TestResponsesUnmarshalJSON_*`, `TestValidateResponsesAndMedia_*` (media-only,
  undetectable rejeitado, content parts/alternativas, failures/credential leak, `output_text` media
  field ignorado, URL MIME metadata, image_generation não concluído ignorado, misto, teto de data URL
  de áudio), `TestValidateResponses_DelegatesToValidateResponsesAndMedia`, `TestV6CompleteResponses`
  (`resposta_so_midia`, `geracao_failed_in_progress_sem_issue`, `alternativa_valida_apos_invalida`,
  `tipo_errado_entre_validos`, `sem_texto_nem_midia_erro_com_log`, `output_text_text_*`,
  `status_global_failed_sem_retry`, `error_em_200_sem_retry`, `segredo_concatenado_sem_retry`,
  `string_vazia_explicita_passa`), `TestV6CompleteChat` (`vazio_sem_midia_sem_novo_post`,
  `texto_only_misto_com_descarte`).
- **AC5** (anexos gerados persistidos no storage e validados contra a capability do canal;
  incompatíveis descartados individualmente com log e nota visível; válidos seguem pelo pipeline
  outbound multi-anexo): `TestGenerateAIResponse_OutputLifecycle`,
  `TestGenerateAIResponse_OutputChannelBudget`, `TestGenerateAIResponse_OutputSecurityAndFilename`,
  `TestGenerateAIResponse_OutputUnconfigured`, `TestGenerateAIResponse_PartialWriteErrorCleanup`,
  `TestGenerateAIResponse_OutputCleanup*` (bounded/cancel/deadline/ignore_ctx/late_audit),
  `TestGenerateAIResponse_OutputNonCustomIgnored`, `TestGenerateAIResponse_Integration` (outbound
  publicado, mensagem/anexo persistidos, URL durável, auditoria `output_attachments`),
  `TestGenerateAIResponse_IntegrationEscalation` (escalonamento por baixa confiança: zero
  upload/outbound; auditoria existente sem `output_attachments`; ver pendência de AC3 para falha de
  retry),
  `TestAIHandler_GenerateResponse_ExposesAttachments`.
- **AC6** (somente bots `custom` encaminham mídia; demais logam aviso e seguem texto-only):
  `TestProcessAIMessage_Multimodal_LegacyNonCustomDoesNotForward`,
  `TestGenerateAIResponse_MultimodalInput_LookupFailureScopeAndNonCustom`,
  `TestGenerateAIResponse_OutputNonCustomIgnored`, `TestV6PublicRetry/nativo_400_com_anexos`,
  `TestV6Dispatch`, `TestV6Wire/nativo_estilo_responses_com_anexo_mantem_chat_textual`.
- **AC7** (nenhuma credencial em logs/erros; URL externa de saída passa pela política de egresso da
  IA; tetos de download/base64 respeitados): `TestV6HTTP` (erros sanitizados, orçamento de
  request/response, token cap), `TestProvider_Complete_UpstreamErrorNeverReflectsToken`,
  `TestProvider_Complete_RejectsReflectedTokenOnSuccess`,
  `TestGenerateAIResponse_OutputSecurityAndFilename`,
  `TestGenerateAIResponse_OutputDownloadEgressPolicy` (AllowLocal ligado/desligado),
  `TestGenerateAIResponse_OutputLogFields`,
  `TestGenerateAIResponse_OutputLogHostileDeclaredMetadata`,
  `TestGenerateAIResponse_MultimodalInput_OwnershipAndSigning`,
  `TestGenerateAIResponse_HostileMessageIDNotLogged`,
  `TestGenerateAIResponse_MultimodalInput_LookupFailureScopeAndNonCustom`,
  `TestFetchMediaWithPolicy_*` (`ActualLimit`, `BlocksLocal`, `AllowsLocal`, `ContextCancel`),
  `TestParseBase64DataURL_LimitBeforeDecode`,
  `TestParseBase64DataURL_ManySeparatorsNoProportionalAlloc`, `TestFitsBase64`, `TestSafeFilename`,
  `TestValidateOutputMedia`, `TestScopedInputURL*`, `TestV6Fetch` (`url_invalida_sem_get`,
  `loopback_negado`, `allow_local_sem_credencial`, `nao_encontrado`, `download_vazio`,
  `saldo_declarado_acima`, `saldo_efetivo_acima`, `saldo_exato`), `TestV6Budget`,
  `TestV6PublicSlot`, `TestV6Slot`, `TestBuildOutboundEmail_SanitizesProviderFilenameHeaders`.
- **AC8** (`go test ./...` verde nos pacotes afetados; `golangci-lint run` limpo): ver seção
  Verificação. Pacotes afetados verdes localmente; check local de `go test ./...` verde com os 3
  skips de Windows + flake documentado/excluído (exceção explícita do main; ver Verificação); suíte
  integral no CI pendente. `golangci-lint run` **não é executável neste ambiente** (v1.64.8
  incompatível com Go 1.27.4: `export data version 5 is greater than maximum supported version 2`)
  e não há job de lint
  no CI; exceção explícita registrada no plano do fork (V7) — `staticcheck -checks=U1000` sem
  diagnósticos novos vs baseline `upstream/main`. **Pendente**: `golangci-lint run` em ambiente
  compatível antes do merge.

## Adaptações e resoluções de conflito (port)
- **`cmd/server/main.go`**: conflito da era-tenant resolvido removendo o bloco `theirs` e conectando
  `registerAIRoutes` no lugar do bloco inline de rotas de IA; o wiring foi extraído em helpers
  testáveis (`botResponseCallback`, `botResponseSendInput`, `newHTTPServer`, `registerAIRoutes`),
  preservando o estado final do fork.
- **Upload do webchat**: o fork gravava a mídia do widget em `webchat/<channelID>/...`; o escopo de
  entrada (`media.ScopedInputURL`) só aceita `attachments/<tenantID>/...` ou
  `inbound/<tipo>/<canal>/...`, então o upload passou a gravar em `inbound/webchat/<channelID>/...`
  (`handler.go` + `handler_test.go`/`upload_test.go` atualizados).
- **Email sender**: `sanitizarNomeAnexo` aplica `media.SafeFilename` re-anexando a extensão dentro do
  limite de 120 runas antes dos cabeçalhos MIME (spec §4.1/AC7).
- **Spec/plano do fork preservados** em `docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/`
  (precedente dos PRs #139 e #152).
- **Fora do escopo do PR** (issue #165): demais provedores (openai nativo, anthropic, openrouter,
  ollama, opencode), consolidação inbound de grupos de mídia, transcodificação/compressão/conversão/
  redimensionamento.

## Verificação (comandos, cobertura, resultado e pendências de CI)
**Resultados registrados localmente (ID histórico de evidência local: snapshot `8d22951b`; Windows/Go 1.27.4):**
- `go vet ./...` → limpo.
- `go build ./...` → limpo.
- `go test ./...` → as 3 falhas pré-existentes de Windows são reproduzidas idênticas na baseline
  `upstream/main`: `TestAdapterTestSuite/TestDescarteSaiNoLog` (hang em
  `internal/adapters/whatsapp` até o timeout de 10m), `TestInferMimeType/.aac_extension`
  (`mime.TypeByExtension` em `internal/adapters/whatsapp_official`),
  `TestLocalClient_Upload_InvalidDirectory` (panic em `internal/infrastructure/storage`). A spec do
  fluxo (§4.2) autoriza **somente esses 3 skips**:
  `go test -skip "TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType|TestLocalClient_Upload_InvalidDirectory"
  -timeout 600s ./...` (o skip do subteste exige o caminho completo porque `-skip` casa por elemento
  do nome). Com apenas os 3 skips ainda dispara o flake intermitente **pré-existente**
  `TestHandleClientMessage_SameSessionKeepsOneConversation` em `internal/adapters/webchat` — também
  reproduzido na baseline `upstream/main` (`-count=10`: 6/10 falhas no branch, 7/10 na baseline;
  passa isolado em reexecuções), distinto dos 3 skips de Windows e não é regressão do PR 2.
  **Exceção explícita concedida pelo main:** este flake é documentado/excluído como pré-existente
  intermitente, não é bloqueador. O check local verde é `go test ./...` com os 3 skips de Windows
  **mais** este flake documentado/excluído:
  `-skip "TestAdapterTestSuite/TestDescarteSaiNoLog|TestInferMimeType|TestLocalClient_Upload_InvalidDirectory|TestHandleClientMessage_SameSessionKeepsOneConversation"`
  → **63 pacotes `ok`, 0 `FAIL`**. O CI (job `backend`) roda a suíte completa em Linux (sem `-skip`; os testes NATS-dependentes fazem `t.Skip` lá).
- `make test` (`go test -v ./...`, sem `-race`) é alvo **local** e não roda no CI. A suíte integral
  equivalente no CI é o job `backend` de `ci.yml` (`go test -race -count=1 ./...` em ubuntu-latest`,
  sem `-skip`), que roda **após a abertura do PR** (gatilho `pull_request` para `main`) — **pendente
  de execução no CI**. O CI não provisiona NATS, então os testes JetStream dependentes de NATS fazem `t.Skip` lá.

**Comandos específicos por área e o que cobrem:**
- `go test ./internal/adapters/ai/openai/... -count=1` → PASS (33.5 s). Entrada Chat/Responses,
  extração, retry 4xx, degradação/notas, wire/bodies/orçamentos, slot de concorrência, HTTP
  sanitizado, dispatch: `TestV6ChatInput`, `TestV6ResponsesInput`, `TestV6Notes`, `TestV6Retry`,
  `TestV6PublicRetry`, `TestV6ExtractChat`, `TestV6Media`, `TestV6Content`, `TestV6Bodies`,
  `TestV6Wire`, `TestV6URLSize`, `TestV6CompleteChat`, `TestV6CompleteResponses`, `TestV6Dispatch`,
  `TestV6Budget`, `TestV6PublicSlot`, `TestV6Slot`, `TestV6HTTP`, `TestV6Fetch`.
- `go test ./internal/adapters/ai/custombody/... ./internal/adapters/ai/openrouter/... -count=1` →
  PASS (3.5 s / 1.8 s). `ValidateResponsesAndMedia` (mídia só, citações, alternativas, item inválido
  isolado, teto de áudio), `ResponsesResponse`/`URLValue`/`FormatMIME`, scan limit; regressão de
  payload do OpenRouter byte a byte.
- `go test ./internal/application/usecase/... -count=1` → PASS (19.2 s). Entrada (titularidade/
  escopo/assinatura, só mensagem atual, não-custom, logs sem segredo), saída (capability por canal,
  orçamento do primeiro restante, limpeza de objetos, filename/ativo/egress, escalonamento sem
  storage, auditoria, prazos/cancelamento, projeção HTTP).
- `go test ./internal/application/service/... -count=1` → PASS (6.6 s). Contrato com anexos e caminho
  legado (`TestProcessAIMessage_Multimodal_*`, payload texto-only byte a byte).
- `go test ./internal/media/... -count=1` → PASS (4.3 s). Fetch/egress/teto 64 MiB, data URL com
  limite antes do decode e sem alocação proporcional, `SafeFilename`, MIME/`ValidateOutputMedia`,
  escopo de URL.
- `go test ./internal/api/handlers/... -count=1` → PASS (18.9 s). `POST /ai/generate` expõe anexos
  assinados sem mutar o durável; auditoria; orçamento de escrita HTTP; deadline/panic/slow body.
- `go test ./internal/outbound/... ./internal/adapters/email/... -count=1` → PASS (3.6 s / 2.3 s).
  Fetch migrado para `internal/media` (senders mattermost/email/slack), sanitização de filename nos
  cabeçalhos MIME do e-mail, plano/worker multi-anexo (core do PR 1).
- `go test ./internal/infrastructure/nats -count=1` com `AI_MULTIMODAL_TEST_NATS_URL` → PASS (37.1 s).
  `TestAIConsumerBurst`, `TestBotResponseFIFOPendingDeliveries`,
  `TestBotResponseDifferentConversationsDoNotBlock`, `TestBotResponseSlots*`,
  `TestBotResponseSlotWaitCountsAgainstDeliveryDeadline*`, `TestBotResponseStop*`,
  `TestBotResponseErrorRetries`, `TestBotResponseErrorDeadLetters*`, `TestSubscribeBotAnalysisAndEscalationRemainSerial`.
  Sem a variável, esses testes fazem `t.Skip` (`ai_consumer_test_helpers_test.go:38`).
- `go test ./cmd/server -count=1` com `AI_MULTIMODAL_TEST_NATS_URL` → PASS (6.3 s).
  `TestGenerateAIResponse_Integration` (ambos os estilos, HTTP real, JetStream, body com URL
  assinada, outbound com URL durável sem assinatura, persistência e auditoria),
  `TestGenerateAIResponse_IntegrationEscalation` (escalonamento por baixa confiança: zero
  upload/outbound; auditoria existente sem `output_attachments`),
  `TestGenerateAIResponse_IntegrationSameConversationBurst` (FIFO por conversa: segunda entrega
  pendente de ACK enquanto a primeira bloqueia), `TestBotResponseCallback_*`,
  `TestBotResponseSendInput`, `TestPublishedAIRoute_GenerateResponseAndNoAlias`,
  `TestNewHTTPServer_PreservesTimeoutsAndWrapsRouter`,
  `TestHTTPGenerateResponse_TimeoutWritesWithinMargin`. Esses testes de `cmd/server`
  **estão no CI** (o job `backend` roda `go test -race -count=1 ./...`, que inclui `./cmd/server`): sem `AI_MULTIMODAL_TEST_NATS_URL`, `TestGenerateAIResponse_Integration` e `TestGenerateAIResponse_IntegrationEscalation` executam via callback direto (`multimodal_integration_test.go:320-329,389-393`); só o caminho JetStream real não é coberto no CI — `TestGenerateAIResponse_IntegrationSameConversationBurst` e `newTestNATSClient` fazem `t.Skip` sem a variável (`multimodal_burst_test.go:116-119`). O job `migrations` roda só `go test -tags=integration -count=1
  ./internal/infrastructure/database/...`. O comando local acima exige NATS JetStream descartável para cobrir o caminho JetStream real.

**Evidência do teste de burst SEM SKIP (finding 2):**
`cmd/server/multimodal_burst_test.go:118` faz `t.Skip` quando `AI_MULTIMODAL_TEST_NATS_URL` não está
definido. Execução real com NATS JetStream descartável local:
```
nats-server -js -p 14222 -sd <tempdir>
$env:AI_MULTIMODAL_TEST_NATS_URL = "nats://127.0.0.1:14222"
go test ./cmd/server -run TestGenerateAIResponse_IntegrationSameConversationBurst -v -count=1
=== RUN   TestGenerateAIResponse_IntegrationSameConversationBurst
--- PASS: TestGenerateAIResponse_IntegrationSameConversationBurst (0.34s)
PASS
ok  	github.com/msgfy/linktor/cmd/server	2.735s
```
Sem a variável (comportamento padrão/CI, que não provisiona NATS):
`--- SKIP: TestGenerateAIResponse_IntegrationSameConversationBurst (0.00s)` com
`multimodal_burst_test.go:118: AI_MULTIMODAL_TEST_NATS_URL não definido`.

**Lint (spec AC8):**
- `golangci-lint run` → **não executável neste ambiente**: binário v1.64.8 falha ao carregar
  `internal/goarch` (Go 1.27.4; `export data version 5 is greater than maximum supported version
  2`); não há job de lint no `.github/workflows/ci.yml`. O plano do fork (V7) registra a exceção
  explícita aprovada pelo dono: `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 -checks=U1000`
  sem diagnósticos novos vs baseline. Executado no branch: mesmos 4 achados pré-existentes da
  baseline `upstream/main` (`cmd/server/call_signals_test.go:136`,
  `internal/application/service/coexistence_monitor_test.go:37`,
  `internal/application/service/history_import.go:319,369`); zero achados novos.
  **Pendente**: rodar `golangci-lint run` em ambiente compatível (ou CI) antes do merge.

**Revisão de código (execução):** `revisor-pleno` da adaptação do `cmd/server/main.go` → **APROVADO**.

## Dependências (alinhadas ao body pr-02.md)
**PR 1 da cadeia — issue #163 (núcleo de múltiplos anexos), branch
`feat/multi-attachments-upstream`** — merge antes (a saída usa o pipeline outbound multi-anexo e
`MessageAttachment` do #163). Body: `**Depende de**: PR 1 da cadeia (issue #163 — núcleo de
múltiplos anexos; branch `feat/multi-attachments-upstream`) — merge antes.` Cadeia:
1→2→3→4→6→7→8→9→10→11→12→13→14, PR 5 no topo; o PR 4 adapta o wiring de rotas de IA e depende
deste.

## Pendente
- Pass de docs: commitar este plano como `plano-port-ai-multimodal-custom.md` em
  `docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/` no branch (F3a; nome distinto,
  preservando `plano-ai-multimodal-attachments.md`/`spec-ai-multimodal-attachments.md` originais do
  fork) e criar o PR (F4).
- **Sem print** — PR de backend (sem mudança visual/admin; nenhuma tela alterada).
- Teste de integração de AC3 agendado para a **F3b** (antes do merge; não bloqueador do plano): E2E
  com dois 4xx consecutivos → fallback/escalonamento, exatamente 2 requisições e ausência de entrega
  (ver seção AC3). AC3 já coberto em unidade por `TestV6Retry`/`TestV6PublicRetry`.
- Verificações pendentes: suíte integral no CI (job `backend`, `go test -race -count=1 ./...` em
  Linux, após abertura do PR); `golangci-lint run` em ambiente compatível; execução do caminho
  JetStream real de `cmd/server` (burst/testes NATS — `t.Skip` no CI sem NATS; o job `backend` roda
  `Integration`/`IntegrationEscalation` via callback direto; evidência local registrada acima).
  O check local de `go test ./...` está verde com os 3 skips de Windows + flake pré-existente
  documentado/excluído (exceção explícita do main).

## PR
Body: `pr-bodies/pr-02.md` · Plano/spec de origem:
`docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/` no branch
`feat/ai-multimodal-custom-upstream` (o SHA `8d22951b` é apenas ID histórico de evidência local) ·
Spec do fluxo: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md` (cópia
acessível).
