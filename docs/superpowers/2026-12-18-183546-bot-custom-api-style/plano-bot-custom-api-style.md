# Padrão da API custom (Chat Completions | Responses) — Plano de Implementação (reescrito)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.
>
> **Granulação já máxima:** 45 tarefas, uma por arquivo e uma única responsabilidade cada; não há subtarefas adicionais a extrair — correções devem editar estas tarefas, sem dividi-las.

**Goal:** Permitir que bots `custom` escolham `chat_completions` (legado) ou `responses` na criação e na edição, roteando a inferência e a sonda [Validar] ao endpoint escolhido, sem alterar a inferência legada.

**Architecture:** O estilo é salvo no JSONB `bots.config` existente e chega ao adapter via `buildCustomAIProvider` → `openai.ProviderConfig.CustomAPIStyle`; Responses usa `custombody` para validar o corpo na inferência e na sonda, com mínimo de 16 tokens. O `/validate` usa `resolveCustomValidation`, carregando o `bot_id` autorizado mesmo com chave explícita ou tokenless (modelo e estilo de fallback independentes da credencial). Na edição, a validação bem-sucedida vale só para os dados sondados e o estilo segue no primeiro `PUT /bots/:id`.

**Tech Stack:** Go 1.26 + Gin + `github.com/stretchr/testify` (backend); Next.js + TypeScript + Radix UI + `next-intl` + `@tanstack/react-query` (web/admin); Playwright (e2e).

**Spec:** `docs/superpowers/2026-12-18-183546-bot-custom-api-style/spec-bot-custom-api-style.md` (issue #16) · Protótipo: `proto-bot-custom-api-style.html` na mesma pasta.

## Global Constraints

- Contrato de dados: `BotConfig.custom_api_style` (`json:"custom_api_style,omitempty"`): `"chat_completions"` | `"responses"`; ausente/vazio = `chat_completions` (legado). Sem migração (JSONB). Nenhum outro provedor muda.
- Requests (`internal/api/handlers/bot.go`): `CreateBotRequest`, `UpdateBotRequest`/`UpdateBotConfigRequest` ganham `custom_api_style` (string / `*string`, somente custom). **Escrita custom-only com presença**: Create rejeita `custom_api_style` não vazio com provedor != custom → 400 `"custom_api_style is only supported by the custom provider"`; Update rejeita `input.CustomAPIStyle != nil` (campo presente, mesmo vazio) com provedor resultante != custom → 400 e só grava para custom; UpdateConfig rejeita `config.CustomAPIStyleSet == true` (campo presente no request, mesmo igual ao valor dormente ou vazio) com bot não-custom → 400; omissão no UpdateConfig é aceita e preserva o valor salvo dormente. Para custom, valor fora do conjunto → 400 em `validateCustomBotConfig`; vazio = legado. Em bot convertido para outro provedor o valor salvo fica dormente e não é herdado por outro provedor.
- Snapshot/guarda atômica de estilo e provedor (mesmo padrão da URL): `BotConfig.OriginalCustomAPIStyle string` + `OriginalCustomAPIStyleSet bool` e `BotConfig.OriginalProvider string` + `OriginalProviderSet bool` (`json:"-"`) carregam o estilo e o provedor lidos antes da edição; `BotRepository.Update` compara `COALESCE(b.config ->> 'custom_api_style','')` com o snapshot de estilo e `b.provider` com o snapshot de provedor quando o respectivo snapshot está presente (senão ignora) e retorna 409 `"bot or custom endpoint changed; reload before saving"` quando nenhuma linha casa; `UpdateConfig` faz a checagem antecipada dos snapshots de estilo e provedor contra a leitura fresca, antes das validações (corrida handler→service → 409), e o handler do `PUT /config` propaga URL, estilo e provedor lidos. `Update`, `UpdateConfig` e `AddEscalationRule` preenchem os dois snapshots, de modo que uma regra salva ou um `PUT /config` obsoleto não restaura o estilo antigo nem o provedor antigo após uma conversão concorrente (URL e estilo dormente inalterados). `CustomAPIStyleSet bool` (`json:"-"`) é só a marca de presença do request no `UpdateConfig`.
- Revisão da credencial salva: `BotConfig.custom_api_key_revision` (int, `omitempty`, não-secreto). Create com token inicia em 1. **Decisão da 13ª revisão (refina a atribuição do incremento na spec, linha 73):** em `Update`, `UpdateConfig` e `AddEscalationRule`, o serviço indica o modo de escrita e o `UPDATE` calcula a revisão da linha corrente: +1 em token novo (não vazio/não redigido) ou tokenless; preservação mantém o par atual. `RETURNING` devolve a revisão gravada. `UpdateBotRequest.custom_api_key_revision` (`*int`, presença custom-only): presente em não-custom → 400 `"custom_api_key_revision is only supported by the custom provider"`; junto de token novo/tokenless → 400 `"custom_api_key_revision is only valid when preserving the stored credential"`; ausente → sem guarda de revisão. Em preservação com eco (inclusive 0), divergência na leitura do serviço ou no `UPDATE` (`$20`/`$21`) → 409. O admin vincula a validação à revisão carregada e a ecoa no PUT.
- Validação (`internal/api/handlers/ai.go`): `ValidateProviderModelsRequest.api_style` usa `json.RawMessage` para distinguir omissão de `null`. Qualquer campo presente em não-custom → 400 `"api_style is only supported by the custom provider"`; em custom só as strings `"chat_completions"`/`"responses"` são válidas. Omissão → estilo salvo do bot autorizado **somente se esse bot é `custom`**, senão `chat_completions`. O `/validate` usa `resolveCustomValidation`: carrega o `bot_id` autorizado uma vez, inclusive com `api_key` explícita ou `tokenless`; credencial é escolhida separadamente, mantendo a rejeição de novo destino sem chave nova nem tokenless. Só `/ai/custom-models` preserva a precedência da chave explícita sem consultar o bot (`resolveCustomDiscoveryToken` → `resolveCustomDiscoveryWithBot`). Fixtures usam chave válida `sk-test-key`.
- Validação — `GET {baseURL}/models` continua a fonte da lista. A sonda usa o primeiro modelo; **com lista vazia, usa o `Model` não vazio do bot `custom` autorizado**, sucesso → 200 `models: []`; **sem modelo → 502** (não sonda). Chat envia `max_tokens: 1` e `"ping"`; Responses envia `max_output_tokens: 16` (`custombody.ResponsesMinOutputTokens`) e input equivalente. Ambas as sondas usam `custombody.ScanJSON` (duplicatas com folding Unicode do `encoding/json`); Responses compartilha também `ValidateResponses` com a inferência. No Chat, decodificar mensagens com `openai.ChatMessage`, exigir `choices` não vazio e primeira `message` objeto, sem `error` não nulo no topo nem nas escolhas. Falha → 502 sanitizado (`"custom endpoint returned an invalid response"` para scan/formato/texto, `"custom endpoint returned an unexpected response"` para status/erro/failed). A consulta do bot autorizado, GET `/models` e a sonda compartilham um único deadline total de 12 s (`customValidationTimeout`), abaixo do `WriteTimeout` de 15 s do servidor (`cmd/server/main.go:1834`), com margem para serializar a resposta; prazo esgotado ou contexto cancelado → 502, inclusive após sonda válida com leitura completa (guarda pós-leitura consultada via seam `validationCtxExpired`, testável de forma determinística — a janela CPU-only entre a leitura e a guarda não é alcançável por wall-clock).
- Inferência (runtime): Chat Completions e Embeddings mantêm o scan literal só com chave (`custombody.ScanLegacyJSON`); `max_tokens` do Chat continua inalterado, inclusive abaixo de 16. Responses usa `POST {baseURL}/responses` (`model`, `input`, `max_output_tokens` com **mínimo 16**). `CreateResponse` usa `custombody.ScanJSON` inclusive em tokenless e `ValidateResponses`: rejeitar `failed`/`error` em HTTP 200 e credencial inclusive no texto concatenado; exigir `text` string em cada parte `output_text` e texto em uma parte ou no `output_text` do topo (ausente/`null` não equivale a `""` explícito). Mapear para `service.CompletionResponse`, preservando parcial válida `incomplete` com `FinishReason: "length"`. Egress policy existente, sem tentar outro endpoint.
- Admin — persistência/validação: criação envia `custom_api_style` no `POST /bots`. Na edição, enviar no **primeiro PUT (`PUT /bots/:id`)** junto com URL/token/modelo quando o estilo muda ou na conversão para custom (enviar o estilo dormente ou `chat_completions` no legado); nunca enviar para não-custom nem no segundo PUT. O `PUT /config` mantém o contrato para outros clientes (presença e snapshot 409). Troca de estilo ou de provedor envolvendo custom e o sucesso da sonda custom ativam `pendingStyleValidation`; `[Validar]` registra `validatedProbeKey = currentProbeKey` (URL normalizada, token/tokenless, estilo e — em modo manter-credencial-salva — a revisão da credencial salva) só no sucesso, com `null` na invalidação/falha. O PUT em modo preservação ecoa `custom_api_key_revision = savedCustomApiKeyRevision` (a revisão carregada com o bot), para o backend recusar com 409 um save que assume credencial trocada por outra sessão; com token digitado/tokenless o campo não é enviado. Em custom, `styleNeedsValidation` exige uma sonda bem-sucedida da chave atual se `pendingStyleValidation` está ativo **ou** a chave atual difere da identidade salva. Assim, trocar só a URL antes da primeira validação bloqueia Salvar mesmo após o 400 de destino sem credencial. O gate vale apenas para Salvar/`handleSave` (`canSave = canSaveModel && !styleNeedsValidation`); Testar bot mantém `canSaveModel = validModel && !missingCredential` (testa o bot persistido, não o rascunho). `resetModelDraft` zera ambos os estados. Preservar fallback do modelo salvo (inclusive lista vazia) e pular auto-load ao converter/reconverter (`activeProvider === 'custom' && selectedProvider === 'custom'`). Ao converter/reconverter para custom, descartar o rascunho de `custom_api_style` no estado de config para exibir o estilo salvo (ausente → `chat_completions`, R3).
- UI: campo “Padrão da API” nas duas telas (`bots/page.tsx` e `bots/[id]/page.tsx`), somente para `custom`, logo abaixo do Provedor e acima da URL, duas opções na mesma linha (`Chat Completions`, `Responses`), sem selo “novo”. `CustomApiStyleField` usa `RadioGroup`/`RadioGroupItem` de `web/admin/src/components/ui/radio-group.tsx`; item `sr-only` com `aria-label`, `Label htmlFor` visível como segmento e `focus-within:ring-2 focus-within:ring-ring focus-within:ring-offset-2` para foco visível; Radix fornece roving focus/navegação por setas. Criação: default `Responses` ao selecionar `custom` (reset após ter escolhido outro padrão). Edição: carrega o salvo; ausente → `Chat Completions` com nota de compatibilidade; ao voltar para `custom` numa reconversão, descartar rascunho divergente e exibir o salvo. Trocar o padrão limpa a lista de modelos. `[Validar]` envia `api_style` para custom. Avaliação e2e por teclado: `Tab` a partir do provedor foca o radio marcado (foco visível) e `ArrowLeft` seleciona `Chat Completions`.
- i18n nos 3 locales (`pt-BR`, `en`, `es`), chaves sob `bots.*`: `customApiStyle`, `customApiStyleChatCompletions` (`Chat Completions`), `customApiStyleResponses` (`Responses`), `customApiStyleChatHelp`, `customApiStyleResponsesHelp`, `customApiStyleLegacyNote` (sem placeholders ICU `{...}`).
- Tipos admin (`web/admin/src/types/index.ts`): `CustomAPIStyle = 'chat_completions' | 'responses'`; `BotConfig.custom_api_style?`, `BotConfig.custom_api_key_revision?`, `CreateBotInput.custom_api_style?`, `UpdateBotInput.custom_api_style?`, `UpdateBotInput.custom_api_key_revision?`, `UpdateBotConfigInput.custom_api_style?`.
- Fora de escopo (não tocar): outros provedores OpenAI-compatible (openrouter, opencode-go, opencode-zen), migração de bots existentes, prompts/fluxo/canais/escalonamento, `POST /ai/custom-models` (contrato inalterado além do helper compartilhado), `docs/swagger.*`/`docs/docs.go` gerados, `web/admin/src/components/ai-providers-settings.tsx`.
- TDD: cada task de teste (um arquivo de teste por task) antecede a implementação; registrar o vermelho (falha de compilação ou asserção pelo motivo declarado) e rodar o mesmo teste até PASS. Encadear tasks que escrevem no mesmo arquivo ou rodam `go test` lendo o mesmo pacote. Refactors sem comportamento novo registram baseline verde. Tasks de UI fecham o verde por grupo e2e (`--grep`); o arquivo completo roda no Checkpoint final.
- Convenções do repo: godoc/código Go em inglês; mudanças cirúrgicas (S3); KISS/YAGNI; cada task escreve **um único arquivo** e deixa mudanças **sem commit** — só o controller commita (rodando antes `code-review-graph update` na raiz; `code-review-graph build` se o índice for de outra branch), apenas o arquivo em `Files:`.
- Ferramental admin (espelha `.github/workflows/ci.yml:79–95`): Node **24** / npm **11** (`web/admin/package-lock.json` gerado no npm 11; npm 10/Node 22 rejeita o lock no `npm ci`). Em `web/admin`: `npm ci --no-audit --no-fund` (se `node_modules` ausente), type-check `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`, browsers `npx playwright install --with-deps chromium` (CI Linux; em Windows/macOS `npx playwright install chromium`), e2e `npx playwright test e2e/bots-custom.spec.ts` (sobe `npm run dev` na :3000; se ocupada, `--config playwright.local.config.ts` com admin manual em :3100).
- Execuções Playwright das Tasks 40, 42, 43, 44 e 45 são serializadas pela cadeia de `Depends on:` (40 → 42 → 43 → 44 → 45), porque todas compartilham o `webServer` na porta 3000 (`web/admin/playwright.config.ts:20–24`): uma execução por vez evita conflito de porta em CI/local sem mudar a granulação de um arquivo por task.
- Verificação Go: `go test ./<pacote>/ -run '<regex>' -count=1` por task; integração de DB com `-tags=integration` e env `LINKTOR_DATABASE_*` (mesmo job `migrations` do CI); Checkpoint final: `go vet ./...`, `go build ./...`, `go test -race -count=1 ./...`.
- Testes determinísticos: Go com `httptest` (`egress.Policy{AllowLocal: true}`); capturas em handlers de `httptest.Server` protegidas por `sync.Mutex`/`atomic` (CI roda `-race`); chaves explícitas de teste com tamanho válido (`sk-test-key`, >= 8 bytes). E2E com `setupAuth(page)` fixando `locale=en` (matchers com textos de `en.json`); monitores capturados comparados após `expect.poll`.

---

## File Structure

| Arquivo | Responsabilidade | Task |
|---|---|---|
| `internal/domain/entity/custom_api_style_test.go` | Teste JSON do campo (`omitempty`, legado) — vermelho | 1 |
| `internal/domain/entity/bot.go` | (1) campos `CustomAPIStyle` e `CustomAPIKeyRevision`; (2) constantes/helpers `Valid*`/`Effective*`; (3) campos transitórios `OriginalCustomAPIStyle`/`Set`, `OriginalProvider`/`Set`, `CustomAPIStyleSet` e `OriginalCustomAPIKeyRevision`/`Set` | 2, 4, 6 |
| `internal/domain/entity/custom_api_style_helpers_test.go` | Teste de constantes/helpers — vermelho | 3 |
| `internal/domain/entity/custom_api_style_snapshot_test.go` | Teste dos campos `json:"-"` — vermelho | 5 |
| `internal/adapters/ai/custombody/custombody_test.go` | Teste do scan + parse/validação Responses + constante 16 — vermelho | 7 |
| `internal/adapters/ai/custombody/custombody.go` | `ScanJSON`, `ScanLegacyJSON`, `ResponsesResponse`/`Text`, `ValidateResponses`, erros sentinela, `ResponsesMinOutputTokens = 16` | 8 |
| `internal/adapters/ai/openai/client.go` | (1) `postCustom` usa `custombody.ScanLegacyJSON`; (2) `ResponsesRequest` + aliases + `CreateResponse` com scan estrito e `ValidateResponses` | 9, 11 |
| `internal/adapters/ai/openai/responses_test.go` | Testes do `CreateResponse` (parse/fallback/parcial/falhas/chaves duplicadas/token fragmentado) — vermelho | 10 |
| `internal/adapters/ai/openai/custom_responses_test.go` | Testes do `Provider.Complete` (roteamento, clamp 16, falhas, token) — vermelho | 12 |
| `internal/adapters/ai/openai/provider.go` | `ProviderConfig.CustomAPIStyle`; ramo `/responses` com clamp mínimo 16 | 13 |
| `internal/application/service/custom_api_style_test.go` | Testes de persistência/validação de valor no service — vermelho | 14 |
| `internal/application/service/bot.go` | (1) inputs, validação e revisão inicial; (2) guards Create/Update (incl. presença da revisão); (3) guard UpdateConfig por presença; (4) snapshots, `AddEscalationRule` e 409 apenas com eco para a revisão | 15, 17, 19, 21 |
| `internal/application/service/custom_api_style_guard_test.go` | Testes custom-only de Create/Update — vermelho | 16 |
| `internal/application/service/update_config_style_presence_test.go` | Testes de presença omitido×explícito no UpdateConfig — vermelho | 18 |
| `internal/application/service/custom_api_style_snapshot_test.go` | Testes de snapshot/409 e regressão de `AddEscalationRule` — vermelho | 20 |
| `internal/infrastructure/database/bot_custom_api_style_guard_integration_test.go` | Teste de integração da guarda SQL de estilo e provedor — vermelho | 22 |
| `internal/infrastructure/database/bot_repo.go` | `UPDATE` atômico de credencial/revisão, `RETURNING`, guardas de estilo, provedor e revisão (preservação com eco) + conflito | 23 |
| `cmd/server/custom_provider_style_test.go` | Teste de wiring do provider por estilo — vermelho | 24 |
| `cmd/server/main.go` | `buildCustomAIProvider` passa `CustomAPIStyle` efetivo | 25 |
| `internal/api/handlers/bot_custom_style_requests_test.go` | Testes dos requests/handlers (incl. presença, snapshot e revisão da credencial 409/400) — vermelho | 26 |
| `internal/api/handlers/bot.go` | (1) campos/wiring/snapshot no UpdateConfig (incl. `custom_api_key_revision`); (2) `resolveCustomValidation` separado de `resolveCustomDiscoveryWithBot` + wrapper; (3) `probeCustomEndpoint` com `custombody` e `openai.ChatMessage` | 27, 29, 32 |
| `internal/api/handlers/resolve_custom_discovery_test.go` | Teste do helper (bot único, precedência `sk-test-key`) — vermelho | 28 |
| `internal/api/handlers/bot_custom_style_probe_test.go` | Testes da sonda (1/16, auth, formato compartilhado, 502) — vermelho | 30 |
| `internal/api/handlers/probe_parity_test.go` | Teste de paridade sonda×inferência nos corpos Responses — vermelho | 31 |
| `internal/api/handlers/ai_validate_test.go` | Ajuste do teste existente de mesmo destino (`/v1/models` + `/v1/chat/completions`, Bearer nos dois, 2 hits) — vermelho | 33 |
| `internal/api/handlers/ai_validate_style_test.go` | Testes do validate custom (estilo, defaults, não-herança, lista vazia com sonda, 400, 502, cancelamento tardio via seam) — vermelho | 34 |
| `internal/api/handlers/ai.go` | godoc do handler, `api_style` no validate + derivagem do bot único + sonda sempre + seam `validationCtxExpired` | 35 |
| `web/admin/src/types/index.ts` | `CustomAPIStyle` + campos nos 4 tipos (+ `custom_api_key_revision` em BotConfig/UpdateBotInput) | 36 |
| `web/admin/src/i18n/locales/{en,es,pt-BR}.json` | Chaves `bots.customApiStyle*` | 37, 38, 39 |
| `web/admin/e2e/bots-custom.spec.ts` | E2E realinhado + cenários novos (teclado com Tab, conversão com estilo, reconversão, 502, parcial, 409 de revisão obsoleta) — vermelho | 40 |
| `web/admin/src/components/custom-api-style-field.tsx` | `CustomApiStyleField` com Radix RadioGroup e foco visível | 41 |
| `web/admin/src/app/(dashboard)/bots/page.tsx` | (1) campo/default/reset/clearDiscovery; (2) `api_style` no Validar + payload de criação | 42, 43 |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | (1) campo/estado de validação obrigatória/`api_style`/revisão na chave de sonda; (2) estilo + `custom_api_key_revision` no `PUT /bots/:id` (incl. conversão) | 44, 45 |

---

## Mapa de cobertura da spec

| Requisito / seção | Tasks |
|---|---|
| R1 — campo “Padrão da API” nas duas telas, somente custom, abaixo do Provedor, 2 opções na mesma linha | 36-45 |
| R2 — criação default `Responses` (reset ao escolher custom) | 40, 42, 43 |
| R3 — existente sem padrão salvo permanece `Chat Completions` (legado) | 1-8, 12, 13, 34, 35, 40, 44, 45 |
| R4 — salva na config e determina endpoint de inferência | 1-6, 12-15, 17, 24, 25, 36, 42-45 |
| R5 — [Validar] valida o padrão escolhido (sonda 1/16, corpo compartilhado, sempre sonda) | 7-13, 26-35 |
| R6 — escopo somente `custom` (writes 400, presença, não-herança) | 16-19, 26, 27, 28, 29, 34, 35, 40, 44, 45 |
| Contrato de dados (BotConfig, requests, Validate, tipos admin) | 1-6, 26-35, 36 |
| Inferência (parse/fallback/parcial/failed/error/token concat/clamp 16/egress) | 7-13, 24, 25 |
| Validação (GET /models + sonda sempre + formato compartilhado + 502 + bot único) | 7-11, 26-35 |
| Snapshot/409 (estilo e provedor) e AddEscalationRule (finding 1) | 5, 6, 20-23, 26, 27 |
| Clamp mínimo Responses 16 na inferência (finding 2) | 7, 8, 12, 13 |
| Presença omitido×explícito no `/config` (finding 3) | 5, 6, 18, 19, 26, 27 |
| Validação compartilhada sonda×inferência + paridade (finding 4) | 7-11, 30-32 |
| E2E conversão com `custom_api_style: "chat_completions"` (finding 5) | 40, 45 |
| Revisão da credencial salva (`custom_api_key_revision`: bump, presença 400, 409 no service e na guarda SQL, eco no PUT, chave de sonda) | 1, 2, 5, 6, 15-17, 20-23, 26, 27, 36, 40, 44, 45 |
| Cancelamento tardio após sonda válida (guarda pós-leitura antes do 200, seam determinístico) | 34, 35 |
| UI/reações (validação obrigatória, conversão/reconversão, primeiro PUT, teclado/foco) | 40-45 |
| Testes Admin (e2e) | 40 |

---

## Review Focus

1. **AddEscalationRule e conversão não ressuscitam estado antigo**: `OriginalCustomAPIStyle`/`Set` e `OriginalProvider`/`Set` preenchidos em `Update`, `UpdateConfig` e `AddEscalationRule`; o handler do `PUT /config` propaga URL, estilo e provedor lidos e o service compara os snapshots de estilo e provedor contra a leitura fresca antes das validações (corrida handler→service → 409); `BotRepository.Update` guarda `custom_api_style` e `provider` atomicamente (409). Testes: fake com guarda no service (Task 20/21), integração SQL (Task 22/23) e corrida no handler (Task 26/27), incl. `PUT /config` obsoleto após conversão para não-custom sem restaurar o provedor.
2. **Limites de tokens Responses**: mínimo 16 aplicado na sonda e na inferência (clamp) somente em `responses`; Chat Completions continua enviando `max_tokens` do bot como hoje (ex.: 8). Tasks 12/13.
3. **Presença do campo `/config`**: `CustomAPIStyleSet` distingue omissão de envio explícito; bot não-custom com `responses` dormente aceita omissão e rejeita envio explícito (mesmo igual). Tasks 18/19/26/27.
4. **Paridade sonda×inferência**: `custombody.ScanJSON` (chaves duplicadas, vazamento de credencial) + `custombody.ValidateResponses` são a única fonte para ambos; teste de paridade roda sonda e `CreateResponse` contra os mesmos corpos (incl. `error` duplicado escondendo o primeiro e token fragmentado). Tasks 7-11, 30-32.
5. **Sonda e corpo compartilhado**: lista vazia usa o `Model` salvo do bot `custom` autorizado (inclusive com chave explícita/tokenless); sem modelo → 502 sem sonda. O `/validate` custom usa um deadline total de 12 s compartilhado entre consulta do bot, GET `/models` e sonda, abaixo do `WriteTimeout` de 15 s; prazo esgotado ou contexto cancelado → 502, inclusive após sonda válida com leitura completa — a guarda pós-leitura é consultada via seam `validationCtxExpired` (padrão de `customValidationTimeout`) porque a janela CPU-only entre a leitura e a guarda não é deterministicamente alcançável por wall-clock; o teste `TestValidate_CustomLateCancellationAfterValidProbeIs502` fecha o sinal antes de escrever o corpo válido e exige 502 (sem a guarda seria 200). O Chat usa `openai.ChatMessage` e verifica ausência de `error` no topo/escolhas; Responses compartilha o scan com folding Unicode e `ValidateResponses` com a inferência. Chat e Embeddings legados mantêm scan literal só com chave. Tasks 7-11, 28-35.
6. **Token final concatenado**: `ValidateResponses` checa `Text()` concatenado; Chat Completions intacto. Tasks 7-11.
7. **Admin**: estilo no primeiro PUT (incl. conversão com `custom_api_style: "chat_completions"`), `/config` sem `custom_api_style`; com `pendingStyleValidation` ou identidade atual diferente da salva, Salvar depende de `validatedProbeKey === currentProbeKey`, inclusive se a primeira sonda de uma nova URL recebe 400 sem troca de estilo; o bloqueio incide só em Salvar/`handleSave` (`canSave`), mantendo Testar bot em `canSaveModel`. Falha ou mudança de URL/token/tokenless/estilo invalida o sucesso, sem perder o fallback do modelo salvo; ao voltar para custom, o rascunho divergente de `custom_api_style` é descartado e o estilo salvo é restaurado; Radix RadioGroup com foco visível e teste `Tab` + `ArrowLeft`. Em modo preservação a chave de sonda inclui a revisão da credencial salva e o PUT ecoa `custom_api_key_revision` (e2e do 409 com reload). Tasks 40-45.
8. **TDD e higiene**: teste antes de cada implementação (vermelho registrado no arquivo de teste da task), um arquivo por task, imports completos, capturas sincronizadas, fixtures de chave válidas (`sk-test-key`), precedência da chave explícita em `/ai/custom-models`, verificação cruzada só no Checkpoint final.
9. **Uma validação antiga não autoriza salvar com outra credencial**: serialização (Tasks 1/2), transitórios (5/6), Create com token inicia em 1 (15), presença inválida → 400 (16/17), modos dos três escritores e 409 só por revisão ecoada divergente (20/21), incremento SQL concorrente, preservação sem eco e guarda `$20`/`$21` com eco (22/23), handler 409 (26/27), e2e com 409, reload, nova validação e retry parcial (40/44/45).

---

---

---

---

---

---

---

## Phase 1: Nível 1 do grafo de dependências (Tasks 1, 7, 36, 37, 38, 39)

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 6 tasks, one subagent each, dispatched as they become available.

### Task 1: Teste JSON de `BotConfig.CustomAPIStyle` — vermelho

**Depends on:** []

**Files:**
- Create: `internal/domain/entity/custom_api_style_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/domain/entity/ -run 'TestBotConfig_CustomAPIStyleJSON|TestBotConfig_CustomAPIKeyRevisionJSON' -count=1` — **Expected: FAIL** (compilação: campos `CustomAPIStyle` e `CustomAPIKeyRevision` indefinidos). Task 2 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotConfig` existente.
- Produces (Task 2): nomes esperados `BotConfig.CustomAPIStyle string` (`json:"custom_api_style,omitempty"`) e `BotConfig.CustomAPIKeyRevision int` (`json:"custom_api_key_revision,omitempty"`).

- [ ] **Step 1: Criar o teste**:

```go
package entity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotConfig_CustomAPIStyleJSON(t *testing.T) {
	var cfg BotConfig
	require.NoError(t, json.Unmarshal([]byte(`{"custom_api_style":"responses"}`), &cfg))
	assert.Equal(t, "responses", cfg.CustomAPIStyle)

	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"custom_api_style":"responses"`)

	// Empty (legacy) is omitted from serialization.
	raw, err = json.Marshal(BotConfig{})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "custom_api_style")

	// Legacy config without the field loads as empty.
	var legacy BotConfig
	require.NoError(t, json.Unmarshal([]byte(`{"system_prompt":"oi"}`), &legacy))
	assert.Empty(t, legacy.CustomAPIStyle)
}

func TestBotConfig_CustomAPIKeyRevisionJSON(t *testing.T) {
	var cfg BotConfig
	require.NoError(t, json.Unmarshal([]byte(`{"custom_api_key_revision":3}`), &cfg))
	assert.Equal(t, 3, cfg.CustomAPIKeyRevision)

	raw, err := json.Marshal(BotConfig{CustomAPIKeyRevision: 3})
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"custom_api_key_revision":3`)

	// Zero (no stored credential yet) is omitted.
	raw, err = json.Marshal(BotConfig{})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "custom_api_key_revision")
}
```

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/domain/entity/ -run TestBotConfig_CustomAPIStyleJSON -count=1`
Expected: FAIL (compilação: `CustomAPIStyle` indefinido).

---

### Task 7: Teste do pacote `custombody` — vermelho

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/custombody/custombody_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/adapters/ai/custombody/ -run 'TestScanJSON|TestResponsesResponse|TestValidateResponses|TestResponsesMinOutputTokens' -count=1` — **Expected: FAIL** (pacote/arquivo ainda ausente na Task 8). Task 8 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces (Tasks 8/9 implementam a integração): `ScanLegacyJSON(body []byte, apiKey string) error` preserva comparação literal de chaves e as mesmas regras/sentinelas de JSON e credencial; Chat Completions e Embeddings só o chamam quando há chave.
- Produces (Task 8 implementa; Tasks 9-13, 30-32, 35 consomem): `ResponsesMinOutputTokens = 16`; sentinelas `ErrInvalidResponse = errors.New("invalid custom OpenAI response")`, `ErrResponseFailed = errors.New("custom OpenAI response failed")`, `ErrCredentialLeak = errors.New("custom OpenAI response contains a credential")`; `ScanJSON(body []byte, apiKey string) error` (rejeita JSON inválido/chaves duplicadas — comparação case-insensitive como o `encoding/json` — com `ErrInvalidResponse`; string contendo `apiKey` com `ErrCredentialLeak`; profundidade máxima 128); tipos `ResponsesResponse{ID, Model, Status string; Output []ResponsesOutputItem; OutputText *string; Error *json.RawMessage; Usage ResponsesUsage}`, `ResponsesOutputItem{Type string; Content []ResponsesContentItem}`, `ResponsesContentItem{Type string; Text *string}`, `ResponsesUsage{InputTokens, OutputTokens, TotalTokens int}`, `func (r *ResponsesResponse) Text() string`; `ValidateResponses(resp *ResponsesResponse, apiKey string) error` (Error != nil ou Status=="failed" → `ErrResponseFailed`; cada parte `output_text` com `Text == nil` → `ErrInvalidResponse`; sem parte `output_text` e `OutputText == nil` → `ErrInvalidResponse`; `apiKey != "" && strings.Contains(resp.Text(), apiKey)` → `ErrCredentialLeak`; `""` explícito em `text`/`output_text` é válido).

- [ ] **Step 1: Criar o arquivo de teste**:

```go
package custombody

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponsesMinOutputTokens(t *testing.T) {
	assert.Equal(t, 16, ResponsesMinOutputTokens)
}

func TestScanJSON(t *testing.T) {
	t.Run("accepts clean json", func(t *testing.T) {
		require.NoError(t, ScanJSON([]byte(`{"output_text":"ok","body":{"a":[1,2]}}`), "sk-test-key"))
	})

	t.Run("rejects malformed json", func(t *testing.T) {
		assert.ErrorIs(t, ScanJSON([]byte(`{"output_text":`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(` `), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{} {}`), "sk-test-key"), ErrInvalidResponse)
	})

	t.Run("rejects duplicate keys in the same object", func(t *testing.T) {
		assert.ErrorIs(t, ScanJSON([]byte(`{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{"output_text":"a","output_text":"b"}`), ""), ErrInvalidResponse)
	})

	t.Run("rejects case-variant duplicate keys like encoding/json field matching", func(t *testing.T) {
		// encoding/json matches struct fields case-insensitively, so a later
		// "Error":null could hide an earlier non-null "error" before
		// ValidateResponses; the scan must reject it as a duplicate.
		assert.ErrorIs(t, ScanJSON([]byte(`{"error":{"message":"boom"},"Error":null,"output_text":"ok"}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{"output_text":"a","OUTPUT_TEXT":"b"}`), ""), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","Text":"a","text":"b"}]}]}`), ""), ErrInvalidResponse)
	})

	t.Run("matches encoding/json Unicode folding without merging distinct keys", func(t *testing.T) {
		assert.ErrorIs(t, ScanJSON([]byte(`{"status":"failed","\u017ftatus":"completed"}`), ""), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{"key":"a","\u212aey":"b"}`), ""), ErrInvalidResponse)
		assert.ErrorIs(t, ScanJSON([]byte(`{"Σ":"a","ς":"b"}`), ""), ErrInvalidResponse)
		require.NoError(t, ScanJSON([]byte(`{"i":"a","İ":"b"}`), ""))
	})

	t.Run("legacy scan compares literal keys", func(t *testing.T) {
		require.NoError(t, ScanLegacyJSON([]byte(`{"model":"a","MODEL":"b"}`), "sk-test-key"))
		assert.ErrorIs(t, ScanLegacyJSON([]byte(`{"model":"a","model":"b"}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ScanLegacyJSON([]byte(`{"model":"a","MODEL":"sk-test-key"}`), "sk-test-key"), ErrCredentialLeak)
	})

	t.Run("rejects credential in a string value", func(t *testing.T) {
		err := ScanJSON([]byte(`{"output_text":"value sk-test-key leaked"}`), "sk-test-key")
		assert.ErrorIs(t, err, ErrCredentialLeak)
		assert.NotContains(t, err.Error(), "sk-test-key")
	})

	t.Run("field names are never checked as values", func(t *testing.T) {
		require.NoError(t, ScanJSON([]byte(`{"sk-test-key":"ok"}`), "sk-test-key"))
	})

	t.Run("rejects duplicate keys nested inside output", func(t *testing.T) {
		assert.ErrorIs(t, ScanJSON([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"a","text":"b"}]}]}`), ""), ErrInvalidResponse)
	})
}

func TestResponsesResponse_Text(t *testing.T) {
	t.Run("concatenates output_text parts", func(t *testing.T) {
		var r ResponsesResponse
		require.NoError(t, json.Unmarshal([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"a"},{"type":"output_text","text":"b"}]}]}`), &r))
		assert.Equal(t, "ab", r.Text())
	})

	t.Run("falls back to output_text field", func(t *testing.T) {
		var r ResponsesResponse
		require.NoError(t, json.Unmarshal([]byte(`{"output":[{"type":"reasoning","content":[{"type":"summary_text","text":"ignored"}]}],"output_text":"fallback"}`), &r))
		assert.Equal(t, "fallback", r.Text())
	})

	t.Run("empty when nothing", func(t *testing.T) {
		assert.Equal(t, "", (&ResponsesResponse{}).Text())
	})
}

func TestValidateResponses(t *testing.T) {
	valid := func(raw string) *ResponsesResponse {
		var r ResponsesResponse
		require.NoError(t, json.Unmarshal([]byte(raw), &r))
		return &r
	}

	t.Run("accepts complete and partial valid", func(t *testing.T) {
		require.NoError(t, ValidateResponses(valid(`{"status":"completed","output_text":"ok"}`), "sk-test-key"))
		require.NoError(t, ValidateResponses(valid(`{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"par"}]}]}`), "sk-test-key"))
	})

	t.Run("explicit empty text is valid; missing or null text is invalid", func(t *testing.T) {
		require.NoError(t, ValidateResponses(valid(`{"status":"completed","output_text":""}`), "sk-test-key"))
		require.NoError(t, ValidateResponses(valid(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":""}]}]}`), "sk-test-key"))
		assert.ErrorIs(t, ValidateResponses(valid(`{"output":[{"type":"message","content":[{"type":"output_text"}]}]}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ValidateResponses(valid(`{"output":[{"type":"message","content":[{"type":"output_text","text":null}]}]}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ValidateResponses(valid(`{"output_text":null}`), "sk-test-key"), ErrInvalidResponse)
	})

	t.Run("failed status and in-band error", func(t *testing.T) {
		assert.ErrorIs(t, ValidateResponses(valid(`{"status":"failed","output_text":"x"}`), "sk-test-key"), ErrResponseFailed)
		assert.ErrorIs(t, ValidateResponses(valid(`{"error":{"message":"boom"}}`), "sk-test-key"), ErrResponseFailed)
		assert.ErrorIs(t, ValidateResponses(valid(`{"error":"boom"}`), "sk-test-key"), ErrResponseFailed)
	})

	t.Run("missing output text", func(t *testing.T) {
		assert.ErrorIs(t, ValidateResponses(valid(`{}`), "sk-test-key"), ErrInvalidResponse)
		assert.ErrorIs(t, ValidateResponses(valid(`{"status":"completed","output":[]}`), "sk-test-key"), ErrInvalidResponse)
	})

	t.Run("rejects credential in concatenated text", func(t *testing.T) {
		r := valid(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`)
		err := ValidateResponses(r, "sk-test-key")
		assert.ErrorIs(t, err, ErrCredentialLeak)
		assert.NotContains(t, err.Error(), "sk-test-key")
	})

	t.Run("credential equal to field name still ok", func(t *testing.T) {
		r := valid(`{"status":"completed","output_text":"ok"}`)
		require.NoError(t, ValidateResponses(r, "output_text"))
	})
}

```

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/ai/custombody/ -run 'TestScanJSON|TestResponsesResponse|TestValidateResponses|TestResponsesMinOutputTokens' -count=1`
Expected: FAIL (pacote não compila/arquivo `custombody.go` ausente).

---

### Task 36: Tipos admin para `custom_api_style`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/types/index.ts` — `AIProvider` (l.656), `BotConfig` (l.700-718), `CreateBotInput` (l.751-760), `UpdateBotInput` (l.762-774), `UpdateBotConfigInput` (l.776-790).

**Verify:** em `web/admin`: `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` — PASS (só campos opcionais novos).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces (Tasks 40-45 consomem): `export type CustomAPIStyle = 'chat_completions' | 'responses'`; `BotConfig.custom_api_style?`; `BotConfig.custom_api_key_revision?: number`; `CreateBotInput.custom_api_style?`; `UpdateBotInput.custom_api_style?`; `UpdateBotInput.custom_api_key_revision?: number`; `UpdateBotConfigInput.custom_api_style?`.

- [ ] **Step 1: Adicionar o tipo** após `export type AIProvider`:

```ts
export type CustomAPIStyle = 'chat_completions' | 'responses'
```

- [ ] **Step 2: Adicionar o campo em `BotConfig`** (após `custom_api_key?: string`):

```ts
  // Padrão da API do endpoint custom; ausente/vazio = chat_completions (legado).
  custom_api_style?: CustomAPIStyle
  // Contador não-secreto da credencial salva (backend faz o bump); a edição
  // ecoa de volta no PUT para o backend recusar saves obsoletos (409).
  custom_api_key_revision?: number
```

- [ ] **Step 3: Adicionar `custom_api_style?: CustomAPIStyle`** (mesma linha) em `CreateBotInput`, `UpdateBotInput` e `UpdateBotConfigInput`, após `custom_api_key?: string` em cada um; e `custom_api_key_revision?: number` em `UpdateBotInput` (após `custom_api_style?`).

- [ ] **Step 4: Rodar a verificação**

Run (em `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: PASS.

---

### Task 37: i18n `en.json`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/en.json` — objeto `bots`, após `"customBaseUrl": "Base URL",` (l.1244).

**Verify:** `node -e "const m=require('./web/admin/src/i18n/locales/en.json'); for (const k of ['customApiStyle','customApiStyleChatCompletions','customApiStyleResponses','customApiStyleChatHelp','customApiStyleResponsesHelp','customApiStyleLegacyNote']) { if (!m.bots[k]) throw new Error(k) }"` (raiz) — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces (Tasks 40-41 consomem): chaves `bots.customApiStyle` (`API style`), `customApiStyleChatCompletions` (`Chat Completions`), `customApiStyleResponses` (`Responses`), `customApiStyleChatHelp` (`Calls POST /chat/completions`), `customApiStyleResponsesHelp` (`Calls POST /responses`), `customApiStyleLegacyNote` (`Bot saved without an API style: keeps Chat Completions (compatibility).`).

- [ ] **Step 1: Inserir as chaves**:

```json
    "customApiStyle": "API style",
    "customApiStyleChatCompletions": "Chat Completions",
    "customApiStyleResponses": "Responses",
    "customApiStyleChatHelp": "Calls POST /chat/completions",
    "customApiStyleResponsesHelp": "Calls POST /responses",
    "customApiStyleLegacyNote": "Bot saved without an API style: keeps Chat Completions (compatibility).",
```

- [ ] **Step 2: Rodar a verificação** com o comando do `Verify` (Expected: PASS sem saída).

---

### Task 38: i18n `es.json`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/es.json` — objeto `bots`, após `"customBaseUrl": "URL base",` (l.1244).

**Verify:** mesmo comando `node -e` apontando para `es.json` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces (Task 41): mesmas chaves em espanhol (`customApiStyleChatCompletions`/`customApiStyleResponses` permanecem `Chat Completions`/`Responses`).

- [ ] **Step 1: Inserir as chaves**:

```json
    "customApiStyle": "Estándar de la API",
    "customApiStyleChatCompletions": "Chat Completions",
    "customApiStyleResponses": "Responses",
    "customApiStyleChatHelp": "Llamadas a POST /chat/completions",
    "customApiStyleResponsesHelp": "Llamadas a POST /responses",
    "customApiStyleLegacyNote": "Bot guardado sin estándar: mantiene Chat Completions (compatibilidad).",
```

- [ ] **Step 2: Rodar a verificação** com o comando do `Verify`.

---

### Task 39: i18n `pt-BR.json`

**Depends on:** []

**Files:**
- Modify: `web/admin/src/i18n/locales/pt-BR.json` — objeto `bots`, após `"customBaseUrl": "URL base",` (l.1249).

**Verify:** mesmo comando `node -e` apontando para `pt-BR.json` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: nada.
- Produces (Task 41): mesmas chaves em pt-BR.

- [ ] **Step 1: Inserir as chaves**:

```json
    "customApiStyle": "Padrão da API",
    "customApiStyleChatCompletions": "Chat Completions",
    "customApiStyleResponses": "Responses",
    "customApiStyleChatHelp": "Chamadas para POST /chat/completions",
    "customApiStyleResponsesHelp": "Chamadas para POST /responses",
    "customApiStyleLegacyNote": "Bot salvo sem padrão: mantém Chat Completions (compatibilidade).",
```

- [ ] **Step 2: Rodar a verificação** com o comando do `Verify`.

---

## Phase 2: Nível 2 do grafo de dependências (Tasks 2, 8, 40)

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 2: `BotConfig.CustomAPIStyle` (campo + serialização)

**Depends on:** [1]

**Files:**
- Modify: `internal/domain/entity/bot.go` — struct `BotConfig`, após `CustomAPIKey` (l.105).

**Verify:** `go test ./internal/domain/entity/ -run 'TestBotConfig_CustomAPIStyleJSON|TestBotConfig_CustomAPIKeyRevisionJSON' -count=1` — PASS (Task 1). Rodar `go test ./internal/domain/entity/ -count=1` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: teste da Task 1.
- Produces (Task 3): campo `CustomAPIStyle string` (`json:"custom_api_style,omitempty"`); `CustomAPIKeyRevision int` (`json:"custom_api_key_revision,omitempty"`).

- [ ] **Step 1: Adicionar os campos**:

```go
	CustomBaseURL string `json:"custom_base_url,omitempty"`
	CustomAPIKey  string `json:"custom_api_key,omitempty"`
	// CustomAPIStyle selects the custom endpoint API: "chat_completions" or
	// "responses". Empty means the legacy default chat_completions.
	CustomAPIStyle string `json:"custom_api_style,omitempty"`
	// CustomAPIKeyRevision is a non-secret counter advanced by the SQL UPDATE
	// whenever the stored custom credential changes. The admin echoes it back
	// on save so a cross-session token replacement cannot ride an old probe
	// success (the backend 409s instead). Never holds key material.
	CustomAPIKeyRevision int `json:"custom_api_key_revision,omitempty"`
```

- [ ] **Step 2: Rodar a verificação** (`Verify`).

---

### Task 8: Pacote `custombody` (scan + validação compartilhada Responses)

**Depends on:** [7]

**Files:**
- Create: `internal/adapters/ai/custombody/custombody.go` — único arquivo desta task.

**Verify:** `go test ./internal/adapters/ai/custombody/ -count=1` — PASS (Task 7).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: testes da Task 7.
- Produces (Tasks 9-13, 30-32, 35 consomem): símbolos e regras da Task 7. `ScanLegacyJSON` extrai `checkCustomResponse` (`internal/adapters/ai/openai/client.go:419-496`) sem mudar a comparação literal; `ScanJSON` usa o mesmo scanner com folding Unicode equivalente a `encoding/json` para Responses e as sondas. Ambos preservam frames, `UseNumber`, profundidade 128 e mensagens via sentinelas. `ResponsesMinOutputTokens = 16`; `ValidateResponses`; `Text()` com fallback nil-safe para `*OutputText`.

- [ ] **Step 1: Criar o arquivo** com o conteúdo completo:

```go
// Package custombody holds the shared custom JSON scanner and Responses validation.
package custombody

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode"
)

// ResponsesMinOutputTokens is the smallest max_output_tokens accepted by the
// OpenAI Responses API (observed: values below it are rejected). Both the
// validation probe and inference clamp up to this value.
const ResponsesMinOutputTokens = 16

// Sentinel errors keep the public messages identical to the historical ones.
var (
	ErrInvalidResponse = errors.New("invalid custom OpenAI response")
	ErrResponseFailed  = errors.New("custom OpenAI response failed")
	ErrCredentialLeak  = errors.New("custom OpenAI response contains a credential")
)

// maxCustomScanDepth caps JSON nesting scanned by ScanJSON so deep bodies are
// rejected before the scan allocates per-object frame state.
const maxCustomScanDepth = 128

// ScanJSON scans the raw JSON token stream: every string value is checked
// against the credential (when non-empty) and duplicate keys in the same object
// are rejected, so duplicate keys cannot hide a credential, a failed status or
// an in-band error from the final decode. Field names are keys, never values.
// Requires one complete JSON value. Keys use encoding/json Unicode folding.
func ScanJSON(respBody []byte, apiKey string) error {
	return scanJSON(respBody, apiKey, true)
}

// ScanLegacyJSON preserves literal duplicate-key checks for authenticated
// custom Chat Completions and Embeddings.
func ScanLegacyJSON(respBody []byte, apiKey string) error {
	return scanJSON(respBody, apiKey, false)
}

// foldJSONKey picks the smallest rune in each fold cycle, as encoding/json does.
func foldJSONKey(key string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, key)
}

func scanJSON(respBody []byte, apiKey string, strict bool) error {
	type frame struct {
		object    bool
		keys      map[string]bool
		expectKey bool
	}
	var stack []frame
	seenRoot := false
	dec := json.NewDecoder(bytes.NewReader(respBody))
	// Keep out-of-range numeric literals from failing the token scan.
	dec.UseNumber()
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			if strict && (!seenRoot || len(stack) != 0) {
				return ErrInvalidResponse
			}
			return nil
		}
		if err != nil {
			return ErrInvalidResponse
		}
		if strict && len(stack) == 0 {
			if seenRoot {
				return ErrInvalidResponse
			}
			seenRoot = true
		}
		switch t := tok.(type) {
		case json.Delim:
			switch t {
			case '{':
				if len(stack) >= maxCustomScanDepth {
					return ErrInvalidResponse
				}
				stack = append(stack, frame{object: true, keys: map[string]bool{}, expectKey: true})
			case '[':
				if len(stack) >= maxCustomScanDepth {
					return ErrInvalidResponse
				}
				stack = append(stack, frame{})
			case '}', ']':
				if len(stack) == 0 {
					return ErrInvalidResponse
				}
				stack[len(stack)-1] = frame{}
				stack = stack[:len(stack)-1]
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
			case ',':
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
			}
		case string:
			if len(stack) > 0 && stack[len(stack)-1].object && stack[len(stack)-1].expectKey {
				key := t
				if strict {
					key = foldJSONKey(key)
				}
				if stack[len(stack)-1].keys[key] {
					return ErrInvalidResponse
				}
				stack[len(stack)-1].keys[key] = true
				stack[len(stack)-1].expectKey = false
			} else {
				if len(stack) > 0 && stack[len(stack)-1].object {
					stack[len(stack)-1].expectKey = true
				}
				if apiKey != "" && strings.Contains(t, apiKey) {
					return ErrCredentialLeak
				}
			}
		default:
			if len(stack) > 0 && stack[len(stack)-1].object && !stack[len(stack)-1].expectKey {
				stack[len(stack)-1].expectKey = true
			}
		}
	}
}

// ResponsesResponse is the OpenAI Responses API response payload.
type ResponsesResponse struct {
	ID         string                `json:"id"`
	Model      string                `json:"model"`
	Status     string                `json:"status"`
	Output     []ResponsesOutputItem `json:"output"`
	OutputText *string               `json:"output_text"`
	Error      *json.RawMessage      `json:"error"`
	Usage      ResponsesUsage        `json:"usage"`
}

// ResponsesOutputItem is one entry of output[].
type ResponsesOutputItem struct {
	Type    string                 `json:"type"`
	Content []ResponsesContentItem `json:"content"`
}

// ResponsesContentItem is one entry of output[].content[]. Text is a pointer
// so a missing key or explicit null is distinguishable from an explicit empty
// string (explicit "" is valid; missing/null is not).
type ResponsesContentItem struct {
	Type string  `json:"type"`
	Text *string `json:"text"`
}

// ResponsesUsage is the Responses API token usage block.
type ResponsesUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

// Text returns every output[].content[] part with type "output_text"
// concatenated in order, falling back to the top-level output_text field when
// no output_text part carries text.
func (r *ResponsesResponse) Text() string {
	var b strings.Builder
	for _, item := range r.Output {
		for _, part := range item.Content {
			if part.Type == "output_text" && part.Text != nil {
				b.WriteString(*part.Text)
			}
		}
	}
	if b.Len() > 0 {
		return b.String()
	}
	if r.OutputText != nil {
		return *r.OutputText
	}
	return ""
}

// ValidateResponses enforces the Responses contract on an already-decoded body:
// failed status or in-band error in HTTP 200 is an error; every output_text
// content part must carry a string text key (explicit "" is valid, missing or
// null is invalid); some text must exist in an output_text part or in the
// top-level output_text field (absence/null does not equal ""); a valid partial
// response (status "incomplete" with output_text) is accepted; and the FINAL
// concatenated text is checked against the credential (a token split across
// output_text parts only appears after concatenation).
func ValidateResponses(resp *ResponsesResponse, apiKey string) error {
	if resp.Error != nil || resp.Status == "failed" {
		return ErrResponseFailed
	}
	hasOutputText := false
	for _, item := range resp.Output {
		for _, part := range item.Content {
			if part.Type != "output_text" {
				continue
			}
			if part.Text == nil {
				return ErrInvalidResponse
			}
			hasOutputText = true
		}
	}
	if resp.OutputText != nil {
		hasOutputText = true
	}
	if !hasOutputText {
		return ErrInvalidResponse
	}
	if apiKey != "" && strings.Contains(resp.Text(), apiKey) {
		return ErrCredentialLeak
	}
	return nil
}
```

- [ ] **Step 2: Rodar a verificação** (`Verify`).

---

### Task 40: E2E `bots-custom.spec.ts` — realinhar e cobrir o padrão da API — vermelho

**Depends on:** [36]

**Files:**
- Modify: `web/admin/e2e/bots-custom.spec.ts` — substituir o arquivo inteiro pelo conteúdo do Step 1.

**Verify:** em `web/admin` (Node 24/npm 11; `npm ci --no-audit --no-fund` se `node_modules` ausente; `npx playwright install chromium` na primeira vez): `npx playwright test e2e/bots-custom.spec.ts` — **Expected: FAIL** (a UI atual não tem o campo “API style”, não envia `api_style`/`custom_api_style`, não bloqueia Salvar em mudança/conversão/reconversão, ao editar só a URL antes da primeira validação ou ao editar o token de um bot já validado). Tasks 42-45 fecham o verde por subset (42: `--grep "shows the API style"`; 43: `--grep "create dialog"`; 44: subset de edição; 45: `--grep "edit detail"`). O verde do arquivo inteiro é verificado no Checkpoint final.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `Bot`/`CustomAPIStyle` (Task 36); textos de `en.json` (Task 37).
- Produces (Tasks 41-45 verificam): cenários: campo só para custom; default `responses` e reset provado mudando antes para `Chat Completions`; teclado `Tab` (foco no radio marcado + rótulo com `focus-within:ring-2`) + `ArrowLeft`; [Validar] envia `api_style` e `bot_id` em custom (inclusive com token digitado ou tokenless); migração de provedor com `filter({ hasText })` (dois comboboxes no modal); bot legado `chat_completions`; padrão salvo em `PUT /bots/:id` (não em `/config`); Salvar bloqueado antes da sonda e após 502; fallback do modelo salvo liberado após validar; editar URL/token após sucesso re-bloqueia Salvar até nova sonda; validar bot existente após alteração independente (sem troca de estilo/provedor) e editar o token re-bloqueia Salvar até revalidar; Test Bot permanece habilitado enquanto Salvar está bloqueado por validação pendente; lista vazia + token digitado/tokenless mantêm `bot_id` e liberam Salvar; preservação ecoa `custom_api_key_revision`, troca concorrente após a sonda gera 409 e repetir a troca de estilo após reload exige nova validação; conversão OpenAI→custom envia `custom_api_style: "chat_completions"`; conversão com `responses` dormente envia `responses`; reconversão custom→outro→custom exige validar sem auto-load; reconversão com rascunho divergente restaura o padrão salvo e exige validar; save parcial com estilo no primeiro PUT e retry enviando apenas a revisão retornada em `PUT /bots/:id` e os campos pendentes em `/config`; paridade de normalização.

- [ ] **Step 1: Substituir o arquivo** pelo conteúdo completo:

```ts
import { test, expect, type Page, type Route, type Locator } from '@playwright/test'
import type { Bot } from '../src/types'
import { setupAuth } from './helpers'

// "Modelo custom por bot": the admin lets a bot point at an operator-owned
// OpenAI-compatible endpoint. Discovery and validation both use
// POST /ai/providers/:provider/validate; requests carrying api_style are the
// explicit [Validar] clicks (captured), while auto-load requests (no api_style)
// answer with no models so each test only sees explicit validation.
// The create dialog sends the trimmed input verbatim; the backend normalizes
// it before storing. The detail page sends the trimmed raw URL on [Validar]
// and the normalized form on save (PUT /bots/:id).

type Body = Record<string, unknown>

const MODELS = ['modelo-1', 'modelo-2']

const PROVIDERS = [
  { name: 'openai', label: 'OpenAI', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'anthropic', label: 'Anthropic', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'ollama', label: 'Ollama', credential_policy: 'optional', global_credential: true, configured: false, source: 'none', has_stored_token: false },
  { name: 'custom', label: 'Custom', credential_policy: 'optional', global_credential: false, configured: false, source: 'none', has_stored_token: false },
  { name: 'openrouter', label: 'OpenRouter', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'opencode-go', label: 'Opencode Go', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
  { name: 'opencode-zen', label: 'Opencode Zen', credential_policy: 'required', global_credential: true, configured: true, source: 'env', has_stored_token: false },
]

async function fulfillJson(route: Route, payload: unknown, status = 200) {
  await route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(payload) })
}

async function mockProviders(page: Page) {
  await page.route('**/api/v1/ai/providers', (route) =>
    fulfillJson(route, { success: true, data: { providers: PROVIDERS } }),
  )
}

const baseConfig = {
  system_prompt: '',
  temperature: 0.7,
  max_tokens: 1024,
  context_window: 4096,
  confidence_threshold: 0.7,
  welcome_message: '',
  fallback_message: '',
  knowledge_base_ids: [],
  escalation_rules: [],
}

const customBot = (customBaseUrl: string, apiStyle?: 'chat_completions' | 'responses'): Bot => ({
  id: 'bot-1',
  tenant_id: 'tenant-1',
  name: 'Bot Custom',
  type: 'customer_service',
  provider: 'custom',
  model: 'modelo-1',
  status: 'active',
  channels: [],
  config: {
    ...baseConfig,
    custom_base_url: customBaseUrl,
    custom_api_key: '__redacted__',
    ...(apiStyle ? { custom_api_style: apiStyle } : {}),
  },
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-15T00:00:00Z',
})

const openaiBot: Bot = {
  ...customBot(''),
  provider: 'openai',
  model: 'gpt-4',
  config: { ...baseConfig },
}

const openaiBotWithDormantResponses: Bot = {
  ...openaiBot,
  config: { ...baseConfig, custom_api_style: 'responses' },
}

// Minimal mirror of the real handler's rejection rules (the handler runs
// egress.NormalizeBaseURL on base_url and answers 400 before any upstream
// call): query, fragment, userinfo and '..' segments (raw or %2E-encoded).
function backendWouldReject(raw: string): boolean {
  if (raw.includes('?') || raw.includes('#')) return true
  const authority = raw.slice(raw.indexOf('://') + 3).split(/[/?#]/)[0]
  if (authority.includes('@')) return true
  return /(^|\/)(\.\.|%2e%2e)(\/|$)/i.test(raw)
}

async function mockValidate(page: Page, captures: Body[], all?: Body[], savedBaseUrl?: string) {
  await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
    const body = JSON.parse(route.request().postData() ?? '{}') as Body
    if (all) all.push(body)
    if (!('api_style' in body)) {
      // Silent auto-load: no style yet, no models so tests stay deterministic.
      await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      return
    }
    captures.push(body)
    if (backendWouldReject(String(body.base_url ?? ''))) {
      await fulfillJson(route, { success: false, error: { code: '400', message: 'invalid base_url' } }, 400)
      return
    }
    if (savedBaseUrl && body.bot_id && body.base_url !== savedBaseUrl && !body.api_key && body.tokenless !== true) {
      await fulfillJson(route, {
        success: false,
        error: { code: '400', message: "base_url differs from the bot's configured endpoint: provide api_key or set tokenless" },
      }, 400)
      return
    }
    await fulfillJson(route, { success: true, data: { provider: 'custom', models: MODELS } })
  })
}

type DetailCaptures = { botPuts: Body[]; configPuts: Body[] }

async function mockBotDetail(page: Page, bot: Bot, caps: DetailCaptures) {
  // List first: Playwright matches the most recently registered route first,
  // so the specific routes below take precedence.
  await page.route('**/api/v1/bots**', (route) =>
    fulfillJson(route, { success: true, data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 } }),
  )
  await page.route('**/api/v1/bots/bot-1', async (route) => {
    if (route.request().method() === 'PUT') {
      caps.botPuts.push(JSON.parse(route.request().postData() ?? '{}'))
    }
    await fulfillJson(route, { success: true, data: bot })
  })
  await page.route('**/api/v1/bots/bot-1/config', async (route) => {
    caps.configPuts.push(JSON.parse(route.request().postData() ?? '{}'))
    await fulfillJson(route, { success: true, data: {} })
  })
  await page.route('**/api/v1/channels**', (route) => fulfillJson(route, { success: true, data: [] }))
  await page.route('**/api/v1/knowledge-bases**', (route) => fulfillJson(route, { success: true, data: [] }))
}

async function openBotDetail(page: Page) {
  await page.goto('/bots/bot-1')
  await expect(page.getByRole('button', { name: 'Save Changes' })).toBeVisible({ timeout: 15000 })
}

const detailUrlInput = (page: Page) => page.getByPlaceholder('https://api.exemplo.com/v1')
const detailTokenInput = (page: Page) => page.getByPlaceholder('Leave blank to keep the current token')
const validateButton = (page: Page) => page.getByRole('button', { name: 'Validate' })
const saveChangesButton = (page: Page) => page.getByRole('button', { name: 'Save Changes' })

async function selectModel(page: Page, trigger: Locator, model = 'modelo-1') {
  await trigger.click()
  await page.getByRole('option', { name: model, exact: true }).click()
}

test.describe('Bots — custom provider', () => {
  test.beforeEach(async ({ page }) => {
    await setupAuth(page)
    await mockProviders(page)
  })

  test.describe('create dialog', () => {
    async function openCreateDialog(page: Page) {
      await page.goto('/bots')
      await page.getByRole('button', { name: 'Create Bot' }).first().click()
      const dialog = page.getByRole('dialog')
      await expect(dialog).toBeVisible({ timeout: 15000 })
      return dialog
    }

    // The modal has two comboboxes (Bot type and AI provider); the provider
    // trigger is identified by the label it currently shows.
    async function pickProvider(page: Page, dialog: Locator, current: string, target: string) {
      await dialog.getByRole('combobox').filter({ hasText: current }).click()
      await page.getByRole('option', { name: target, exact: true }).click()
    }

    const modelTrigger = (dialog: Locator) => dialog.getByRole('button', { name: 'Select a model' })
    const apiStyleGroup = (dialog: Locator) => dialog.getByRole('radiogroup', { name: 'API style' })

    test('shows the API style only for custom, resets to Responses and navigates by keyboard', async ({ page }) => {
      const dialog = await openCreateDialog(page)
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await expect(apiStyleGroup(dialog)).toBeVisible()
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')

      // Click changes the selection (visible label of the Radix radio item).
      await dialog.getByText('Chat Completions', { exact: true }).click()
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')

      await pickProvider(page, dialog, 'Custom', 'OpenAI')
      await expect(apiStyleGroup(dialog)).toHaveCount(0)

      // Switching back to custom resets the style to Responses (R2).
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')

      // Radix RadioGroup: Tab from the provider trigger focuses the checked
      // radio (visible focus ring on the label) and ArrowLeft selects Chat.
      await dialog.getByRole('combobox').filter({ hasText: 'Custom' }).focus()
      await page.keyboard.press('Tab')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toBeFocused()
      const responsesLabel = dialog.locator('label').filter({ hasText: 'Responses' })
      await expect(responsesLabel).toHaveClass(/focus-within:ring-2/)
      await page.keyboard.press('ArrowLeft')
      await expect(dialog.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(dialog.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')
    })

    test('discovers models and posts the custom create payload', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await page.route('**/api/v1/bots', async (route) => {
        if (route.request().method() === 'POST') {
          created.push(JSON.parse(route.request().postData() ?? '{}'))
          await fulfillJson(route, { success: true, data: customBot('https://api.exemplo.com/v1') }, 201)
          return
        }
        await fulfillJson(route, {
          success: true,
          data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 },
        })
      })
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1/')
      await dialog.getByPlaceholder('type to set/update').fill('nk-token-4')
      await dialog.getByRole('button', { name: 'Validate' }).click()

      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-4', api_style: 'responses' },
      ])
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'modelo-1' })).toBeVisible()
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect(created).toEqual([
        {
          name: 'Bot Custom Novo',
          type: 'customer_service',
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1/',
          custom_api_key: 'nk-token-4',
          custom_api_style: 'responses',
        },
      ])
      await expect(page.getByRole('dialog')).toHaveCount(0)
    })

    test('changing the API style clears models and validates the chosen style', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await page.route('**/api/v1/bots', async (route) => {
        if (route.request().method() === 'POST') {
          created.push(JSON.parse(route.request().postData() ?? '{}'))
          await fulfillJson(route, { success: true, data: customBot('https://api.exemplo.com/v1', 'chat_completions') }, 201)
          return
        }
        await fulfillJson(route, {
          success: true,
          data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 },
        })
      })
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')
      await dialog.locator('#custom-base-url').fill('https://api.exemplo.com/v1')
      await dialog.getByPlaceholder('type to set/update').fill('nk-token-5')
      await dialog.getByRole('button', { name: 'Validate' }).click()
      await selectModel(page, modelTrigger(dialog))
      await expect(dialog.getByRole('button', { name: 'modelo-1' })).toBeVisible()

      await dialog.getByText('Chat Completions', { exact: true }).click()
      // Changing the style clears both the listed models and the selection.
      await expect(dialog.getByRole('button', { name: 'Select a model' })).toBeVisible()
      await modelTrigger(dialog).click()
      await expect(page.getByText('No models found')).toBeVisible()
      await page.keyboard.press('Escape')

      await dialog.getByRole('button', { name: 'Validate' }).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-5',
        api_style: 'chat_completions',
      })
      await selectModel(page, modelTrigger(dialog))
      await dialog.getByRole('button', { name: 'Create Bot' }).click()
      await expect(created).toHaveLength(1)
      expect(created[0]).toMatchObject({
        provider: 'custom',
        model: 'modelo-1',
        custom_api_style: 'chat_completions',
      })
    })

    test('rejects invalid URLs and never creates the bot', async ({ page }) => {
      const discovery: Body[] = []
      const created: Body[] = []
      await page.route('**/api/v1/bots', async (route) => {
        if (route.request().method() === 'POST') {
          created.push(JSON.parse(route.request().postData() ?? '{}'))
        }
        await fulfillJson(route, {
          success: true,
          data: { data: [], total: 0, page: 1, per_page: 20, total_pages: 0 },
        })
      })
      await mockValidate(page, discovery)

      const dialog = await openCreateDialog(page)
      await dialog.locator('#name').fill('Bot Custom Novo')
      await pickProvider(page, dialog, 'OpenAI', 'Custom')

      const backendRejected = ['https://api.exemplo.com/v1?trace=1', 'https://api.exemplo.com/v1#frag']
      for (const [i, bad] of backendRejected.entries()) {
        await dialog.locator('#custom-base-url').fill(bad)
        await dialog.getByRole('button', { name: 'Validate' }).click()
        await expect.poll(() => discovery.length).toBe(i + 1)
        await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
      }
      expect(discovery).toEqual(
        backendRejected.map((base_url) => ({ base_url, api_style: 'responses' })),
      )

      await expect(dialog.getByRole('button', { name: 'Create Bot' })).toBeDisabled()
      expect(created).toHaveLength(0)
    })
  })

  test.describe('edit detail', () => {
    test('legacy custom bot loads Chat Completions and saves the chosen style in PUT /bots/:id', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'false')
      await expect(
        page.getByText('Bot saved without an API style: keeps Chat Completions (compatibility).'),
      ).toBeVisible()

      await page.getByText('Responses', { exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' },
      ])
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{ custom_api_style: 'responses', custom_api_key_revision: 0 }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('changed API style stays unsavable after a 502 probe and unlocks after a successful one', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        if (!('api_style' in body)) {
          await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
          return
        }
        discovery.push(body)
        await fulfillJson(
          route,
          { success: false, error: { code: '502', message: 'custom endpoint returned an unexpected response' } },
          502,
        )
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()

      await validateButton(page).click()
      await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' })
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('saved Responses bot loads Responses without the legacy note', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
      await expect(page.getByText(/Bot saved without an API style/)).toHaveCount(0)
    })

    test('reconverts an existing custom bot after switching provider away and back, requiring validation', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const all: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery, all)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'Custom' }).click()
      await page.getByRole('option', { name: 'OpenAI', exact: true }).click()
      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()

      // No automatic validation request when returning to custom (only the
      // initial custom load and the switch to OpenAI's auto-load ran).
      await expect.poll(() => all.length).toBe(2)
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{ custom_api_key_revision: 0 }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('reconverts an existing custom bot restoring the saved style after a divergent draft', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      // Unsaved draft style diverges from the saved Responses style.
      await page.getByText('Chat Completions', { exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')

      await page.getByRole('combobox').filter({ hasText: 'Custom' }).click()
      await page.getByRole('option', { name: 'OpenAI', exact: true }).click()
      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()

      // Returning to custom restores the saved style, not the abandoned draft.
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'false')
      await expect(saveChangesButton(page)).toBeDisabled()

      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('unchanged destination keeps the stored token', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1/'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://api.exemplo.com/v1//')
      await expect(validateButton(page)).toBeEnabled()
      await validateButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'modelo-1' }))
      await expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1//', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{ custom_api_key_revision: 0 }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('changed destination requires re-auth and sends the normalized URL', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-2')
      await validateButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'modelo-1' }))
      await expect(discovery).toEqual([
        { base_url: 'https://novo.exemplo.com/v2', api_key: 'nk-token-2', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        { custom_base_url: 'https://novo.exemplo.com/v2', custom_api_key: 'nk-token-2' },
      ])
    })

    test('rejects URLs the backend refuses', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://api.exemplo.com/v1?trace=1')
      await validateButton(page).click()
      await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1?trace=1', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)
    })

    test('converts an openai bot to custom', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const all: Body[] = []
      await mockBotDetail(page, openaiBot, caps)
      await mockValidate(page, discovery, all)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      await expect(page.getByRole('radiogroup', { name: 'API style' })).toBeVisible()
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')

      await detailUrlInput(page).fill('https://api.exemplo.com/v1/')
      await detailTokenInput(page).fill('nk-token-3')
      // Only the initial OpenAI auto-load ran; converting to custom has no
      // automatic validation request.
      await expect.poll(() => all.length).toBe(1)
      await expect(saveChangesButton(page)).toBeDisabled()

      await validateButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'Select a model' }))
      await expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1/', api_key: 'nk-token-3', bot_id: 'bot-1', api_style: 'chat_completions' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_key: 'nk-token-3',
          custom_api_style: 'chat_completions',
        },
      ])
    })

    test('converts an openai bot with dormant responses style requiring explicit validation', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, openaiBotWithDormantResponses, caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await page.getByRole('combobox').filter({ hasText: 'OpenAI' }).click()
      await page.getByRole('option', { name: 'Custom', exact: true }).click()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      await expect(saveChangesButton(page)).toBeDisabled()

      await detailUrlInput(page).fill('https://api.exemplo.com/v1')
      await detailTokenInput(page).fill('nk-token-6')
      await validateButton(page).click()
      await selectModel(page, page.getByRole('button', { name: 'Select a model' }))
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://api.exemplo.com/v1', api_key: 'nk-token-6', bot_id: 'bot-1', api_style: 'responses' },
      ])

      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(caps.botPuts).toEqual([
        {
          provider: 'custom',
          model: 'modelo-1',
          custom_base_url: 'https://api.exemplo.com/v1',
          custom_api_key: 'nk-token-6',
          custom_api_style: 'responses',
        },
      ])
    })

    test('empty model list still unlocks save after a successful validation', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        if ('api_style' in body) discovery.push(body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({ base_url: 'https://api.exemplo.com/v1', bot_id: 'bot-1', api_style: 'responses' })
      await expect(saveChangesButton(page)).toBeEnabled()
      await saveChangesButton(page).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect.poll(() => caps.botPuts).toEqual([{ custom_api_style: 'responses', custom_api_key_revision: 0 }])
      expect(caps.configPuts).toHaveLength(0)
    })

    test('editing URL before the first successful validation blocks save after 400 and editing inputs re-blocks save', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const savedBaseUrl = 'https://api.exemplo.com/v1'
      await mockBotDetail(page, customBot(savedBaseUrl), caps)
      await mockValidate(page, discovery, undefined, savedBaseUrl)
      await page.route('**/api/v1/ai/providers/custom/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        if ('api_style' in body) {
          await route.fallback()
          return
        }
        // Opening the bot must not supply a previous successful probe.
        await fulfillJson(route, { success: false, error: { code: '502', message: 'upstream unavailable' } }, 502)
      })
      await openBotDetail(page)

      // Change only the URL: neither the saved legacy style nor the provider
      // changes, and no successful validation precedes this edit.
      await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
      expect(discovery).toHaveLength(0)
      await detailUrlInput(page).fill('https://api.exemplo.com/v2')
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      const rejection = page.waitForResponse((response) =>
        response.url().endsWith('/ai/providers/custom/validate') && response.status() === 400,
      )
      await validateButton(page).click()
      await rejection
      expect(discovery).toHaveLength(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v2',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(page.getByText('Token not accepted by the provider').first()).toBeVisible()
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      expect(caps.botPuts).toHaveLength(0)
      expect(caps.configPuts).toHaveLength(0)

      await detailTokenInput(page).fill('nk-token-7')
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v2',
        api_key: 'nk-token-7',
        bot_id: 'bot-1',
        api_style: 'chat_completions',
      })
      await expect(saveChangesButton(page)).toBeEnabled()

      // Editing the token also invalidates the successful validation.
      await detailTokenInput(page).fill('nk-token-8')
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(3)
      expect(discovery[2]).toEqual({ ...discovery[1], api_key: 'nk-token-8' })
      await expect(saveChangesButton(page)).toBeEnabled()

      await detailUrlInput(page).fill('https://api.exemplo.com/v3')
      await expect(saveChangesButton(page)).toBeDisabled()
    })

    test('editing token after a successful validation re-blocks save without a style change', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1', 'responses'), caps)
      await mockValidate(page, discovery)
      await openBotDetail(page)

      // Save starts disabled (no changes); an unrelated config edit (max
      // tokens) enables it without touching style or provider.
      await expect(saveChangesButton(page)).toBeDisabled()
      await page.locator('input[type="number"]').first().fill('2048')
      await expect(saveChangesButton(page)).toBeEnabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()

      // Validate the existing custom bot without changing style or provider,
      // and wait for the first probe to succeed before editing the token.
      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(page.getByText('Token accepted by the provider').first()).toBeVisible()
      await expect(saveChangesButton(page)).toBeEnabled()

      // Editing the token invalidates that probe even though the saved-model
      // fallback still provides a valid model and Test Bot uses the persisted bot.
      await detailTokenInput(page).fill('nk-token-9')
      await expect(saveChangesButton(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Test Bot' })).toBeEnabled()
      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(2)
      expect(discovery[1]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-9',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('stale credential revision surfaces 409 and requires a new probe after reload', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const baseUrl = 'https://api.exemplo.com/v1'
      const bot = customBot(baseUrl, 'chat_completions')
      bot.config.custom_api_key_revision = 3
      await mockBotDetail(page, bot, caps)
      await mockValidate(page, discovery)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() !== 'PUT') {
          await route.fallback()
          return
        }
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        caps.botPuts.push(body)
        if (body.custom_api_key_revision !== bot.config.custom_api_key_revision) {
          await fulfillJson(route, {
            success: false,
            error: { code: '409', message: 'bot or custom endpoint changed; reload before saving' },
          }, 409)
          return
        }
        if (body.custom_api_style === 'responses') bot.config.custom_api_style = 'responses'
        await fulfillJson(route, { success: true, data: bot })
      })
      await openBotDetail(page)

      const probe = { base_url: baseUrl, bot_id: 'bot-1', api_style: 'responses' }
      const switchAndValidate = async (count: number) => {
        await expect(page.getByRole('radio', { name: 'Chat Completions' })).toHaveAttribute('aria-checked', 'true')
        await page.getByText('Responses', { exact: true }).click()
        await expect(saveChangesButton(page)).toBeDisabled()
        expect(discovery).toHaveLength(count - 1)
        await validateButton(page).click()
        await expect.poll(() => discovery).toEqual(Array(count).fill(probe))
        await expect(saveChangesButton(page)).toBeEnabled()
      }
      await switchAndValidate(1)
      bot.config.custom_api_key_revision = 4 // Another session replaces the token after validation.
      await saveChangesButton(page).click()
      await expect(page.getByText('bot or custom endpoint changed; reload before saving').first()).toBeVisible()
      const stale = { custom_api_style: 'responses', custom_api_key_revision: 3 }
      expect(caps.botPuts).toEqual([stale])
      expect(caps.configPuts).toHaveLength(0)

      await page.reload()
      await switchAndValidate(2)
      await saveChangesButton(page).click()
      await expect.poll(() => caps.botPuts).toEqual([stale, { ...stale, custom_api_key_revision: 4 }])
      await expect(saveChangesButton(page)).toBeDisabled()
      await page.reload()
      await expect(page.getByRole('radio', { name: 'Responses' })).toHaveAttribute('aria-checked', 'true')
      expect(caps.configPuts).toHaveLength(0)
    })

    test('empty list validation keeps bot_id with typed token', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        if ('api_style' in body) discovery.push(body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await detailTokenInput(page).fill('nk-token-7')
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        api_key: 'nk-token-7',
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('empty list validation keeps bot_id with tokenless', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      await mockBotDetail(page, customBot('https://api.exemplo.com/v1'), caps)
      await page.route('**/api/v1/ai/providers/*/validate', async (route) => {
        const body = JSON.parse(route.request().postData() ?? '{}') as Body
        if ('api_style' in body) discovery.push(body)
        await fulfillJson(route, { success: true, data: { provider: 'custom', models: [] } })
      })
      await openBotDetail(page)

      await page.getByText('Responses', { exact: true }).click()
      await page.getByRole('switch').click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery[0]).toEqual({
        base_url: 'https://api.exemplo.com/v1',
        tokenless: true,
        bot_id: 'bot-1',
        api_style: 'responses',
      })
      await expect(saveChangesButton(page)).toBeEnabled()
    })

    test('partial save sends style with URL/token in the first PUT and retry does not resend them', async ({ page }) => {
      const caps: DetailCaptures = { botPuts: [], configPuts: [] }
      const discovery: Body[] = []
      const initial = customBot('https://api.exemplo.com/v1')
      let saved: Bot = initial
      let configRequests = 0
      await mockBotDetail(page, initial, caps)
      await page.route('**/api/v1/bots/bot-1', async (route) => {
        if (route.request().method() === 'PUT') {
          const body = JSON.parse(route.request().postData() ?? '{}') as Body
          caps.botPuts.push(body)
          saved = {
            ...saved,
            provider: (body.provider as Bot['provider'] | undefined) ?? saved.provider,
            model: typeof body.model === 'string' ? body.model : saved.model,
            config: {
              ...saved.config,
              custom_base_url:
                typeof body.custom_base_url === 'string' ? body.custom_base_url : saved.config.custom_base_url,
              custom_api_key:
                typeof body.custom_api_key === 'string' ? '__redacted__' : saved.config.custom_api_key,
              custom_api_key_revision:
                (saved.config.custom_api_key_revision ?? 0) + (typeof body.custom_api_key === 'string' ? 1 : 0),
              ...(typeof body.custom_api_style === 'string'
                ? { custom_api_style: body.custom_api_style as 'chat_completions' | 'responses' }
                : {}),
            },
          }
        }
        await fulfillJson(route, { success: true, data: saved })
      })
      await page.route('**/api/v1/bots/bot-1/config', async (route) => {
        caps.configPuts.push(JSON.parse(route.request().postData() ?? '{}') as Body)
        configRequests += 1
        if (configRequests === 1) {
          await fulfillJson(
            route,
            { success: false, error: { code: '500', message: 'config save failed' } },
            500,
          )
          return
        }
        await fulfillJson(route, { success: true, data: {} })
      })
      await mockValidate(page, discovery)
      await openBotDetail(page)

      await detailUrlInput(page).fill('https://novo.exemplo.com/v2')
      await detailTokenInput(page).fill('nk-token-4')
      await page.getByText('Responses', { exact: true }).click()
      await expect(saveChangesButton(page)).toBeDisabled()
      await validateButton(page).click()
      await expect.poll(() => discovery.length).toBe(1)
      expect(discovery).toEqual([
        { base_url: 'https://novo.exemplo.com/v2', api_key: 'nk-token-4', bot_id: 'bot-1', api_style: 'responses' },
      ])
      await page.locator('input[type="number"]').first().fill('2048')

      await saveChangesButton(page).click()
      await expect(
        page.getByText('Model settings saved. Retry saving the remaining settings.'),
      ).toBeVisible()
      await expect(saveChangesButton(page)).toBeEnabled()
      expect(caps.botPuts).toEqual([
        {
          custom_base_url: 'https://novo.exemplo.com/v2',
          custom_api_key: 'nk-token-4',
          custom_api_style: 'responses',
        },
      ])
      expect(caps.configPuts).toEqual([{ max_tokens: 2048 }])

      await saveChangesButton(page).click()
      await expect.poll(() => caps.configPuts.length).toBe(2)
      await expect(saveChangesButton(page)).toBeDisabled()
      expect(caps.botPuts).toHaveLength(2)
      expect(caps.botPuts[1]).toEqual({ custom_api_key_revision: 1 })
      expect(caps.configPuts).toEqual([{ max_tokens: 2048 }, { max_tokens: 2048 }])
      for (const payload of caps.configPuts) {
        expect(payload).not.toHaveProperty('custom_api_key')
        expect(payload).not.toHaveProperty('custom_base_url')
        expect(payload).not.toHaveProperty('custom_api_style')
      }
    })
  })

  test.describe('normalization parity with egress.NormalizeBaseURL', () => {
    const cases: [string, string][] = [
      ['https://api.exemplo.com/v1/', 'https://api.exemplo.com/v1'],
      ['https://api.exemplo.com/v1///', 'https://api.exemplo.com/v1'],
      ['https://API.Exemplo.COM:8443/v1', 'https://API.Exemplo.COM:8443/v1'],
      ['http://localhost:11434/api/', 'http://localhost:11434/api'],
      ['https://api.exemplo.com/v1%2Fopenai', 'https://api.exemplo.com/v1%2Fopenai'],
      ['https://api.exemplo.com/v1%ff', 'https://api.exemplo.com/v1%ff'],
      ["https://api.exemplo.com/v1!x'y(z)[q]*w", "https://api.exemplo.com/v1!x'y(z)[q]*w"],
      ['https://api.exemplo.com/./v1', 'https://api.exemplo.com/./v1'],
    ]

    for (const [input, expected] of cases) {
      test(`sends ${expected} for ${input}`, async ({ page }) => {
        const caps: DetailCaptures = { botPuts: [], configPuts: [] }
        const discovery: Body[] = []
        await mockBotDetail(page, customBot('https://salvo.exemplo.com/v1'), caps)
        await mockValidate(page, discovery)
        await openBotDetail(page)

        await detailUrlInput(page).fill(input)
        await detailTokenInput(page).fill('nk-token-1')
        await validateButton(page).click()
        await expect.poll(() => discovery.length).toBe(1)
        expect(discovery).toEqual([
          { base_url: input, api_key: 'nk-token-1', bot_id: 'bot-1', api_style: 'chat_completions' },
        ])

        await saveChangesButton(page).click()
        await expect(saveChangesButton(page)).toBeDisabled()
        await expect(caps.botPuts).toEqual([
          { custom_base_url: expected, custom_api_key: 'nk-token-1' },
        ])
        expect(caps.configPuts).toHaveLength(0)
      })
    }
  })
})
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL por ausência da UI).

---

## Phase 3: Nível 3 do grafo de dependências (Tasks 3, 9, 41)

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 3: Teste de constantes/helpers de estilo — vermelho

**Depends on:** [2]

**Files:**
- Create: `internal/domain/entity/custom_api_style_helpers_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/domain/entity/ -run 'TestValidCustomAPIStyle|TestBotConfig_EffectiveCustomAPIStyle' -count=1` — **Expected: FAIL** (compilação: constantes/funções indefinidas). Task 4 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotConfig.CustomAPIStyle` (Task 2).
- Produces (Task 4): nomes esperados `CustomAPIStyleChatCompletions`, `CustomAPIStyleResponses`, `ValidCustomAPIStyle(style string) bool`, `func (c BotConfig) EffectiveCustomAPIStyle() string`.

- [ ] **Step 1: Criar o teste**:

```go
package entity

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidCustomAPIStyle(t *testing.T) {
	assert.True(t, ValidCustomAPIStyle(""))
	assert.True(t, ValidCustomAPIStyle(CustomAPIStyleChatCompletions))
	assert.True(t, ValidCustomAPIStyle(CustomAPIStyleResponses))
	assert.False(t, ValidCustomAPIStyle("chat-completions"))
	assert.False(t, ValidCustomAPIStyle("Responses"))
}

func TestBotConfig_EffectiveCustomAPIStyle(t *testing.T) {
	cases := map[string]string{
		"":                            CustomAPIStyleChatCompletions,
		CustomAPIStyleChatCompletions: CustomAPIStyleChatCompletions,
		CustomAPIStyleResponses:       CustomAPIStyleResponses,
		"unknown":                     CustomAPIStyleChatCompletions,
	}
	for stored, want := range cases {
		assert.Equal(t, want, BotConfig{CustomAPIStyle: stored}.EffectiveCustomAPIStyle(), "stored=%q", stored)
	}
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL por compilação).

---

### Task 9: Client OpenAI usa `custombody.ScanLegacyJSON` (refactor de baseline)

**Depends on:** [8]

**Files:**
- Modify: `internal/adapters/ai/openai/client.go` — imports (`custombody`), `postCustom` (l.386-417) e remoção de `checkCustomResponse`/`maxCustomScanDepth` (l.419-496).

**Verify:** `go test ./internal/adapters/ai/openai/ -count=1` — PASS (baseline verde dos testes existentes; refactor sem comportamento novo — `TestProvider_Complete_RejectsReflectedToken*` de `custom_provider_test.go` cobrem o scan). O build global fica só no Checkpoint final, para não disputar leitura com escritas Go independentes.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `custombody.ScanLegacyJSON` (Task 8).
- Produces: `postCustom` chama `custombody.ScanLegacyJSON(respBody, c.apiKey)` só quando `c.apiKey != ""`. Chat Completions e Embeddings autenticados continuam comparando chaves literalmente; os tokenless continuam sem scan.

- [ ] **Step 1: Rodar `Verify` antes da alteração** e registrar o baseline PASS.

- [ ] **Step 2: Trocar a chamada em `postCustom`**:

```go
	if c.apiKey != "" {
		if err := custombody.ScanLegacyJSON(respBody, c.apiKey); err != nil {
			return err
		}
	}
```

- [ ] **Step 3: Ajustar o arquivo** — remover `checkCustomResponse`, `maxCustomScanDepth` e o import `strings` (ficou sem uso); importar `"github.com/msgfy/linktor/internal/adapters/ai/custombody"`.

- [ ] **Step 4: Rodar a verificação** (`Verify`; comparar com o baseline PASS).

---

### Task 41: Componente `CustomApiStyleField` (RadioGroup Radix, foco visível)

**Depends on:** [36, 37, 38, 39, 40]

**Files:**
- Create: `web/admin/src/components/custom-api-style-field.tsx` — único arquivo desta task.

**Verify:** em `web/admin`: `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` — PASS. Baseline vermelho do e2e registrado na Task 40; a UI integrada é verificada nas Tasks 42 (grep `shows the API style`) e 45 (grep `edit detail`).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `CustomAPIStyle` (Task 36); chaves `bots.customApiStyle*` (Tasks 37-39); `RadioGroup`/`RadioGroupItem` (`@/components/ui/radio-group`), `Label`, `cn`, `useTranslations`, `useId`.
- Produces (Tasks 42-45 consomem): `CustomApiStyleFieldProps { value: CustomAPIStyle; onChange: (value: CustomAPIStyle) => void; legacyNote?: boolean }`; `RadioGroup` (`aria-label` = `t('customApiStyle')`, `grid grid-cols-2`), itens `RadioGroupItem` `sr-only` com `aria-label`, `Label htmlFor` visível como segmento com `focus-within:ring-2 focus-within:ring-ring focus-within:ring-offset-2`; `onValueChange` só chama `onChange` quando muda; linha de ajuda/nota de legado.

- [ ] **Step 1: Criar o arquivo**:

```tsx
'use client'

import { useId } from 'react'
import { useTranslations } from 'next-intl'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { Label } from '@/components/ui/label'
import { cn } from '@/lib/utils'
import type { CustomAPIStyle } from '@/types'

export interface CustomApiStyleFieldProps {
  value: CustomAPIStyle
  onChange: (value: CustomAPIStyle) => void
  // True when the bot was saved without an API style (legacy default).
  legacyNote?: boolean
}

const STYLES: CustomAPIStyle[] = ['chat_completions', 'responses']

/**
 * "Padrão da API" segmented control for the custom provider: Chat Completions
 * and Responses on the same row, with the endpoint help line below. Built on
 * the Radix RadioGroup so keyboard users get roving focus and arrow-key
 * selection; the radio item is visually hidden and the visible Label renders
 * the segment with a focus-within ring when the item is focused.
 */
export function CustomApiStyleField({ value, onChange, legacyNote }: CustomApiStyleFieldProps) {
  const t = useTranslations('bots')
  const idPrefix = useId()
  const labelFor = (style: CustomAPIStyle) =>
    style === 'responses' ? t('customApiStyleResponses') : t('customApiStyleChatCompletions')

  return (
    <div className="grid gap-2">
      <Label>{t('customApiStyle')}</Label>
      <RadioGroup
        value={value}
        onValueChange={(next) => {
          if (next !== value) onChange(next as CustomAPIStyle)
        }}
        aria-label={t('customApiStyle')}
        className="grid grid-cols-2 gap-1.5 rounded-lg border bg-muted/30 p-1.5"
      >
        {STYLES.map((style) => {
          const id = `${idPrefix}-${style}`
          const active = value === style
          return (
            <Label
              key={style}
              htmlFor={id}
              className={cn(
                'flex cursor-pointer items-center justify-center rounded-md border border-transparent px-2.5 py-2 text-sm font-semibold text-muted-foreground hover:text-foreground focus-within:ring-2 focus-within:ring-ring focus-within:ring-offset-2',
                active && 'border-primary bg-primary/10 text-primary'
              )}
            >
              <RadioGroupItem
                id={id}
                value={style}
                aria-label={labelFor(style)}
                className="sr-only"
              />
              {labelFor(style)}
            </Label>
          )
        })}
      </RadioGroup>
      <p className="text-xs text-muted-foreground">
        {legacyNote && value === 'chat_completions'
          ? t('customApiStyleLegacyNote')
          : t(value === 'responses' ? 'customApiStyleResponsesHelp' : 'customApiStyleChatHelp')}
      </p>
    </div>
  )
}
```

- [ ] **Step 2: Rodar a verificação** (`Verify`).

---

## Phase 4: Nível 4 do grafo de dependências (Tasks 4, 10, 42)

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 4: Constantes e helpers de estilo no domínio

**Depends on:** [3]

**Files:**
- Modify: `internal/domain/entity/bot.go` — constantes/helpers logo após a struct `BotConfig` (antes de `type Bot`).

**Verify:** `go test ./internal/domain/entity/ -run 'TestValidCustomAPIStyle|TestBotConfig_EffectiveCustomAPIStyle' -count=1` — PASS (Task 3). Rodar `go test ./internal/domain/entity/ -count=1` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: testes da Task 3.
- Produces (Tasks 12, 13, 15, 17, 19, 25, 30, 32, 34, 35 consomem): os símbolos da Task 3; `EffectiveCustomAPIStyle` retorna `"responses"` somente se igual a `CustomAPIStyleResponses`, senão `"chat_completions"`.

- [ ] **Step 1: Adicionar**:

```go
// Custom API styles for the custom provider (BotConfig.CustomAPIStyle).
const (
	CustomAPIStyleChatCompletions = "chat_completions"
	CustomAPIStyleResponses       = "responses"
)

// ValidCustomAPIStyle reports whether style is empty (legacy default) or one
// of the supported custom API styles.
func ValidCustomAPIStyle(style string) bool {
	switch style {
	case "", CustomAPIStyleChatCompletions, CustomAPIStyleResponses:
		return true
	}
	return false
}

// EffectiveCustomAPIStyle resolves the custom API style for runtime use:
// "responses" when configured, otherwise the legacy default chat_completions.
func (c BotConfig) EffectiveCustomAPIStyle() string {
	if c.CustomAPIStyle == CustomAPIStyleResponses {
		return CustomAPIStyleResponses
	}
	return CustomAPIStyleChatCompletions
}
```

- [ ] **Step 2: Rodar a verificação** (`Verify`).

---

### Task 10: Testes do `CreateResponse` (`responses_test.go`) — vermelho

**Depends on:** [8, 9]

**Files:**
- Create: `internal/adapters/ai/openai/responses_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/adapters/ai/openai/ -run 'TestClient_(CreateResponse|ChatCompletion_Tokenless|AuthenticatedChatAndEmbeddings)' -count=1` — **Expected: FAIL** (compilação: `ResponsesRequest`/`CreateResponse` indefinidos; os testes legados só rodam após compilar). Task 11 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `NewClient`/`ClientConfig`; `custombody` via aliases a criar na Task 11.
- Produces (Task 11): nomes/erros esperados: `ResponsesRequest{Model string; Input []ChatMessage; MaxOutputTokens int}`; aliases `ResponsesRequest` (próprio) e `ResponsesResponse`/`ResponsesOutputItem`/`ResponsesContentItem`/`ResponsesUsage` = tipos de `custombody`; `CreateResponse(ctx, req) (*ResponsesResponse, error)` via `postCustom` (`/responses`) + `custombody.ValidateResponses`; erros `custombody.ErrInvalidResponse` (`"invalid custom OpenAI response"`), `custombody.ErrResponseFailed` (`"custom OpenAI response failed"`), `custombody.ErrCredentialLeak` (`"custom OpenAI response contains a credential"`), `"API error (401)"` em não-200.

- [ ] **Step 1: Criar o teste** com o conteúdo completo:

```go
package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_CreateResponse_PostsResponsesAndParsesOutputText(t *testing.T) {
	var mu sync.Mutex
	var gotPath, gotAuth string
	var gotReq ResponsesRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ResponsesRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		mu.Lock()
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotReq = req
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1","model":"modelo-1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()

	client := NewClient(&ClientConfig{
		APIKey: "sk-test-key", BaseURL: srv.URL + "/v1/", CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	resp, err := client.CreateResponse(context.Background(), &ResponsesRequest{
		Model: "modelo-1", Input: []ChatMessage{{Role: "user", Content: "ping"}}, MaxOutputTokens: 16,
	})
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "/v1/responses", gotPath)
	assert.Equal(t, "Bearer sk-test-key", gotAuth)
	assert.Equal(t, "modelo-1", gotReq.Model)
	assert.Equal(t, 16, gotReq.MaxOutputTokens)
	require.Len(t, gotReq.Input, 1)
	assert.Equal(t, "user", gotReq.Input[0].Role)
	assert.Equal(t, "ping", gotReq.Input[0].Content)
	assert.Equal(t, "ok", resp.Text())
	assert.Equal(t, "modelo-1", resp.Model)
	assert.Equal(t, 2, resp.Usage.TotalTokens)
}

func TestClient_CreateResponse_ParsesFallbackPartialAndRejectsInvalid(t *testing.T) {
	cases := []struct {
		name, body, wantText, wantErr string
	}{
		{"fallback output_text", `{"model":"modelo-1","output":[{"type":"reasoning","content":[{"type":"summary_text","text":"ignored"}]}],"output_text":"fallback"}`, "fallback", ""},
		{"partial valid", `{"model":"modelo-1","status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"parcial"}]}]}`, "parcial", ""},
		{"empty object", `{}`, "", "invalid custom OpenAI response"},
		{"no output text", `{"status":"completed","output":[]}`, "", "invalid custom OpenAI response"},
		{"failed status", `{"status":"failed","output_text":"x"}`, "", "custom OpenAI response failed"},
		{"in-band error", `{"error":{"message":"boom"}}`, "", "custom OpenAI response failed"},
		{"duplicate keys", `{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`, "", "invalid custom OpenAI response"},
		{"split token", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`, "", "custom OpenAI response contains a credential"},
		{"reflected token", `{"output_text":"sk-test-key"}`, "", "custom OpenAI response contains a credential"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			client := NewClient(&ClientConfig{
				APIKey: "sk-test-key", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
			})
			resp, err := client.CreateResponse(context.Background(), &ResponsesRequest{Model: "modelo-1"})
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Nil(t, resp)
				assert.Equal(t, tc.wantErr, err.Error())
				assert.NotContains(t, err.Error(), "sk-test-key")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantText, resp.Text())
		})
	}
}

func TestClient_CreateResponse_TokenlessSendsNoAuthorization(t *testing.T) {
	var mu sync.Mutex
	var authPresent bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, present := r.Header["Authorization"]
		mu.Lock()
		authPresent = present
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output_text":"ok"}`))
	}))
	defer srv.Close()

	client := NewClient(&ClientConfig{BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true})
	resp, err := client.CreateResponse(context.Background(), &ResponsesRequest{Model: "modelo-1"})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp.Text())
	mu.Lock()
	defer mu.Unlock()
	assert.False(t, authPresent, "a tokenless custom endpoint must not send Authorization")
}

func TestClient_CreateResponse_NonOKErrorIsSanitized(t *testing.T) {
	const secret = "sk-upstream-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: ` + secret + `"}}`))
	}))
	defer srv.Close()

	client := NewClient(&ClientConfig{
		APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	resp, err := client.CreateResponse(context.Background(), &ResponsesRequest{Model: "modelo-1"})
	require.Error(t, err)
	assert.Nil(t, resp)
	assert.Equal(t, "API error (401)", err.Error())
	assert.NotContains(t, err.Error(), secret)
}

func TestClient_CreateResponse_TokenlessRejectsDuplicateAndFailedBodies(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"duplicate keys", `{"output_text":"ok","output_text":"b"}`, "invalid custom OpenAI response"},
		{"case-variant duplicate hiding error", `{"error":{"message":"boom"},"Error":null,"output_text":"ok"}`, "invalid custom OpenAI response"},
		{"failed status", `{"status":"failed","output_text":"x"}`, "custom OpenAI response failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			client := NewClient(&ClientConfig{BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true})
			resp, err := client.CreateResponse(context.Background(), &ResponsesRequest{Model: "modelo-1"})
			require.Error(t, err)
			assert.Nil(t, resp)
			assert.Equal(t, tc.wantErr, err.Error())
		})
	}
}

func TestClient_ChatCompletion_TokenlessKeepsLegacyNoScan(t *testing.T) {
	// Chat Completions tokenless keeps the legacy key-gated scan: duplicate
	// keys are not rejected there (Responses tokenless no longer accepts them).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"a"},"message":{"role":"assistant","content":"b"}}]}`))
	}))
	defer srv.Close()
	client := NewClient(&ClientConfig{BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true})
	resp, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{
		Model: "modelo-1", Messages: []ChatMessage{{Role: "user", Content: "hi"}},
	})
	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	assert.Equal(t, "b", resp.Choices[0].Message.Content)
}

func TestClient_AuthenticatedChatAndEmbeddingsKeepLiteralKeyScan(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer sk-test-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"a","MODEL":"b"}`))
	}))
	defer srv.Close()

	client := NewClient(&ClientConfig{
		APIKey: "sk-test-key", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
	})
	chat, err := client.CreateChatCompletion(context.Background(), &ChatCompletionRequest{Model: "m"})
	require.NoError(t, err)
	assert.Equal(t, "b", chat.Model)
	embedding, err := client.CreateEmbedding(context.Background(), &EmbeddingRequest{Model: "m"})
	require.NoError(t, err)
	assert.Equal(t, "b", embedding.Model)
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL por compilação).

---

### Task 42: Modal de criação — renderizar o campo, default Responses e reset (parte 1)

**Depends on:** [36, 40, 41]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx` — imports (l.27-28 e bloco `@/types` l.66-74), `onValueChange` do provedor (l.447-453), JSX entre o bloco do provedor (l.445-466) e o `div grid gap-4` (l.468).

**Verify:** em `web/admin`: `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` — PASS; `npx playwright test e2e/bots-custom.spec.ts --grep "shows the API style"` — PASS (subset da Task 40).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `CustomApiStyleField` (Task 41); `CustomAPIStyle`, `CreateBotInput.custom_api_style` (Task 36); e2e (Task 40).
- Produces (Tasks 43, 45 consomem): campo visível só para `custom` logo após o Provedor; selecionar `custom` seta `formData.custom_api_style = 'responses'`; trocar o padrão chama `clearDiscovery()` e atualiza `formData.custom_api_style`.

- [ ] **Step 1: Imports** (`CustomApiStyleField` e `CustomAPIStyle` no import de tipos).
- [ ] **Step 2: `onValueChange` do provedor**:

```tsx
                onValueChange={(value: AIProvider) => {
                  clearDiscovery()
                  setToken('')
                  setFormData((prev) => ({
                    ...prev,
                    provider: value,
                    ...(value === 'custom' ? { custom_api_style: 'responses' as CustomAPIStyle } : {}),
                  }))
                }}
```

- [ ] **Step 3: Renderizar o campo** logo após o `</div>` do bloco do Provedor e antes do `<div className="grid gap-4">`:

```tsx
            {formData.provider === 'custom' && (
              <CustomApiStyleField
                value={formData.custom_api_style ?? 'responses'}
                onChange={(style) => {
                  clearDiscovery()
                  setFormData((prev) => ({ ...prev, custom_api_style: style }))
                }}
              />
            )}
```

- [ ] **Step 4: Rodar a verificação** (`Verify`).

---

## Phase 5: Nível 5 do grafo de dependências (Tasks 5, 11, 14, 43)

> **Execution:** non-blocking — level 5 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 4 tasks, one subagent each, dispatched as they become available.

### Task 5: Teste dos campos transitórios de snapshot/presença — vermelho

**Depends on:** [4]

**Files:**
- Create: `internal/domain/entity/custom_api_style_snapshot_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/domain/entity/ -run TestBotConfig_CustomAPIStyleTransientFields -count=1` — **Expected: FAIL** (compilação: campos `OriginalCustomAPIStyle`, `OriginalCustomAPIStyleSet`, `OriginalProvider`, `OriginalProviderSet`, `CustomAPIStyleSet`, `OriginalCustomAPIKeyRevision`, `OriginalCustomAPIKeyRevisionSet` indefinidos). Task 6 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotConfig` (Tasks 2/4).
- Produces (Task 6): nomes esperados `BotConfig.OriginalCustomAPIStyle string` (`json:"-"`), `OriginalCustomAPIStyleSet bool` (`json:"-"`), `OriginalProvider string` (`json:"-"`), `OriginalProviderSet bool` (`json:"-"`), `CustomAPIStyleSet bool` (`json:"-"`), `OriginalCustomAPIKeyRevision int` (`json:"-"`), `OriginalCustomAPIKeyRevisionSet bool` (`json:"-"`).

- [ ] **Step 1: Criar o teste**:

```go
package entity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotConfig_CustomAPIStyleTransientFieldsNotSerialized(t *testing.T) {
	cfg := BotConfig{
		CustomAPIStyle:                 "responses",
		OriginalCustomAPIStyle:         "chat_completions",
		OriginalCustomAPIStyleSet:      true,
		OriginalProvider:               "custom",
		OriginalProviderSet:            true,
		CustomAPIStyleSet:              true,
		OriginalCustomAPIKeyRevision:   5,
		OriginalCustomAPIKeyRevisionSet: true,
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "original_custom_api_style")
	assert.NotContains(t, string(raw), "original_custom_api_style_set")
	assert.NotContains(t, string(raw), "original_provider")
	assert.NotContains(t, string(raw), "original_provider_set")
	assert.NotContains(t, string(raw), "custom_api_style_set")
	assert.NotContains(t, string(raw), "original_custom_api_key_revision")
	assert.NotContains(t, string(raw), "original_custom_api_key_revision_set")
	assert.Contains(t, string(raw), `"custom_api_style":"responses"`)

	var parsed BotConfig
	require.NoError(t, json.Unmarshal([]byte(`{"original_custom_api_style":"responses","original_custom_api_style_set":true,"original_provider":"openai","original_provider_set":true,"custom_api_style_set":true,"original_custom_api_key_revision":9,"original_custom_api_key_revision_set":true}`), &parsed))
	assert.Empty(t, parsed.OriginalCustomAPIStyle)
	assert.False(t, parsed.OriginalCustomAPIStyleSet)
	assert.Empty(t, parsed.OriginalProvider)
	assert.False(t, parsed.OriginalProviderSet)
	assert.False(t, parsed.CustomAPIStyleSet)
	assert.Zero(t, parsed.OriginalCustomAPIKeyRevision)
	assert.False(t, parsed.OriginalCustomAPIKeyRevisionSet)
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL por compilação).

---

### Task 11: `ResponsesRequest` + `CreateResponse` no client OpenAI

**Depends on:** [9, 10]

**Files:**
- Modify: `internal/adapters/ai/openai/client.go` — (1) `postCustom` vira wrapper e ganha `postCustomWithScan(..., strictScan bool)`; (2) adicionar `ResponsesRequest`, aliases de `custombody`, e `CreateResponse` (após `CreateChatCompletion`).

**Verify:** `go test ./internal/adapters/ai/openai/ -run 'TestClient_(CreateResponse|ChatCompletion_Tokenless|AuthenticatedChatAndEmbeddings)' -count=1` — PASS (Task 10). `go test ./internal/adapters/ai/openai/ -count=1` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `custombody` (Task 8), `postCustom` (Task 9), testes da Task 10.
- Produces (Tasks 12/13/30/31 consomem): `ResponsesRequest{Model string; Input []ChatMessage; MaxOutputTokens int}`; aliases `ResponsesResponse`/`ResponsesOutputItem`/`ResponsesContentItem`/`ResponsesUsage` = tipos de `custombody`; `CreateResponse(ctx, req) (*ResponsesResponse, error)` via `postCustomWithScan(ctx, "/responses", body, &result, true)` + `custombody.ValidateResponses(&result, c.apiKey)` (erros sentinela propagados sem wrap; `API error (%d)` em não-200). `strictScan` usa `custombody.ScanJSON` até sem chave. O wrapper `postCustom` passa `false` e preserva `custombody.ScanLegacyJSON` só com chave.

- [ ] **Step 1: Separar o scan Responses do legado** — em `internal/adapters/ai/openai/client.go`, renomear o `postCustom` atual para `postCustomWithScan(ctx context.Context, path string, body []byte, result any, strictScan bool) error` e substituir o bloco do scan:

```go
	if strictScan {
		if err := custombody.ScanJSON(respBody, c.apiKey); err != nil {
			return err
		}
	} else if c.apiKey != "" {
		if err := custombody.ScanLegacyJSON(respBody, c.apiKey); err != nil {
			return err
		}
	}
```

  e adicionar o wrapper com a assinatura original (usado por `CreateChatCompletion` e `CreateEmbedding`):

```go
// postCustom runs the legacy key-gated scan (Chat Completions/Embeddings keep
// their historical tokenless behavior).
func (c *Client) postCustom(ctx context.Context, path string, body []byte, result any) error {
	return c.postCustomWithScan(ctx, path, body, result, false)
}
```

- [ ] **Step 2: Adicionar** após `CreateChatCompletion`:

```go
// ResponsesRequest is the request body of the OpenAI Responses API for a
// custom endpoint.
type ResponsesRequest struct {
	Model           string        `json:"model"`
	Input           []ChatMessage `json:"input"`
	MaxOutputTokens int           `json:"max_output_tokens,omitempty"`
}

// Responses API payload types live in custombody so the validation probe and
// the authenticated client share one definition and one validator.
type (
	ResponsesResponse    = custombody.ResponsesResponse
	ResponsesOutputItem  = custombody.ResponsesOutputItem
	ResponsesContentItem = custombody.ResponsesContentItem
	ResponsesUsage       = custombody.ResponsesUsage
)

// CreateResponse calls POST {baseURL}/responses for a custom endpoint. It goes
// through postCustomWithScan (custom egress policy, ScanJSON duplicate-key/
// credential scan even for tokenless Responses and sanitized status errors) and
// then applies the shared Responses body validation (failed/error in HTTP 200,
// missing output text, credential in the final concatenated text).
func (c *Client) CreateResponse(ctx context.Context, req *ResponsesRequest) (*ResponsesResponse, error) {
	if err := c.rateLimiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("rate limit wait: %w", err)
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	var result ResponsesResponse
	if err := c.postCustomWithScan(ctx, "/responses", body, &result, true); err != nil {
		return nil, err
	}
	if err := custombody.ValidateResponses(&result, c.apiKey); err != nil {
		return nil, err
	}
	return &result, nil
}
```

- [ ] **Step 3: Rodar a verificação** (`Verify`).

---

### Task 14: Testes do service para persistência/validação do estilo — vermelho

**Depends on:** [4]

**Files:**
- Create: `internal/application/service/custom_api_style_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/application/service/ -run TestBotService_CustomAPIStylePersistence -count=1` — **Expected: FAIL** (compilação: campos `CustomAPIStyle` nos inputs indefinidos). Task 15 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.CustomAPIStyleResponses` (Task 4); helpers `NewMockBotRepository`, `newTestBotService`, `apperrors.IsValidation` existentes.
- Produces (Task 15): nomes esperados `CreateBotInput.CustomAPIStyle string`, `UpdateBotInput.CustomAPIStyle *string`; Create/Update/UpdateConfig persistem valor válido para custom e rejeitam valor inválido com validação (400).

- [ ] **Step 1: Criar o teste**:

```go
package service

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotService_CustomAPIStylePersistence(t *testing.T) {
	ctx := context.Background()

	t.Run("create persists responses and legacy empty stays empty", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
			Provider: entity.AIProviderCustom, Model: "modelo-1",
			CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIStyle: entity.CustomAPIStyleResponses,
		})
		require.NoError(t, err)
		assert.Equal(t, entity.CustomAPIStyleResponses, bot.Config.CustomAPIStyle)

		legacy, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Legacy Bot", Type: entity.BotTypeAI,
			Provider: entity.AIProviderCustom, Model: "modelo-1", CustomBaseURL: "https://api.exemplo.com/v2",
		})
		require.NoError(t, err)
		assert.Empty(t, legacy.Config.CustomAPIStyle)
	})

	t.Run("create rejects invalid style for custom", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		_, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Custom Bot", Type: entity.BotTypeAI,
			Provider: entity.AIProviderCustom, Model: "modelo-1",
			CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIStyle: "bogus",
		})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		assert.Empty(t, botRepo.Bots)
	})

	t.Run("update sets and rejects invalid style", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		botRepo.Bots["bot-1"] = bot

		style := entity.CustomAPIStyleResponses
		updated, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIStyle: &style})
		require.NoError(t, err)
		assert.Equal(t, entity.CustomAPIStyleResponses, updated.Config.CustomAPIStyle)

		bad := "bogus"
		_, err = svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIStyle: &bad})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)
	})

	t.Run("update config sets and rejects invalid style", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		botRepo.Bots["bot-1"] = bot

		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIStyle = entity.CustomAPIStyleResponses
		require.NoError(t, svc.UpdateConfig(ctx, "bot-1", cfg, nil))
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)

		cfg = botRepo.Bots["bot-1"].Config
		cfg.CustomAPIStyle = "bogus"
		err := svc.UpdateConfig(ctx, "bot-1", cfg, nil)
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)
	})
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL por compilação).

---

### Task 43: Modal de criação — `api_style` no Validar e payload de criação (parte 2)

**Depends on:** [42]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx` — `handleValidate` (l.298-304) e `buildCreatePayload` (l.356-373).

**Verify:** em `web/admin`: `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` — PASS; `npx playwright test e2e/bots-custom.spec.ts --grep "create dialog"` — PASS (todos os cenários de criação da Task 40).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: estado do campo da Task 42; e2e da Task 40.
- Produces (Task 40): `handleValidate` custom envia `api_style: formData.custom_api_style ?? 'responses'`; `buildCreatePayload` custom inclui `custom_api_style: formData.custom_api_style ?? 'responses'`.

- [ ] **Step 1: `handleValidate`**:

```tsx
    const body: { api_key?: string; base_url?: string; api_style?: CustomAPIStyle } = {}
    if (typedToken) body.api_key = typedToken
    if (isCustom) {
      body.base_url = (formData.custom_base_url ?? '').trim()
      body.api_style = formData.custom_api_style ?? 'responses'
    }
```

- [ ] **Step 2: `buildCreatePayload`** — ramo custom:

```tsx
    if (formData.provider === 'custom') {
      return {
        ...payload,
        custom_base_url: (formData.custom_base_url ?? '').trim(),
        custom_api_key: typedToken,
        custom_api_style: formData.custom_api_style ?? 'responses',
      }
    }
```

- [ ] **Step 3: Rodar a verificação** (`Verify`).

---

## Phase 6: Nível 6 do grafo de dependências (Tasks 6, 12, 15, 44)

> **Execution:** non-blocking — level 6 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 4 tasks, one subagent each, dispatched as they become available.

### Task 6: Campos transitórios de snapshot/presença no domínio

**Depends on:** [5]

**Files:**
- Modify: `internal/domain/entity/bot.go` — logo após `CustomAPIStyle` em `BotConfig`.

**Verify:** `go test ./internal/domain/entity/ -run TestBotConfig_CustomAPIStyleTransientFields -count=1` — PASS (Task 5). `go test ./internal/domain/entity/ -count=1` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: teste da Task 5.
- Produces (Tasks 18-23, 26-27 consomem): os campos transitórios da Task 5.

- [ ] **Step 1: Adicionar**:

```go
	// OriginalCustomAPIStyle carries the previously stored custom_api_style
	// into BotRepository.Update so the UPDATE can reject a stale edit
	// atomically (same guard pattern as OriginalCustomBaseURL). The Set flag
	// distinguishes "snapshot supplied, stored style was empty" from "no
	// snapshot". Never serialized.
	OriginalCustomAPIStyle    string `json:"-"`
	OriginalCustomAPIStyleSet bool   `json:"-"`
	// OriginalProvider carries the previously stored provider into
	// BotRepository.Update so the UPDATE can reject a stale edit atomically
	// (e.g. a stale PUT /config restoring the old provider after a concurrent
	// conversion while URL and style stayed dormant). The Set flag
	// distinguishes "snapshot supplied" from "no snapshot". Never serialized.
	OriginalProvider    string `json:"-"`
	OriginalProviderSet bool   `json:"-"`
	// CustomAPIStyleSet marks that an UpdateConfig request carried the
	// custom_api_style key (even with the same stored value or empty), so the
	// custom-only guard can reject explicit presence on non-custom bots.
	// Never serialized.
	CustomAPIStyleSet bool `json:"-"`
	// OriginalCustomAPIKeyRevision carries the previously stored
	// custom_api_key_revision into BotRepository.Update so the UPDATE can
	// reject a save that assumes a credential another session already
	// replaced (the probe tested the old token, never the new one). The Set
	// flag distinguishes "snapshot supplied" from "no snapshot". Never
	// serialized.
	OriginalCustomAPIKeyRevision    int  `json:"-"`
	OriginalCustomAPIKeyRevisionSet bool `json:"-"`
```

- [ ] **Step 2: Rodar a verificação** (`Verify`).

---

### Task 12: Testes do provider OpenAI (roteamento, clamp mínimo 16, falhas) — vermelho

**Depends on:** [4, 11]

**Files:**
- Create: `internal/adapters/ai/openai/custom_responses_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/adapters/ai/openai/ -run 'TestProvider_Complete_Custom' -count=1` — **Expected: FAIL** (compilação: `ProviderConfig.CustomAPIStyle` indefinido). Task 13 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.CustomAPIStyleResponses`/`ChatCompletions` (Task 4); `ResponsesRequest`/`CreateResponse` (Task 11); `service.CompletionRequest`/`CompletionResponse`.
- Produces (Task 13): `ProviderConfig.CustomAPIStyle string`; `Complete` em responses usa `/responses` com `{model, input, max_output_tokens}` **clampado para min 16** quando `MaxTokens < 16` (ex.: 8 → 16; 64 → 64; 0 → default 1024); chat (`""`/`chat_completions`) continua em `/chat/completions` com `max_tokens` do bot intacto (8 → 8); erros do client (`failed`/`error` em 200, corpo inválido, chaves duplicadas, token fragmentado) propagam como `"OpenAI completion failed: ..."`; `incomplete` válido → `FinishReason: "length"`.

- [ ] **Step 1: Criar o teste**:

```go
package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProvider_Complete_CustomResponsesStyle(t *testing.T) {
	var mu sync.Mutex
	var gotPath string
	var gotBody ResponsesRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ResponsesRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		mu.Lock()
		gotPath = r.URL.Path
		gotBody = req
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"resp_1","model":"modelo-1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":3,"output_tokens":1,"total_tokens":4}}`))
	}))
	defer srv.Close()

	p := NewProvider(&ProviderConfig{
		APIKey: "sk-custom-key", BaseURL: srv.URL + "/v1/", CustomEndpoint: true, AllowLocalEndpoints: true,
		CustomAPIStyle: entity.CustomAPIStyleResponses,
	})
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", SystemPrompt: "sys",
		Messages: []service.Message{{Role: "user", Content: "hi"}}, MaxTokens: 32,
	})
	require.NoError(t, err)
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "/v1/responses", gotPath)
	assert.Equal(t, "modelo-1", gotBody.Model)
	assert.Equal(t, 32, gotBody.MaxOutputTokens)
	require.Len(t, gotBody.Input, 2)
	assert.Equal(t, ChatMessage{Role: "system", Content: "sys"}, gotBody.Input[0])
	assert.Equal(t, ChatMessage{Role: "user", Content: "hi"}, gotBody.Input[1])
	assert.Equal(t, "ok", resp.Content)
	assert.Equal(t, "modelo-1", resp.Model)
	assert.Equal(t, 4, resp.TokensUsed)
	assert.Equal(t, 3, resp.PromptTokens)
	assert.Equal(t, 1, resp.CompTokens)
	assert.Equal(t, "stop", resp.FinishReason)
}

func TestProvider_Complete_CustomResponsesClampsMinOutputTokens(t *testing.T) {
	cases := []struct{ maxTokens, wantMaxOutput int }{
		{8, 16},
		{16, 16},
		{64, 64},
		{0, 1024},
	}
	for _, tc := range cases {
		var mu sync.Mutex
		var gotBody ResponsesRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req ResponsesRequest
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			mu.Lock()
			gotBody = req
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"modelo-1","status":"completed","output_text":"ok"}`))
		}))
		p := NewProvider(&ProviderConfig{
			APIKey: "sk-custom-key", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
			CustomAPIStyle: entity.CustomAPIStyleResponses,
		})
		_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1", MaxTokens: tc.maxTokens})
		require.NoError(t, err)
		mu.Lock()
		assert.Equal(t, tc.wantMaxOutput, gotBody.MaxOutputTokens, "MaxTokens=%d", tc.maxTokens)
		mu.Unlock()
		srv.Close()
	}
}

func TestProvider_Complete_CustomChatKeepsSmallMaxTokens(t *testing.T) {
	for _, style := range []string{"", entity.CustomAPIStyleChatCompletions} {
		t.Run("style="+style, func(t *testing.T) {
			var mu sync.Mutex
			var gotPath string
			var gotBody ChatCompletionRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req ChatCompletionRequest
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				mu.Lock()
				gotPath = r.URL.Path
				gotBody = req
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`))
			}))
			p := NewProvider(&ProviderConfig{
				APIKey: "sk-custom-key", BaseURL: srv.URL + "/v1", CustomEndpoint: true, AllowLocalEndpoints: true,
				CustomAPIStyle: style,
			})
			resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1", MaxTokens: 8})
			require.NoError(t, err)
			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, "/v1/chat/completions", gotPath)
			assert.Equal(t, 8, gotBody.MaxTokens, "Chat Completions must keep the configured max_tokens")
			assert.Equal(t, "ok", resp.Content)
		})
	}
}

func TestProvider_Complete_CustomResponsesIncompleteMapsToLength(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"modelo-1","status":"incomplete","output_text":"parcial"}`))
	}))
	defer srv.Close()
	p := NewProvider(&ProviderConfig{
		APIKey: "sk-custom-key", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
		CustomAPIStyle: entity.CustomAPIStyleResponses,
	})
	resp, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
	require.NoError(t, err)
	assert.Equal(t, "parcial", resp.Content)
	assert.Equal(t, "length", resp.FinishReason)
}

func TestProvider_Complete_CustomResponsesHTTP200FailuresPropagate(t *testing.T) {
	cases := []struct {
		name, body, wantErr string
	}{
		{"failed status", `{"status":"failed","output_text":"x"}`, "OpenAI completion failed: custom OpenAI response failed"},
		{"in-band error", `{"error":{"message":"boom"}}`, "OpenAI completion failed: custom OpenAI response failed"},
		{"empty body", `{}`, "OpenAI completion failed: invalid custom OpenAI response"},
		{"duplicate keys", `{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`, "OpenAI completion failed: invalid custom OpenAI response"},
		{"split token", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`, "OpenAI completion failed: custom OpenAI response contains a credential"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			p := NewProvider(&ProviderConfig{
				APIKey: "sk-test-key", BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
				CustomAPIStyle: entity.CustomAPIStyleResponses,
			})
			_, err := p.Complete(context.Background(), &service.CompletionRequest{Model: "modelo-1"})
			require.EqualError(t, err, tc.wantErr)
		})
	}
}

func TestProvider_Complete_CustomResponsesErrorSanitized(t *testing.T) {
	const secret = "sk-upstream-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: ` + secret + `"}}`))
	}))
	defer srv.Close()
	p := NewProvider(&ProviderConfig{
		APIKey: secret, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
		CustomAPIStyle: entity.CustomAPIStyleResponses,
	})
	_, err := p.Complete(context.Background(), &service.CompletionRequest{
		Model: "modelo-1", Messages: []service.Message{{Role: "user", Content: "hi"}},
	})
	require.EqualError(t, err, "OpenAI completion failed: API error (401)")
	assert.NotContains(t, err.Error(), secret)
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL por compilação).

---

### Task 15: Service — inputs e persistência/validação do estilo

**Depends on:** [4, 14]

**Files:**
- Modify: `internal/application/service/bot.go` — `CreateBotInput` (l.20-36), `UpdateBotInput` (l.39-63), `Create` (l.136-148), `Update` (l.211-213), `validateCustomBotConfig` (l.1165-1176).

**Verify:** `go test ./internal/application/service/ -run TestBotService_CustomAPIStylePersistence -count=1` — PASS (Task 14). `go test ./internal/application/service/ -count=1` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.ValidCustomAPIStyle` (Task 4); testes da Task 14.
- Produces (Tasks 16-19 consomem): `CreateBotInput.CustomAPIStyle string`; `UpdateBotInput.CustomAPIStyle *string`; `UpdateBotInput.CustomAPIKeyRevision *int` (eco da revisão da credencial salva carregada com o bot; presença custom-only, Task 17); Create grava `bot.Config.CustomAPIStyle = input.CustomAPIStyle` e inicia `bot.Config.CustomAPIKeyRevision = 1` quando `input.CustomAPIKey != ""`; Update aplica `*input.CustomAPIStyle` quando não-nil; `validateCustomBotConfig` (somente custom) valida `entity.ValidCustomAPIStyle` → 400 `"invalid custom_api_style: must be chat_completions or responses"`.

- [ ] **Step 1:** Em `CreateBotInput`, adicionar após `CustomAPIKey`: `CustomAPIStyle string // "chat_completions" | "responses"; empty = legacy chat_completions`; em `UpdateBotInput`, após `CustomBaseURL`: `CustomAPIStyle *string` e `CustomAPIKeyRevision *int`.
- [ ] **Step 2:** Em `Create`, após `bot.Config.CustomAPIKey = input.CustomAPIKey`: `bot.Config.CustomAPIStyle = input.CustomAPIStyle` e, quando `input.CustomAPIKey != ""`, `bot.Config.CustomAPIKeyRevision = 1` (contador não-secreto da credencial armazenada; o SQL da Task 23 incrementa nas atualizações).
- [ ] **Step 3:** Em `Update`, após `if input.CustomBaseURL != nil { ... }`:

```go
	if input.CustomAPIStyle != nil {
		bot.Config.CustomAPIStyle = *input.CustomAPIStyle
	}
```

- [ ] **Step 4:** Em `validateCustomBotConfig`, após a checagem de `NormalizeBaseURL`:

```go
	if !entity.ValidCustomAPIStyle(bot.Config.CustomAPIStyle) {
		return errors.New(errors.ErrCodeBadRequest, "invalid custom_api_style: must be chat_completions or responses")
	}
```

- [ ] **Step 5: Rodar a verificação** (`Verify`).

---

### Task 44: Edição — campo, validação obrigatória vinculada ao probe, bot_id e `api_style` (parte 1)

**Depends on:** [36, 40, 41, 42, 43]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` — imports (l.25-26 e tipos l.58-72), realocar `const [config, setConfig]` (l.362 → após `modelsRequestRef`, l.243), estados/derivações (l.243-327), efeito de auto-load (l.335-359), `clearDiscovery` (l.247-253), `resetModelDraft` (l.377-386), guarda de `handleSave` (l.484), `handleValidate` (l.526-566), botão Testar bot (l.658) e Salvar (l.674), `onValueChange` do provedor (l.742-752), JSX entre o select de provedor (l.765) e o `div space-y-4` (l.767). Depende das Tasks 42/43 apenas para serializar as execuções Playwright que compartilham o `webServer` na porta 3000 (`playwright.config.ts:20–24`); a página de criação não é consumida por este arquivo.

**Verify:** em `web/admin`: `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` — PASS (`canSaveModel` declarado antes de `canSave`); `npx playwright test e2e/bots-custom.spec.ts --grep "changed API style stays|saved Responses bot loads|rejects URLs the backend refuses|reconverts an existing custom bot restoring|blocks save after 400|re-blocks save|empty list validation keeps bot_id"` — PASS (502, reconversão com rascunho divergente, URL inválida, 400, edição após validar, fallback e Test Bot). Reservar os testes que exigem eco no PUT, inclusive reconversão com save e conflito 409, para a Task 45.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `CustomApiStyleField` (Task 41); `CustomAPIStyle`/`BotConfig.custom_api_style` (Task 36); e2e (Task 40).
- Ordem das derivações: `styleNeedsValidation` após `activeModel`; `canSave` imediatamente após o `canSaveModel` existente.
- Produces (Task 45 e Task 40 consomem): `pendingStyleValidation: boolean` e `validatedProbeKey: string | null`; `savedCustomApiStyle` (legado → `chat_completions`), `hasSavedCustomApiStyle`, `savedCustomApiKeyRevision` (revisão da credencial salva, `0` quando ausente) e `activeCustomApiStyle`. `currentProbeKey` e `savedProbeKey` serializam URL normalizada (ou o valor bruto para URL inválida), token digitado, modo tokenless, padrão e — em modo manter-credencial-salva (sem token digitado nem tokenless) — a revisão da credencial salva; no salvo, token vazio + `false` + revisão carregada significa manter a credencial persistida. Em custom, `styleNeedsValidation` exige igualdade entre a chave sondada e a atual se `pendingStyleValidation` ou se a chave atual difere da salva. `canSaveModel = validModel && !missingCredential` (inalterado, gate de Testar bot) e `canSave = canSaveModel && !styleNeedsValidation` (somente Salvar/`handleSave`).
- `pendingStyleValidation` vira `true` na troca de padrão, na conversão/reconversão envolvendo `custom` e no sucesso de [Validar] custom (mesmo sem troca de estilo/provedor). `validatedProbeKey` é zerado em `clearDiscovery` (URL/token/tokenless/provedor/padrão) e no `catch`; somente [Validar] custom bem-sucedido grava a chave do pedido. `resetModelDraft` zera ambos. Ao voltar para custom, descartar o rascunho de estilo e pular o auto-load; campo renderizado abaixo do Provedor com `legacyNote={!hasSavedCustomApiStyle}`. [Validar] custom envia `base_url`, `api_style = activeCustomApiStyle` e `bot_id = botId` sempre, mais `api_key` ou `tokenless: true` quando aplicável.

- [ ] **Step 1: Imports** e **mover o estado `config`** para logo após `modelsRequestRef`; adicionar `const [pendingStyleValidation, setPendingStyleValidation] = useState(false)` e `const [validatedProbeKey, setValidatedProbeKey] = useState<string | null>(null)`.

- [ ] **Step 2: Derivações** após `activeModel` (l.290), movendo `savedCustomBaseUrlRaw` e `savedCustomBaseUrl` da l.367–368 para cá (continuam disponíveis em `handleSave`):

```tsx
  const savedCustomApiStyle: CustomAPIStyle =
    bot?.config?.custom_api_style === 'responses' ? 'responses' : 'chat_completions'
  const hasSavedCustomApiStyle = Boolean(bot?.config?.custom_api_style)
  // Non-secret counter of the stored credential, loaded with the bot. Echoed
  // on save (Task 45) and bound into the probe key below so a cross-session
  // token replacement cannot ride an old probe success.
  const savedCustomApiKeyRevision = bot?.config?.custom_api_key_revision ?? 0
  const activeCustomApiStyle: CustomAPIStyle = config.custom_api_style ?? savedCustomApiStyle
  const savedCustomBaseUrlRaw = bot?.config?.custom_base_url ?? ''
  const savedCustomBaseUrl = normalizeBaseUrl(savedCustomBaseUrlRaw)
  const currentCustomBaseUrlRaw = (config.custom_base_url ?? savedCustomBaseUrlRaw).trim()
  // An unprobed draft may keep the persisted model and credential, but not
  // silently move them to a different destination. In keep-stored mode the
  // key also carries the loaded credential revision; a typed token or
  // tokenless is its own credential and needs no revision binding.
  const savedProbeKey = JSON.stringify([
    savedCustomBaseUrl || savedCustomBaseUrlRaw.trim(), '', false, savedCustomApiStyle,
    savedCustomApiKeyRevision,
  ])
  const currentProbeKey = JSON.stringify([
    normalizeBaseUrl(currentCustomBaseUrlRaw) || currentCustomBaseUrlRaw,
    token.trim(),
    customTokenless,
    activeCustomApiStyle,
    token.trim() === '' && !customTokenless ? savedCustomApiKeyRevision : 0,
  ])
  const styleNeedsValidation =
    activeProvider === 'custom' &&
    (pendingStyleValidation || currentProbeKey !== savedProbeKey) &&
    validatedProbeKey !== currentProbeKey
```

- [ ] **Step 2b: Salvar × Testar bot** — declarar `canSave` imediatamente após o `canSaveModel` existente (l.327), sem alterar sua expressão:

```tsx
  const canSaveModel = validModel && !missingCredential
  // Validation gating blocks saving only; Test Bot tests the persisted bot.
  const canSave = canSaveModel && !styleNeedsValidation
```

  Manter o botão Testar bot (l.658) com `disabled={!canSaveModel}`. Usar `canSave` apenas no botão Salvar (l.674), com `disabled={!hasChanges || !canSave || updateConfigMutation.isPending}`, e na guarda de `handleSave` (l.484), com `if (!bot || !canSave) return`.

- [ ] **Step 3: `clearDiscovery` e `resetModelDraft`** — `clearDiscovery` (l.247-253) ganha `setValidatedProbeKey(null)` após `setSelectedModel(null)`; `resetModelDraft` ganha `setPendingStyleValidation(false)` e `setValidatedProbeKey(null)`.

- [ ] **Step 3b: Efeito de auto-load** (l.335-359) — logo após `if (!loadedBotId) return`, adicionar a guarda:

```tsx
    // No automatic [Validar] when converting or reconverting to custom: the
    // user must click [Validar] explicitly for the displayed style.
    if (activeProvider === 'custom' && selectedProvider === 'custom') {
      modelsRequestRef.current += 1
      setModels([])
      setModelsLoading(false)
      return
    }
```

- [ ] **Step 4: `onValueChange` do provedor** — antes de `setSelectedProvider(value)` adicionar (ao voltar/converter para `custom`, descartar o rascunho divergente de `custom_api_style` para exibir o estilo salvo/dormente):

```tsx
                      if (value === 'custom' || activeProvider === 'custom') {
                        setPendingStyleValidation(true)
                        setValidatedProbeKey(null)
                      }
                      if (value === 'custom') {
                        // Returning to custom restores the saved style instead of
                        // keeping an abandoned unsaved draft.
                        setConfig((prev) => {
                          if (prev.custom_api_style === undefined) return prev
                          const next = { ...prev }
                          delete next.custom_api_style
                          return next
                        })
                      }
```

- [ ] **Step 5: Renderizar o campo** após o select de provedor:

```tsx
                {activeProvider === 'custom' && (
                  <CustomApiStyleField
                    value={activeCustomApiStyle}
                    legacyNote={!hasSavedCustomApiStyle}
                    onChange={(style) => {
                      clearDiscovery()
                      setConfig({ ...config, custom_api_style: style })
                      setPendingStyleValidation(true)
                      setValidatedProbeKey(null)
                      setHasChanges(true)
                    }}
                  />
                )}
```

- [ ] **Step 6: `handleValidate`** — corpo custom passa a enviar sempre `bot_id` (também com token digitado/tokenless) para habilitar o fallback de modelo salvo no backend; no sucesso marca a chave sondada e ativa `pendingStyleValidation` (também sem troca prévia de estilo/provedor) e no catch invalida:

```tsx
    if (activeProvider === 'custom') {
      body.base_url = currentCustomBaseUrlRaw
      body.api_style = activeCustomApiStyle
      body.bot_id = botId
      if (typedToken) body.api_key = typedToken
      else if (customTokenless) body.tokenless = true
    } else if (typedToken) {
```

  no `try`, após o guard de `requestId` e `setSelectedModel` (a chave vem do render que disparou o pedido, não de um rascunho posterior):

```tsx
      if (activeProvider === 'custom') {
        setPendingStyleValidation(true)
        setValidatedProbeKey(currentProbeKey)
      }
```

  no `catch`, após `setSelectedModel(null)`: `setValidatedProbeKey(null)` (`pendingStyleValidation` não é zerado pela falha da sonda; `resetModelDraft` o zera).

- [ ] **Step 7: Rodar a verificação** (`Verify`).

---

## Phase 7: Nível 7 do grafo de dependências (Tasks 13, 16, 22, 45)

> **Execution:** non-blocking — level 7 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 4 tasks, one subagent each, dispatched as they become available.

### Task 13: Provider OpenAI — roteamento `/responses` com clamp mínimo 16

**Depends on:** [4, 11, 12]

**Files:**
- Modify: `internal/adapters/ai/openai/provider.go` — `Provider` (l.20-24), `ProviderConfig` (l.27-37), `NewProvider` (l.40-66), `Complete` (l.137-206).

**Verify:** `go test ./internal/adapters/ai/openai/ -run 'TestProvider_Complete_Custom' -count=1` — PASS (Task 12). `go test ./internal/adapters/ai/openai/ -count=1` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.CustomAPIStyleResponses` (Task 4); `custombody.ResponsesMinOutputTokens` (Task 8); `CreateResponse`/`ResponsesRequest` (Task 11); testes da Task 12.
- Produces (Tasks 24/25 consomem): `ProviderConfig.CustomAPIStyle`; `Provider.customAPIStyle`; `Complete` em responses com `maxOutputTokens := maxTokens; if maxOutputTokens < custombody.ResponsesMinOutputTokens { maxOutputTokens = custombody.ResponsesMinOutputTokens }`; resto inalterado.

- [ ] **Step 1: Adicionar campos** (`customAPIStyle` em `Provider`, `CustomAPIStyle` em `ProviderConfig` com godoc "Only meaningful with CustomEndpoint") e `customAPIStyle: config.CustomAPIStyle` no retorno de `NewProvider`; importar `custombody`.

- [ ] **Step 2: Ramo responses no `Complete`** logo após `temperature`:

```go
	// Custom Responses API: same completion contract, different endpoint/body.
	// The Responses API rejects max_output_tokens below 16 (the same limit the
	// [Validar] probe uses); clamp only here so Chat Completions keeps the
	// configured max_tokens untouched.
	if p.client.customEndpoint && p.customAPIStyle == entity.CustomAPIStyleResponses {
		maxOutputTokens := maxTokens
		if maxOutputTokens < custombody.ResponsesMinOutputTokens {
			maxOutputTokens = custombody.ResponsesMinOutputTokens
		}
		resp, err := p.client.CreateResponse(ctx, &ResponsesRequest{
			Model:           model,
			Input:           messages,
			MaxOutputTokens: maxOutputTokens,
		})
		if err != nil {
			return nil, fmt.Errorf("OpenAI completion failed: %w", err)
		}
		tokensUsed := resp.Usage.TotalTokens
		if tokensUsed == 0 {
			tokensUsed = resp.Usage.InputTokens + resp.Usage.OutputTokens
		}
		finishReason := "stop"
		if resp.Status == "incomplete" {
			finishReason = "length"
		}
		return &service.CompletionResponse{
			Content:      resp.Text(),
			Model:        resp.Model,
			TokensUsed:   tokensUsed,
			PromptTokens: resp.Usage.InputTokens,
			CompTokens:   resp.Usage.OutputTokens,
			FinishReason: finishReason,
			LatencyMs:    time.Since(startTime).Milliseconds(),
		}, nil
	}
```

- [ ] **Step 3: Rodar a verificação** (`Verify`).

---

### Task 16: Testes custom-only de Create/Update — vermelho

**Depends on:** [15]

**Files:**
- Create: `internal/application/service/custom_api_style_guard_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/application/service/ -run TestBotService_CustomAPIStyleGuards -count=1` — **Expected: FAIL** (Create/Update não rejeitam estilo em não-custom; os guards de `custom_api_key_revision` também não existem). Task 17 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `CreateBotInput`/`UpdateBotInput` (Task 15); `envCredFactory` existente.
- Produces (Task 17): Create com provedor não-custom e estilo não vazio → validação 400 `"custom_api_style is only supported by the custom provider"`; Update com provedor resultante não-custom e `CustomAPIStyle != nil` (presente, inclusive vazio) → 400; Update custom→outro provedor sem estilo preserva o valor dormente; Update com `CustomAPIKeyRevision != nil` em bot não-custom → 400 `"custom_api_key_revision is only supported by the custom provider"`; Update com `CustomAPIKeyRevision != nil` junto de token novo (`CustomAPIKey` não vazio/não redigido) ou `Tokenless` → 400 `"custom_api_key_revision is only valid when preserving the stored credential"`; omissão do campo é sempre aceita (sem guarda).

- [ ] **Step 1: Criar o teste**:

```go
package service

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotService_CustomAPIStyleGuards(t *testing.T) {
	ctx := context.Background()

	t.Run("create rejects non-empty style for non-custom provider", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		_, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "OpenAI Bot", Type: entity.BotTypeAI,
			Provider: entity.AIProviderOpenAI, Model: "gpt-4",
			CustomAPIStyle: entity.CustomAPIStyleResponses,
		})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_style is only supported by the custom provider", appErr.Message)
		assert.Empty(t, botRepo.Bots)
	})

	t.Run("update rejects style when switching away from custom", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		botRepo.Bots["bot-1"] = bot

		openai := entity.AIProviderOpenAI
		style := entity.CustomAPIStyleResponses
		_, err := svc.Update(ctx, "bot-1", &UpdateBotInput{Provider: &openai, CustomAPIStyle: &style})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_style is only supported by the custom provider", appErr.Message)
		assert.Equal(t, entity.AIProviderCustom, botRepo.Bots["bot-1"].Provider)
	})

	t.Run("update rejects explicit empty style for non-custom provider", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		botRepo.Bots["bot-1"] = bot
		empty := ""
		_, err := svc.Update(ctx, "bot-1", &UpdateBotInput{CustomAPIStyle: &empty})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
	})

	t.Run("update away from custom without style keeps dormant style", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
		botRepo.Bots["bot-1"] = bot

		openai := entity.AIProviderOpenAI
		updated, err := svc.Update(ctx, "bot-1", &UpdateBotInput{Provider: &openai})
		require.NoError(t, err)
		assert.Equal(t, entity.AIProviderOpenAI, updated.Provider)
		assert.Equal(t, entity.CustomAPIStyleResponses, updated.Config.CustomAPIStyle)
	})

	t.Run("update rejects credential revision on non-custom bot", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-2"
		botRepo.Bots["bot-2"] = bot

		rev := 3
		_, err := svc.Update(ctx, "bot-2", &UpdateBotInput{CustomAPIKeyRevision: &rev})
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_key_revision is only supported by the custom provider", appErr.Message)
	})

	t.Run("update rejects credential revision with new token or tokenless", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-3"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKeyRevision = 2
		botRepo.Bots["bot-3"] = bot

		rev, newKey := 2, "nk-new-token-9"
		_, err := svc.Update(ctx, "bot-3", &UpdateBotInput{CustomAPIKey: &newKey, CustomAPIKeyRevision: &rev})
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_key_revision is only valid when preserving the stored credential", appErr.Message)

		_, err = svc.Update(ctx, "bot-3", &UpdateBotInput{Tokenless: true, CustomAPIKeyRevision: &rev})
		require.Error(t, err)
		appErr = apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_key_revision is only valid when preserving the stored credential", appErr.Message)
	})
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL runtime nas asserções de 400).

---

### Task 22: Teste de integração da guarda SQL de estilo e provedor — vermelho

**Depends on:** [6]

**Files:**
- Create: `internal/infrastructure/database/bot_custom_api_style_guard_integration_test.go` — único arquivo desta task.

**Verify:** (com Postgres de teste, mesmas envs do job `migrations` do CI: `LINKTOR_DATABASE_HOST/PORT/USER/PASSWORD/DATABASE`)
`go test -tags=integration ./internal/infrastructure/database/ -run TestBotRepository_Update_CustomAPIStyleSnapshotGuard -count=1` — **Expected: FAIL** (o UPDATE atual não guarda `custom_api_style`, `provider` nem a revisão da credencial: o escritor obsoleto sobrescreve `responses` por `chat_completions`, um `PUT /config` obsoleto restaura o provedor antigo após conversão concorrente e um save com revisão obsoleta aplicaria por cima do token trocado, sem erro). Task 23 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: helpers `testDBConfig`, `seedTenant` existentes nos testes de integração do pacote `database`.
- Produces (Task 23): guarda atômica comparando `COALESCE(b.config ->> 'custom_api_style','')` com o snapshot de estilo, `b.provider` com o snapshot de provedor e `COALESCE(b.config ->> 'custom_api_key_revision','0')::int` com o snapshot de revisão da credencial (somente em modo preservação); divergência → `ErrCodeConflict` e nada é escrito.

- [ ] **Step 1: Criar o teste**:

```go
//go:build integration

package database

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotRepository_Update_CustomAPIStyleSnapshotGuard(t *testing.T) {
	ctx := context.Background()
	db, err := NewPostgresDB(testDBConfig(t))
	require.NoError(t, err)
	defer db.Close()
	require.NoError(t, db.RunMigrations(ctx))

	repo := NewBotRepository(db, nil)
	tenantID := seedTenant(t, ctx, db)
	bot := &entity.Bot{
		ID: uuid.New().String(), TenantID: tenantID, Name: "bot-style-guard",
		Type: entity.BotTypeAI, Provider: entity.AIProviderCustom, Model: "modelo-1",
		Config: entity.BotConfig{CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIStyle: entity.CustomAPIStyleResponses},
	}
	require.NoError(t, repo.Create(ctx, bot))

	// Stale writer: snapshot carries the legacy style while the row already
	// has "responses"; the UPDATE must match no row (conflict) and must not
	// restore the old style.
	stale := *bot
	stale.Config.CustomAPIStyle = entity.CustomAPIStyleChatCompletions
	stale.Config.OriginalCustomAPIStyle = ""
	stale.Config.OriginalCustomAPIStyleSet = true
	err = repo.Update(ctx, &stale)
	require.Error(t, err)
	appErr := apperrors.GetAppError(err)
	require.NotNil(t, appErr)
	assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)

	stored, err := repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle)

	// Fresh snapshot matches: the style update succeeds.
	fresh := *stored
	fresh.Config.CustomAPIStyle = entity.CustomAPIStyleChatCompletions
	fresh.Config.OriginalCustomAPIStyle = entity.CustomAPIStyleResponses
	fresh.Config.OriginalCustomAPIStyleSet = true
	require.NoError(t, repo.Update(ctx, &fresh))

	stored, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, entity.CustomAPIStyleChatCompletions, stored.Config.CustomAPIStyle)

	// Provider guard: a concurrent conversion (custom -> openai) leaves the
	// URL and dormant style unchanged, so only the provider snapshot catches a
	// stale PUT /config that would otherwise restore the old provider.
	staleBeforeConversion := *stored
	converted := *stored
	converted.Provider = entity.AIProviderOpenAI
	converted.Config.OriginalProvider = string(entity.AIProviderCustom)
	converted.Config.OriginalProviderSet = true
	require.NoError(t, repo.Update(ctx, &converted))

	stored, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	require.Equal(t, entity.AIProviderOpenAI, stored.Provider)
	require.Equal(t, entity.CustomAPIStyleChatCompletions, stored.Config.CustomAPIStyle)

	staleProvider := staleBeforeConversion
	staleProvider.Config.OriginalProvider = string(entity.AIProviderCustom)
	staleProvider.Config.OriginalProviderSet = true
	staleProvider.Config.OriginalCustomAPIStyle = entity.CustomAPIStyleChatCompletions
	staleProvider.Config.OriginalCustomAPIStyleSet = true
	staleProvider.Config.OriginalCustomBaseURL = "https://api.exemplo.com/v1"
	staleProvider.Config.OriginalCustomBaseURLSet = true
	staleProvider.Model = "modelo-obsoleto"
	err = repo.Update(ctx, &staleProvider)
	require.Error(t, err)
	appErr = apperrors.GetAppError(err)
	require.NotNil(t, appErr)
	assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)

	stored, err = repo.FindByID(ctx, bot.ID)
	require.NoError(t, err)
	assert.Equal(t, entity.AIProviderOpenAI, stored.Provider, "conversion must not be reverted")
	assert.Equal(t, "modelo-1", stored.Model, "stale write must not apply")

	// Only Create supplies an absolute revision. Both writers read revision 1.
	revBot := &entity.Bot{
		ID: uuid.New().String(), TenantID: tenantID, Name: "bot-revision-guard",
		Type: entity.BotTypeAI, Provider: entity.AIProviderCustom, Model: "modelo-1",
		Config: entity.BotConfig{
			CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIKey: "sk-token-1",
			CustomAPIStyle: entity.CustomAPIStyleResponses, CustomAPIKeyRevision: 1,
		},
	}
	require.NoError(t, repo.Create(ctx, revBot))
	storedRev, err := repo.FindByID(ctx, revBot.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, storedRev.Config.CustomAPIKeyRevision)

	second := *storedRev
	replaced := *storedRev
	replaced.Config.CustomAPIKey = "sk-token-2"
	replaced.Config.OriginalCustomAPIStyle = storedRev.Config.CustomAPIStyle
	replaced.Config.OriginalCustomAPIStyleSet = true
	replaced.Config.OriginalProvider = string(storedRev.Provider)
	replaced.Config.OriginalProviderSet = true
	require.NoError(t, repo.Update(ctx, &replaced))
	require.Equal(t, 2, replaced.Config.CustomAPIKeyRevision)
	storedRev, err = repo.FindByID(ctx, revBot.ID)
	require.NoError(t, err)
	require.Equal(t, 2, storedRev.Config.CustomAPIKeyRevision)
	require.Equal(t, "sk-token-2", storedRev.Config.CustomAPIKey)

	// The probe observed token 2. The second writer still has snapshot 1.
	staleRev := *storedRev
	second.Config.CustomAPIKey = "sk-token-3"
	require.NoError(t, repo.Update(ctx, &second))
	require.Equal(t, 3, second.Config.CustomAPIKeyRevision)
	staleRev.Model = "modelo-obsoleto"
	staleRev.Config.CustomAPIKey = "" // preserve mode
	staleRev.Config.OriginalCustomAPIKeyRevision = storedRev.Config.CustomAPIKeyRevision
	staleRev.Config.OriginalCustomAPIKeyRevisionSet = true
	staleRev.Config.OriginalCustomAPIStyle = storedRev.Config.CustomAPIStyle
	staleRev.Config.OriginalCustomAPIStyleSet = true
	staleRev.Config.OriginalProvider = string(storedRev.Provider)
	staleRev.Config.OriginalProviderSet = true
	err = repo.Update(ctx, &staleRev)
	require.Error(t, err)
	appErr = apperrors.GetAppError(err)
	require.NotNil(t, appErr)
	assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)

	storedRev, err = repo.FindByID(ctx, revBot.ID)
	require.NoError(t, err)
	assert.Equal(t, "modelo-1", storedRev.Model, "stale write must not apply")
	require.Equal(t, 3, storedRev.Config.CustomAPIKeyRevision)
	require.Equal(t, "sk-token-3", storedRev.Config.CustomAPIKey)

	// Concurrent replacements must return distinct committed revisions.
	results := make(chan error, 2)
	start := make(chan struct{})
	writers := [2]entity.Bot{*storedRev, *storedRev}
	for i, key := range []string{"sk-token-A", "sk-token-B"} {
		writers[i].Config.CustomAPIKey = key
		go func(b *entity.Bot) {
			<-start
			results <- repo.Update(ctx, b)
		}(&writers[i])
	}
	close(start)
	errA, errB := <-results, <-results
	require.NoError(t, errA)
	require.NoError(t, errB)
	require.ElementsMatch(t, []int{4, 5}, []int{
		writers[0].Config.CustomAPIKeyRevision, writers[1].Config.CustomAPIKeyRevision,
	})
	winner := writers[0]
	if winner.Config.CustomAPIKeyRevision != 5 {
		winner = writers[1]
	}
	// Update without echo, UpdateConfig and AddEscalationRule all pass a
	// stale config through the same SQL, with no revision guard.
	staleRev.Config.OriginalCustomAPIKeyRevisionSet = false
	for _, mode := range []string{"update", "config", "rule"} {
		write := staleRev
		switch mode {
		case "update":
			write.Config.CustomAPIKey = entity.RedactedSecret
		case "config":
			write.Config.SystemPrompt = "config edit"
		case "rule":
			write.AddEscalationRule(entity.EscalationRule{})
		}
		require.NoError(t, repo.Update(ctx, &write))
		require.Equal(t, 5, write.Config.CustomAPIKeyRevision)
		current, err := repo.FindByID(ctx, write.ID)
		require.NoError(t, err)
		require.Equal(t, 5, current.Config.CustomAPIKeyRevision)
		require.Equal(t, winner.Config.CustomAPIKey, current.Config.CustomAPIKey)
	}
	// /config replacement and explicit tokenless, both from stale input.
	config := staleRev
	config.Config.CustomAPIKey = "sk-config-new"
	require.NoError(t, repo.Update(ctx, &config))
	require.Equal(t, 6, config.Config.CustomAPIKeyRevision)
	current, err := repo.FindByID(ctx, config.ID)
	require.NoError(t, err)
	require.Equal(t, "sk-config-new", current.Config.CustomAPIKey)
	require.Equal(t, 6, current.Config.CustomAPIKeyRevision)
	clear := staleRev
	clear.Config.ClearCustomAPIKey = true
	require.NoError(t, repo.Update(ctx, &clear))
	current, err = repo.FindByID(ctx, clear.ID)
	require.NoError(t, err)
	require.Empty(t, current.Config.CustomAPIKey)
	require.Equal(t, 7, current.Config.CustomAPIKeyRevision)
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL runtime).

---

### Task 45: Edição — salvar `custom_api_style` no primeiro `PUT /bots/:id` (parte 2)

**Depends on:** [44]

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` — `handleSave` (l.483-519): destructuring do config e `botPayload`.

**Verify:** em `web/admin`: `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` — PASS; `npx playwright test e2e/bots-custom.spec.ts --grep "edit detail"` — PASS (inclui `stale credential revision`: validar → 409 → reload → trocar estilo → validar novamente → salvar com revisão nova; inclui também conversão, reconversão e retry parcial com eco). O arquivo inteiro, incluindo `create dialog` da Task 43, roda no Checkpoint final.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: derivações e guarda `canSave` de `handleSave` da Task 44; e2e da Task 40.
- Produces: `handleSave` destrincha `custom_base_url` e `custom_api_style` do rascunho de config (o `configPayload` nunca leva `custom_api_style`); no ramo `activeProvider === 'custom'`, envia `botPayload.custom_api_style = activeCustomApiStyle` quando `bot.provider !== 'custom'` (conversão envia `chat_completions` no legado) ou `activeCustomApiStyle !== savedCustomApiStyle`; trocar para não-custom não envia nada. Em modo preservação (sem token digitado nem tokenless), envia `botPayload.custom_api_key_revision = savedCustomApiKeyRevision` (Task 44) para o backend recusar saves obsoletos com 409.

- [ ] **Step 1: Atualizar `handleSave`**:

```tsx
    const { custom_base_url, custom_api_style, ...generalConfig } = config
    const botPayload: UpdateBotInput = {}
    if (activeProvider !== bot.provider) botPayload.provider = activeProvider
    if (activeModel !== bot.model) botPayload.model = activeModel
    if (activeProvider === 'custom') {
      // Mesma URL validada/normalizada da descoberta; o backend rejeita a forma bruta.
      const baseUrl = normalizeBaseUrl(custom_base_url ?? '')
      if (baseUrl && baseUrl !== savedCustomBaseUrl) {
        botPayload.custom_base_url = baseUrl
      }
      // Style travels with the inference settings in the first PUT (never in
      // PUT /config). A conversation from a non-custom provider always writes
      // the effective style (chat_completions for a legacy bot).
      if (bot.provider !== 'custom' || activeCustomApiStyle !== savedCustomApiStyle) {
        botPayload.custom_api_style = activeCustomApiStyle
      }
      if (customTokenless) {
        botPayload.tokenless = true
      } else if (token.trim()) {
        botPayload.custom_api_key = token.trim()
      } else {
        // Preserve mode: echo the loaded credential revision so the backend
        // 409s if another session replaced the token since this page's read
        // (the old probe success never tested the new credential).
        botPayload.custom_api_key_revision = savedCustomApiKeyRevision
      }
    } else if (clearProviderToken) {
```

(o restante de `handleSave` permanece: `configPayload` a partir de `generalConfig`/`escalation_rules`).

- [ ] **Step 2: Rodar a verificação** (`Verify`).

---

## Phase 8: Nível 8 do grafo de dependências (Tasks 17, 23, 24)

> **Execution:** non-blocking — level 8 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 17: Service — guards custom-only de Create/Update

**Depends on:** [15, 16]

**Files:**
- Modify: `internal/application/service/bot.go` — `Create` (guarda + assign condicional) e `Update` (guarda após provider + assign condicional).

**Verify:** `go test ./internal/application/service/ -run TestBotService_CustomAPIStyleGuards -count=1` — PASS (Task 16). `go test ./internal/application/service/ -count=1` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: testes da Task 16.
- Produces: Create guard logo após `validateModel(input.Model)`:

```go
	if input.Provider != entity.AIProviderCustom && input.CustomAPIStyle != "" {
		return nil, errors.New(errors.ErrCodeBadRequest, "custom_api_style is only supported by the custom provider")
	}
```

  e assign somente para custom (`if input.Provider == entity.AIProviderCustom { bot.Config.CustomAPIStyle = input.CustomAPIStyle }`); Update guard logo após `if input.Provider != nil { ... }`:

```go
	if bot.Provider != entity.AIProviderCustom && input.CustomAPIStyle != nil {
		return nil, errors.New(errors.ErrCodeBadRequest, "custom_api_style is only supported by the custom provider")
	}
	if bot.Provider == entity.AIProviderCustom && input.CustomAPIStyle != nil {
		bot.Config.CustomAPIStyle = *input.CustomAPIStyle
	}
	// custom_api_key_revision echoes the loaded credential revision so the
	// service can 409 a save whose probe assumed a credential another session
	// already replaced. Presence is custom-only and only meaningful while
	// preserving the stored credential.
	if bot.Provider != entity.AIProviderCustom && input.CustomAPIKeyRevision != nil {
		return nil, errors.New(errors.ErrCodeBadRequest, "custom_api_key_revision is only supported by the custom provider")
	}
	newStoredKey := input.CustomAPIKey != nil && *input.CustomAPIKey != "" && *input.CustomAPIKey != entity.RedactedSecret
	if input.CustomAPIKeyRevision != nil && (newStoredKey || input.Tokenless) {
		return nil, errors.New(errors.ErrCodeBadRequest, "custom_api_key_revision is only valid when preserving the stored credential")
	}
```

- [ ] **Step 1: Aplicar os guards/assigns** acima em `Create` e `Update`.
- [ ] **Step 2: Rodar a verificação** (`Verify`).

---

### Task 23: `BotRepository.Update` — guarda SQL de `custom_api_style` e provedor

**Depends on:** [6, 22]

**Files:**
- Modify: `internal/infrastructure/database/bot_repo.go` — `Update` (l.192-345): cálculo de `expectedStyle`/`styleGuard`, `expectedProvider`/`providerGuard` e `expectedRevision`/`revisionGuard`, WHERE e parâmetros `$16`-`$21`, detecção de conflito.

**Verify:** `go test -tags=integration ./internal/infrastructure/database/ -run TestBotRepository_Update_CustomAPIStyleSnapshotGuard -count=1` — PASS (Task 22, com Postgres de teste). `go test ./internal/infrastructure/database/ -count=1` — PASS (testes unitários existentes).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotConfig.OriginalCustomAPIStyle`/`Set` e `OriginalProvider`/`Set` (Task 6); teste da Task 22.
- Produces: `BotRepository.Update` aplica as guardas de estilo, provedor e revisão (só com eco em preservação), grava token e revisão atomicamente e devolve a revisão efetivamente salva em `bot.Config.CustomAPIKeyRevision`. Um conflito de snapshot resulta em `pgx.ErrNoRows` → `ErrCodeConflict`.

- [ ] **Step 1: Calcular snapshot** (perto de `expectedURL`):

```go
	expectedStyle := bot.Config.CustomAPIStyle
	styleGuard := bot.Config.OriginalCustomAPIStyleSet || bot.Config.OriginalCustomAPIStyle != ""
	if styleGuard {
		expectedStyle = bot.Config.OriginalCustomAPIStyle
	}

	// $18/$19 guard the provider read so a stale write cannot restore the old
	// provider after a concurrent conversion while URL and style stayed dormant.
	expectedProvider := string(bot.Provider)
	providerGuard := bot.Config.OriginalProviderSet || bot.Config.OriginalProvider != ""
	if providerGuard {
		expectedProvider = bot.Config.OriginalProvider
	}

	// $20/$21 guard the stored credential revision, but only while this write
	// preserves the stored credential: a save that keeps the token assumes the
	// probed one is still stored, and a cross-session replacement must 409.
	// A write that replaces or clears the credential needs no revision guard.
	expectedRevision := bot.Config.OriginalCustomAPIKeyRevision
	revisionGuard := bot.Config.OriginalCustomAPIKeyRevisionSet && preserveToken && !clearToken
```

- [ ] **Step 1b: Atualizar o par credencial/revisão no mesmo `SET`.** Trocar `config = CASE` por `config = (CASE` e substituir apenas o `END,` externo antes de `status = $8` pelo trecho abaixo. Manter os três ramos de segredo intactos. `$7` é `preserveToken` (vazio ou redigido); é falso tanto na substituição como na remoção `$6`. Descartar qualquer contador de `$5`; manter a ausência do campo em configs legadas sem revisão. O PostgreSQL recalcula sobre a linha corrente após esperar por outro escritor.

```sql
			END - 'custom_api_key_revision') || CASE
				WHEN $7::boolean AND b.config ->> 'custom_api_key_revision' IS NULL
					THEN '{}'::jsonb
				ELSE jsonb_build_object('custom_api_key_revision',
					COALESCE((b.config ->> 'custom_api_key_revision')::int, 0)
					+ CASE WHEN $7::boolean THEN 0 ELSE 1 END)
			END,
```

- [ ] **Step 2: Estender o `WHERE`**:

```sql
		WHERE id = $11 AND tenant_id = $12
			AND (NOT ($7::boolean OR $6::boolean) OR
				COALESCE(b.config ->> 'custom_base_url', '') = $13)
			AND (NOT $16::boolean OR COALESCE(b.config ->> 'custom_api_style', '') = $17)
			AND (NOT $18::boolean OR b.provider = $19)
			AND (NOT $20::boolean OR COALESCE(b.config ->> 'custom_api_key_revision', '0')::int = $21)
		RETURNING COALESCE((b.config ->> 'custom_api_key_revision')::int, 0)
```

  Documentar `$18`/`$19` (conversão de provedor) e `$20`/`$21` (revisão ecoada). O `RETURNING` fornece a revisão do primeiro PUT ao admin, inclusive no retry parcial.

- [ ] **Step 3: Detecção de conflito** — em `Update`, substituir de `result, err := r.db.Pool.Exec` até o retorno final, mantendo o fechamento da função. `pgx` já está importado:

```go
	err = r.db.Pool.QueryRow(ctx, query,
		bot.Name, string(bot.Type), string(bot.Provider), bot.Model, config,
		clearToken, preserveToken, string(bot.Status), pq.Array(bot.Channels),
		bot.UpdatedAt, bot.ID, bot.TenantID, expectedURL, preserveProviderKey,
		clearProviderKey, styleGuard, expectedStyle, providerGuard, expectedProvider,
		revisionGuard, expectedRevision,
	).Scan(&bot.Config.CustomAPIKeyRevision)
	if err == pgx.ErrNoRows {
		urlGuardByCaller := (preserveToken || clearToken) && (bot.Config.OriginalCustomBaseURLSet || bot.Config.CustomBaseURL != "")
		if urlGuardByCaller || styleGuard || providerGuard || revisionGuard {
			return errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
		}
		return errors.New(errors.ErrCodeNotFound, "bot not found")
	}
	if err != nil {
		return errors.Wrap(err, errors.ErrCodeInternal, "failed to update bot")
	}
	return nil
```

- [ ] **Step 4: Rodar a verificação** (`Verify`).

---

### Task 24: Teste de wiring do provider custom por estilo — vermelho

**Depends on:** [4, 13]

**Files:**
- Create: `cmd/server/custom_provider_style_test.go` — único arquivo desta task.

**Verify:** `go test ./cmd/server/ -run TestCustomProviderFactory_StyleRouting -count=1` — **Expected: FAIL** (o provider já suporta `responses`, mas `buildCustomAIProvider` não repassa o estilo; ambas as chamadas vão a `/v1/chat/completions`). Task 25 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `buildCustomAIProvider` existente; `entity.CustomAPIStyleResponses` (Task 4); `realHTTPBotRepo` (mesmo pacote, `custom_provider_test.go`).
- Produces (Task 25): `buildCustomAIProvider` passa `CustomAPIStyle: bot.Config.EffectiveCustomAPIStyle()`.

- [ ] **Step 1: Criar o teste**:

```go
package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCustomProviderFactory_StyleRouting(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/responses":
			_, _ = w.Write([]byte(`{"model":"modelo-1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok-responses"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`))
		default:
			_, _ = w.Write([]byte(`{"model":"modelo-1","choices":[{"message":{"role":"assistant","content":"ok-chat"},"finish_reason":"stop"}],"usage":{"total_tokens":2}}`))
		}
	}))
	defer srv.Close()

	service.SetCustomProviderBuilder(func(bot *entity.Bot) service.AIProvider {
		return buildCustomAIProvider(bot, true)
	})
	defer service.SetCustomProviderBuilder(nil)

	factory := service.NewAIProviderFactory()
	bot := &entity.Bot{
		Provider: entity.AIProviderCustom, Model: "modelo-1",
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL + "/v1", CustomAPIStyle: entity.CustomAPIStyleResponses,
		},
	}
	svc := service.NewBotService(realHTTPBotRepo{bot: bot}, nil, nil, nil, factory, nil)

	resp, err := svc.TestBot(context.Background(), bot.ID, "hi")
	require.NoError(t, err)
	assert.Equal(t, "ok-responses", resp.Content)

	// Legacy bot without custom_api_style stays on chat/completions.
	bot.Config.CustomAPIStyle = ""
	resp, err = svc.TestBot(context.Background(), bot.ID, "hi")
	require.NoError(t, err)
	assert.Equal(t, "ok-chat", resp.Content)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"/v1/responses", "/v1/chat/completions"}, paths)
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL em `paths`).

---

## Phase 9: Nível 9 do grafo de dependências (Tasks 18, 25)

> **Execution:** non-blocking — level 9 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 18: Testes de presença (omissão × explícito) no `UpdateConfig` — vermelho

**Depends on:** [6, 17]

**Files:**
- Create: `internal/application/service/update_config_style_presence_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/application/service/ -run TestBotService_UpdateConfig_CustomAPIStylePresence -count=1` — **Expected: FAIL** (bot não-custom com envio explícito é aceito; falta a guarda por presença). Task 19 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotConfig.CustomAPIStyleSet` (Task 6); `envCredFactory`.
- Produces (Task 19): UpdateConfig em bot não-custom rejeita `CustomAPIStyleSet == true` (qualquer valor, inclusive igual ao dormente ou vazio) com 400 `"custom_api_style is only supported by the custom provider"`; omissão (`Set == false`) é aceita e preserva o valor dormente; em custom, `Set == true` com valor válido salva e inválido → 400.

- [ ] **Step 1: Criar o teste**:

```go
package service

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotService_UpdateConfig_CustomAPIStylePresence(t *testing.T) {
	ctx := context.Background()

	t.Run("non-custom omission is accepted and keeps dormant style", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		bot.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
		botRepo.Bots["bot-1"] = bot

		cfg := botRepo.Bots["bot-1"].Config // copied from the bot: field omitted
		require.NoError(t, svc.UpdateConfig(ctx, "bot-1", cfg, nil))
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)
	})

	t.Run("non-custom explicit same dormant value is rejected", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		bot.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
		botRepo.Bots["bot-1"] = bot

		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIStyle = entity.CustomAPIStyleResponses
		cfg.CustomAPIStyleSet = true
		err := svc.UpdateConfig(ctx, "bot-1", cfg, nil)
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, "custom_api_style is only supported by the custom provider", appErr.Message)
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)
	})

	t.Run("non-custom explicit empty is rejected", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, envCredFactory())
		bot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
		bot.ID = "bot-1"
		botRepo.Bots["bot-1"] = bot

		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIStyleSet = true
		err := svc.UpdateConfig(ctx, "bot-1", cfg, nil)
		require.Error(t, err)
		assert.True(t, apperrors.IsValidation(err))
	})

	t.Run("custom explicit value is saved", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-1"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		botRepo.Bots["bot-1"] = bot

		cfg := botRepo.Bots["bot-1"].Config
		cfg.CustomAPIStyle = entity.CustomAPIStyleResponses
		cfg.CustomAPIStyleSet = true
		require.NoError(t, svc.UpdateConfig(ctx, "bot-1", cfg, nil))
		assert.Equal(t, entity.CustomAPIStyleResponses, botRepo.Bots["bot-1"].Config.CustomAPIStyle)
	})
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL runtime).

---

### Task 25: Wiring do provider custom em `cmd/server/main.go`

**Depends on:** [24]

**Files:**
- Modify: `cmd/server/main.go` — `buildCustomAIProvider` (l.2366-2375).

**Verify:** `go test ./cmd/server/ -run TestCustomProviderFactory_StyleRouting -count=1` — PASS (Task 24). `go test ./cmd/server/ -count=1` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `openai.ProviderConfig.CustomAPIStyle` (Task 13); `EffectiveCustomAPIStyle` (Task 4); teste da Task 24.
- Produces: `CustomAPIStyle: bot.Config.EffectiveCustomAPIStyle()` em `buildCustomAIProvider`.

- [ ] **Step 1: Atualizar `buildCustomAIProvider`**:

```go
func buildCustomAIProvider(bot *entity.Bot, allowLocalEndpoints bool) service.AIProvider {
	return openai.NewProvider(&openai.ProviderConfig{
		APIKey:              bot.Config.CustomAPIKey,
		BaseURL:             bot.Config.CustomBaseURL,
		CustomEndpoint:      true,
		AllowLocalEndpoints: allowLocalEndpoints,
		CustomAPIStyle:      bot.Config.EffectiveCustomAPIStyle(),
	})
}
```

- [ ] **Step 2: Rodar a verificação** (`Verify`).

---

## Phase 10: Nível 10 do grafo de dependências (Tasks 19)

> **Execution:** non-blocking — level 10 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 19: Service — guarda de presença no `UpdateConfig`

**Depends on:** [6, 17, 18]

**Files:**
- Modify: `internal/application/service/bot.go` — `UpdateConfig` (l.687-769), antes de `bot.Config = config`.

**Verify:** `go test ./internal/application/service/ -run TestBotService_UpdateConfig_CustomAPIStylePresence -count=1` — PASS (Task 18). `go test ./internal/application/service/ -count=1` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: testes da Task 18; `CustomAPIStyleSet` (Task 6).
- Produces: no `UpdateConfig`, após as validações de token/chave e antes de `bot.Config = config`:

```go
	if loaded.Provider != entity.AIProviderCustom && config.CustomAPIStyleSet {
		return errors.New(errors.ErrCodeBadRequest, "custom_api_style is only supported by the custom provider")
	}
	config.CustomAPIStyleSet = false
```

- [ ] **Step 1: Aplicar o trecho** em `UpdateConfig`.
- [ ] **Step 2: Rodar a verificação** (`Verify`).

---

## Phase 11: Nível 11 do grafo de dependências (Tasks 20)

> **Execution:** non-blocking — level 11 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 20: Testes de snapshot/409 e regressão de `AddEscalationRule` — vermelho

**Depends on:** [19]

**Files:**
- Create: `internal/application/service/custom_api_style_snapshot_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/application/service/ -run 'TestBotService_CustomAPIStyleSnapshot|TestBotService_AddEscalationRulePreservesStyle|TestBotService_Update_CustomAPIKeyRevisionGuard' -count=1` — **Expected: FAIL** (faltam snapshots de estilo/provedor, checagem de revisão obsoleta e snapshot com eco). Task 21 fecha o verde. Conferir no mock os modos enviados pelos três escritores; a Task 22 testa o incremento real.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `BotConfig.OriginalCustomAPIStyle`/`Set` e `OriginalProvider`/`Set` (Task 6).
- Produces (Task 21): `AddEscalationRule` preserva o estilo salvo no caminho normal e, com snapshot preenchido, uma mudança concorrente de estilo gera conflito sem sobrescrever; `Update`/`UpdateConfig`/`AddEscalationRule` preenchem os snapshots de estilo e provedor e `UpdateConfig` checa snapshot divergente antes de escrever (409), inclusive conversão concorrente de provedor e snapshot de provedor obsoleto propagado pelo handler.

- [ ] **Step 1: Criar o teste**:

```go
package service

import (
	"context"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// styleGuardedBotRepository mirrors BotRepository.Update's style and provider
// snapshot guards without a DB: when the caller supplied a snapshot, the
// UPDATE only matches if the stored custom_api_style/provider still equals it.
// rotateStoredStyle/rotateStoredProvider simulate a concurrent writer
// committing a change after the caller's read.
type styleGuardedBotRepository struct {
	*MockBotRepository
	rotateStoredStyle    string
	rotateStoredProvider entity.AIProviderType
}

func (r *styleGuardedBotRepository) Update(ctx context.Context, bot *entity.Bot) error {
	stored := r.MockBotRepository.Bots[bot.ID]
	if stored != nil && (r.rotateStoredStyle != "" || r.rotateStoredProvider != "") {
		moved := *stored
		if r.rotateStoredStyle != "" {
			moved.Config.CustomAPIStyle = r.rotateStoredStyle
		}
		if r.rotateStoredProvider != "" {
			moved.Provider = r.rotateStoredProvider
		}
		r.MockBotRepository.Bots[bot.ID] = &moved
		stored = &moved
	}
	styleGuard := bot.Config.OriginalCustomAPIStyleSet || bot.Config.OriginalCustomAPIStyle != ""
	if stored != nil && styleGuard && stored.Config.CustomAPIStyle != bot.Config.OriginalCustomAPIStyle {
		return apperrors.New(apperrors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
	}
	providerGuard := bot.Config.OriginalProviderSet || bot.Config.OriginalProvider != ""
	if stored != nil && providerGuard && string(stored.Provider) != bot.Config.OriginalProvider {
		return apperrors.New(apperrors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
	}
	return r.MockBotRepository.Update(ctx, bot)
}

func newStyleGuardedService(bot *entity.Bot, rotate string) (*BotServiceImpl, *styleGuardedBotRepository) {
	return newStyleGuardedServiceWithProvider(bot, rotate, "")
}

func newStyleGuardedServiceWithProvider(bot *entity.Bot, rotateStyle string, rotateProvider entity.AIProviderType) (*BotServiceImpl, *styleGuardedBotRepository) {
	repo := &styleGuardedBotRepository{
		MockBotRepository:    NewMockBotRepository(),
		rotateStoredStyle:    rotateStyle,
		rotateStoredProvider: rotateProvider,
	}
	repo.Bots[bot.ID] = bot
	contextRepo := newMockConversationContextRepository()
	return NewBotService(repo, testutil.NewMockChannelRepository(), contextRepo, NewConversationContextService(contextRepo, nil), envCredFactory(), nil), repo
}

func seedCustomStyleBot(style string) *entity.Bot {
	bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
	bot.ID = "bot-1"
	bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
	bot.Config.CustomAPIStyle = style
	return bot
}

func TestBotService_AddEscalationRulePreservesStyle(t *testing.T) {
	ctx := context.Background()

	t.Run("normal path keeps style and saves rule", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		svc, repo := newStyleGuardedService(bot, "")
		err := svc.AddEscalationRule(ctx, bot.ID, entity.EscalationRule{Condition: entity.EscalationConditionKeyword, Value: "humano", Priority: "high"})
		require.NoError(t, err)
		stored := repo.Bots[bot.ID]
		assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle)
		require.Len(t, stored.Config.EscalationRules, 1)
		require.NotNil(t, repo.LastUpdate)
		assert.True(t, repo.LastUpdate.Config.OriginalCustomAPIStyleSet)
		assert.Equal(t, entity.CustomAPIStyleResponses, repo.LastUpdate.Config.OriginalCustomAPIStyle)
		assert.True(t, repo.LastUpdate.Config.OriginalProviderSet)
		assert.Equal(t, string(entity.AIProviderCustom), repo.LastUpdate.Config.OriginalProvider)
	})

	t.Run("concurrent style change returns conflict and does not restore old style", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleChatCompletions)
		svc, repo := newStyleGuardedService(bot, entity.CustomAPIStyleResponses)
		err := svc.AddEscalationRule(ctx, bot.ID, entity.EscalationRule{Condition: entity.EscalationConditionKeyword, Value: "humano"})
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)
		stored := repo.Bots[bot.ID]
		assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle, "new style must not be overwritten")
		assert.Empty(t, stored.Config.EscalationRules, "rule must not be written on conflict")
	})
}

func TestBotService_CustomAPIStyleSnapshot(t *testing.T) {
	ctx := context.Background()

	t.Run("update config rejects stale style snapshot", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		svc, repo := newStyleGuardedService(bot, "")
		cfg := repo.Bots[bot.ID].Config
		cfg.OriginalCustomAPIStyle = entity.CustomAPIStyleChatCompletions
		cfg.OriginalCustomAPIStyleSet = true
		err := svc.UpdateConfig(ctx, bot.ID, cfg, nil)
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)
		assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots[bot.ID].Config.CustomAPIStyle)
	})

	t.Run("update sets snapshot and rejects concurrent style change", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleChatCompletions)
		svc, repo := newStyleGuardedService(bot, entity.CustomAPIStyleResponses)
		originalPrompt := repo.Bots[bot.ID].Config.SystemPrompt
		prompt := "novo"
		_, err := svc.Update(ctx, bot.ID, &UpdateBotInput{SystemPrompt: &prompt})
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)
		stored := repo.Bots[bot.ID]
		assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle)
		assert.Equal(t, originalPrompt, stored.Config.SystemPrompt, "stale update must not overwrite the prompt")
	})

	t.Run("update config sets snapshot from loaded style", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleChatCompletions)
		svc, repo := newStyleGuardedService(bot, "")
		cfg := repo.Bots[bot.ID].Config
		cfg.CustomAPIStyle = entity.CustomAPIStyleResponses
		cfg.CustomAPIStyleSet = true
		require.NoError(t, svc.UpdateConfig(ctx, bot.ID, cfg, nil))
		assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots[bot.ID].Config.CustomAPIStyle)
		require.NotNil(t, repo.LastUpdate)
		assert.True(t, repo.LastUpdate.Config.OriginalCustomAPIStyleSet)
		assert.Equal(t, entity.CustomAPIStyleChatCompletions, repo.LastUpdate.Config.OriginalCustomAPIStyle)
		assert.True(t, repo.LastUpdate.Config.OriginalProviderSet)
		assert.Equal(t, string(entity.AIProviderCustom), repo.LastUpdate.Config.OriginalProvider)
	})

	t.Run("update sets provider snapshot from loaded bot", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		svc, repo := newStyleGuardedService(bot, "")
		prompt := "novo"
		_, err := svc.Update(ctx, bot.ID, &UpdateBotInput{SystemPrompt: &prompt})
		require.NoError(t, err)
		require.NotNil(t, repo.LastUpdate)
		assert.True(t, repo.LastUpdate.Config.OriginalProviderSet)
		assert.Equal(t, string(entity.AIProviderCustom), repo.LastUpdate.Config.OriginalProvider)
	})

	t.Run("update config rejects concurrent provider conversion", func(t *testing.T) {
		bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		originalPrompt := bot.Config.SystemPrompt
		svc, repo := newStyleGuardedServiceWithProvider(bot, "", entity.AIProviderOpenAI)
		cfg := repo.Bots[bot.ID].Config
		cfg.SystemPrompt = "novo prompt"
		err := svc.UpdateConfig(ctx, bot.ID, cfg, nil)
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)
		stored := repo.Bots[bot.ID]
		assert.Equal(t, entity.AIProviderOpenAI, stored.Provider, "conversion must not be reverted")
		assert.Equal(t, originalPrompt, stored.Config.SystemPrompt, "stale config must not apply")
	})

	t.Run("update config rejects stale provider snapshot forwarded by the handler", func(t *testing.T) {
		// Plain mock repo (no snapshot guard) so the 409 can only come from the
		// service checking the handler-forwarded provider snapshot before
		// writing; envCredFactory supplies the OpenAI env credential so a
		// missing guard lets the stale write advance instead of panicking.
		botRepo := NewMockBotRepository()
		converted := seedCustomStyleBot(entity.CustomAPIStyleResponses)
		originalPrompt := converted.Config.SystemPrompt
		// Simulate a concurrent conversion committed after the handler's read
		// and before the service's read: the repo now returns openai while the
		// handler-built config still carries the custom provider snapshot.
		cfg := converted.Config
		cfg.OriginalProvider = string(entity.AIProviderCustom)
		cfg.OriginalProviderSet = true
		cfg.SystemPrompt = "novo prompt"
		converted.Provider = entity.AIProviderOpenAI
		botRepo.Bots[converted.ID] = converted

		svc := newTestBotService(botRepo, nil, envCredFactory())
		err := svc.UpdateConfig(ctx, converted.ID, cfg, nil)
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)
		stored := botRepo.Bots[converted.ID]
		assert.Equal(t, entity.AIProviderOpenAI, stored.Provider)
		assert.Equal(t, originalPrompt, stored.Config.SystemPrompt)
	})
}

func TestBotService_Update_CustomAPIKeyRevisionGuard(t *testing.T) {
	ctx := context.Background()

	t.Run("stale credential revision conflicts without applying", func(t *testing.T) {
		// The page loaded revision 1 and probed the stored token; another
		// session then replaced the token (revision 2). The save echoes 1 and
		// must 409 without touching the newer credential or the model.
		botRepo := NewMockBotRepository()
		bot := entity.NewBot("tenant-1", "Custom Bot", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-rev"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKeyRevision = 1
		botRepo.Bots["bot-rev"] = bot

		// Concurrent session: new token bumps the stored revision.
		stored := botRepo.Bots["bot-rev"]
		stored.Config.CustomAPIKeyRevision = 2
		stored.Config.CustomAPIKey = "nk-outra-sessao"

		svc := newTestBotService(botRepo, nil, envCredFactory())
		stale := 1
		prompt := "prompt obsoleto"
		_, err := svc.Update(ctx, "bot-rev", &UpdateBotInput{CustomAPIKeyRevision: &stale, SystemPrompt: &prompt})
		require.Error(t, err)
		appErr := apperrors.GetAppError(err)
		require.NotNil(t, appErr)
		assert.Equal(t, apperrors.ErrCodeConflict, appErr.Code)

		final := botRepo.Bots["bot-rev"]
		assert.Equal(t, "nk-outra-sessao", final.Config.CustomAPIKey, "new credential must be preserved")
		assert.Equal(t, 2, final.Config.CustomAPIKeyRevision)
		assert.NotEqual(t, "prompt obsoleto", final.Config.SystemPrompt, "stale write must not apply")
	})

	t.Run("fresh revision is accepted and absent field skips the guard", func(t *testing.T) {
		botRepo := NewMockBotRepository()
		bot := entity.NewBot("tenant-1", "Custom Bot 2", entity.BotTypeAI, entity.AIProviderCustom, "modelo-1")
		bot.ID = "bot-rev-2"
		bot.Config.CustomBaseURL = "https://api.exemplo.com/v1"
		bot.Config.CustomAPIKeyRevision = 2
		botRepo.Bots["bot-rev-2"] = bot

		svc := newTestBotService(botRepo, nil, envCredFactory())
		fresh := 2
		prompt := "novo prompt"
		_, err := svc.Update(ctx, "bot-rev-2", &UpdateBotInput{CustomAPIKeyRevision: &fresh, SystemPrompt: &prompt})
		require.NoError(t, err)
		assert.Equal(t, "novo prompt", botRepo.Bots["bot-rev-2"].Config.SystemPrompt)
		require.True(t, botRepo.LastUpdate.Config.OriginalCustomAPIKeyRevisionSet)
		require.Equal(t, fresh, botRepo.LastUpdate.Config.OriginalCustomAPIKeyRevision)

		prompt2 := "sem revisao"
		_, err = svc.Update(ctx, "bot-rev-2", &UpdateBotInput{SystemPrompt: &prompt2})
		require.NoError(t, err)
		assert.Equal(t, "sem revisao", botRepo.Bots["bot-rev-2"].Config.SystemPrompt)
		require.False(t, botRepo.LastUpdate.Config.OriginalCustomAPIKeyRevisionSet)
		require.Zero(t, botRepo.LastUpdate.Config.OriginalCustomAPIKeyRevision)
	})

	for _, tc := range []struct {
		path, key string
		clear bool
	}{
		{"update", "sk-token-new", false}, {"update", "", true},
		{"config", "sk-token-new", false}, {"config", "", true},
		{"config", "", false}, {"rule", "", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			bot := seedCustomStyleBot(entity.CustomAPIStyleResponses)
			bot.Config.CustomAPIKey = "sk-token-old"
			bot.Config.CustomAPIKeyRevision = 2
			svc, repo := newStyleGuardedService(bot, "")
			var err error
			switch tc.path {
			case "update":
				_, err = svc.Update(ctx, bot.ID, &UpdateBotInput{CustomAPIKey: &tc.key, Tokenless: tc.clear})
			case "config":
				cfg := bot.Config
				cfg.CustomAPIKey, cfg.ClearCustomAPIKey = tc.key, tc.clear
				err = svc.UpdateConfig(ctx, bot.ID, cfg, nil)
			case "rule":
				err = svc.AddEscalationRule(ctx, bot.ID, entity.EscalationRule{})
			}
			require.NoError(t, err)
			require.NotNil(t, repo.LastUpdate)
			got := repo.LastUpdate.Config
			require.False(t, got.OriginalCustomAPIKeyRevisionSet)
			require.Equal(t, 2, got.CustomAPIKeyRevision, "only SQL advances the counter")
			require.Equal(t, tc.clear, got.ClearCustomAPIKey)
			if tc.key == "" && !tc.clear {
				require.Contains(t, []string{"", entity.RedactedSecret}, got.CustomAPIKey)
			} else {
				require.Equal(t, tc.key, got.CustomAPIKey)
			}
		})
	}
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL runtime).

---

## Phase 12: Nível 12 do grafo de dependências (Tasks 21)

> **Execution:** non-blocking — level 12 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 21: Service — snapshots em `Update`, `UpdateConfig` e `AddEscalationRule`

**Depends on:** [19, 20]

**Files:**
- Modify: `internal/application/service/bot.go` — `Update` (l.168-279), `UpdateConfig` (l.687-769), `AddEscalationRule` (l.666-679).

**Verify:** `go test ./internal/application/service/ -run 'TestBotService_CustomAPIStyleSnapshot|TestBotService_AddEscalationRulePreservesStyle|TestBotService_UpdateConfig_CustomAPIStylePresence|TestBotService_Update_CustomAPIKeyRevisionGuard' -count=1` — PASS (Tasks 18/20). `go test ./internal/application/service/ -count=1` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: testes das Tasks 18/20.
- Produces: `Update`, `UpdateConfig` e `AddEscalationRule` capturam estilo e provedor. `UpdateConfig` compara também os snapshots do handler. Somente `Update` com revisão explícita compara a revisão e ativa sua guarda. Os três métodos mantêm os modos existentes de substituição, remoção e preservação; o repositório calcula a revisão na linha corrente (Task 23).

- [ ] **Step 1: `Update`** — capturar perto de `oldRawURL`/`oldToken`:

```go
	oldStyle := bot.Config.CustomAPIStyle
	oldProvider := loaded.Provider
	oldRevision := bot.Config.CustomAPIKeyRevision
```

  e preencher junto do snapshot da URL:

```go
	bot.Config.OriginalCustomAPIStyle = oldStyle
	bot.Config.OriginalCustomAPIStyleSet = true
	bot.Config.OriginalProvider = string(oldProvider)
	bot.Config.OriginalProviderSet = true
	bot.Config.OriginalCustomAPIKeyRevision = 0
	bot.Config.OriginalCustomAPIKeyRevisionSet = false
```

- [ ] **Step 1b: `Update` — checagem do eco.** Após os guards da Task 17 (400 tem precedência), antes de `validateCustomBotConfig`:

```go
	if input.CustomAPIKeyRevision != nil {
		if *input.CustomAPIKeyRevision != oldRevision {
			return nil, errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
		}
		bot.Config.OriginalCustomAPIKeyRevision = oldRevision
		bot.Config.OriginalCustomAPIKeyRevisionSet = true
	}
```

  Zero explícito ativa a guarda. Omissão desativa apenas o conflito por revisão; URL, estilo e provedor continuam protegidos. Manter `applyCustomToken` nos dois updates e retornar o bot atualizado pelo repositório sem recalcular o contador.

- [ ] **Step 2: `UpdateConfig`** — capturar `oldStyle := bot.Config.CustomAPIStyle` no topo (perto de `oldToken`); após a checagem de `OriginalCustomBaseURL`, antes das validações, adicionar:

```go
	if config.OriginalCustomAPIStyleSet && config.OriginalCustomAPIStyle != oldStyle {
		return errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
	}
	if config.OriginalProviderSet && config.OriginalProvider != string(loaded.Provider) {
		return errors.New(errors.ErrCodeConflict, "bot or custom endpoint changed; reload before saving")
	}
```

  e após `bot.Config = config` / snapshot da URL:

```go
	bot.Config.OriginalCustomAPIStyle = oldStyle
	bot.Config.OriginalCustomAPIStyleSet = true
	bot.Config.OriginalProvider = string(loaded.Provider)
	bot.Config.OriginalProviderSet = true
	bot.Config.OriginalCustomAPIKeyRevision = 0
	bot.Config.OriginalCustomAPIKeyRevisionSet = false
```

- [ ] **Step 3: `AddEscalationRule`**:

```go
	updated := *bot
	updated.Config.CustomAPIKey = ""
	updated.Config.OriginalCustomBaseURL = bot.Config.CustomBaseURL
	updated.Config.OriginalCustomBaseURLSet = true
	updated.Config.OriginalCustomAPIStyle = bot.Config.CustomAPIStyle
	updated.Config.OriginalCustomAPIStyleSet = true
	updated.Config.OriginalProvider = string(bot.Provider)
	updated.Config.OriginalProviderSet = true
	updated.Config.OriginalCustomAPIKeyRevision = 0
	updated.Config.OriginalCustomAPIKeyRevisionSet = false
	updated.AddEscalationRule(rule)
	return s.botRepo.Update(ctx, &updated)
```

- [ ] **Step 4: Rodar a verificação** (`Verify`).

---

## Phase 13: Nível 13 do grafo de dependências (Tasks 26)

> **Execution:** non-blocking — level 13 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 26: Testes dos handlers de bot (requests, presença, snapshot) — vermelho

**Depends on:** [6, 17, 19, 21]

**Files:**
- Create: `internal/api/handlers/bot_custom_style_requests_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/api/handlers/ -run 'TestBotHandler_(Create|UpdateAndConfig)_CustomAPIStyle|TestBotHandler_UpdateConfig_Concurrent|TestBotHandler_Update_CustomAPIKeyRevision' -count=1` — **Expected: FAIL** (compilação: campos `CustomAPIStyle`/`CustomAPIKeyRevision` nos requests indefinidos; os testes de corrida também dependem dos snapshots propagados pelo handler na Task 27 e das checagens do service na Task 21). Task 27 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `setupBotTest`, `setupPreservingBotHandler`, `seedCustomBotForHandler`, `newTestContext` existentes; service guards das Tasks 17/19 e checagens de snapshot da Task 21 (não executar `go test` dos handlers enquanto a Task 21 escreve em `service/bot.go`).
- Produces (Task 27): campos `CreateBotRequest.CustomAPIStyle string`, `UpdateBotRequest.CustomAPIStyle *string`, `UpdateBotConfigRequest.CustomAPIStyle *string`, `UpdateBotRequest.CustomAPIKeyRevision *int`; Create/Update só persistem para custom e rejeitam não-custom (400); UpdateConfig para custom salva/invalida; para não-custom, omissão aceita preservando estilo dormente e envio explícito (mesmo igual) rejeitado 400 (presença propagada); handler preenche snapshots de estilo e provedor do UpdateConfig; corridas handler→service de estilo e de provedor retornam 409 preservando o estado concorrente; PUT com `custom_api_key_revision` obsoleto retorna 409 e omissão/valor fresco são aceitos.

- [ ] **Step 1: Criar o teste**:

```go
package handlers

import (
	"context"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBotHandler_Create_CustomAPIStyle(t *testing.T) {
	handler, botRepo, _ := setupBotTest(t)

	w, c := newTestContext(http.MethodPost, "/bots", CreateBotRequest{
		Name: "Custom Bot", Type: "customer_service", Provider: "custom", Model: "modelo-1",
		CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIStyle: entity.CustomAPIStyleResponses,
	})
	c.Set("tenant_id", "tenant-1")
	handler.Create(c)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Len(t, botRepo.Bots, 1)
	for _, stored := range botRepo.Bots {
		assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle)
	}

	w, c = newTestContext(http.MethodPost, "/bots", CreateBotRequest{
		Name: "Custom Bot", Type: "customer_service", Provider: "custom", Model: "modelo-1",
		CustomBaseURL: "https://api.exemplo.com/v1", CustomAPIStyle: "bogus",
	})
	c.Set("tenant_id", "tenant-1")
	handler.Create(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Len(t, botRepo.Bots, 1)

	w, c = newTestContext(http.MethodPost, "/bots", CreateBotRequest{
		Name: "OpenAI Bot", Type: "customer_service", Provider: "openai", Model: "gpt-4",
		CustomAPIStyle: entity.CustomAPIStyleResponses,
	})
	c.Set("tenant_id", "tenant-1")
	handler.Create(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "custom_api_style is only supported by the custom provider")
	assert.Len(t, botRepo.Bots, 1)
}

func TestBotHandler_UpdateAndConfig_CustomAPIStyle(t *testing.T) {
	style := entity.CustomAPIStyleResponses
	bad := "bogus"

	// PUT /bots/:id (custom)
	handler, repo := setupPreservingBotHandler(t)
	seedCustomBotForHandler(repo)
	w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{CustomAPIStyle: &style})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-1"].Config.CustomAPIStyle)

	w, c = newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{CustomAPIStyle: &bad})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-1"].Config.CustomAPIStyle)

	// Non-custom bot: explicit style rejected.
	openaiBot := entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	openaiBot.ID = "bot-openai"
	repo.Bots["bot-openai"] = openaiBot
	w, c = newTestContext(http.MethodPut, "/bots/bot-openai", UpdateBotRequest{CustomAPIStyle: &style})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-openai"}}
	handler.Update(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Empty(t, repo.Bots["bot-openai"].Config.CustomAPIStyle)

	// PUT /bots/:id/config (custom)
	handler, repo = setupPreservingBotHandler(t)
	seedCustomBotForHandler(repo)
	w, c = newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{CustomAPIStyle: &style})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-1"].Config.CustomAPIStyle)

	w, c = newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{CustomAPIStyle: &bad})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-1"].Config.CustomAPIStyle)

	// PUT /bots/:id/config on a non-custom bot: omission accepted (dormant style
	// preserved), explicit same value rejected.
	handler, repo = setupPreservingBotHandler(t)
	openaiBot = entity.NewBot("tenant-1", "OpenAI Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	openaiBot.ID = "bot-openai"
	openaiBot.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
	repo.Bots["bot-openai"] = openaiBot
	prompt := "novo prompt"
	w, c = newTestContext(http.MethodPut, "/bots/bot-openai/config", UpdateBotConfigRequest{SystemPrompt: &prompt})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-openai"}}
	handler.UpdateConfig(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-openai"].Config.CustomAPIStyle)

	w, c = newTestContext(http.MethodPut, "/bots/bot-openai/config", UpdateBotConfigRequest{CustomAPIStyle: &style})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-openai"}}
	handler.UpdateConfig(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "custom_api_style is only supported by the custom provider")
	assert.Equal(t, entity.CustomAPIStyleResponses, repo.Bots["bot-openai"].Config.CustomAPIStyle)
}

// rotatingStyleBotRepository simulates a concurrent PUT /bots/:id that commits
// a new style right after the handler's first read (call #0). Later reads see
// the new style; a handler that forwards the read snapshot gets 409 from the
// service check, while a handler that drops it would overwrite the new style.
type rotatingStyleBotRepository struct {
	*preservingBotRepository
	findCalls    int
	rotatedStyle string
}

func (r *rotatingStyleBotRepository) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	bot, err := r.preservingBotRepository.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.findCalls == 0 {
		if stored := r.mockBotRepository.Bots[id]; stored != nil {
			moved := *stored
			moved.Config.CustomAPIStyle = r.rotatedStyle
			r.mockBotRepository.Bots[id] = &moved
		}
	}
	r.findCalls++
	return bot, nil
}

func newHandlerWithBotRepo(repo repository.BotRepository) *BotHandler {
	channelRepo := testutil.NewMockChannelRepository()
	contextRepo := &mockConversationContextRepository{}
	contextService := service.NewConversationContextService(contextRepo, nil)
	aiFactory := service.NewAIProviderFactory()
	aiFactory.SetEnvCredentials(map[entity.AIProviderType]string{
		entity.AIProviderOpenAI:      "sk-fixture",
		entity.AIProviderAnthropic:   "sk-fixture",
		entity.AIProviderOpenRouter:  "sk-fixture",
		entity.AIProviderOpenCodeGo:  "sk-fixture",
		entity.AIProviderOpenCodeZen: "sk-fixture",
	})
	flowEngine := service.NewFlowEngineService(newMockFlowRepository(), contextRepo)
	return NewBotHandler(service.NewBotService(repo, channelRepo, contextRepo, contextService, aiFactory, flowEngine))
}

func TestBotHandler_UpdateConfig_ConcurrentStyleChangeReturnsConflictPreservingNewStyle(t *testing.T) {
	base := &preservingBotRepository{mockBotRepository: newMockBotRepository()}
	repo := &rotatingStyleBotRepository{preservingBotRepository: base, rotatedStyle: entity.CustomAPIStyleResponses}
	handler := newHandlerWithBotRepo(repo)
	bot := seedCustomBotForHandler(base)
	bot.Config.CustomAPIStyle = entity.CustomAPIStyleChatCompletions
	originalPrompt := bot.Config.SystemPrompt

	prompt := "novo prompt"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{SystemPrompt: &prompt})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)

	assert.Equal(t, http.StatusConflict, w.Code)
	stored := base.Bots["bot-1"]
	require.NotNil(t, stored)
	assert.Equal(t, entity.CustomAPIStyleResponses, stored.Config.CustomAPIStyle, "concurrent style must be preserved")
	assert.Equal(t, originalPrompt, stored.Config.SystemPrompt, "stale write must not apply")
}

// rotatingProviderBotRepository simulates a concurrent PUT /bots/:id that
// converts the bot from custom to openai right after the handler's first read
// (call #0), leaving URL and style unchanged/dormant. Later reads see the
// converted provider; a handler that forwards the provider snapshot gets 409
// from the service check, while a handler that drops it would accept the stale
// config over the conversion.
type rotatingProviderBotRepository struct {
	*preservingBotRepository
	findCalls       int
	rotatedProvider entity.AIProviderType
}

func (r *rotatingProviderBotRepository) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	bot, err := r.preservingBotRepository.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.findCalls == 0 {
		if stored := r.mockBotRepository.Bots[id]; stored != nil {
			moved := *stored
			moved.Provider = r.rotatedProvider
			r.mockBotRepository.Bots[id] = &moved
		}
	}
	r.findCalls++
	return bot, nil
}

func TestBotHandler_UpdateConfig_ConcurrentProviderConversionReturnsConflictPreservingConversion(t *testing.T) {
	base := &preservingBotRepository{mockBotRepository: newMockBotRepository()}
	repo := &rotatingProviderBotRepository{preservingBotRepository: base, rotatedProvider: entity.AIProviderOpenAI}
	handler := newHandlerWithBotRepo(repo)
	bot := seedCustomBotForHandler(base)
	bot.Config.CustomAPIStyle = entity.CustomAPIStyleResponses
	originalPrompt := bot.Config.SystemPrompt

	prompt := "novo prompt"
	w, c := newTestContext(http.MethodPut, "/bots/bot-1/config", UpdateBotConfigRequest{SystemPrompt: &prompt})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.UpdateConfig(c)

	assert.Equal(t, http.StatusConflict, w.Code)
	stored := base.Bots["bot-1"]
	require.NotNil(t, stored)
	assert.Equal(t, entity.AIProviderOpenAI, stored.Provider, "conversion must be preserved")
	assert.Equal(t, originalPrompt, stored.Config.SystemPrompt, "stale config must not apply")
}

func TestBotHandler_Update_CustomAPIKeyRevision(t *testing.T) {
	handler, botRepo, _ := setupBotTest(t)
	bot := seedCustomBotForHandler(botRepo)
	originalModel := bot.Model

	// The page loaded revision 1; another session replaced the stored token
	// (the SQL update advances the revision to 2). The save echoing 1 must 409
	// without applying.
	stored := botRepo.Bots["bot-1"]
	stored.Config.CustomAPIKeyRevision = 2
	stale := 1
	w, c := newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{CustomAPIKeyRevision: &stale})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)
	assert.Equal(t, http.StatusConflict, w.Code)

	// Fresh revision and omission are both accepted.
	fresh := 2
	w, c = newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{CustomAPIKeyRevision: &fresh})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)
	assert.Equal(t, http.StatusOK, w.Code)

	w, c = newTestContext(http.MethodPut, "/bots/bot-1", UpdateBotRequest{})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "id", Value: "bot-1"}}
	handler.Update(c)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, originalModel, botRepo.Bots["bot-1"].Model, "no stale write must apply")
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL por compilação).

---

## Phase 14: Nível 14 do grafo de dependências (Tasks 27)

> **Execution:** non-blocking — level 14 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 27: Handlers de bot — campos `custom_api_style`, wiring e snapshot no UpdateConfig

**Depends on:** [6, 17, 19, 21, 26]

**Files:**
- Modify: `internal/api/handlers/bot.go` — `CreateBotRequest` (l.45-62), `UpdateBotRequest` (l.65-86), `UpdateBotConfigRequest` (l.89-111), `Create` (l.214-226), `Update` (l.302-320), `UpdateConfig` (snapshots de URL, estilo e provedor l.560-565 e merge l.600-603).

**Verify:** `go test ./internal/api/handlers/ -run 'TestBotHandler_(Create|UpdateAndConfig)_CustomAPIStyle|TestBotHandler_UpdateConfig_Concurrent|TestBotHandler_Update_CustomAPIKeyRevision' -count=1` — PASS (Task 26; os testes de corrida exigem as checagens de snapshot do service da Task 21). `go test ./internal/api/handlers/ -count=1` — PASS (pacote compila; probe ainda não existe e não é referenciado).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `CreateBotInput.CustomAPIStyle`/`UpdateBotInput.CustomAPIStyle` (Task 15); `CustomAPIStyleSet`/`OriginalCustomAPIStyle`/`Set` e `OriginalProvider`/`Set` (Task 6); checagens de snapshot do service `UpdateConfig` (Task 21); testes da Task 26.
- Produces (Tasks 28, 29, 32 consomem o arquivo): request fields + wiring; em `UpdateConfig`: snapshots `config.OriginalCustomAPIStyle = bot.Config.CustomAPIStyle; config.OriginalCustomAPIStyleSet = true` e `config.OriginalProvider = string(bot.Provider); config.OriginalProviderSet = true` junto do snapshot de URL, e no merge:

```go
	if req.CustomAPIStyle != nil {
		config.CustomAPIStyle = *req.CustomAPIStyle
	}
	config.CustomAPIStyleSet = req.CustomAPIStyle != nil
```

- [ ] **Step 1:** Adicionar `CustomAPIStyle string` (`json:"custom_api_style"`) em `CreateBotRequest` (bloco custom), `CustomAPIStyle *string` (`json:"custom_api_style"`) em `UpdateBotRequest` e `UpdateBotConfigRequest`; adicionar `CustomAPIKeyRevision *int` (`json:"custom_api_key_revision"`) em `UpdateBotRequest` (bloco custom).
- [ ] **Step 2:** Mapear `CustomAPIStyle: req.CustomAPIStyle` nos inputs de `Create` e `Update`, e `CustomAPIKeyRevision: req.CustomAPIKeyRevision` no input de `Update` (o serviço verifica o eco e o SQL atualiza a revisão; presença/omissão seguem o ponteiro).
- [ ] **Step 3:** Em `UpdateConfig`, após `config.OriginalCustomBaseURLSet = true`, adicionar os snapshots de estilo e provedor (`config.OriginalCustomAPIStyle = bot.Config.CustomAPIStyle; config.OriginalCustomAPIStyleSet = true` e `config.OriginalProvider = string(bot.Provider); config.OriginalProviderSet = true`); após o bloco `if req.CustomBaseURL != nil` adicionar o merge e a marca de presença acima.
- [ ] **Step 4: Rodar a verificação** (`Verify`).

---

## Phase 15: Nível 15 do grafo de dependências (Tasks 28)

> **Execution:** non-blocking — level 15 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 28: Teste do helper `resolveCustomDiscoveryWithBot` (bot único, precedência `sk-test-key`) — vermelho

**Depends on:** [27]

**Files:**
- Create: `internal/api/handlers/resolve_custom_discovery_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/api/handlers/ -run 'TestResolveCustomDiscoveryWithBot|TestResolveCustomValidation' -count=1` — **Expected: FAIL** (compilação: `resolveCustomDiscoveryWithBot`/`resolveCustomValidation` indefinidas). Task 29 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `setupCustomModelsTest`, `newTestContext`; chave explícita de fixture `sk-test-key` (>= 8 bytes).
- Produces (Task 29): (1) `resolveCustomDiscoveryWithBot(c, botService, tenantID, baseURL, apiKey, botID string, tokenless bool) (normalizedURL, token string, bot *entity.Bot, err error)`: com `api_key` explícito NÃO carrega o bot (retorna `bot == nil`), preservando `/ai/custom-models` e a precedência da chave explícita sobre a busca do bot; somente com `bot_id` e sem `api_key` carrega o bot uma vez (tenant-scoped), aplica as regras de token/destino existentes e retorna o bot junto para o estilo; wrapper `resolveCustomDiscoveryToken` mantém 3 retornos para `CustomModels`. (2) `resolveCustomValidation(ctx, c, botService, ...)` para `/validate`: mesmos retornos, recebe também `ctx context.Context` para a consulta do bot autorizado uma vez sempre que `bot_id != ""` (inclusive com `api_key` explícito ou `tokenless`) para ler modelo salvo e estilo, mantendo a credencial independente: `api_key` explícito vence e é o Bearer; `tokenless` devolve token vazio; sem `api_key`/tokenless aplica as regras de token salvo/destino existentes.

- [ ] **Step 1: Criar o teste**:

```go
package handlers

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/msgfy/linktor/internal/domain/entity"
)

func TestResolveCustomDiscoveryWithBot(t *testing.T) {
	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{
			CustomBaseURL:  "https://api.exemplo.com/v1",
			CustomAPIKey:   "sk-stored-token",
			CustomAPIStyle: entity.CustomAPIStyleResponses,
		},
	}
	w, c := newTestContext(http.MethodPost, "/ai/custom-models", CustomModelsRequest{})
	c.Set("tenant_id", "tenant-1")
	_ = w

	// Explicit key takes precedence over the bot lookup: no bot is loaded.
	normalizedURL, token, bot, err := resolveCustomDiscoveryWithBot(c, handler.botService, "tenant-1", "https://api.exemplo.com/v1/", "sk-test-key", "bot-1", false)
	require.NoError(t, err)
	assert.Equal(t, "https://api.exemplo.com/v1", normalizedURL)
	assert.Equal(t, "sk-test-key", token)
	assert.Nil(t, bot, "an explicit api_key must take precedence over the bot lookup")

	// Without an explicit key the bot is loaded once and supplies both the
	// stored token and the stored style.
	_, token, bot, err = resolveCustomDiscoveryWithBot(c, handler.botService, "tenant-1", "https://api.exemplo.com/v1/", "", "bot-1", false)
	require.NoError(t, err)
	assert.Equal(t, "sk-stored-token", token)
	require.NotNil(t, bot)
	assert.Equal(t, "bot-1", bot.ID)
	assert.Equal(t, entity.CustomAPIStyleResponses, bot.Config.CustomAPIStyle)

	// No bot referenced: nil bot, empty token.
	_, token, bot, err = resolveCustomDiscoveryWithBot(c, handler.botService, "tenant-1", "https://api.exemplo.com/v1", "", "", false)
	require.NoError(t, err)
	assert.Empty(t, token)
	assert.Nil(t, bot)
}

func TestResolveCustomValidation(t *testing.T) {
	handler, botRepo := setupCustomModelsTest(t)
	botRepo.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom, Model: "modelo-salvo",
		Config: entity.BotConfig{
			CustomBaseURL:  "https://api.exemplo.com/v1",
			CustomAPIKey:   "sk-stored-token",
			CustomAPIStyle: entity.CustomAPIStyleResponses,
		},
	}
	_, c := newTestContext(http.MethodPost, "/ai/providers/custom/validate", ValidateProviderModelsRequest{})
	c.Set("tenant_id", "tenant-1")

	t.Run("explicit key wins and bot is still returned for model/style", func(t *testing.T) {
		normalizedURL, token, bot, err := resolveCustomValidation(c.Request.Context(), c, handler.botService, "tenant-1", "https://api.exemplo.com/v1/", "sk-test-key", "bot-1", false)
		require.NoError(t, err)
		assert.Equal(t, "https://api.exemplo.com/v1", normalizedURL)
		assert.Equal(t, "sk-test-key", token)
		require.NotNil(t, bot)
		assert.Equal(t, "modelo-salvo", bot.Model)
		assert.Equal(t, entity.CustomAPIStyleResponses, bot.Config.CustomAPIStyle)
	})

	t.Run("tokenless returns no token and the authorized bot", func(t *testing.T) {
		_, token, bot, err := resolveCustomValidation(c.Request.Context(), c, handler.botService, "tenant-1", "https://outro.exemplo.com/v2", "", "bot-1", true)
		require.NoError(t, err)
		assert.Empty(t, token)
		require.NotNil(t, bot)
	})

	t.Run("stored token requires same destination", func(t *testing.T) {
		_, _, _, err := resolveCustomValidation(c.Request.Context(), c, handler.botService, "tenant-1", "https://outro.exemplo.com/v2", "", "bot-1", false)
		require.Error(t, err)
	})
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL por compilação).

---

## Phase 16: Nível 16 do grafo de dependências (Tasks 29)

> **Execution:** non-blocking — level 16 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 29: Helpers de descoberta/validação (`resolveCustomDiscoveryWithBot`, `resolveCustomValidation`) + wrapper

**Depends on:** [28]

**Files:**
- Modify: `internal/api/handlers/bot.go` — `resolveCustomDiscoveryToken` (l.787-831): wrapper de 3 retornos + novas `resolveCustomDiscoveryWithBot` e `resolveCustomValidation`.

**Verify:** `go test ./internal/api/handlers/ -run 'TestResolveCustomDiscoveryWithBot|TestResolveCustomValidation|TestBotHandler_CustomModels' -count=1` — PASS (Task 28 + regressão). `go test ./internal/api/handlers/ -count=1` — PASS (o `ai.go` existente continua usando o wrapper de 3 retornos até a Task 35).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: testes da Task 28.
- Produces (Tasks 30-35 consomem): (1) funções e comportamento de `resolveCustomDiscoveryWithBot`/wrapper listados na Task 28 (`CustomModels` permanece chamando `normalizedURL, apiKey, err := resolveCustomDiscoveryToken(...)`, sem mudança); (2) `resolveCustomValidation(ctx context.Context, c *gin.Context, botService *service.BotServiceImpl, tenantID, baseURL, apiKey, botID string, tokenless bool) (normalizedURL, token string, bot *entity.Bot, err error)` para `/validate`: passa `ctx` à consulta do bot uma vez sempre que `bot_id != ""` (mesmo com `api_key`/`tokenless`), aplica o gate `bots:read` via `c`, valida `api_key`, rejeita `api_key`+`tokenless`, escolhe credencial de forma independente (explícito vence; tokenless = vazio; senão token salvo com regras de destino) e devolve o bot para estilo/modelo salvo.

- [ ] **Step 1: Substituir `resolveCustomDiscoveryToken` por**:

```go
// resolveCustomDiscoveryToken keeps the 3-value contract used by
// POST /ai/custom-models, delegating to resolveCustomDiscoveryWithBot.
// Validation does not use this path: POST /ai/providers/:provider/validate
// uses resolveCustomValidation, which always loads the authorized bot_id.
func resolveCustomDiscoveryToken(c *gin.Context, botService *service.BotServiceImpl, tenantID, baseURL, apiKey, botID string, tokenless bool) (normalizedURL, token string, err error) {
	normalizedURL, token, _, err = resolveCustomDiscoveryWithBot(c, botService, tenantID, baseURL, apiKey, botID, tokenless)
	return normalizedURL, token, err
}

// resolveCustomDiscoveryWithBot resolves the effective credential for custom
// model discovery (POST /ai/custom-models only): it normalizes baseURL, gates
// API-key callers on bots:read when bot_id is used, validates an explicitly
// supplied api_key with the same contract as save, and applies the
// same-destination/tokenless rule for a bot's stored custom token. An explicit
// api_key wins without loading the bot (bot is nil); otherwise the referenced
// bot is loaded once (tenant-scoped) and returned. Stored legacy tokens
// resolved via bot_id are intentionally not revalidated. Validation
// (POST /ai/providers/:provider/validate) uses resolveCustomValidation below.
func resolveCustomDiscoveryWithBot(c *gin.Context, botService *service.BotServiceImpl, tenantID, baseURL, apiKey, botID string, tokenless bool) (normalizedURL, token string, bot *entity.Bot, err error) {
	normalizedURL, err = egress.NormalizeBaseURL(baseURL)
	if err != nil {
		return "", "", nil, errors.New(errors.ErrCodeBadRequest, "invalid base_url: "+err.Error())
	}

	// Using a bot's stored credential requires bot authorization, not only the
	// /ai group's ai:use scope. Human/JWT callers are not gated by scopes.
	if botID != "" {
		if scopes, isAPIKey := middleware.GrantedScopes(c); isAPIKey && !middleware.HasScope(scopes, middleware.ScopeBotsRead) {
			return "", "", nil, errors.New(errors.ErrCodeForbidden, "API key is missing the required scope: "+middleware.ScopeBotsRead)
		}
	}

	// An explicitly supplied key must satisfy the same contract as save.
	if apiKey != "" {
		if err := service.ValidateCustomAPIKeyInput(apiKey); err != nil {
			return "", "", nil, err
		}
	}

	if apiKey != "" && tokenless {
		return "", "", nil, errors.New(errors.ErrCodeValidation, "api_key and tokenless are mutually exclusive")
	}

	// An explicit api_key takes precedence over the bot lookup: POST
	// /ai/custom-models stays unchanged (no bot read) when a key is supplied.
	if apiKey != "" {
		return normalizedURL, apiKey, nil, nil
	}
	if botID == "" {
		return normalizedURL, "", nil, nil
	}

	// No explicit key: load the referenced bot once (tenant-scoped) and apply
	// the stored-token destination/tokenless rules from this authorized record.
	loaded, loadErr := botService.GetByTenantAndID(c.Request.Context(), tenantID, botID)
	if loadErr != nil {
		return "", "", nil, loadErr
	}
	bot = loaded
	storedURL, normalizeErr := egress.NormalizeBaseURL(bot.Config.CustomBaseURL)
	sameDestination := normalizeErr == nil && storedURL == normalizedURL
	if !sameDestination && !tokenless {
		return "", "", nil, errors.New(errors.ErrCodeValidation, "base_url differs from the bot's configured endpoint: provide api_key or set tokenless")
	}
	if sameDestination && !tokenless {
		if bot.Config.CustomAPIKeyUnavailable {
			return "", "", nil, errors.New(errors.ErrCodeValidation, "stored custom_api_key is unavailable; provide a new api_key or set tokenless")
		}
		return normalizedURL, bot.Config.CustomAPIKey, bot, nil
	}
	return normalizedURL, "", bot, nil
}

// resolveCustomValidation is the credential/bot resolution used by
// POST /ai/providers/:provider/validate (custom). Unlike
// resolveCustomDiscoveryWithBot (used by /ai/custom-models, which never loads
// the bot when an explicit api_key is supplied), it ALWAYS loads the authorized
// bot_id (tenant-scoped, after the bots:read gate) so validation can read the
// saved model for the empty-/models probe fallback and the stored style, while
// the credential choice stays independent: explicit api_key wins, tokenless
// sends no token, otherwise the stored-token destination rules apply.
// The database lookup uses ctx (the caller's validation deadline); c is
// only used to read the API-key scopes.
func resolveCustomValidation(ctx context.Context, c *gin.Context, botService *service.BotServiceImpl, tenantID, baseURL, apiKey, botID string, tokenless bool) (normalizedURL, token string, bot *entity.Bot, err error) {
	normalizedURL, err = egress.NormalizeBaseURL(baseURL)
	if err != nil {
		return "", "", nil, errors.New(errors.ErrCodeBadRequest, "invalid base_url: "+err.Error())
	}
	if botID != "" {
		if scopes, isAPIKey := middleware.GrantedScopes(c); isAPIKey && !middleware.HasScope(scopes, middleware.ScopeBotsRead) {
			return "", "", nil, errors.New(errors.ErrCodeForbidden, "API key is missing the required scope: "+middleware.ScopeBotsRead)
		}
	}
	if apiKey != "" {
		if err := service.ValidateCustomAPIKeyInput(apiKey); err != nil {
			return "", "", nil, err
		}
	}
	if apiKey != "" && tokenless {
		return "", "", nil, errors.New(errors.ErrCodeValidation, "api_key and tokenless are mutually exclusive")
	}
	if botID != "" {
		loaded, loadErr := botService.GetByTenantAndID(ctx, tenantID, botID)
		if loadErr != nil {
			return "", "", nil, loadErr
		}
		bot = loaded
	}
	switch {
	case apiKey != "":
		return normalizedURL, apiKey, bot, nil
	case tokenless:
		return normalizedURL, "", bot, nil
	case bot == nil:
		return normalizedURL, "", nil, nil
	}
	storedURL, normalizeErr := egress.NormalizeBaseURL(bot.Config.CustomBaseURL)
	sameDestination := normalizeErr == nil && storedURL == normalizedURL
	if !sameDestination {
		return "", "", nil, errors.New(errors.ErrCodeValidation, "base_url differs from the bot's configured endpoint: provide api_key or set tokenless")
	}
	if bot.Config.CustomAPIKeyUnavailable {
		return "", "", nil, errors.New(errors.ErrCodeValidation, "stored custom_api_key is unavailable; provide a new api_key or set tokenless")
	}
	return normalizedURL, bot.Config.CustomAPIKey, bot, nil
}
```

- [ ] **Step 2: Rodar a verificação** (`Verify`).

---

## Phase 17: Nível 17 do grafo de dependências (Tasks 30)

> **Execution:** non-blocking — level 17 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 30: Testes da sonda `probeCustomEndpoint` — vermelho

**Depends on:** [8, 29]

**Files:**
- Create: `internal/api/handlers/bot_custom_style_probe_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/api/handlers/ -run TestProbeCustomEndpoint -count=1` — **Expected: FAIL** (compilação: `probeCustomEndpoint` indefinida). Task 32 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `entity.CustomAPIStyle*` (Task 4); `egress.Policy`; `apperrors.GetAppError`.
- Produces (Task 32): `probeCustomEndpoint(ctx, policy, baseURL, apiKey, style, model)`: chat `max_tokens: 1`; responses `max_output_tokens: 16` (`custombody.ResponsesMinOutputTokens`); mensagem/input `ping`; Bearer só com token; scan compartilhado + validação de formato: no chat, `choices` não vazio, `message` objeto JSON e nenhum `error` não nulo no topo nem nas escolhas; no responses, `custombody.ValidateResponses` (inclui `text` string obrigatório por parte `output_text` e `output_text` presente/`""` vs ausente/`null`); erros 502 sanitizados (`invalid response` para scan/formato/credencial; `unexpected response` para status/erro/failed).

- [ ] **Step 1: Criar o teste**:

```go
package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	apperrors "github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProbeCustomEndpoint_RequestShapeAndAuth(t *testing.T) {
	type capture struct {
		method, path, auth string
		authPresent        bool
		body               map[string]any
	}
	cases := []struct {
		name, style, wantPath, wantMaxKey, apiKey, responseBody string
		wantMax                                                 int
	}{
		{"chat_completions", entity.CustomAPIStyleChatCompletions, "/v1/chat/completions", "max_tokens", "sk-test-key", `{"choices":[{"message":{"role":"assistant","content":""}}]}`, 1},
		{"responses", entity.CustomAPIStyleResponses, "/v1/responses", "max_output_tokens", "sk-test-key", `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":""}]}]}`, 16},
		{"tokenless", entity.CustomAPIStyleChatCompletions, "/v1/chat/completions", "max_tokens", "", `{"choices":[{"message":{"role":"assistant","content":""}}]}`, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var got capture
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				_, authPresent := r.Header["Authorization"]
				mu.Lock()
				got = capture{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization"), authPresent: authPresent, body: body}
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.responseBody))
			}))
			defer srv.Close()

			err := probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL+"/v1/", tc.apiKey, tc.style, "modelo-1")
			require.NoError(t, err)

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, http.MethodPost, got.method)
			assert.Equal(t, tc.wantPath, got.path)
			assert.Equal(t, "modelo-1", got.body["model"])
			assert.Equal(t, float64(tc.wantMax), got.body[tc.wantMaxKey])
			if tc.wantPath == "/v1/responses" {
				input, ok := got.body["input"].([]any)
				require.True(t, ok)
				require.Len(t, input, 1)
				assert.Equal(t, "ping", input[0].(map[string]any)["content"])
			} else {
				messages, ok := got.body["messages"].([]any)
				require.True(t, ok)
				require.Len(t, messages, 1)
				assert.Equal(t, "ping", messages[0].(map[string]any)["content"])
			}
			if tc.apiKey == "" {
				assert.False(t, got.authPresent, "tokenless probe must not send Authorization")
			} else {
				assert.Equal(t, "Bearer "+tc.apiKey, got.auth)
			}
		})
	}
}

func TestProbeCustomEndpoint_RejectsInvalidBodyInHTTP200(t *testing.T) {
	const apiKey = "sk-test-key"
	cases := []struct {
		name, style, body, wantMessage string
	}{
		{"chat empty object", entity.CustomAPIStyleChatCompletions, `{}`, "custom endpoint returned an invalid response"},
		{"chat empty choices", entity.CustomAPIStyleChatCompletions, `{"choices":[]}`, "custom endpoint returned an invalid response"},
		{"chat null message", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":null}]}`, "custom endpoint returned an invalid response"},
		{"chat duplicate keys", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":{"content":"a"},"message":{"content":"b"}}]}`, "custom endpoint returned an invalid response"},
		{"chat scalar message", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":"text"}]}`, "custom endpoint returned an invalid response"},
		{"chat numeric content", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":{"content":42}}]}`, "custom endpoint returned an invalid response"},
		{"chat numeric content in later choice", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":{"content":"ok"}},{"message":{"content":42}}]}`, "custom endpoint returned an invalid response"},
		{"chat top-level error", entity.CustomAPIStyleChatCompletions, `{"error":{"message":"boom"},"choices":[{"message":{"role":"assistant","content":""}}]}`, "custom endpoint returned an unexpected response"},
		{"chat choice error", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":{"role":"assistant","content":""},"error":{"message":"boom"}}]}`, "custom endpoint returned an unexpected response"},
		{"responses empty object", entity.CustomAPIStyleResponses, `{}`, "custom endpoint returned an invalid response"},
		{"responses no output text", entity.CustomAPIStyleResponses, `{"status":"completed","output":[]}`, "custom endpoint returned an invalid response"},
		{"responses output_text missing text", entity.CustomAPIStyleResponses, `{"output":[{"type":"message","content":[{"type":"output_text"}]}]}`, "custom endpoint returned an invalid response"},
		{"responses output_text null text", entity.CustomAPIStyleResponses, `{"output":[{"type":"message","content":[{"type":"output_text","text":null}]}]}`, "custom endpoint returned an invalid response"},
		{"responses null output_text", entity.CustomAPIStyleResponses, `{"output_text":null}`, "custom endpoint returned an invalid response"},
		{"responses failed status", entity.CustomAPIStyleResponses, `{"status":"failed","output_text":"x"}`, "custom endpoint returned an unexpected response"},
		{"responses in-band error", entity.CustomAPIStyleResponses, `{"error":{"message":"boom"}}`, "custom endpoint returned an unexpected response"},
		{"responses duplicate error key", entity.CustomAPIStyleResponses, `{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`, "custom endpoint returned an invalid response"},
		{"responses case-variant duplicate error key", entity.CustomAPIStyleResponses, `{"error":{"message":"boom"},"Error":null,"output_text":"ok"}`, "custom endpoint returned an invalid response"},
		{"responses split token", entity.CustomAPIStyleResponses, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`, "custom endpoint returned an invalid response"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			err := probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL, apiKey, tc.style, "modelo-1")
			require.Error(t, err)
			appErr := apperrors.GetAppError(err)
			require.NotNil(t, appErr)
			assert.Equal(t, apperrors.ErrCodeBadGateway, appErr.Code)
			assert.Equal(t, http.StatusBadGateway, appErr.StatusCode)
			assert.Equal(t, tc.wantMessage, appErr.Message)
			assert.NotContains(t, err.Error(), apiKey)
		})
	}
}

func TestProbeCustomEndpoint_AcceptsValidPartialResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"par"}]}]}`))
	}))
	defer srv.Close()
	require.NoError(t, probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL, "sk-test-key", entity.CustomAPIStyleResponses, "modelo-1"))
}

func TestProbeCustomEndpoint_TokenlessRejectsDuplicateKeys(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output_text":"ok","output_text":"b"}`))
	}))
	defer srv.Close()
	err := probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL, "", entity.CustomAPIStyleResponses, "modelo-1")
	require.Error(t, err)
	appErr := apperrors.GetAppError(err)
	require.NotNil(t, appErr)
	assert.Equal(t, apperrors.ErrCodeBadGateway, appErr.Code)
	assert.Equal(t, "custom endpoint returned an invalid response", appErr.Message)
}

func TestProbeCustomEndpoint_Non200MapsToSanitized502(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"sk-test-key leaked"}`))
	}))
	defer srv.Close()
	err := probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL, "sk-test-key", entity.CustomAPIStyleResponses, "modelo-1")
	require.Error(t, err)
	appErr := apperrors.GetAppError(err)
	require.NotNil(t, appErr)
	assert.Equal(t, apperrors.ErrCodeBadGateway, appErr.Code)
	assert.Equal(t, "custom endpoint returned an unexpected response", appErr.Message)
	assert.NotContains(t, err.Error(), "sk-test-key")
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL por compilação).

---

## Phase 18: Nível 18 do grafo de dependências (Tasks 31)

> **Execution:** non-blocking — level 18 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 31: Teste de paridade sonda × inferência nos corpos Responses — vermelho

**Depends on:** [11, 30]

**Files:**
- Create: `internal/api/handlers/probe_parity_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/api/handlers/ -run TestProbeAndClientResponsesParity -count=1` — **Expected: FAIL** (compilação: `probeCustomEndpoint` indefinida). Task 32 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `probeCustomEndpoint` (a produzir na Task 32); `openai.NewClient`/`CreateResponse` (Task 11).
- Produces (Task 32 fecha): os mesmos corpos na sonda e em `CreateResponse` com chave e tokenless. Ambos rejeitam `failed`, `error` em 200, corpo vazio/sem texto e duplicatas ASCII/Unicode (incl. `ſtatus` escondendo `"failed"`); aceitam válido/parcial e chaves Unicode distintas; token fragmentado/refletido só é rejeitado com chave.

- [ ] **Step 1: Criar o teste**:

```go
package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/msgfy/linktor/internal/adapters/ai/openai"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
)

func TestProbeAndClientResponsesParity(t *testing.T) {
	const apiKey = "sk-test-key"
	cases := []struct {
		name, body          string
		validWithKey        bool
		credentialSensitive bool
	}{
		{"valid partial", `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"par"}]}]}`, true, false},
		{"valid fallback", `{"status":"completed","output_text":"ok"}`, true, false},
		{"failed status", `{"status":"failed","output_text":"x"}`, false, false},
		{"in-band error", `{"error":{"message":"boom"}}`, false, false},
		{"missing output", `{}`, false, false},
		{"duplicate error key", `{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`, false, false},
		{"case-variant duplicate hiding error", `{"error":{"message":"boom"},"Error":null,"output_text":"ok"}`, false, false},
		{"long s duplicate hiding failed status", `{"status":"failed","\u017ftatus":"completed","output_text":"ok"}`, false, false},
		{"Kelvin sign duplicate", `{"status":"completed","output_text":"ok","key":"a","\u212aey":"b"}`, false, false},
		{"Greek final sigma duplicate", `{"output_text":"ok","Σ":"a","ς":"b"}`, false, false},
		{"distinct dotted capital I", `{"output_text":"ok","i":"a","İ":"b"}`, true, false},
		{"duplicate output_text", `{"output_text":"a","output_text":"b"}`, false, false},
		{"split token", `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`, false, true},
		{"reflected token", `{"output_text":"sk-test-key"}`, false, true},
	}
	modes := []struct{ name, apiKey string }{
		{"with key", apiKey},
		{"tokenless", ""},
	}
	for _, mode := range modes {
		for _, tc := range cases {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()

				valid := tc.validWithKey || (mode.apiKey == "" && tc.credentialSensitive)
				probeErr := probeCustomEndpoint(context.Background(), egress.Policy{AllowLocal: true}, srv.URL, mode.apiKey, entity.CustomAPIStyleResponses, "modelo-1")
				client := openai.NewClient(&openai.ClientConfig{
					APIKey: mode.apiKey, BaseURL: srv.URL, CustomEndpoint: true, AllowLocalEndpoints: true,
				})
				resp, clientErr := client.CreateResponse(context.Background(), &openai.ResponsesRequest{Model: "modelo-1"})
				if valid {
					assert.NoError(t, probeErr, "probe must accept valid body")
					assert.NoError(t, clientErr, "inference must accept valid body")
					return
				}
				assert.Error(t, probeErr, "probe must reject invalid body")
				assert.Error(t, clientErr, "inference must reject invalid body")
				assert.Nil(t, resp)
			})
		}
	}
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL por compilação).

---

## Phase 19: Nível 19 do grafo de dependências (Tasks 32)

> **Execution:** non-blocking — level 19 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 32: `probeCustomEndpoint` com validação compartilhada `custombody`

**Depends on:** [8, 29, 30, 31]

**Files:**
- Modify: `internal/api/handlers/bot.go` — imports (`bytes`, `stderrors "errors"`, `custombody`, `openai`), helper `probeCustomEndpoint` após `fetchCustomModels` (l.899) + `probeValidationError`.

**Verify:** `go test ./internal/api/handlers/ -run 'TestProbeCustomEndpoint|TestProbeAndClientResponsesParity' -count=1` — PASS (Tasks 30/31). `go test ./internal/api/handlers/ -count=1` — PASS.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `custombody` (Task 8); `openai.ChatMessage` do client existente; testes das Tasks 30/31.
- Produces (Tasks 34, 35 consomem): `probeCustomEndpoint(ctx context.Context, policy egress.Policy, baseURL, apiKey, style, model string) error` (respeita o deadline do `ctx` recebido; o `WithTimeout(10s)` interno só limita chamadas diretas e é derivado do pai) com `custombody.ScanJSON` nos dois padrões, `custombody.ValidateResponses` em Responses e, no Chat, `choices` não vazio com primeira `message` não nula e todas as mensagens decodificadas como `*openai.ChatMessage`, sem `error` não nulo no topo nem nas escolhas; `max_output_tokens: custombody.ResponsesMinOutputTokens`; `max_tokens: 1`.

- [ ] **Step 1: Adicionar `probeCustomEndpoint` e `probeValidationError`**:

```go
// probeCustomEndpoint sends a minimal request to the chosen custom endpoint
// using the selected model, so [Validar] fails on unsupported formats and
// errors even under HTTP 200. Chat Completions uses max_tokens: 1;
// the OpenAI Responses API rejects
// max_output_tokens below 16, so the Responses probe uses
// custombody.ResponsesMinOutputTokens and shares body validation with inference.
// The Chat probe uses the inference message type and adds probe-only checks.
func probeCustomEndpoint(ctx context.Context, policy egress.Policy, baseURL, apiKey, style, model string) error {
	normalizedKey := egress.NormalizeAPIKey(apiKey)
	if apiKey != "" && normalizedKey == "" {
		return errors.New(errors.ErrCodeBadRequest, "api_key must not be blank")
	}
	apiKey = normalizedKey

	path := "/chat/completions"
	var payload any
	if style == entity.CustomAPIStyleResponses {
		path = "/responses"
		payload = map[string]any{
			"model":             model,
			"input":             []map[string]string{{"role": "user", "content": "ping"}},
			"max_output_tokens": custombody.ResponsesMinOutputTokens,
		}
	} else {
		payload = map[string]any{
			"model":      model,
			"messages":   []map[string]string{{"role": "user", "content": "ping"}},
			"max_tokens": 1,
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New(errors.ErrCodeBadRequest, "invalid probe request")
	}
	endpoint, err := egress.BuildEndpoint(baseURL, path)
	if err != nil {
		return errors.New(errors.ErrCodeBadRequest, "invalid base_url")
	}

	// The parent context may carry the validation-wide deadline; this only
	// caps a single probe request when called directly.
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New(errors.ErrCodeBadRequest, "invalid base_url")
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	client := egress.NewHTTPClient(policy, 10*time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return errors.New(errors.ErrCodeBadGateway, "failed to reach the custom endpoint")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an unexpected response")
	}
	respBody, err := egress.ReadLimited(resp.Body, egress.MaxResponseBytes)
	if err != nil {
		return errors.New(errors.ErrCodeBadGateway, "failed to read the custom endpoint response")
	}
	if err := custombody.ScanJSON(respBody, apiKey); err != nil {
		return probeValidationError(err)
	}
	if style == entity.CustomAPIStyleResponses {
		var result custombody.ResponsesResponse
		if err := json.Unmarshal(respBody, &result); err != nil {
			return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an invalid response")
		}
		if err := custombody.ValidateResponses(&result, apiKey); err != nil {
			return probeValidationError(err)
		}
		return nil
	}
	var result struct {
		Error   *json.RawMessage `json:"error"`
		Choices []struct {
			Error   *json.RawMessage    `json:"error"`
			Message *openai.ChatMessage `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an invalid response")
	}
	if result.Error != nil {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an unexpected response")
	}
	if len(result.Choices) == 0 {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an invalid response")
	}
	for _, choice := range result.Choices {
		if choice.Error != nil {
			return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an unexpected response")
		}
	}
	if result.Choices[0].Message == nil {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an invalid response")
	}
	return nil
}

// probeValidationError maps shared custombody validation failures to the
// probe's sanitized 502 messages (failed/in-band error is "unexpected";
// invalid body or credential leak is "invalid" and never echoes the token).
func probeValidationError(err error) error {
	if stderrors.Is(err, custombody.ErrResponseFailed) {
		return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an unexpected response")
	}
	return errors.New(errors.ErrCodeBadGateway, "custom endpoint returned an invalid response")
}
```

- [ ] **Step 2: Rodar a verificação** (`Verify`).

---

## Phase 20: Nível 20 do grafo de dependências (Tasks 33)

> **Execution:** non-blocking — level 20 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 33: Ajustar `TestValidate_CustomSameDestinationRule` para a sonda — vermelho

**Depends on:** [32]

**Files:**
- Modify: `internal/api/handlers/ai_validate_test.go` — substituir a função `TestValidate_CustomSameDestinationRule` (l.293-321).

**Verify:** `go test ./internal/api/handlers/ -run TestValidate_CustomSameDestinationRule -count=1` — **Expected: FAIL** (o handler ainda não sonda: `hits == 1` e `probeAuth` vazio; esperado 2 hits em `/v1/models` e `/v1/chat/completions`, Bearer nos dois). Task 35 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: pacote compilando após Task 32 (`probeCustomEndpoint` existe; `ai.go` ainda usa o wrapper antigo).
- Produces (Task 35 fecha): teste com base `srv.URL + "/v1"`, `GET /v1/models` e `POST /v1/chat/completions` (corpo de chat completions válido), Bearer do GET e da sonda verificados separadamente, `hits == 2` na primeira validação e permanece 2 após o 400 de destino diferente.

- [ ] **Step 1: Substituir a função**:

```go
func TestValidate_CustomSameDestinationRule(t *testing.T) {
	var hits atomic.Int32
	var mu sync.Mutex
	var getAuth, probeAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			mu.Lock()
			getAuth = r.Header.Get("Authorization")
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			mu.Lock()
			probeAuth = r.Header.Get("Authorization")
			mu.Unlock()
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":""}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	h, _, _, _, bots := newValidateTest(t)
	bots.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom,
		Config: entity.BotConfig{CustomBaseURL: srv.URL + "/v1", CustomAPIKey: "sk-stored-custom-key"},
	}

	// Same destination after normalization uses the stored token for BOTH the
	// model listing (GET /v1/models) and the probe (POST /v1/chat/completions,
	// the legacy style of a bot saved without api_style).
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL + "/v1/", BotID: "bot-1"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	mu.Lock()
	assert.Equal(t, "Bearer sk-stored-custom-key", getAuth)
	assert.Equal(t, "Bearer sk-stored-custom-key", probeAuth)
	mu.Unlock()
	require.Equal(t, int32(2), hits.Load(), "GET /models + probe")

	// A different destination without api_key/tokenless is rejected with no call.
	w = callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL + "/v2", BotID: "bot-1"})
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "base_url differs from the bot's configured endpoint")
	assert.Equal(t, int32(2), hits.Load(), "rejected destination must not trigger an upstream call")
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL runtime).

---

## Phase 21: Nível 21 do grafo de dependências (Tasks 34)

> **Execution:** non-blocking — level 21 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 34: Testes do validate custom (`ai_validate_style_test.go`) — vermelho

**Depends on:** [29, 32, 33]

**Files:**
- Create: `internal/api/handlers/ai_validate_style_test.go` — único arquivo desta task.

**Verify:** `go test ./internal/api/handlers/ -run 'TestValidate_(CustomProbesChosenAPI|CustomStyleDefaults|CustomStyleNotInheritedFromOtherProvider|CustomAPIStyleValidation|CustomProbeFailureIs502|CustomProbeInvalidBodyIs502|CustomEmptyModelsUsesSavedBotModel|CustomEmptyModelsWithoutModelIs502|CustomEmptyModelsFallbackWithExplicitKeyAndTokenless|CustomDeadlineExhaustionIs502|CustomModelsDeadlineStopsBeforeProbe|CustomResolverContextErrorIs502|CustomLateCancellationAfterValidProbeIs502)' -count=1` — **Expected: FAIL** (compilação: `ValidateProviderModelsRequest.APIStyle`, `customValidationTimeout` e `validationCtxExpired` ainda não existem). Task 35 fecha o verde.

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `ValidateProviderModelsRequest.APIStyle json.RawMessage` + ramo custom com `resolveCustomValidation` (bot carregado mesmo com chave/tokenless) e sonda sempre (Task 35, a produzir); helpers `newValidateTest`, `callValidate`.
- Produces (Task 35 fecha): sonda 1/16; chaves válidas (`sk-test-key`); defaults do bot custom na mesma carga (Bearer salvo no GET e na sonda); não-herança de outro provedor; `api_style`: ausente = default, presente inválido/vazio/`null` em custom → 400, qualquer presença em não-custom → 400 (inclusive vazio e `null`); 502 não-200/corpo inválido/erros em 200/chaves duplicadas (inclusive variante de caixa)/`text` ausente ou `null`; lista vazia com bot `custom` autorizado sonda com o `Model` salvo (200 `models: []`, 2 hits) inclusive com `api_key` digitado (Bearer explícito) e `tokenless` (sem Authorization); sem modelo (nenhum ou bot não-custom) → 502 sem sonda.
- Deadline (override de `customValidationTimeout` nos testes, sem paralelismo): consulta lenta do bot + GET `/models` bem-sucedido + sonda iniciada, com headers e corpo parcial já enviados, cancelada durante a leitura (502 sanitizado antes do timeout de 10 s da sonda). Se GET `/models` esgotar o prazo, o mock observa o cancelamento do GET, a sonda não recebe chamada e a resposta é 502 sanitizado. Esgotamento na consulta ou `context.Canceled` encapsulado pelo repositório → 502 sanitizado sem chamar a rede. Cancelamento tardio com sonda VÁLIDA e leitura completa → 502 sanitizado, provado via override do seam `validationCtxExpired` (o mock fecha o sinal antes de escrever o corpo válido; sem a guarda pós-leitura a resposta seria 200) — determinístico, sem dependência de wall-clock na janela CPU-only entre a leitura e a guarda.

- [ ] **Step 1: Criar o teste**:

```go
package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const validChatProbeResponse = `{"choices":[{"message":{"role":"assistant","content":""}}]}`
const validResponsesProbeResponse = `{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":""}]}]}`

func styleJSON(s string) json.RawMessage {
	raw, _ := json.Marshal(s)
	return raw
}

func TestValidate_CustomProbesChosenAPI(t *testing.T) {
	const apiKey = "sk-test-key"
	for _, tc := range []struct {
		style, wantPath, wantMaxKey, probeResponse string
		wantMax                                    int
	}{
		{entity.CustomAPIStyleChatCompletions, "/chat/completions", "max_tokens", validChatProbeResponse, 1},
		{entity.CustomAPIStyleResponses, "/responses", "max_output_tokens", validResponsesProbeResponse, 16},
	} {
		t.Run(tc.style, func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			var probeBody map[string]any
			var probeAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/models" {
					mu.Lock()
					paths = append(paths, r.URL.Path)
					mu.Unlock()
					_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"},{"id":"modelo-2"}]}`))
					return
				}
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				mu.Lock()
				paths = append(paths, r.URL.Path)
				probeBody = body
				probeAuth = r.Header.Get("Authorization")
				mu.Unlock()
				_, _ = w.Write([]byte(tc.probeResponse))
			}))
			defer srv.Close()

			h, _, _, _, _ := newValidateTest(t)
			w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
				BaseURL: srv.URL, APIKey: apiKey, APIStyle: styleJSON(tc.style),
			})
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, []string{"/models", tc.wantPath}, paths)
			assert.Equal(t, "Bearer "+apiKey, probeAuth)
			assert.Equal(t, "modelo-1", probeBody["model"])
			assert.Equal(t, float64(tc.wantMax), probeBody[tc.wantMaxKey])
		})
	}
}

func TestValidate_CustomStyleDefaultsFromBotOrChatCompletions(t *testing.T) {
	t.Run("saved custom bot style and credential come from the same bot read", func(t *testing.T) {
		var mu sync.Mutex
		var paths []string
		var getAuth, probeAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/models" {
				mu.Lock()
				paths = append(paths, r.URL.Path)
				getAuth = r.Header.Get("Authorization")
				mu.Unlock()
				_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
				return
			}
			mu.Lock()
			paths = append(paths, r.URL.Path)
			probeAuth = r.Header.Get("Authorization")
			mu.Unlock()
			_, _ = w.Write([]byte(validResponsesProbeResponse))
		}))
		defer srv.Close()

		h, _, _, _, bots := newValidateTest(t)
		bots.Bots["bot-1"] = &entity.Bot{
			ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom,
			Config: entity.BotConfig{
				CustomBaseURL: srv.URL, CustomAPIKey: "sk-stored-custom-key",
				CustomAPIStyle: entity.CustomAPIStyleResponses,
			},
		}
		w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL, BotID: "bot-1"})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, []string{"/models", "/responses"}, paths)
		assert.Equal(t, "Bearer sk-stored-custom-key", getAuth)
		assert.Equal(t, "Bearer sk-stored-custom-key", probeAuth)
	})

	t.Run("no bot defaults to chat_completions", func(t *testing.T) {
		var mu sync.Mutex
		var probePath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/models" {
				_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
				return
			}
			mu.Lock()
			probePath = r.URL.Path
			mu.Unlock()
			_, _ = w.Write([]byte(validChatProbeResponse))
		}))
		defer srv.Close()
		h, _, _, _, _ := newValidateTest(t)
		w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		mu.Lock()
		defer mu.Unlock()
		assert.Equal(t, "/chat/completions", probePath)
	})
}

func TestValidate_CustomStyleNotInheritedFromOtherProvider(t *testing.T) {
	var mu sync.Mutex
	var probePath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
			return
		}
		mu.Lock()
		probePath = r.URL.Path
		mu.Unlock()
		_, _ = w.Write([]byte(validChatProbeResponse))
	}))
	defer srv.Close()
	h, _, _, _, bots := newValidateTest(t)
	bots.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderOpenAI,
		Config: entity.BotConfig{
			CustomBaseURL: srv.URL, CustomAPIKey: "sk-dormant-style",
			CustomAPIStyle: entity.CustomAPIStyleResponses,
		},
	}
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL, BotID: "bot-1"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, "/chat/completions", probePath, "style from a non-custom bot must not be inherited")
}

func TestValidate_CustomAPIStyleValidation(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	}))
	defer srv.Close()
	h, _, _, _, _ := newValidateTest(t)

	for _, raw := range []json.RawMessage{styleJSON("bogus"), styleJSON(""), json.RawMessage("null"), json.RawMessage("42")} {
		w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL, APIKey: "sk-test-key", APIStyle: raw})
		assert.Equal(t, http.StatusBadRequest, w.Code, "api_style=%s", raw)
		assert.Contains(t, w.Body.String(), "invalid api_style: must be chat_completions or responses")
	}
	for _, raw := range []json.RawMessage{styleJSON(entity.CustomAPIStyleResponses), styleJSON(""), json.RawMessage("null")} {
		w := callValidate(t, h, "openai", ValidateProviderModelsRequest{APIStyle: raw})
		assert.Equal(t, http.StatusBadRequest, w.Code, "api_style=%s", raw)
		assert.Contains(t, w.Body.String(), "api_style is only supported by the custom provider")
	}
	assert.Zero(t, hits.Load(), "invalid api_style must not reach upstream")
}

func TestValidate_CustomProbeFailureIs502(t *testing.T) {
	const secret = "sk-probe-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"` + secret + `"}}`))
	}))
	defer srv.Close()
	h, _, _, _, _ := newValidateTest(t)
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
		BaseURL: srv.URL, APIKey: secret, APIStyle: styleJSON(entity.CustomAPIStyleResponses),
	})
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.Contains(t, w.Body.String(), "custom endpoint returned an unexpected response")
	assert.NotContains(t, w.Body.String(), secret)
}

func TestValidate_CustomProbeInvalidBodyIs502(t *testing.T) {
	const secret = "sk-test-key"
	cases := []struct {
		name, style, probeBody, wantMessage string
	}{
		{"chat empty object", entity.CustomAPIStyleChatCompletions, `{}`, "custom endpoint returned an invalid response"},
		{"chat numeric content", entity.CustomAPIStyleChatCompletions, `{"choices":[{"message":{"content":42}}]}`, "custom endpoint returned an invalid response"},
		{"responses empty object", entity.CustomAPIStyleResponses, `{}`, "custom endpoint returned an invalid response"},
		{"responses failed in 200", entity.CustomAPIStyleResponses, `{"status":"failed","output_text":"x"}`, "custom endpoint returned an unexpected response"},
		{"responses error in 200", entity.CustomAPIStyleResponses, `{"error":{"message":"boom"}}`, "custom endpoint returned an unexpected response"},
		{"responses duplicate error key", entity.CustomAPIStyleResponses, `{"status":"completed","output_text":"ok","error":null,"error":{"message":"boom"}}`, "custom endpoint returned an invalid response"},
		{"responses case-variant duplicate error key", entity.CustomAPIStyleResponses, `{"error":{"message":"boom"},"Error":null,"output_text":"ok"}`, "custom endpoint returned an invalid response"},
		{"responses output_text missing text", entity.CustomAPIStyleResponses, `{"output":[{"type":"message","content":[{"type":"output_text"}]}]}`, "custom endpoint returned an invalid response"},
		{"responses output_text null text", entity.CustomAPIStyleResponses, `{"output":[{"type":"message","content":[{"type":"output_text","text":null}]}]}`, "custom endpoint returned an invalid response"},
		{"responses null output_text", entity.CustomAPIStyleResponses, `{"output_text":null}`, "custom endpoint returned an invalid response"},
		{"responses split token", entity.CustomAPIStyleResponses, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"sk-test-"},{"type":"output_text","text":"key"}]}]}`, "custom endpoint returned an invalid response"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/models" {
					_, _ = w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
					return
				}
				_, _ = w.Write([]byte(tc.probeBody))
			}))
			defer srv.Close()
			h, _, _, _, _ := newValidateTest(t)
			w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
				BaseURL: srv.URL, APIKey: secret, APIStyle: styleJSON(tc.style),
			})
			assert.Equal(t, http.StatusBadGateway, w.Code)
			assert.Contains(t, w.Body.String(), tc.wantMessage)
			assert.NotContains(t, w.Body.String(), secret)
		})
	}
}

func TestValidate_CustomEmptyModelsUsesSavedBotModel(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	var probeBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/models" {
			mu.Lock()
			paths = append(paths, r.URL.Path)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		var body map[string]any
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		mu.Lock()
		paths = append(paths, r.URL.Path)
		probeBody = body
		mu.Unlock()
		_, _ = w.Write([]byte(validChatProbeResponse))
	}))
	defer srv.Close()

	h, _, _, _, bots := newValidateTest(t)
	bots.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom, Model: "modelo-salvo",
		Config: entity.BotConfig{CustomBaseURL: srv.URL, CustomAPIKey: "sk-stored-custom-key"},
	}
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL, BotID: "bot-1"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"/models", "/chat/completions"}, paths)
	assert.Equal(t, "modelo-salvo", probeBody["model"], "empty model list falls back to the authorized custom bot's saved model")
	assert.Contains(t, w.Body.String(), `"models":[]`)
}

func TestValidate_CustomEmptyModelsWithoutModelIs502(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	h, _, _, _, bots := newValidateTest(t)
	// A non-custom bot's saved model must not be borrowed to probe custom.
	bots.Bots["bot-1"] = &entity.Bot{
		ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderOpenAI, Model: "gpt-4",
		Config: entity.BotConfig{CustomBaseURL: srv.URL, CustomAPIKey: "sk-stored-custom-key"},
	}
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{BaseURL: srv.URL, BotID: "bot-1"})
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.Contains(t, w.Body.String(), "no model available to validate the custom endpoint")
	assert.Equal(t, int32(1), hits.Load(), "no probe request without a model to probe")
}

func TestValidate_CustomEmptyModelsFallbackWithExplicitKeyAndTokenless(t *testing.T) {
	const apiKey = "sk-test-key"
	for _, tc := range []struct {
		name              string
		apiKey            string
		tokenless         bool
		wantAuth          string
		wantAuthPresent   bool
	}{
		{"typed key", apiKey, false, "Bearer " + apiKey, true},
		{"tokenless", "", true, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			var probeBody map[string]any
			var probeAuth string
			var authPresent bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/models" {
					mu.Lock()
					paths = append(paths, r.URL.Path)
					mu.Unlock()
					_, _ = w.Write([]byte(`{"data":[]}`))
					return
				}
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				_, present := r.Header["Authorization"]
				mu.Lock()
				paths = append(paths, r.URL.Path)
				probeBody = body
				probeAuth = r.Header.Get("Authorization")
				authPresent = present
				mu.Unlock()
				_, _ = w.Write([]byte(validResponsesProbeResponse))
			}))
			defer srv.Close()

			h, _, _, _, bots := newValidateTest(t)
			bots.Bots["bot-1"] = &entity.Bot{
				ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom, Model: "modelo-salvo",
				Config: entity.BotConfig{
					CustomBaseURL: srv.URL, CustomAPIKey: "sk-stored-custom-key",
					CustomAPIStyle: entity.CustomAPIStyleResponses,
				},
			}
			w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
				BaseURL: srv.URL, APIKey: tc.apiKey, Tokenless: tc.tokenless, BotID: "bot-1",
			})
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			mu.Lock()
			defer mu.Unlock()
			// The authorized bot still supplies the saved model and style; the
			// credential choice is independent (explicit key wins, tokenless
			// sends no Authorization).
			assert.Equal(t, []string{"/models", "/responses"}, paths)
			assert.Equal(t, "modelo-salvo", probeBody["model"])
			assert.Equal(t, tc.wantAuthPresent, authPresent)
			assert.Equal(t, tc.wantAuth, probeAuth)
		})
	}
}

type validateBotLookupRepo struct {
	*mockBotRepository
	find func(context.Context, string) (*entity.Bot, error)
}

func (r *validateBotLookupRepo) FindByID(ctx context.Context, id string) (*entity.Bot, error) {
	return r.find(ctx, id)
}

func TestValidate_CustomDeadlineExhaustionIs502(t *testing.T) {
	oldTimeout := customValidationTimeout
	customValidationTimeout = time.Second
	t.Cleanup(func() { customValidationTimeout = oldTimeout })

	// Each stage would finish in its own timeout. Lookup + GET fit within
	// the shared timeout, but all three together do not (350 + 350 + 500 ms).
	const stageDelay = 350 * time.Millisecond
	var modelsResponded, probeStarted, probeResponded atomic.Bool
	probeCanceled := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			time.Sleep(stageDelay)
			w.Header().Set("Content-Type", "application/json")
			_, err := w.Write([]byte(`{"data":[{"id":"modelo-1"}]}`))
			modelsResponded.Store(err == nil)
		case r.Method == http.MethodPost && r.URL.Path == "/chat/completions":
			// Drain the request so net/http can observe the peer disconnect.
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				return
			}
			probeStarted.Store(true)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, validChatProbeResponse[:1])
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				probeCanceled <- struct{}{}
			case <-time.After(500 * time.Millisecond):
				probeResponded.Store(true)
				_, _ = io.WriteString(w, validChatProbeResponse[1:])
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	h, _, _, _, bots := newValidateTest(t)
	bots.Bots["bot-1"] = &entity.Bot{ID: "bot-1", TenantID: "tenant-1", Provider: entity.AIProviderCustom}
	repo := &validateBotLookupRepo{mockBotRepository: bots, find: func(ctx context.Context, id string) (*entity.Bot, error) {
		time.Sleep(stageDelay)
		return bots.FindByID(ctx, id)
	}}
	h.botService = service.NewBotService(repo, nil, nil, nil, nil, nil)

	start := time.Now()
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
		BaseURL: srv.URL, APIKey: "sk-test-key", BotID: "bot-1", APIStyle: styleJSON(entity.CustomAPIStyleChatCompletions),
	})
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "custom validation timed out or was canceled")
	assert.Less(t, time.Since(start), 3*time.Second, "the 10s probe timeout must not fire")
	assert.True(t, modelsResponded.Load(), "GET /models must return the model list")
	assert.True(t, probeStarted.Load(), "the probe must start before the shared deadline")
	select {
	case <-probeCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("the upstream probe did not observe request cancellation")
	}
	assert.False(t, probeResponded.Load(), "the probe must be canceled before completing its body")
}

func TestValidate_CustomModelsDeadlineStopsBeforeProbe(t *testing.T) {
	oldTimeout := customValidationTimeout
	customValidationTimeout = 500 * time.Millisecond
	t.Cleanup(func() { customValidationTimeout = oldTimeout })

	var modelsHits, probeHits atomic.Int32
	modelsCanceled := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			modelsHits.Add(1)
			select {
			case <-r.Context().Done():
				modelsCanceled <- struct{}{}
			case <-time.After(2 * time.Second):
				// Unblock even if GET used the original context. In that
				// case it would get a valid list, but miss the assertion
				// below that the GET itself observed cancellation.
				_, _ = io.WriteString(w, `{"data":[{"id":"modelo-1"}]}`)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/chat/completions":
			probeHits.Add(1)
			_, _ = io.WriteString(w, validChatProbeResponse)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	h, _, _, _, _ := newValidateTest(t)
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
		BaseURL: srv.URL, APIKey: "sk-test-key", APIStyle: styleJSON(entity.CustomAPIStyleChatCompletions),
	})
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "custom validation timed out or was canceled")
	assert.Equal(t, int32(1), modelsHits.Load(), "GET /models must start")
	select {
	case <-modelsCanceled:
	case <-time.After(2 * time.Second):
		t.Error("GET /models did not observe the shared deadline")
	}
	assert.Zero(t, probeHits.Load(), "the server must not receive a probe after the GET exhausts the deadline")
}

func TestValidate_CustomResolverContextErrorIs502(t *testing.T) {
	oldTimeout := customValidationTimeout
	customValidationTimeout = 100 * time.Millisecond
	t.Cleanup(func() { customValidationTimeout = oldTimeout })

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"deadline", context.DeadlineExceeded},
		{"canceled", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var upstreamHits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamHits.Add(1)
				http.NotFound(w, r)
			}))
			defer srv.Close()

			h, _, _, _, bots := newValidateTest(t)
			repo := &validateBotLookupRepo{mockBotRepository: bots, find: func(ctx context.Context, _ string) (*entity.Bot, error) {
				cause := tc.err
				if cause == context.DeadlineExceeded {
					select {
					case <-ctx.Done():
						require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
						cause = ctx.Err()
					case <-time.After(2 * time.Second):
						t.Fatal("the bot lookup did not receive the validation deadline")
					}
				}
				// Match BotRepository.FindByID wrapping a database error.
				return nil, errors.Wrap(cause, errors.ErrCodeInternal, "failed to find bot")
			}}
			h.botService = service.NewBotService(repo, nil, nil, nil, nil, nil)

			w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
				BaseURL: srv.URL, APIKey: "sk-test-key", BotID: "bot-1",
			})
			assert.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
			assert.Contains(t, w.Body.String(), "custom validation timed out or was canceled")
			assert.NotContains(t, w.Body.String(), "failed to find bot")
			assert.Zero(t, upstreamHits.Load(), "a failed lookup must stop before GET /models")
		})
	}
}

func TestValidate_CustomLateCancellationAfterValidProbeIs502(t *testing.T) {
	// The wall-clock window between a fully-read valid probe and the
	// post-read checks is CPU-only, so wall-clock cannot land the deadline
	// there deterministically. The probe mock closes probeServed BEFORE
	// writing the full valid response, and the validationCtxExpired override
	// reports expiry only after that signal: every I/O succeeds (the probe
	// body is read completely), the checks after the probe read observe the
	// expired state, and the pre-200 guard must turn it into a sanitized 502.
	// Without the post-probe/pre-200 guard the handler would return 200.
	probeServed := make(chan struct{})
	var probeServedOnce sync.Once
	oldExpired := validationCtxExpired
	validationCtxExpired = func(context.Context) error {
		select {
		case <-probeServed:
			return context.DeadlineExceeded
		default:
			return nil
		}
	}
	t.Cleanup(func() { validationCtxExpired = oldExpired })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"modelo-1"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/chat/completions":
			probeServedOnce.Do(func() { close(probeServed) })
			_, _ = io.WriteString(w, validChatProbeResponse)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	h, _, _, _, _ := newValidateTest(t)
	w := callValidate(t, h, "custom", ValidateProviderModelsRequest{
		BaseURL: srv.URL, APIKey: "sk-test-key", APIStyle: styleJSON(entity.CustomAPIStyleChatCompletions),
	})
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "custom validation timed out or was canceled")
}
```

- [ ] **Step 2: Rodar e registrar o vermelho** (`Verify`; Expected FAIL por compilação).

---

## Phase 22: Nível 22 do grafo de dependências (Tasks 35)

> **Execution:** non-blocking — level 22 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 35: `POST /ai/providers/:provider/validate` — presença de `api_style`, bot autorizado + credencial independente e sonda

**Depends on:** [29, 32, 33, 34]

**Files:**
- Modify: `internal/api/handlers/ai.go` — imports `context`, `encoding/json`, `strings` e `time`, `customValidationTimeout` + seam `validationCtxExpired` (perto de `maxCompletionTokens`, l.18), `ValidateProviderModelsRequest` (l.404-409), godoc e validação/ramo custom de `ValidateProviderModels` (l.411-473).

**Verify:** `go test ./internal/api/handlers/ -run 'TestValidate(_CustomSameDestinationRule|_CustomProbesChosenAPI|_CustomStyleDefaultsFromBotOrChatCompletions|_CustomStyleNotInheritedFromOtherProvider|_CustomAPIStyleValidation|_CustomProbeFailureIs502|_CustomProbeInvalidBodyIs502|_CustomEmptyModelsUsesSavedBotModel|_CustomEmptyModelsWithoutModelIs502|_CustomEmptyModelsFallbackWithExplicitKeyAndTokenless|_CustomDeadlineExhaustionIs502|_CustomModelsDeadlineStopsBeforeProbe|_CustomResolverContextErrorIs502|_CustomLateCancellationAfterValidProbeIs502)' -count=1` — PASS (Tasks 33/34). `go test ./internal/api/handlers/ -count=1` — PASS (pacote inteiro; Tasks 33/34 são dependências).

**Commit (controller only):** The implementer leaves changes uncommitted. The controller commits only the file in `Files:` after the implementer reports back, before task review.

**Interfaces:**
- Consumes: `probeCustomEndpoint` (Task 32), `resolveCustomValidation` (Task 29); `entity.CustomAPIStyleChatCompletions/Responses` (Task 4); testes das Tasks 33/34.
- Produces: `customValidationTimeout = 12 * time.Second` (abaixo do `WriteTimeout` de 15 s de `cmd/server/main.go:1834`) e um único `validationCtx` via `context.WithTimeout`, passado a `resolveCustomValidation` (consulta do bot), `fetchCustomModels` e `probeCustomEndpoint`. O ramo custom verifica o contexto após cada etapa via `validationCtxExpired` (seam de teste no padrão de `customValidationTimeout`), também com retorno `nil`, e imediatamente antes de `RespondSuccess`, após montar a lista; sonda válida com leitura completa + cancelamento tardio (forçado pelo seam) → 502 sanitizado (Task 34, `TestValidate_CustomLateCancellationAfterValidProbeIs502`). Prazo esgotado, cancelamento ou erro de contexto encapsulado → 502 sanitizado; GET cancelado não inicia a sonda. O godoc de `ValidateProviderModels` descreve as três etapas e o deadline total sem atribuir ao `/validate` o helper de `/ai/custom-models`.
- `ValidateProviderModelsRequest.APIStyle json.RawMessage` (`json:"api_style,omitempty"`); `nil` só na omissão, `null` explícito conta como presença. Qualquer presença em não-custom → 400 `"api_style is only supported by the custom provider"`; em custom somente as strings `"chat_completions"`/`"responses"` são válidas, demais valores (incluindo `null` e `""`) → 400 `"invalid api_style: must be chat_completions or responses"`. No ramo custom: `resolveCustomValidation` carrega o bot autorizado sempre que `bot_id != ""`, com credencial independente (chave explícita ou tokenless, mutuamente exclusivos; senão regras do token salvo); estilo explícito > `bot.Config.EffectiveCustomAPIStyle()` se o bot é `custom` > `chat_completions`. Após `fetchCustomModels`, usar `customModels[0].ID`, ou `bot.Model` não vazio do bot `custom` autorizado, ou falhar com 502 `"no model available to validate the custom endpoint"` sem sonda; erro de sonda propaga 502; sucesso retorna 200 `{provider, models}` (vazio quando lista vazia).

- [ ] **Step 1: Imports** (`context`, `encoding/json`, `strings`, `time`), deadline total e request (`omitempty` mantém omissão nas chamadas de teste que serializam a struct):

```go
// customValidationTimeout bounds the bot lookup, GET /models, and probe
// below the server's 15s WriteTimeout, leaving time to serialize a response.
// Tests override it to exercise the timeout path.
var customValidationTimeout = 12 * time.Second

// validationCtxExpired mirrors validationCtx.Err() at the response gate. The
// wall-clock window between a fully-read valid probe and the post-read checks
// is CPU-only, so a black-box test cannot land the deadline there; tests
// override it (same pattern as customValidationTimeout) to prove that a late
// cancellation after a valid probe still yields a sanitized 502.
var validationCtxExpired = func(ctx context.Context) error { return ctx.Err() }

type ValidateProviderModelsRequest struct {
	BaseURL   string `json:"base_url"`
	APIKey    string `json:"api_key"`
	BotID     string `json:"bot_id"`
	Tokenless bool   `json:"tokenless"`
	// Keep explicit JSON null distinct from an omitted field (nil).
	APIStyle json.RawMessage `json:"api_style,omitempty"`
}
```

- [ ] **Step 2: Validações** — após o bloco `if req.BaseURL != "" && !isCustom`:

```go
	if req.APIStyle != nil && !isCustom {
		RespondValidationError(c, "api_style is only supported by the custom provider", nil)
		return
	}
	var requestedStyle string
	if req.APIStyle != nil {
		// JSON null leaves the zero string, which is not a valid style.
		if err := json.Unmarshal(req.APIStyle, &requestedStyle); err != nil ||
			(requestedStyle != entity.CustomAPIStyleChatCompletions && requestedStyle != entity.CustomAPIStyleResponses) {
			RespondValidationError(c, "invalid api_style: must be chat_completions or responses", nil)
			return
		}
	}
```

- [ ] **Step 3: Ramo custom** — substituir todo o bloco `if isCustom` após `ctx := c.Request.Context()`:

```go
	if isCustom {
		// Bound the authorized bot lookup, GET /models, and probe together
		// below the server's 15s WriteTimeout so we can still return a 502.
		validationCtx, cancel := context.WithTimeout(ctx, customValidationTimeout)
		defer cancel()
		respondValidationError := func(err error) bool {
			if ctxErr := validationCtxExpired(validationCtx); ctxErr != nil || stderrors.Is(err, context.DeadlineExceeded) || stderrors.Is(err, context.Canceled) {
				err = errors.New(errors.ErrCodeBadGateway, "custom validation timed out or was canceled")
			}
			if err == nil {
				return false
			}
			RespondError(c, err)
			return true
		}
		// resolveCustomValidation enforces the bots:read gate, loads the
		// authorized bot even with an explicit api_key/tokenless (model/style
		// fallback) while keeping the credential choice independent.
		normalizedURL, apiKey, bot, err := resolveCustomValidation(validationCtx, c, h.botService, tenantID, req.BaseURL, req.APIKey, req.BotID, req.Tokenless)
		if respondValidationError(err) {
			return
		}
		apiStyle := entity.CustomAPIStyleChatCompletions
		if req.APIStyle != nil {
			apiStyle = requestedStyle
		} else if bot != nil && bot.Provider == entity.AIProviderCustom {
			apiStyle = bot.Config.EffectiveCustomAPIStyle()
		}
		customModels, err := fetchCustomModels(validationCtx, h.egressPolicy, normalizedURL, apiKey)
		if respondValidationError(err) {
			return
		}
		// Empty model list: probe with the authorized custom bot's saved model
		// when available; without any model to probe the style cannot be
		// validated, so fail with 502 without calling the probe.
		probeModel := ""
		if len(customModels) > 0 {
			probeModel = customModels[0].ID
		} else if bot != nil && bot.Provider == entity.AIProviderCustom && strings.TrimSpace(bot.Model) != "" {
			probeModel = bot.Model
		} else {
			respondValidationError(errors.New(errors.ErrCodeBadGateway, "no model available to validate the custom endpoint"))
			return
		}
		err = probeCustomEndpoint(validationCtx, h.egressPolicy, normalizedURL, apiKey, apiStyle, probeModel)
		if respondValidationError(err) {
			return
		}
		models := make([]string, 0, len(customModels))
		for _, m := range customModels {
			models = append(models, m.ID)
		}
		if respondValidationError(nil) {
			return
		}
		RespondSuccess(c, gin.H{"provider": string(provider), "models": models})
		return
	}
```

- [ ] **Step 4: Godoc de `ValidateProviderModels` (l.411-416)** — substituir pelo texto abaixo (sem mencionar helper compartilhado com `/ai/custom-models`):

```go
// ValidateProviderModels lists the models a provider exposes with the
// effective credential: typed api_key > the bot's stored override (same
// provider only) > global UI credential > env. The typed key is validated
// like a save but never persisted by this endpoint. The custom branch uses
// resolveCustomValidation: it always loads the authorized bot_id (even with a
// typed api_key or tokenless) for the stored style and empty-list model
// fallback, isolates the credential choice (same-destination token, tokenless,
// bots:read gate for API-key callers), and shares one validation-wide deadline
// across the bot lookup, GET /models, and the API style probe. The deadline is
// below the server WriteTimeout; timeout or cancellation returns 502.
// POST /ai/custom-models keeps resolveCustomDiscoveryWithBot,
// where an explicit api_key wins without loading the bot.
```

- [ ] **Step 5: Rodar a verificação** (`Verify`).

---

## Checkpoint final (controller — sem commit próprio)

> **Execution:** roda depois que todas as tasks acima estiverem aprovadas e commitadas. Não é uma task de arquivo; consolida a verificação que cruza pacotes (inclui rodar juntos os testes das Tasks 33/34/35 e a suíte completa).

- [ ] **Go (na raiz do repo):**

```bash
go vet ./...
go build ./...
go test -race -count=1 ./...
```

Expected: tudo PASS (`go test -race` conforme `.github/workflows/ci.yml` backend job).

- [ ] **Go integração de DB (guardas SQL, inclui a Task 22/23)**, com o Postgres de teste do job `migrations` (`LINKTOR_DATABASE_HOST/PORT/USER/PASSWORD/DATABASE`):

```bash
go test -tags=integration -count=1 ./internal/infrastructure/database/...
```

Expected: PASS.

- [ ] **Admin (em `web/admin`, Node 24/npm 11; `npm ci --no-audit --no-fund` se `node_modules` ausente; `npx playwright install chromium` na primeira vez — CI Linux usa `npx playwright install --with-deps chromium`):**

```bash
node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false
npx playwright test e2e/bots-custom.spec.ts
```

Expected: PASS. Se a porta 3000 estiver ocupada, use `--config playwright.local.config.ts` com o admin manual em :3100.

- [ ] **Higiene:** `git status --short` sem arquivos não intencionais; um commit por task (controller commita apenas o arquivo em `Files:` de cada task, rodando `code-review-graph update` antes; `code-review-graph build` se o índice for de outra branch).
