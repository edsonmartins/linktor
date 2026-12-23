# Plano — PR 2: Inferência multimodal de entrada e saída para bots custom

Branch: `feat/ai-multimodal-custom-upstream` (posição 2 da cadeia; empilhada sobre `feat/multi-attachments-upstream`, PR 1; base do PR 3 `feat/ai-inline-media-upstream`) · Issue upstream: **#165** · Origem: fork `LeonardoDiasRR/linktor`, PRs #19–#31 (issue fork #17, decomposição da #9; spec/plano originais preservados em `docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/`)

## Por quê
Bots `custom` ignoravam os anexos da mensagem na inferência: a API de IA não aceitava múltiplos
anexos e respostas da inferência com anexos (ex.: imagem gerada) não eram entregues ao contato.
Issue: #165.

## O que muda
1. **Contrato canônico** (`internal/application/service/ai_provider.go`):
   `MediaAttachment{ID, Type, MimeType, Filename, URL, Data json:"-", SizeBytes}`;
   `Message.Attachments` e `CompletionResponse.Attachments` (`omitempty`; sem anexos o payload
   texto-only continua byte a byte igual ao atual); `CompletionRequest.MessageID` (`json:"-"`) e
   `CompletionResponse.AttachmentIssues` (descartes estruturais). Tipo canônico derivado do MIME.
2. **Adapter custom OpenAI** (`internal/adapters/ai/openai/`, somente `CustomEndpoint == true`):
   - **Chat Completions**: `content` vira array — `text` (conteúdo + notas), `image_url` por URL
     http(s), `input_audio` (wav/mp3 em base64), `file` (PDF inline + filename sanitizado); vídeo,
     áudio não wav/mp3 e documento não-PDF degradam com nota.
   - **Responses**: `input[]` — `input_text`, `input_image` (URL), `input_audio` (data URL ≤ 50 MiB),
     `input_file` (URL); vídeo degrada.
   - Regras comuns: ordem (texto primeiro, anexos na ordem persistida); nota + log
     `ai_attachment_degraded` por degradação (nunca URL/bytes/credencial); tetos 64 MiB
     binário/agregado, 50 MiB para `audio_url`, 88 MiB de corpo JSON por direção nas completions
     custom; partes por URL com `SizeBytes` > 64 MiB degradam sem download.
   - **Retry texto-only 4xx**: erro HTTP tipado (só status, sem corpo/credencial); se havia partes de
     anexo, refaz uma única vez sem anexos, preservando histórico/notas e gerando nota por parte
     removida + log `ai_multimodal_retry_text_only`; 5xx/transporte/4xx sem anexos/validação em
     HTTP 200 não fazem retry.
   - **Extração**: Chat por item (`image_url`, áudio, `file`/`file_url`, `video_url`, `message.audio`,
     `message.images`, alternativas até uma válida); Responses `output[]`/`content[]` (partes de
     mídia conhecidas, `video_url`, `image_generation_call` só `completed` com `result`; citações
     nunca viram anexos); bytes inline exigem MIME detectável; item inválido descartado
     isoladamente com motivo/log; `ValidateResponses` aceita resposta só de mídia.
   - Um slot por processo para completion custom (espera cancelável) e scanner limitado a 32.768
     tokens JSON.
3. **custombody** (`internal/adapters/ai/custombody/`): `ValidateResponsesAndMedia` (delegado por
   `ValidateResponses`), decodificação isolada por item/parte, MIME por sniff, teto de data URL de
   áudio e scan de credencial preservado.
4. **Mídia compartilhada** (`internal/media/`): `FetchMedia` extraído de `internal/outbound/fetch.go`
   (senders mattermost/email/slack migrados) + variante com política de egresso;
   `SafeFilename`, `ValidateOutputMedia`, `DetectMIME`/`ResolveInlineMIME`, `FitsBase64`/
   `DecodeBase64`/`ParseBase64DataURL` (limite antes do decode, sem alocação proporcional a
   separadores), `ScopedInputURL`/`ProxyURL`; sender de e-mail re-sanitiza filename antes dos
   cabeçalhos MIME.
5. **Use case** (`internal/application/usecase/`): `SetMultimodalDeps`; carrega anexos só da
   mensagem atual, valida titularidade/vínculo/escopo (`attachments/<tenantID>/...` ou
   `inbound/<tipo>/<canal>/...`), assina só na requisição/projeção HTTP/outbound (auditoria e
   outbound guardam URL durável); saída valida `ValidateOutputMedia`/filename, capability do canal
   (`ValidateAttachment` + `BodyBytes` do primeiro restante), sobe em
   `attachments/<tenantID>/ai/<uuid><ext>`, gera nota ao contato por descarte, limpa objetos em
   descarte tardio; escalonamento não grava objeto nem entrega (auditoria sem
   `output_attachments`); `POST /api/v1/ai/generate-response` devolve anexos assinados via
   `HTTPOutput`; prazos 45 s/50 s com reserva.
6. **Caminho legado e NATS/wiring**: `BotServiceImpl.processAIMessage` aplica as mesmas regras de
   escopo/assinatura no provider custom; não-custom segue texto-only com log
   `ai_attachment_not_forwarded_non_custom`. `bot.response` com workers concorrentes e FIFO por
   conversa/tenant (análise/escalonamento seriais; espera conta no prazo de 50 s, `AckWait` 60 s).
   `cmd/server/main.go`: `botResponseCallback`/`botResponseSendInput` (prazo total 50 s; envia
   texto e/ou anexos; escalado/vazio não envia), `registerAIRoutes`, `newHTTPServer` com orçamento
   HTTP, `SetMultimodalDeps`/`SetMediaSigner`, `buildCustomAIProvider` com `CustomAPIStyle` efetivo;
   upload do webchat em `inbound/webchat/<channelID>/...`.

## Critérios de aceite da issue #165 (mapeamento explícito — checklist)
- [ ] **Anexos da mensagem chegam à inferência no formato multimodal de cada API (Chat Completions
      e Responses).** → `input_chat.go`/`input_responses.go`/`input_media.go`/`request_body.go`;
      testes `TestV6ChatInput`, `TestV6ResponsesInput`, `TestV6Bodies`, `TestV6Wire`,
      `TestV6CompleteChat`, `TestV6CompleteResponses`, `TestProcessAIMessage_Multimodal_*` e
      `TestGenerateAIResponse_Integration` (subtestes dos dois estilos).
- [ ] **Respostas da inferência com anexos saem pelo pipeline de entrega padrão.** → extração
      `extract_chat.go`/`extract_media.go`/`custombody`; processamento e persistência no use case;
      callback NATS → `SendMessageUseCase` → outbound multi-anexo. Testes `TestV6ExtractChat`,
      `TestV6Media`, `TestValidateResponsesAndMedia_*`, `TestGenerateAIResponse_OutputLifecycle`,
      `TestGenerateAIResponse_OutputChannelBudget`, `TestGenerateAIResponse_Integration`,
      `TestGenerateAIResponse_IntegrationEscalation`, `TestBotResponseSendInput`,
      `TestAIHandler_GenerateResponse_ExposesAttachments`.
- [ ] **Degradação de tipo não suportado é visível, sem descarte silencioso.** → notas no
      prompt/texto final + logs `ai_attachment_degraded`, `ai_output_attachment_skipped`,
      `ai_output_attachment_rejected`, `ai_multimodal_retry_text_only`,
      `ai_attachment_not_forwarded_non_custom`. Testes `TestV6Notes`, `TestV6ChatInput/neg_*`,
      `TestV6ResponsesInput`, `TestV6Bodies`, `TestV6Retry`, `TestV6PublicRetry`,
      `TestGenerateAIResponse_OutputLogFields`, `TestGenerateAIResponse_OutputChannelBudget`,
      `TestGenerateAIResponse_OutputSecurityAndFilename`.
- [ ] **AC3 — 4xx com mídia faz um único retry texto-only; falha no retry escala com fallback.**
      → unidade: `TestV6Retry`, `TestV6PublicRetry` (dois 4xx consecutivos, 2 POSTs, erro final
      sanitizado); integração no branch: `TestGenerateAIResponse_IntegrationRetryFailureEscalation`
      (`cmd/server/multimodal_integration_test.go`: dois 4xx consecutivos com anexo de entrada →
      `ShouldEscalate` + `FallbackMessage`, exatamente 2 POSTs, zero upload/objeto/mensagem/outbound
      e nenhuma auditoria persistida; passa localmente).
- [ ] **`go vet ./...`, `go build ./...` e `make test` passam.** → `go vet ./...` e
      `go build ./...` limpos; `go test ./...` local verde com os 3 skips pré-existentes de Windows
      (+ flake intermitente pré-existente documentado/excluído; exceção explícita do main; 63
      pacotes `ok`, 0 `FAIL`). `make test` (`go test -v ./...`, sem `-race`) é alvo local e não roda
      no CI; o CI (job `backend`: `go test -race -count=1 ./...`, Linux, sem `-skip`) roda após a
      abertura do PR — pendente.

## Adaptações e resoluções de conflito (port)
- `cmd/server/main.go`: conflito da era-tenant resolvido removendo o bloco `theirs` e conectando
  `registerAIRoutes`; wiring extraído em helpers testáveis (`botResponseCallback`,
  `botResponseSendInput`, `newHTTPServer`, `registerAIRoutes`).
- Upload do webchat passou de `webchat/<channelID>/...` para `inbound/webchat/<channelID>/...`
  (escopo aceito por `media.ScopedInputURL`).
- Sender de e-mail aplica `media.SafeFilename` antes dos cabeçalhos MIME.
- Spec/plano originais do fork preservados em
  `docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/` (precedente dos PRs #139/#152);
  sem revert de #146/#160/#161. Fora do escopo: demais provedores, inbound de grupos,
  transcodificação.

## Verificação (específica — como testei)
- `go vet ./...` e `go build ./...` — limpos.
- `go test ./cmd/server -run "TestGenerateAIResponse_Integration" -count=1 -v` — 5 passed: os dois
  estilos, escalonamento por baixa confiança e
  `TestGenerateAIResponse_IntegrationRetryFailureEscalation` (retry 4xx falho →
  fallback/escalonamento; PASS 2,01 s, log `ai_multimodal_retry_text_only`, 2 POSTs 400).
- Cobertura específica local (PASS; `-count=1`): `internal/adapters/ai/openai` (entrada dos dois
  estilos, extração, retry, orçamentos, slot, HTTP sanitizado), `internal/adapters/ai/custombody`,
  `internal/adapters/ai/openrouter` (regressão byte a byte), `internal/application/usecase`,
  `internal/application/service` (caminho legado), `internal/media`, `internal/api/handlers`,
  `internal/outbound`, `internal/adapters/email` (filename nos headers),
  `internal/infrastructure/nats` e `cmd/server` com NATS JetStream descartável
  (`TestGenerateAIResponse_IntegrationSameConversationBurst` PASS 0.34 s sem SKIP;
  `TestAIConsumerBurst`, `TestBotResponseFIFO*`).
- `go test ./...` local: 63 pacotes `ok`, 0 `FAIL`, com os 3 skips pré-existentes de Windows
  (`TestDescarteSaiNoLog`, `TestInferMimeType`, `TestLocalClient_Upload_InvalidDirectory`) + o flake
  intermitente pré-existente `TestHandleClientMessage_SameSessionKeepsOneConversation`
  documentado/excluído (exceção explícita do main; reproduz na baseline `upstream/main`).
- CI: job `backend` (`go test -race -count=1 ./...`, Linux, sem `-skip`; testes NATS-dependentes
  fazem `t.Skip` — o CI não provisiona NATS) roda após a abertura do PR — **pendente**.
- `golangci-lint run` não executável neste ambiente (v1.64.8 × Go 1.27.4) e sem job de lint;
  `staticcheck -checks=U1000` sem achados novos vs baseline (mesmos 4 pré-existentes) — executar em
  ambiente compatível antes do merge.

## Dependências (alinhadas ao body `pr-02.md`)
**Depende de PR 1 — issue #163 (núcleo de múltiplos anexos; branch
`feat/multi-attachments-upstream`)** — mergeado antes (a saída usa o pipeline outbound multi-anexo
e `MessageAttachment` do #163). A branch `feat/ai-multimodal-custom-upstream` é empilhada sobre o
PR 1 e é base do PR 3 (`feat/ai-inline-media-upstream`; issue #162). Cadeia:
1→2→3→4→6→7→8→9→10→11→12→13→14, PR 5 no topo.

## Pendente
- **F3a**: commitar este plano em
  `docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/plano-port-ai-multimodal-custom.md`
  (nome distinto, preservando os originais do fork) e criar o PR na F4.
- Antes da F4, atualizar `pr-bodies/pr-02.md`: o body ainda registra o teste de integração AC3
  (`TestGenerateAIResponse_IntegrationRetryFailureEscalation`) como agendado para a F3b — ele já
  está commitado no branch e passou localmente.
- Backend puro — **sem print** (não visual).
- Confirmações pendentes: suíte integral no CI (job `backend`) após abrir o PR;
  `golangci-lint run` em ambiente compatível; caminho JetStream real dos testes de `cmd/server`
  coberto localmente com NATS descartável (no CI sem NATS esses testes fazem `t.Skip`).

## PR
Body: `pr-bodies/pr-02.md` · Plano/spec de origem (fork, no branch):
`docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/` · Plano de port (a commitar na
F3a): `docs/superpowers/2026-12-18-231859-ai-multimodal-attachments/plano-port-ai-multimodal-custom.md`
· Spec do fluxo: `C:\Users\leonardo.lad\AppData\Local\Temp\opencode\spec-port-workflow.md`
(cópia acessível).
