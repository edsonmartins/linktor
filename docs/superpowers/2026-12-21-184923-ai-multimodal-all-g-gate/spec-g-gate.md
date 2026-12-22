# Spec G — Gate: forwarding de anexos para todos os providers (issue #46)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/46
Onda: 2 (depois de P1–P5 mergeadas na integração). Depende de: F0 + P1–P5.

## Goal

Remover o gate que restringe anexos ao provider `custom`: o use case e o caminho legado passam a
carregar, escopar e assinar anexos para **todos** os providers; o wiring de egress dos seis builders
nativos fica sob propriedade desta spec; e2e prova o fluxo completo com provider não-custom.

## Escopo

**Dentro:**
- `internal/application/usecase/multimodal_input.go` (gate `:93`, log `:117`) + testes;
- `internal/application/service/bot.go` (gate legado `:576–581`) + `bot_multimodal_test.go`;
- `internal/application/usecase/generate_ai_response_input_logs_test.go` (`:34,82,117`);
- `cmd/server/main.go` (seis builders nativos `:249–250,281,2598–2638` — wiring de egress, M2);
- e2e em `cmd/server/` (não-custom com anexos) + testes de escalonamento sem vazamento.

**Fora:**
- adapters (P1–P5) e pacote mediamap (F0) — consumidos;
- comportamento de audit (URLs duráveis) e de mensagem não vinculada/ausente (inalterados).

## Requisitos

1. **Gate do use case** — `prepareInputMessages` carrega/escopa/assina anexos para todos os
   providers (remover a condição `bot.Provider == entity.AIProviderCustom` em `:93`);
   `rejectedInputNotes` (anexo não vinculado, mídia fora de escopo) estendida a todos os providers;
   remover o log `ai_attachment_not_forwarded_non_custom` (`:117`) e atualizar os testes que o
   exigem (`generate_ai_response_input_logs_test.go:34,82,117`).
2. **Gate legado** — mesmo tratamento em `service/bot.go:576–581` (caminho `processAIMessage`):
   forwards para todos os providers; atualizar `bot_multimodal_test.go:151`.
3. **Wiring de egress (M2)** — os seis builders nativos em `cmd/server/main.go` encaminham
   `AllowLocalEndpoints` do snapshot de configuração (`service/ai_credentials.go:53`) para os
   clients (política consumida pelos adapters desde P1–P5); default restritivo mantido quando o
   snapshot não traz o valor; teste do wiring real (builder → client → política).
4. **E2E não-custom** — em `cmd/server/`, fluxo completo (mensagem com anexo → use case →
   adapter nativo contra servidor de teste → resposta) com provider não-custom (ex.: openai
   nativo), cobrindo sucesso com mídia e degradação.
5. **Escalonamento sem vazamento (M4)** — `generate_ai_response.go:242–245` e `service/bot.go:641–644`
   não expõem URL, credencial nem mídia quando o adapter falha — **inclusive quando o retry
   texto-only falha**; testes dedicados.
6. **Inalterado** — audit (`preparedInput.auditMessages` com URLs duráveis), vínculo de mensagem
   (`FindMessageConversationID`), mensagens ausentes/não vinculadas, texto-only.

## Testes obrigatórios

- Forward para cada provider não-custom (anexos presentes na `CompletionRequest` resultante);
  substituição dos testes de `not_forwarded`.
- Notas de rejeição estendidas (mensagem não pertence à conversa; mídia fora de escopo) para
  não-custom.
- Legado `bot.go`: forwards + notas + logs fechados.
- Wiring de egress: cada builder encaminha a política; default restritivo sem snapshot.
- E2E não-custom com mídia (sucesso + degradação fetch).
- Escalonamento: erro do adapter (inclusive pós-retry falho) sem URL/credencial/mídia nos dois
  caminhos.
- Regressão: texto-only e audit inalterados (suítes existentes verdes).

## Critérios de aceite

- `go test ./internal/application/... ./cmd/server/... -count=1` verde.
- `golangci-lint run ./internal/application/... ./cmd/server/...` limpo nos arquivos da spec.
- Nenhum log `ai_attachment_not_forwarded_non_custom` restante no código ou nos testes.
- E2E não-custom verde com servidor de mídia local (mesma fixture da #35).