# Spec V1 — Caminho legado `BotServiceImpl.processAIMessage`

Issue: https://github.com/LeonardoDiasRR/linktor/issues/17 · Fatia **V1** da decomposição
(`plano-orquestrador.md`). Branch: `feat/ai-multimodal-v1-legado`. **Onda 1** — paralela às demais
verticais. Base do PR: branch da F0.

## Goal

Dar ao caminho legado de geração (`BotServiceImpl.processAIMessage`, em
`internal/application/service/bot.go`) o mesmo tratamento multimodal de entrada dos bots
`custom`: anexos da mensagem atual assinados na última mensagem do usuário, `MessageID`
propagado, e aviso estruturado para provedores não-custom.

## Escopo

**Dentro (tasks do monólito T36–T37):**
- `SetMediaSigner` em `BotServiceImpl` (assinador de URL de mídia opcional, nil-safe).
- Mapeamento de `message.Attachments` para a última mensagem do usuário quando o bot é `custom`
  e o anexo está vinculado à conversa; uso de `media.ScopedInputURL` para autorizar origem/chave;
  log `ai_attachment_not_forwarded_non_custom` para não-custom; `MessageID` no
  `CompletionRequest`.

**Fora:** o use case `GenerateAIResponseUseCase` (V4), o adapter (V6), a carga de anexos da
mensagem atual no caminho novo (V4). Esta spec toca só `internal/application/service/bot.go`.

## Dependências

- **F0** (contratos `service.MediaAttachment` e `media.ScopedInputURL`/`SafeFilename`).

## Requisitos

1. **Somente `custom`:** anexos são encaminhados apenas quando `bot.Provider == AIProviderCustom`.
   Demais provedores não recebem anexos e registram `ai_attachment_not_forwarded_non_custom`
   (provider, message_id, conversation_id, quantidade).
2. **Vínculo obrigatório:** só usa anexos quando `message.ConversationID == conversation.ID`;
   caso contrário ignora (não vaza anexo de outra conversa).
3. **Escopo de mídia:** cada anexo passa por `media.ScopedInputURL`; fora do escopo degrada com
   nota textual no prompt + log `ai_attachment_degraded` (reason `media_out_of_scope`), sem
   assinatura nem encaminhamento.
4. **Assinatura:** a URL enviada ao modelo é a cópia assinada (`mediaSigner.SignURL`, nil-safe);
   o nome do anexo é sanitizado (`media.SafeFilename`).
5. **`MessageID`:** o `CompletionRequest` leva `MessageID` da mensagem atual para correlacionar
   logs do adapter.
6. **Texto-only inalterado:** sem anexos (ou bot não-custom), o payload permanece byte a byte
   igual ao atual.

## Contratos-chave

```go
// internal/application/service/bot.go
func (s *BotServiceImpl) SetMediaSigner(signer *storage.MediaSigner, mediaBase string)
// processAIMessage: anexos de message.Attachments → última mensagem do usuário (somente custom,
// vinculada e dentro do escopo), com URL assinada e MessageID no CompletionRequest.
```

Consome de F0: `service.MediaAttachment`, `media.ScopedInputURL`, `media.SafeFilename`,
`storage.MediaSigner.SignURL` (nil-safe).

## Critérios de aceite

- Bot `custom` com anexo vinculado e dentro do escopo: última mensagem do usuário leva o anexo
  com URL assinada (`sig=`/`exp=`) e `ID` real; `MessageID` propagado.
- Anexo fora do escopo ou de outra conversa: não é assinado nem encaminhado; degradação com nota/
  log visível.
- Bot não-custom com anexos: nenhum anexo no request; log `ai_attachment_not_forwarded_non_custom`.
- Sem anexos: payload texto-only idêntico ao atual.
- `go test ./internal/application/service/...` verde (teste legado + suíte existente).

## Testes

`internal/application/service/bot_multimodal_test.go` (T36) cobre: custom recebe anexo assinado +
`MessageID`; não-custom não recebe; vínculo de conversa obrigatório; fora do escopo degrada. Usa os
helpers existentes do pacote (`newTestBotService`, `mockAIProvider`). Sem adapter real nem JetStream.