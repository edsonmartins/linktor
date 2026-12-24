# Spec V7 — Wiring `cmd/server` + integração ponta a ponta + gate final

Issue: https://github.com/LeonardoDiasRR/linktor/issues/17 · Fatia **V7** da decomposição
(`plano-orquestrador.md`). Branch: `feat/ai-multimodal-v7-wiring`. **Onda 3** — converge V1–V6.
Base do PR: branch da F0.

## Goal

Ligar tudo em `cmd/server`: injetar as dependências multimodais no use case e no caminho legado,
implementar o callback do consumidor com prazo total (< `AckWait`) e envio de texto+anexos, provar
a integração ponta a ponta até `PublishOutbound` e rodar o gate final (suíte global + lint).

## Escopo

**Dentro (tasks do monólito T78–T82):**
- **T78/T79:** teste do callback NATS e prazo total no `cmd/server`; implementação de
  `botResponseTimeout`, `botResponseSendInput`, `botResponseCallbackWithTimeout`,
  `botResponseCallback`; substituir a closure inline de `SubscribeBotResponse`.
- **T80:** wiring de dependências multimodais em `cmd/server/main.go` (mover `mediaStore`,
  `SetMultimodalDeps`, `SetMediaSigner`).
- **T81:** integração até `PublishOutbound` e rajada na mesma conversa com bot não-custom.
- **T82:** gate final — regressão global (`go test ./...`) e lint (`golangci-lint run`).

**Fora:** a implementação do adapter/use case/senders (já cobertas por V1–V6). Esta fatia toca
`cmd/server/*`.

## Dependências

- **V1** (caminho legado), **V2** (senders), **V3** (custombody), **V4** (use case),
  **V5** (concorrência NATS), **V6** (adapter). A V7 é o ponto de convergência.

## Requisitos

1. **Callback com prazo total:** `botResponseCallback` aplica `context.WithTimeout` total de 50 s
   (< `AckWait` 60 s) cobrindo geração, downloads, uploads, limpeza e `sendMessageUC.Execute`;
   resultado escalado/vazio/nil não é enviado.
2. **Envio de texto+anexos:** mapear `result.Response` + `result.Attachments` para
   `sendMessageUC.Execute`; `ContentType` = texto quando houver texto, senão o tipo do primeiro
   anexo válido; `Metadata` atual (`ai_model`, `ai_confidence`) preservado.
3. **Wiring:** `SetMultimodalDeps(messageRepo, mediaStore, mediaSigner, aiEgressPolicy,
   mediaPublicBaseURL())` com falha no boot se errar; `botService.SetMediaSigner(...)`; uma única
   inicialização de `mediaStore`.
4. **Integração:** para os dois estilos, provar entrada multimodal assinada → endpoint → extração
   → storage → capability → callback real → `SendMessageUseCase` → `PublishOutbound` com URL
   durável, objeto existente referenciado pela mensagem outbound e por
   `promptData["output_attachments"]`; escalonamento não grava objetos nem publica outbound.
5. **Rajada mesma conversa:** bot não-custom na mesma conversa/tenant não sobrescreve a janela de
   contexto (serialização por conversa).

### Correções obrigatórias

- **Achado 1 — rota HTTP inexistente:** o servidor registra `POST /api/v1/ai/generate-response`,
  não `/api/v1/ai/generate`. A V7 deve alinhar o contrato da spec à rota publicada **ou** planejar
  um alias explícito, preservando a rota existente, e testar **pelo router** (não só chamando o
  handler direto).
- **Achado 2 — prazo HTTP no servidor:** o `WriteTimeout` do servidor é 15 s e o handler repassa só
  o contexto da requisição; uma geração de até 45 s + reserva pode persistir/auditar anexos sem
  conseguir devolver as URLs. A V7 (wiring do servidor) define o prazo HTTP que preserva margem
  para escrever a resposta, **sem reduzir o orçamento NATS** (a parte use case/handler é da V4).

## Contratos-chave

```go
// cmd/server/main.go
const botResponseTimeout = 50 * time.Second
func botResponseSendInput(req *nats.BotResponseRequest, result *usecase.GenerateAIResponseOutput) (*usecase.SendMessageInput, bool)
func botResponseCallbackWithTimeout(generate *usecase.GenerateAIResponseUseCase, send *usecase.SendMessageUseCase, timeout time.Duration) nats.BotResponseHandler
func botResponseCallback(generate *usecase.GenerateAIResponseUseCase, send *usecase.SendMessageUseCase) nats.BotResponseHandler
// wiring: generateAIResponseUC.SetMultimodalDeps(...); botService.SetMediaSigner(...)
```

Consome de V4 (`GenerateAIResponseUseCase` com `SetMultimodalDeps`/`HTTPOutput`), V6 (adapter
roteado), V1 (`SetMediaSigner`), V2 (senders), V5 (consumer concorrente).

## Critérios de aceite

- `botResponseTimeout < 60s`; callback com provider bloqueante retorna dentro do prazo curto.
- Integração (dois estilos): saída só-anexos chega a `PublishOutbound` com URL durável, objeto
  existente e auditoria referenciando; escalonamento não grava/publica nada.
- Rajada na mesma conversa com bot não-custom preserva a janela de contexto.
- Rota HTTP testada pelo router e coerente com a publicada (achado 1); prazo HTTP preserva margem
  de escrita (achado 2).
- `go test ./...` e `golangci-lint run` verdes (gate final).

## Testes

T78 (callback/prazo), T81 (integração até `PublishOutbound`, com JetStream descartável quando
`AI_MULTIMODAL_TEST_NATS_URL` definido) e T82 (gate global + lint). Requer `nats-server`
descartável e o adapter/use case das outras verticais.