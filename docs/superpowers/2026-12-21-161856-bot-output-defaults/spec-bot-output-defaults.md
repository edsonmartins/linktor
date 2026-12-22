# Spec — Padronizar saída em 64.000 tokens e padrão Chat Completions nos bots

**Issue:** #43 (`LeonardoDiasRR/linktor`)
**Data:** 2026-12-21
**Status:** rascunho para revisão do usuário

## Contexto

Dois padrões hoje inconsistentes:

1. **Saída (`max_tokens`) = 1024**, espalhada em sete pontos Go e um na UI. Com modelos de raciocínio (ex.: `glimmer_1_5`), 1024 tokens são consumidos inteiramente em *reasoning* (`finish_reason: length`, `content: null`) e a resposta vazia cai no fallback silencioso — o bot não responde (diagnóstico do issue #35). O usuário definiu **64.000 tokens como padrão universal de saída, para todos os provedores, atuais e futuros**.

2. **Padrão da API do provedor custom:** a criação na UI pré-seleciona `responses` (comportamento R2 do issue #16), enquanto o default legado do backend é `chat_completions` (`BotConfig.EffectiveCustomAPIStyle`). O usuário definiu **Chat Completions como padrão**.

## Objetivos

- **R1** — Todo bot criado, de qualquer provedor, passa a ter `config.max_tokens = 64000` por default.
- **R2** — O padrão de saída 64000 é uma **constante única compartilhada**, herdada por provedores atuais e futuros (não literals espalhados).
- **R3** — Bots custom criados pela UI têm **Chat Completions** pré-selecionado e enviado por default.
- **R4** — `max_tokens` explícito e positivo (inclusive < 64000) é **preservado**: 64000 é padrão, não mínimo.
- **R5** — Orçamentos específicos de operações auxiliares e o cap de segurança do endpoint direto de completions são **preservados** (ver "Valores preservados").

## Abordagem: constante compartilhada

Introduzir `entity.DefaultMaxOutputTokens = 64000` em `internal/domain/entity/bot.go` (junto aos demais valores de domínio do bot; nome sugerido — o plano de implementação pode ajustá-lo). Os cinco adapters de provider e o usecase `GenerateAIResponse` já importam `entity`, sem criar ciclo de importação.

**Racional:** um único ponto de verdade garante que provedores futuros herdem o padrão automaticamente e evita divergência entre os fallbacks. A garantia universal para novos bots vem de `NewBot`, independentemente do provedor.

**Contrato a registrar:** `CompletionRequest.MaxTokens == 0` significa "use o padrão compartilhado".

## Pontos de alteração — saída (64000)

| Arquivo | Linha | Mudança |
|---|---|---|
| `internal/domain/entity/bot.go` | 243 | `NewBot`: `MaxTokens: 1024` → constante |
| `internal/application/usecase/generate_ai_response.go` | 217 | fallback runtime `maxTokens = 1024` → constante |
| `internal/adapters/ai/openai/provider.go` | 154 | fallback OpenAI + custom → constante |
| `internal/adapters/ai/anthropic/provider.go` | 178 | fallback Anthropic → constante |
| `internal/adapters/ai/openrouter/provider.go` | 200 | fallback OpenRouter → constante |
| `internal/adapters/ai/ollama/provider.go` | 149 | fallback Ollama → constante |
| `internal/adapters/ai/opencode/provider.go` | 209 | fallback OpenCode Go/Zen → constante |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | 1008 | fallback de exibição `1024` → `64000` |

**Outros caminhos de bot:** `processAIMessage` (`internal/application/service/bot.go:549`, encaminha em `:632`) e `TestBot` (`:951`, encaminha em `:987`) passam `bot.Config.MaxTokens` diretamente ao provider. Quando o valor armazenado for zero, o fallback do adapter (agora a constante) é acionado — o que reforça a necessidade da constante compartilhada.

## Pontos de alteração — padrão custom (Chat Completions)

Na criação (`web/admin/src/app/(dashboard)/bots/page.tsx`), quatro pontos usam `?? 'responses'`:

- `:308` — `handleValidate`: `body.api_style`
- `:374` — `buildCreatePayload`: `custom_api_style`
- `:461` — ao trocar o provedor para `custom`, reseta `custom_api_style`
- `:480` — `CustomApiStyleField value=`

**Recomendação:** uma única constante TypeScript (ex.: `DEFAULT_CUSTOM_API_STYLE = 'chat_completions'`) referenciada nos quatro pontos, evitando literais independentes.

**Backend: não alterar.** `EffectiveCustomAPIStyle` já interpreta estilo vazio como `chat_completions` (`internal/domain/entity/bot.go:193-198`); `internal/application/service/custom_api_style_test.go` garante a persistência de estilo omitido. A tela de edição (`bots/[id]/page.tsx:317`) lê o estilo **salvo** (baseline de guarda de conflito) — não tem default de criação.

## Valores preservados (não alterar)

| Local | Valor | Motivo |
|---|---|---|
| `/ai/complete` (`AIHandler.Complete`, `ai.go:19-22,207-208`) | default 1024 / cap 4096 | Política própria de segurança/custo; endpoint de completions direta, não é bot |
| `escalate_conversation.go:483` | 200 | Resumo conciso para atendimento humano |
| Classificação de intenção (adapters) | 256 | Operação auxiliar com orçamento específico |
| Análise de sentimento (adapters) | 128 | Operação auxiliar com orçamento específico |
| Validação de endpoints custom (sonda) | 1 / 16 | Probe de conectividade/compatibilidade |
| `openai/request_body.go:91-92` | mínimo 16 | Exigência do formato Responses |
| `sdks/php/src/Types/AI.php:42,51` | 1024 | Outro contrato (SDK PHP), fora do fluxo de criação de bots |

**Nota de correção (vs. texto da issue #43):** o cap 4096 + default 1024 pertence a **`/ai/complete`** (`cmd/server/main.go:2420` → `AIHandler.Complete`), **não** a `/ai/generate-response`. `/ai/generate-response` (`main.go:2424` → `AIHandler.GenerateResponse` → `GenerateAIResponse.Execute`) usa a configuração do bot e não passa por esse cap. Portanto **não há conflito** entre o padrão universal dos bots e o cap de `/ai/complete`, que permanece como exceção explícita.

## Semântica e compatibilidade

- **Padrão, não mínimo:** `max_tokens` explícito e positivo é preservado (inclusive < 64000). A constante só se aplica quando o valor é 0/ausente.
- **Bots existentes (sem migração):** bots com `max_tokens` explícito (ex.: 1024) continuam com esse valor. Bots com `max_tokens` **ausente ou zero** passarão a usar efetivamente 64000 em runtime (via a constante compartilhada), mesmo sem migração — a spec distingue esses dois casos.
- **Criação:** `BotServiceImpl.Create` chama `NewBot` e preserva overrides positivos (`internal/application/service/bot.go:157-158`). Único `INSERT INTO bots` em `internal/infrastructure/database/bot_repo.go:42`; schema `config JSONB DEFAULT '{}'` (`internal/infrastructure/database/postgres.go:377`). Não há criação alternativa em seeds, migrations, flow engine ou canned responses (verificado).

## Riscos

- **Compatibilidade:** modelos com limite de saída ou janela de contexto < 64000 podem rejeitar a requisição inteira. O padrão não garante suporte do modelo.
- **Custo:** 64000 é teto, não consumo obrigatório, mas eleva em 62,5× o orçamento anterior.
- **Timeout:** `/ai/generate-response` tem orçamento HTTP próprio (`internal/api/handlers/ai_http_budget.go`); respostas muito longas podem expirar antes de concluir.
- **Responses:** o clamp mínimo de 16 não interfere em 64000 e permanece.
- **Validação custom:** uma sonda bem-sucedida com 1/16 tokens não garante que o modelo aceite 64000.
- **UI (exibição):** a tela de edição deve refletir o valor **efetivo** — exibir 64000 quando o `max_tokens` salvo estiver ausente **ou zero** (alinhado ao runtime, que trata zero como "use o padrão"). Atenção: o operador `??` em `bots/[id]/page.tsx:1008` não substitui zero, então a implementação precisa de uma checagem explícita (não basta trocar o literal `1024` por `64000`). Um `max_tokens` positivo salvo (ex.: 512) continua sendo exibido como está.

## Testes

**Atualizar (expectativas de default 1024 → 64000):**

- `internal/adapters/ai/openai/custom_responses_test.go:69` (entrada zero espera 1024)
- `internal/adapters/ai/openai/custom_wire_test.go:251,264,274,287,329,337,405`
- `internal/adapters/ai/opencode/provider_test.go:272`
- `internal/adapters/ai/openrouter/provider_test.go:221`

**Adicionar cobertura:**

- Criação de bot sem override → `config.max_tokens = 64000` (via `NewBot`/`Create`).
- Preservação de override positivo (ex.: 512) — `internal/application/service/bot_test.go:367-390` já cobre 512 e deve permanecer válido.
- Fallback zero em cada provedor (openai/custom, anthropic, ollama, openrouter, opencode) → 64000.
- `GenerateAIResponse` com `bot.Config.MaxTokens == 0` → usa 64000.

**Não há** teste de entidade/criação/handler que exija especificamente 1024 como default de `NewBot` (verificado).

**E2E custom (`web/admin/e2e/bots-custom.spec.ts`):** revisar o default de criação para Chat Completions:

- `:183-212` — seleção inicial, reset ao trocar provedor, foco e navegação por teclado (o padrão passa a ser Chat Completions).
- `:240,253` — validação e criação com o novo padrão (`api_style`/`custom_api_style: 'chat_completions'`).
- `:258-305` — inverter a troca explícita para Responses, preservando o teste de invalidação dos modelos.
- `:334` — validações de URLs inválidas ainda esperam `api_style: 'responses'`; revisar conforme o novo padrão.
- **Não** substituir indiscriminadamente os demais `'responses'`: vários testes verificam edição e compatibilidade com bots existentes. A fixture `baseConfig.max_tokens: 1024` pode permanecer (representa um bot existente).

## Documentação

- `web/docs/docs/api/bots-e-ia.md:102` (`max_tokens ... Padrão 1024` → 64000).
- `web/docs/docs/painel/bots.md:65` (`Máx. Tokens ... Padrão 1024` → 64000).
- Preservar `bots-e-ia.md:694` (documenta o endpoint direto `/ai/complete`).
- Regenerar o Swagger (`docs/docs.go`) se as anotações mudarem.

## Fora de escopo

- Migração de bots existentes (valores salvos explícitos são preservados).
- Alterar o cap/default de `/ai/complete`.
- SDK PHP (`sdks/php`).
- Override por bot (continua ajustável via API/UI).
- O conceito de `custom_api_style` em outros provedores (só o provedor custom o possui).

## Referências

- Issue #43 (origem do pedido).
- Issue #35 (diagnóstico do `content: null` em reasoning models).
- Issue #16 (introduziu `custom_api_style`; o R2 definia default `responses` na criação — esta spec altera esse padrão).
- Parecer de escopo: análise estática do subagente `dev-senior` (constante compartilhada, caminhos adicionais de bot, valores preservados, riscos).