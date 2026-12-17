# Credenciais e Seleção de Modelos dos Provedores de IA — Plano de Implementação

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Permitir que cada bot e o deployment tenham sua própria credencial de provedor de IA (precedência `token do bot > credencial global da UI > env`), com validação de token e listagem real de modelos por adapter, bloqueio por política de credencial e gestão no admin — sem expor tokens em respostas, erros, logs ou auditoria.

**Architecture:** Registro estático dos 7 provedores em `internal/application/service` (policy/global_credential/env_key/default_model); a `AIProviderFactory` resolve provedores sob demanda via builders injetados no `cmd/server/main.go` (adapters importam service — nunca o contrário), com cache por `(provider, fingerprint da credencial)` invalidado quando a credencial global muda. Credenciais globais ficam na tabela `ai_provider_credentials` (migration 00021), cifradas com `pkg/crypto.Encryptor` (`EncryptPlaintext`/`Decrypt`, prefixo `enc:v1:`), e o override por bot (`BotConfig.ProviderAPIKey`) segue exatamente o padrão de `custom_api_key` (cifrado, redigido, preservado/limpo atomicamente no SQL). O admin ganha `ProviderTokenField` (input + [Validar]) e `ModelCombobox` (autocomplete pesquisável) usados no formulário de bot (criar/editar) e na nova seção Configurações → Provedores de IA; `POST /ai/providers/:provider/validate` é o único caminho de validação/descoberta da UI.

**Tech Stack:** Go 1.26 + Gin + zap (`pkg/logger`) + `github.com/jackc/pgx/v5` + migrations goose + `github.com/stretchr/testify` (backend); Next.js + TypeScript + Radix UI + `@tanstack/react-query` (web/admin).

**Spec:** `docs/superpowers/2026-12-17-112654-ai-provider-tokens/spec-ai-provider-tokens.md` (issue #11)

## Global Constraints

- Matriz de provedores (decisão 1 da spec, verbatim): `openai` required/global_credential=true; `anthropic` required/true; `openrouter` required/true; `opencode-go` required/true; `opencode-zen` required/true; `ollama` optional/true; `custom` optional/**false**. `none` existe como política para provedores futuros sem credencial.
- Precedência efetiva (decisão 3): `token do bot > credencial global da UI > env`. Para operações sem bot: global da UI > env. Remover a credencial da UI volta a usar a env; a env não pode ser "desconectada" pela UI. A env é lida uma vez no boot (mudança de env exige restart; mudança pela UI/DB é imediata).
- Override por bot (decisão 5): `BotConfig.ProviderAPIKey` (`json:"provider_api_key,omitempty"`), `ProviderAPIKeyUnavailable` (`json:"-"`) e `ClearProviderAPIKey` (`json:"-"`, write-only). Cifrado em repouso pelo `BotRepository`, redigido para `__redacted__` em `Bot.MarshalJSON`, nunca retornado em claro, preservado atomicamente no SQL quando o update vem vazio/ausente/`__redacted__`, removido quando `clear_provider_api_key: true` (400 se junto com token novo). `provider_api_key` é rejeitado para `provider == "custom"`. Trocar o provider **não transporta** o override antigo.
- Bloqueio por política (decisão 6): `required` sem credencial efetiva → `400 BAD_REQUEST` com mensagem `"AI provider <x> requires an API token"` em Create/Update/Test; inferência em runtime (`GetForBot`) → erro claro. `optional` (`ollama`, `custom`) nunca bloqueia. `custom` mantém integralmente as regras atuais de URL/token/tokenless. `validateModel` inalterado.
- Credencial global (decisão 2): tabela `ai_provider_credentials` (uma linha por provedor, `provider` PK); escrita com `EncryptPlaintext` (nunca confia no prefixo `enc:v1:` do cliente); leitura com `Decrypt`; ciphertext indecifrável = credencial **indisponível** (log sem token, não é "sem token" silencioso; provedor `required` fica bloqueado até substituir/remover). `custom` não aceita credencial global.
- Endpoints globais (decisão 7): grupo protegido com `RequireRole("admin", "owner")`; `GET /api/v1/settings/ai-providers`, `PUT/DELETE /api/v1/settings/ai-providers/:provider/token`; auditoria `ai_provider_credential.set`/`ai_provider_credential.delete` com `resource_type: "ai_provider_credential"`, `resource_id: <provider>` e `changes` **sem o token**; ator de `CurrentActor(c)`; tenant do ator. Nunca retornar o token, nem mascarado.
- Validação/listagem (decisão 9): `POST /api/v1/ai/providers/:provider/validate` no grupo `/ai` existente (gate `ScopeAiUse`; `bot_id` por API key exige `bots:read`, como `POST /ai/custom-models`). Precedência `api_key digitado > credencial salva do bot > global da UI > env`. `api_key`+`tokenless` mutuamente exclusivos; `tokenless` só para `custom`; `base_url` só para `custom`; o token digitado **não é persistido** por este endpoint. `GET /ai/providers/:provider/models` e `POST /ai/custom-models` continuam existindo (testes atuais seguem valendo).
- Listagem real (decisão 10): cada adapter ganha `ListModels(ctx)`; sem fallback estático na validação; tokens nunca em erro/log; IDs com formas da credencial filtrados com `upstreamerr.NewKeyForms`; Anthropic pagina (`has_more`/`last_id`) com limite de segurança; OpenRouter faz `GET /key` antes de `/models`; Ollama lê o endpoint de tags pelo client existente (`GET {baseURL}/tags`; a base default `http://localhost:11434/api` já inclui `/api` — nunca duplicar), Bearer só com token; `custom` reutiliza `fetchCustomModels`/egress policy.
- UI (decisões 11–13): `ProviderTokenField` e `ModelCombobox` sem dependência nova (Radix Popover/Input/Button/ScrollArea existentes); mesmo visual/comportamento em todos os provedores e nas duas telas de bot; remover o botão **Ver modelos** e o `Select` estático de modelo; provedores/labels/regra de credencial do select vêm do registro via API (nada de `providerConfigs` estático); chaves i18n nos 3 locales (`pt-BR`, `en`, `es`); `custom` envia `tokenless: true` ao limpar token.
- Arquitetura existente (confirmada no código): `internal/application/service` **não importa** `internal/adapters/ai/*` (builders/hook injetados no `cmd/server/main.go`, padrão do `SetCustomProviderBuilder` atual); cifragem via `pkg/crypto.Encryptor` (AES-256-GCM, `enc:v1:`) no padrão de `internal/infrastructure/database/bot_secrets.go`; egress policy (`internal/egress`) para `custom`; auditoria tenant-scoped via `service.AuditService.Record(ctx, tenantID, actor, action, resourceType, resourceID, changes)` (`internal/application/service/audit.go:33`) com `CurrentActor(c)` (`internal/api/handlers/audit.go:26`).
- Migração: goose (`-- +goose Up` / `-- +goose Down`), arquivo `internal/infrastructure/database/migrations/00021_ai_provider_credentials.sql` (próxima após `00020_drop_duplicate_message_index.sql`), aplicada por `PostgresDB.RunMigrations` (embed `all:migrations`).
- Testes: Go + `github.com/stretchr/testify`; adapters/handlers com `httptest`; testes de integração de banco atrás da build tag `integration` (padrão `bot_secrets_integration_test.go`, Postgres via env `LINKTOR_DATABASE_*`). O admin **não tem runner de testes de componente**: verificação = type-check `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` em `web/admin` + checklist manual quando a spec exigir. **Pré-requisito do type-check**: `web/admin/node_modules` não existe em checkout novo (há `package-lock.json`); antes do primeiro type-check rodar `npm ci --prefix web/admin --no-audit --no-fund` (raiz do repo).
- Convenções do repo: godoc/código em inglês; mudanças cirúrgicas (S3); TDD (E4); commits conventional-commit em pt-BR (`feat(ai): ...`, `test(ai): ...`, `fix(ai): ...` — histórico da branch). **Antes de cada commit**, na raiz do repo: `code-review-graph update` (se a saída informar índice de outra branch: `code-review-graph build`) — AGENTS.md.

## Review Focus

Modos de falha que a spec implica e onde cada um fica pinado:

1. **Token vazando em erro/log/auditoria/resposta** (o mais provável de morder): erros de listagem sanitizados, `changes` de auditoria sem token, GET/PUT/DELETE de credencial sem token (nem mascarado), IDs de modelo que ecoam a chave filtrados. → pinado em `TestAIProviderCredentialHandler_SetToken_StoredAuditedWithoutToken` e `TestAIProviderCredentialHandler_List_SevenProvidersNoToken` (Task 10), `TestValidateProviderModels_ResponseShape` e `TestValidateProviderModels_NoPersistence` (Task 11), testes de erro/eco por adapter (Tasks 12–14) e `TestBot_MarshalJSON_RedactsProviderAPIKey` (Task 2).
2. **Credencial global indecifrável** (chave errada/tampering): provedor `required` bloqueado mesmo com env presente; `optional` sem token sem bloquear; bot com override indecifrável bloqueado com mensagem clara. → pinado em `TestAIProviderFactory_ResolveCredential_RequiredUnavailableGlobalBlocks` e `TestAIProviderFactory_GetForBot_OverrideUnavailable` (Task 7), `TestAIProviderCredentialHandler_List_Sources` (Task 10), `TestBotService_Test_RequiredUnavailableOverrideBlocks` (Task 8) e `TestBotSecrets_restore_ProviderAPIKeyUndecryptable` (Task 3).
3. **Herança de override ao trocar de provedor** (bot openai→anthropic sem token novo não pode carregar a chave antiga): → pinado em `TestBotService_Update_ProviderSwitchClearsOverride` e `TestBotService_Update_ProviderSwitchToRequiredBlockedWithoutFallback` (Task 8).
4. **`bot_id` de outro tenant no validate** (IDOR): token salvo de outro tenant não resolve nem vaza. → pinado em `TestValidateProviderModels_BotIDOtherTenant404NoUpstream` (Task 11, via `GetByTenantAndID` tenant-scoped).
5. **`custom` com URL trocada + token salvo**: token salvo só quando o destino normalizado é o mesmo; URL nova exige `api_key` ou `tokenless` (regra existente preservada). → pinado em `TestValidate_CustomSameDestinationRule` (Task 11) + regressão dos testes atuais de `/ai/custom-models`.
6. **Ollama/Custom sem token**: listagem sem header `Authorization` (não enviar `Bearer ` vazio); Ollama fora do ar = erro de validação, não "token rejeitado". → pinado em `TestOllamaProvider_ListModels_NoAuthHeaderWithoutToken` (Task 14) e `TestValidateProviderModels_OptionalWithoutTokenCallsUpstream` (Task 11).
7. **Persistência acidental ao clicar [Validar]**: o endpoint de validação nunca grava credencial. → pinado em `TestValidateProviderModels_NoPersistence` (Task 11).
8. **Token só com espaços** (whitespace-only): conta como ausente (normalização `egress.NormalizeAPIKey`), não como credencial válida. → pinado em `TestResolveEffectiveCredential_BlankEnvCountsAbsent` (Task 5) e `TestAIProviderCredentialHandler_SetToken_RejectsCustomUnknownBlank` (Task 10).

## File Structure

| Arquivo | Responsabilidade | Tasks |
|---|---|---|
| `internal/application/service/ai_provider_registry.go` (+_test) | Registro estático dos 7 provedores (policy/global_credential/env_key/default_model) | 1 |
| `internal/domain/entity/bot.go` | `BotConfig.ProviderAPIKey`/`ClearProviderAPIKey`/`ProviderAPIKeyUnavailable` + redação em `MarshalJSON` | 2 |
| `internal/infrastructure/database/bot_secrets.go` | Cifragem/preservação/limpeza/restauração de `provider_api_key` | 3 |
| `internal/infrastructure/database/bot_repo.go` | UPDATE SQL com preserve/clear atômico de `provider_api_key` | 4 |
| `internal/application/service/ai_credentials.go` (+_test) | `GlobalCredential`/`GlobalCredentialStore`/`ProviderEnvConfig`/`resolveEffectiveCredential` | 5 |
| `internal/infrastructure/database/migrations/00021_ai_provider_credentials.sql` | Tabela `ai_provider_credentials` | 6 |
| `internal/infrastructure/database/ai_provider_credential_repo.go` (+ integration test) | Repositório cifrado das credenciais globais | 6 |
| `internal/application/service/ai_provider.go` | Factory: resolução sob demanda, cache, `ResolveCredential`, `ListProviders` com metadados, `ModelLister` | 7 |
| `internal/application/service/bot.go` | Política nos Create/Update/Test, override não herdado, rejeição em custom | 8 |
| `internal/api/handlers/bot.go` | `provider_api_key`/`clear_provider_api_key` nos requests; extração do helper de resolução custom | 9, 11 |
| `internal/api/handlers/ai_provider_credentials.go` (+_test) | GET/PUT/DELETE `/settings/ai-providers[/token]` + auditoria | 10 |
| `internal/api/handlers/ai.go` (+ `ai_validate_test.go`) | `POST /ai/providers/:provider/validate` | 11 |
| `internal/adapters/ai/openai`, `.../anthropic` | `ListModels` (headers, paginação Anthropic, filtros) | 12 |
| `internal/adapters/ai/openrouter`, `.../opencode` | `ListModels` (`/key`→`/models`; Bearer+UA) | 13 |
| `internal/adapters/ai/ollama` | `APIKey` no config/client + `Provider.ListModels` (wrapper do `Client.ListModels` existente, `/tags`) | 14 |
| `cmd/server/main.go` | Builders do registro, store de credenciais, rotas novas; `dedicated_providers_test.go` | 15 |
| `web/admin/src/types/index.ts` + 3 locales | Tipos `AIProviderInfo` etc. + chaves i18n | 16 |
| `web/admin/src/components/provider-token-field.tsx` | Componente token + [Validar] | 17 |
| `web/admin/src/components/model-combobox.tsx` | Combobox autocomplete de modelos | 18 |
| `web/admin/src/components/ai-providers-settings.tsx` + `settings/page.tsx` | Seção Configurações → Provedores de IA | 19 |
| `web/admin/src/app/(dashboard)/bots/page.tsx` | Formulário de criar: combobox + token + validate | 20 |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | Página de editar: idem + token salvo + remoção de chaves | 21 |
| `.env.example`, `README.md`, `web/docs/docs/implantar/{configuracao,producao}.md` | Documentação de precedência/tela/env | 22 |

---

### Task 1: Registro estático de provedores

**Files:**
- Create: `internal/application/service/ai_provider_registry.go`
- Test: `internal/application/service/ai_provider_registry_test.go`

**Depends on:** []

**Interfaces:**
- Consumes: constantes `entity.AIProviderType` (`internal/domain/entity/bot.go:23-31`).
- Produces (Tasks 7, 8, 10, 11, 15 consomem): `CredentialPolicy string` com `CredentialPolicyRequired = "required"`, `CredentialPolicyOptional = "optional"`, `CredentialPolicyNone = "none"`; `ProviderMeta{Name entity.AIProviderType; Label string; CredentialPolicy CredentialPolicy; GlobalCredential bool; EnvKey string; DefaultModel string}`; `AIProviderRegistry() []ProviderMeta` (ordem fixa: openai, anthropic, openrouter, opencode-go, opencode-zen, ollama, custom); `LookupProviderMeta(name entity.AIProviderType) (ProviderMeta, bool)`.

- [ ] **Step 1: Escrever os testes falhando** (`ai_provider_registry_test.go`)

  - `TestAIProviderRegistry_Matrix`: `AIProviderRegistry()` devolve exatamente 7 entradas na ordem acima; para cada uma: policy/global_credential/EnvKey/DefaultModel verbatim da matriz da spec (openai required/true/`OPENAI_API_KEY`/`gpt-4-turbo-preview`; anthropic required/true/`ANTHROPIC_API_KEY`/`claude-3-5-sonnet-20241022`; openrouter required/true/`OPENROUTER_API_KEY`/`openai/gpt-4o-mini`; opencode-go required/true/`OPENCODE_API_KEY`/`deepseek-v4.1-flash`; opencode-zen required/true/`OPENCODE_API_KEY`/`deepseek-v4.1-flash-free`; ollama optional/true/`""`/`llama3.1:8b`; custom optional/**false**/`""`/`""`).
  - `TestAIProviderRegistry_Lookup`: `LookupProviderMeta` acha os 7; nome desconhecido → `false`.
  - `TestAIProviderRegistry_PolicyCoverage`: exatamente 5 `required` (openai, anthropic, openrouter, opencode-go, opencode-zen); `ollama`/`custom` `optional`; nenhum `none` hoje.

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/application/service/ -run TestAIProviderRegistry -count=1`
Expected: FAIL — `CredentialPolicy`/`ProviderMeta`/`AIProviderRegistry` indefinidos.

- [ ] **Step 3: Implementar `ai_provider_registry.go`**

Godoc em inglês explicando que o registro é a fonte da verdade para UI e política e que provedores futuros entram aqui herdando UI/validação/bloqueio sem código novo de UI (decisão 1 da spec). Labels: `OpenAI`, `Anthropic`, `OpenRouter`, `Opencode Go`, `Opencode Zen`, `Ollama`, `Custom`. Os `DefaultModel` são os defaults embutidos dos adapters atuais (`internal/adapters/ai/openai/provider.go`, `.../anthropic/provider.go`, `.../ollama/provider.go`, `.../openrouter/provider.go` `defaultModelFallback`, `.../opencode/provider.go`); overrides de env são aplicados pelos builders (Task 15).

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/application/service/ -run TestAIProviderRegistry -count=1`
Expected: PASS. Rodar `gofmt -l internal/application/service/` — sem saída.

- [ ] **Step 5: Commit**

```bash
code-review-graph update   # na raiz; `code-review-graph build` se o índice for de outra branch
git add internal/application/service/ai_provider_registry.go internal/application/service/ai_provider_registry_test.go
git commit -m "feat(ai): registro estático de provedores com política de credencial"
```

---

### Task 2: `BotConfig.ProviderAPIKey` + redação

**Files:**
- Modify: `internal/domain/entity/bot.go` (struct `BotConfig` linhas 85–124; `Bot.MarshalJSON` linhas 145–151)
- Test: `internal/domain/entity/bot_test.go`

**Depends on:** []

**Interfaces:**
- Produces (Tasks 3, 4, 8, 9 consomem): `BotConfig.ProviderAPIKey string` (`json:"provider_api_key,omitempty"`), `ClearProviderAPIKey bool` (`json:"-"`), `ProviderAPIKeyUnavailable bool` (`json:"-"`); `Bot.MarshalJSON` redige `ProviderAPIKey` para `RedactedSecret` (`"__redacted__"`) exatamente como já redige `CustomAPIKey`.

- [ ] **Step 1: Escrever os testes falhando** (`bot_test.go`, padrão do arquivo — serialização via `json.Marshal` do `entity.Bot`)

  - `TestBot_MarshalJSON_RedactsProviderAPIKey`: bot com `Config.ProviderAPIKey = "sk-live-secret"` → JSON contém `"provider_api_key":"__redacted__"` e **não** contém `sk-live-secret`; o valor em memória do struct permanece `sk-live-secret` após o marshal.
  - `TestBot_MarshalJSON_ProviderAPIKeyOmitted`: `ProviderAPIKey == ""` → chave `provider_api_key` ausente do JSON (tag `omitempty`).
  - `TestBot_MarshalJSON_BothSecretsRedacted`: `CustomAPIKey` e `ProviderAPIKey` preenchidos → ambos redigidos.
  - `TestBotConfig_ProviderAPIKeyJSONRoundTrip`: `json.Unmarshal` de `{"provider_api_key":"x"}` preenche `ProviderAPIKey`; `clear_provider_api_key` no JSON **não** preenche `ClearProviderAPIKey` (tag `json:"-"`).

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/domain/entity/ -run "TestBot_MarshalJSON|TestBotConfig_ProviderAPIKey" -count=1`
Expected: FAIL — campo indefinido (compilação).

- [ ] **Step 3: Implementar em `internal/domain/entity/bot.go`**

Adicionar os três campos ao final de `BotConfig` com godoc no estilo dos campos custom (`ProviderAPIKey`: override de credencial por bot, cifrado em repouso pelo BotRepository e redigido por `Bot.MarshalJSON`; `ClearProviderAPIKey`: instrução write-only; `ProviderAPIKeyUnavailable`: marcador transitório de ciphertext indecifrável). Em `Bot.MarshalJSON`, após a redação do `CustomAPIKey`, redigir `b.Config.ProviderAPIKey = RedactedSecret` quando não vazio (o método já opera sobre cópia do struct).

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/domain/entity/ -count=1`
Expected: PASS (todos os testes do pacote entity).

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/domain/entity/bot.go internal/domain/entity/bot_test.go
git commit -m "feat(ai): campo provider_api_key em BotConfig com redação em MarshalJSON"
```

---

### Task 3: Helpers de segredo — cifragem/preservação/limpeza de `provider_api_key`

**Files:**
- Modify: `internal/infrastructure/database/bot_secrets.go`
- Test: `internal/infrastructure/database/bot_secrets_test.go`

**Depends on:** [2]

**Interfaces:**
- Consumes: `entity.BotConfig.ProviderAPIKey`/`ClearProviderAPIKey`/`ProviderAPIKeyUnavailable` (Task 2), `pkg/crypto.Encryptor` (`EncryptPlaintext`, `Decrypt`, `IsEncrypted`).
- Produces (Tasks 4, 8 consomem): `prepareBotSecretsForCreate` passa a cifrar `ProviderAPIKey` também (regra `EncryptPlaintext` inconditionada); nova função:

```go
// prepareProviderAPIKeyForUpdate returns the value to persist for
// provider_api_key plus the SQL write mode: clear (explicit removal),
// preserve (leave the stored ciphertext untouched; incoming empty or
// redacted) or replace (freshly encrypted plaintext). Unlike custom_api_key
// there is no destination guard: provider_api_key is not bound to a URL.
func prepareProviderAPIKeyForUpdate(enc *crypto.Encryptor, cfg entity.BotConfig) (saved string, preserve, clear bool, err error)
```

`restoreBotSecrets` passa a decifrar `ProviderAPIKey` e, em falha, limpar + `ProviderAPIKeyUnavailable = true` + `logger.Warn` sem o token (mesmo padrão da linha 74 do arquivo atual).

- [ ] **Step 1: Escrever os testes falhando** (`bot_secrets_test.go`, helper `newBotSecretsEncryptor` já existe)

  - `TestBotSecrets_prepareForCreate_EncryptsProviderAPIKey`: create com `ProviderAPIKey: "sk-plain"` → salvo `crypto.IsEncrypted`, `NotContains` plaintext, input não mutado.
  - `TestBotSecrets_prepareForCreate_EncryptsPrefixedProviderAPIKey`: plaintext `"enc:v1:not-really-ciphertext"` → vira ciphertext novo (nunca confia no prefixo).
  - `TestProviderAPIKeyUpdate_Clear`: `ClearProviderAPIKey: true` → `saved == ""`, `clear == true`, `preserve == false`.
  - `TestProviderAPIKeyUpdate_PreserveEmpty`: vazio → `preserve == true`.
  - `TestProviderAPIKeyUpdate_PreserveRedacted`: `entity.RedactedSecret` → `preserve == true`.
  - `TestProviderAPIKeyUpdate_ReplaceEncrypts`: valor novo → `saved` cifrado, sem flags.
  - `TestBotSecrets_restore_ProviderAPIKeyRoundTrip` e `TestBotSecrets_restore_ProviderAPIKeyUndecryptable`: ciphertext válido decifra; `"enc:v1:lixo"` → `ProviderAPIKey == ""`, `ProviderAPIKeyUnavailable == true`, sem erro.

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/infrastructure/database/ -run "BotSecrets|ProviderAPIKey" -count=1`
Expected: FAIL — `prepareProviderAPIKeyForUpdate` indefinida; restore não toca `ProviderAPIKey`.

- [ ] **Step 3: Implementar em `bot_secrets.go`**

`prepareBotSecretsForCreate`: cifrar `out.ProviderAPIKey` com a mesma regra do `CustomAPIKey` (extrair o par criptografado num loop/lambda interno para não duplicar — E1). Nova `prepareProviderAPIKeyForUpdate` seguindo a estrutura de `prepareBotSecretsForUpdate` (linhas 37–56) sem o vínculo de URL. `restoreBotSecrets`: mesmo tratamento do `CustomAPIKey` para `ProviderAPIKey`, com warn distinto `"bot provider_api_key could not be decrypted; marking credential unavailable"`.

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/infrastructure/database/ -count=1`
Expected: PASS (unitários do pacote; os de integração ficam para as Tasks 4/6).

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/infrastructure/database/bot_secrets.go internal/infrastructure/database/bot_secrets_test.go
git commit -m "feat(ai): cifragem e preservação de provider_api_key nos helpers de segredo"
```

---

### Task 4: UPDATE SQL do `BotRepository` para `provider_api_key`

**Files:**
- Modify: `internal/infrastructure/database/bot_repo.go` (`Update`, linhas 192–287)
- Test: `internal/infrastructure/database/bot_provider_key_integration_test.go` (create, build tag `integration`)

**Depends on:** [3]

**Interfaces:**
- Consumes: `prepareProviderAPIKeyForUpdate` (Task 3).
- Produces: `BotRepository.Update` persiste `provider_api_key` com preserve/clear atômico **sem** guard de destino (diferente do `custom_api_key`); assinatura pública inalterada.

- [ ] **Step 1: Escrever o teste de integração falhando** (`bot_provider_key_integration_test.go`, `//go:build integration`, padrão de `bot_secrets_integration_test.go`: `newBotSecretsIntegrationEncryptor`, `testDBConfig`, `RunMigrations`, `seedTenant`)

  - `TestBotRepository_ProviderAPIKeyEncryptedAtRest`: create com `ProviderAPIKey` → coluna `config->>'provider_api_key'` satisfaz `crypto.IsEncrypted` e `NotContains` plaintext.
  - `TestBotRepository_ProviderAPIKeyPreservedOnEmptyUpdate`: update com `ProviderAPIKey: ""` → ciphertext anterior intacto (comparar coluna antes/depois).
  - `TestBotRepository_ProviderAPIKeyPreservedOnRedactedUpdate`: idem com `entity.RedactedSecret`.
  - `TestBotRepository_ProviderAPIKeyCleared`: update com `ClearProviderAPIKey: true` → chave removida do JSONB (`config ? 'provider_api_key'` falso).
  - `TestBotRepository_ProviderAPIKeyReplaced`: update com token novo → ciphertext novo diferente do anterior.
  - `TestBotRepository_ProviderAPIKeyAndCustomKeyCoexist`: bot custom com ambos os campos — preserve/clear independentes (o guard de destino do `custom_api_key` continua valendo só para ele).

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test -tags integration ./internal/infrastructure/database/ -run TestBotRepository_ProviderAPIKey -count=1`
Expected: FAIL (requer Postgres de teste via `LINKTOR_DATABASE_*`; sem ele o teste compila mas não roda — registrar o pré-requisito).

- [ ] **Step 3: Implementar no `Update` de `bot_repo.go`**

Chamar `prepareProviderAPIKeyForUpdate(r.enc, bot.Config)` junto de `prepareBotSecretsForUpdate`; o JSON `$5` sai com `provider_api_key == ""` nos modos preserve/clear (a função já devolve `saved`). Envolver o CASE atual de `config` (linhas 211–219) com um CASE externo sobre os dois novos parâmetros `$14` (preserve) e `$15` (clear): clear → `(<inner>) - 'provider_api_key'`; preserve → `(<inner>) || jsonb_build_object('provider_api_key', COALESCE(b.config,'{}'::jsonb) -> 'provider_api_key')` quando a chave existe, senão `(<inner>)`; onde `<inner>` é o CASE custom existente. O guard de destino `AND (NOT ($7 OR $6) OR COALESCE(b.config->>'custom_base_url','') = $13)` (linhas 224–225) e a semântica de conflito (linhas 273–284) permanecem ligados **apenas** ao `custom_api_key`.

- [ ] **Step 4: Rodar e ver passar**

Run: `go test -tags integration ./internal/infrastructure/database/ -run TestBotRepository_ProviderAPIKey -count=1`
Expected: PASS. Também `go test ./internal/infrastructure/database/ -count=1` (unitários) — PASS.

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/infrastructure/database/bot_repo.go internal/infrastructure/database/bot_provider_key_integration_test.go
git commit -m "feat(ai): update atômico de provider_api_key no SQL do BotRepository"
```

---

### Task 5: Contrato de credenciais no service

**Files:**
- Create: `internal/application/service/ai_credentials.go`
- Test: `internal/application/service/ai_credentials_test.go`

**Depends on:** [1]

**Interfaces:**
- Consumes: `ProviderMeta`/`CredentialPolicy` (Task 1), `egress.NormalizeAPIKey`.
- Produces (Tasks 6, 7, 8, 10, 11 consomem):

```go
type CredentialSource string

const (
	CredentialSourceUI   CredentialSource = "ui"
	CredentialSourceEnv  CredentialSource = "env"
	CredentialSourceNone CredentialSource = "none"
)

// GlobalCredential is one provider's deployment-level credential row.
type GlobalCredential struct {
	Provider    entity.AIProviderType
	Token       string // decrypted plaintext; "" when absent or undecryptable
	Unavailable bool   // stored ciphertext could not be decrypted
	HasStored   bool   // an encrypted row exists in UI storage
	UpdatedBy   string
}

// GlobalCredentialStore persists deployment-level provider credentials.
type GlobalCredentialStore interface {
	GetGlobalCredential(ctx context.Context, provider entity.AIProviderType) (GlobalCredential, error)
	SetGlobalCredential(ctx context.Context, provider entity.AIProviderType, token, updatedBy string) error
	DeleteGlobalCredential(ctx context.Context, provider entity.AIProviderType) error
}

// ProviderEnvConfig is the non-secret env snapshot read once at boot.
type ProviderEnvConfig struct {
	OpenAIOrgID             string
	OpenAIDefaultModel      string
	AnthropicDefaultModel   string
	OllamaBaseURL           string
	OllamaDefaultModel      string
	OpenRouterDefaultModel  string
	OpenRouterSiteURL       string
	OpenRouterAppTitle      string
	OpenCodeGoDefaultModel  string
	OpenCodeZenDefaultModel string
	AllowLocalEndpoints     bool
}

// resolveEffectiveCredential implements the spec precedence (bot token > UI
// global > env). envKey is normalized with egress.NormalizeAPIKey; blank
// counts as absent. A stored-but-undecryptable credential yields
// unavailable=true and an empty token and is never silently treated as
// "no token" for required policies.
func resolveEffectiveCredential(meta ProviderMeta, botToken string, stored GlobalCredential, envKey string) (token string, source CredentialSource, unavailable bool)
```

- [ ] **Step 1: Escrever os testes falhando** (`ai_credentials_test.go`, função pura — sem DB)

  - `TestResolveEffectiveCredential_BotWins`: botToken preenchido + stored/env preenchidos → token do bot, `unavailable == false`.
  - `TestResolveEffectiveCredential_UIGlobalBeatsEnv`: stored decifrável + env → token do stored, `source == CredentialSourceUI`.
  - `TestResolveEffectiveCredential_EnvFallbackWhenNoStored`: sem stored, env preenchida → token da env, `source == CredentialSourceEnv`.
  - `TestResolveEffectiveCredential_BlankEnvCountsAbsent`: env `" \t "` → `source == CredentialSourceNone`, token `""`.
  - `TestResolveEffectiveCredential_UnavailableStored`: stored com `Unavailable: true` + env preenchida → token `""`, `source == CredentialSourceUI`, `unavailable == true` (não cai na env silenciosamente; a decisão de bloquear é do policy, Task 7).
  - `TestResolveEffectiveCredential_CustomHasNoGlobal`: meta custom + envKey `""` + stored zero → `source == CredentialSourceNone`.

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/application/service/ -run TestResolveEffectiveCredential -count=1`
Expected: FAIL — símbolos indefinidos.

- [ ] **Step 3: Implementar `ai_credentials.go`**

Corpo de `resolveEffectiveCredential` na ordem: botToken não vazio → devolve ele; senão `stored.HasStored && !stored.Unavailable && stored.Token != ""` → token do stored/ui (se `stored.Unavailable` → `unavailable=true`, source ui, token vazio); senão env normalizada não vazia → env; senão none. Tipos e interface com godoc em inglês.

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/application/service/ -run TestResolveEffectiveCredential -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/application/service/ai_credentials.go internal/application/service/ai_credentials_test.go
git commit -m "feat(ai): contrato de resolução de credencial no service"
```

---

### Task 6: Migration 00021 + repositório de credenciais globais

**Files:**
- Create: `internal/infrastructure/database/migrations/00021_ai_provider_credentials.sql`
- Create: `internal/infrastructure/database/ai_provider_credential_repo.go`
- Test: `internal/infrastructure/database/ai_provider_credential_repo_integration_test.go` (create, build tag `integration`)

**Depends on:** [5]

**Interfaces:**
- Consumes: `service.GlobalCredential`/`GlobalCredentialStore` (Task 5), `pkg/crypto.Encryptor`.
- **Desvio da spec (aceito):** a spec sugere "Repositório de credenciais globais (`internal/domain/repository` + `internal/infrastructure/database`)"; o plano define a interface no **consumidor** (`internal/application/service`, porta definida pelo consumidor — a factory é quem consome) em vez de `internal/domain/repository`. Justificativa verificada no código: o pacote `database` **já importa** `internal/application/service` em produção (`internal/infrastructure/database/knowledge_repo.go:11`) e `service` não importa `database` (sem ciclo); `entity` não tem tipo novo para a porta.
- Produces (Tasks 10, 15 consomem):

```go
type AIProviderCredentialRepository struct { /* db *PostgresDB, enc *crypto.Encryptor */ }

func NewAIProviderCredentialRepository(db *PostgresDB, enc *crypto.Encryptor) *AIProviderCredentialRepository

// Satisfies service.GlobalCredentialStore (o pacote database importa service
// apenas para o tipo — sem ciclo: service não importa database).
func (r *AIProviderCredentialRepository) GetGlobalCredential(ctx context.Context, provider entity.AIProviderType) (service.GlobalCredential, error)
func (r *AIProviderCredentialRepository) SetGlobalCredential(ctx context.Context, provider entity.AIProviderType, token, updatedBy string) error
func (r *AIProviderCredentialRepository) DeleteGlobalCredential(ctx context.Context, provider entity.AIProviderType) error
```

- [ ] **Step 1: Criar a migration** (`00021_ai_provider_credentials.sql`, formato goose do repo)

```sql
-- +goose Up
-- Global deployment credentials for AI providers (one row per provider).
-- token is always stored encrypted with pkg/crypto.Encryptor (enc:v1:...).
CREATE TABLE IF NOT EXISTS ai_provider_credentials (
    provider    VARCHAR(50) PRIMARY KEY,
    token       TEXT NOT NULL,
    updated_by  VARCHAR(255) NOT NULL DEFAULT '',
    created_at  TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS ai_provider_credentials;
```

- [ ] **Step 2: Escrever o teste de integração falhando** (build tag `integration`)

  - `TestAIProviderCredentialRepository_SetGetRoundTrip`: Set com `"sk-global-secret"` → Get devolve o token em claro; a coluna crua satisfaz `crypto.IsEncrypted` e `NotContains` plaintext.
  - `TestAIProviderCredentialRepository_SetEncryptsPrefixedValue`: token `"enc:v1:fake"` → linha contém ciphertext novo (não o literal).
  - `TestAIProviderCredentialRepository_GetMissing`: Get sem linha → zero value, sem erro.
  - `TestAIProviderCredentialRepository_GetUndecryptable`: `UPDATE` manual da coluna com `"enc:v1:lixo"` → Get devolve `Unavailable: true`, `HasStored: true`, `Token: ""`, sem erro.
  - `TestAIProviderCredentialRepository_UpsertReplaces`: dois Set seguidos → segundo token vence, `updated_by` do último.
  - `TestAIProviderCredentialRepository_DeleteIdempotent`: Delete sem linha → sem erro; Delete após Set → Get missing.

- [ ] **Step 3: Rodar e ver falhar**

Run: `go test -tags integration ./internal/infrastructure/database/ -run TestAIProviderCredentialRepository -count=1`
Expected: FAIL — repositório/migration inexistentes (migration nova só existe após `RunMigrations` do Step 4+).

- [ ] **Step 4: Implementar o repositório**

`GetGlobalCredential`: `SELECT token, updated_by FROM ai_provider_credentials WHERE provider = $1`; `pgx.ErrNoRows` → zero value; `enc.Decrypt` falha → `{Unavailable: true, HasStored: true}` + `logger.Warn` sem token; senão token decifrado. `SetGlobalCredential`: `INSERT ... ON CONFLICT (provider) DO UPDATE SET token = EXCLUDED.token, updated_by = EXCLUDED.updated_by, updated_at = NOW()`; token sempre via `enc.EncryptPlaintext` quando `enc != nil` (enc nil = deployment sem cifragem, armazenar como está — padrão do `BotRepository`). `DeleteGlobalCredential`: `DELETE ... WHERE provider = $1`, idempotente (linhas afetadas 0 não é erro).

- [ ] **Step 5: Rodar e ver passar**

Run: `go test -tags integration ./internal/infrastructure/database/ -run TestAIProviderCredentialRepository -count=1`
Expected: PASS (Postgres de teste via `LINKTOR_DATABASE_*`).

- [ ] **Step 6: Commit**

```bash
code-review-graph update
git add internal/infrastructure/database/migrations/00021_ai_provider_credentials.sql internal/infrastructure/database/ai_provider_credential_repo.go internal/infrastructure/database/ai_provider_credential_repo_integration_test.go
git commit -m "feat(ai): tabela ai_provider_credentials e repositório cifrado de credenciais globais"
```

---

### Task 7: Factory — resolução sob demanda, cache e metadados

**Files:**
- Modify: `internal/application/service/ai_provider.go`
- Test: `internal/application/service/ai_provider_test.go`

**Depends on:** [1, 5]

**Interfaces:**
- Consumes: `AIProviderRegistry`/`LookupProviderMeta` (Task 1), `resolveEffectiveCredential`/`GlobalCredentialStore`/`ProviderEnvConfig` (Task 5).
- Produces (Tasks 8, 10, 11, 12–15 consomem):

```go
type ProviderBuildInput struct {
	Credential string            // effective credential ("" when none)
	Env        ProviderEnvConfig // non-secret env snapshot from boot
}

type ProviderBuilder func(in ProviderBuildInput) AIProvider

func (f *AIProviderFactory) SetCredentialStore(store GlobalCredentialStore)
func (f *AIProviderFactory) SetEnvCredentials(env map[entity.AIProviderType]string) // boot snapshot; values normalized on read
func (f *AIProviderFactory) SetProviderEnvConfig(cfg ProviderEnvConfig)
func (f *AIProviderFactory) RegisterBuilder(provider entity.AIProviderType, builder ProviderBuilder)
func (f *AIProviderFactory) InvalidateProvider(provider entity.AIProviderType)

func (f *AIProviderFactory) ResolveCredential(ctx context.Context, provider entity.AIProviderType, botToken string) (token string, source CredentialSource, err error)

// ProviderCredentialStatus resolves ONLY the credential state of a provider
// (store + env, no builder, no instance construction) for the settings
// endpoints (Task 10).
func (f *AIProviderFactory) ProviderCredentialStatus(ctx context.Context, provider entity.AIProviderType) (source CredentialSource, configured bool, hasStoredToken bool, err error)

// ModelLister is implemented by adapters that can list their models using the
// credential they were built with (decision 10).
type ModelLister interface {
	ListModels(ctx context.Context) ([]string, error)
}

func (f *AIProviderFactory) ListModelsForValidation(ctx context.Context, provider entity.AIProviderType, credential string) ([]string, error)

type ProviderInfo struct {
	Name             entity.AIProviderType `json:"name"`
	Available        bool                  `json:"available"`
	DefaultModel     string                `json:"default_model"`
	Models           []string              `json:"models"`
	Label            string                `json:"label"`
	CredentialPolicy CredentialPolicy      `json:"credential_policy"`
	GlobalCredential bool                  `json:"global_credential"`
	Configured       bool                  `json:"configured"`
	Source           CredentialSource      `json:"source"`
	HasStoredToken   bool                  `json:"has_stored_token"`
}
```

`Get(providerType)` e `GetForBot(bot)` **mantêm as assinaturas atuais** (call sites em `internal/api/handlers/ai.go:149,378`, `internal/application/service/embedding.go:55,96`, `internal/application/service/intent.go:68,98`, `internal/application/usecase/escalate_conversation.go:442`, `internal/application/usecase/generate_ai_response.go:115`, `internal/application/service/bot.go:412,695`); leituras do store usam `context.Background()` (uma query indexada por chamada; a instância é cacheada por fingerprint).

- [ ] **Step 1: Escrever os testes falhando** (`ai_provider_test.go`; fake store implementando `GlobalCredentialStore` + fake builder que conta chamadas e devolve provider fake com `IsAvailable() true` e `Models()`/`DefaultModel()` controláveis)

  - `TestAIProviderFactory_ResolveCredential_Precedence`: bot > UI > env (três subcasos, mesmo padrão da Task 5 mas via factory).
  - `TestAIProviderFactory_ResolveCredential_RequiredWithoutCredential`: openai sem nenhuma credencial → erro com `"AI provider openai requires an API token"`.
  - `TestAIProviderFactory_ResolveCredential_RequiredUnavailableGlobalBlocks`: stored indecifrável + env presente → erro (bloqueado mesmo com env — decisão 2).
  - `TestAIProviderFactory_ResolveCredential_OptionalWithoutCredentialOK`: ollama sem token → `("", none, nil)`.
  - `TestAIProviderFactory_ResolveCredential_UnknownProvider`: erro `"unknown AI provider: <x>"`.
  - `TestAIProviderFactory_Get_UsesBuilderAndCaches`: mesmo credencial → 1 construção; credencial trocada no store → nova construção (cache por fingerprint); `InvalidateProvider(openai)` → força reconstrução.
  - `TestAIProviderFactory_Get_RequiredWithoutCredential`: com builder fake registrado (a ordem de `Get` cheque builder antes de credencial — ver Step 3), openai sem credencial → erro de política `"requires an API token"` (decisão 6 runtime).
  - `TestAIProviderFactory_GetForBot_UsesBotOverride`: builder recebe `bot.Config.ProviderAPIKey`.
  - `TestAIProviderFactory_GetForBot_OverrideUnavailable`: `ProviderAPIKeyUnavailable: true` → erro com mensagem clara de reentrada (decisão 5).
  - `TestAIProviderFactory_GetForBot_CustomUnchanged`: caminho custom existente (`CustomAPIKeyUnavailable`, base URL) segue idêntico.
  - `TestAIProviderFactory_ListProviders_AllSeven`: 7 entradas na ordem do registro; campos de metadados corretos; custom → `Available: false`, `Configured: false`, `Source: none`, `Models: nil`; openai com env → `Configured: true`, `Source: env`; instância registrada via `Register` aparece com seus dados (`Available`/`Models`/`DefaultModel` da instância).
  - `TestAIProviderFactory_ListModelsForValidation`: builder recebido com a credencial dada; sem builder → erro; provider sem `ModelLister` → erro.
  - **Contrato dos testes existentes de `Register`/`Get`/`List`/`ListAvailable`/`ListProviders`** (`ai_provider_test.go`): a ordem de `Get` fixada no Step 3 (legado → builder → credencial) preserva o subteste `"not found"` de `TestAIProviderFactory_Get` (linhas 75–79: `Get(anthropic)` não registrado, sem credencial, espera `"not found"`) e `TestAIProviderFactory_GetForBot` (linhas 93–105: openai registrado no mapa legado sem credencial espera `NoError` — `GetForBot` consulta o mapa legado antes do `ResolveCredential`, como `Get`); `TestNewAIProviderFactory`/`TestAIProviderFactory_Register`/`TestAIProviderFactory_ListAvailable` (semântica registrada) passam sem alteração. `TestAIProviderFactory_ListProviders` (linhas 142–161, `Len(infos, 2)`) é **substituído** pela versão dirigida pelo registro acima (`TestAIProviderFactory_ListProviders_AllSeven`), que absorve as asserções por provedor (openai registrado `Available=true`/models; ollama registrada `Available=false`) sobre as 7 entradas.

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/application/service/ -run TestAIProviderFactory -count=1`
Expected: FAIL — métodos novos indefinidos.

- [ ] **Step 3: Implementar em `ai_provider.go`**

Estado novo na factory: `store GlobalCredentialStore`, `envCreds map[entity.AIProviderType]string`, `envConfig ProviderEnvConfig`, `builders map[entity.AIProviderType]ProviderBuilder`, `cache map[cacheKey]AIProvider` com `cacheKey{provider entity.AIProviderType; fp string}` (fingerprint = `sha256` hex da credencial efetiva — `crypto/sha256`; a credencial em si nunca é a chave). **Locking (observação do revisor):** a factory atual segura `f.mu.RLock()` em `Get`/`ListProviders`; `RWMutex` não é reentrante — os caminhos novos NÃO podem segurar `f.mu` durante `ResolveCredential` (query no store), build do builder ou escrita no cache (que usa `Lock`). Padrão: snapshot dos mapas sob `RLock`, soltar o lock, resolver/construir fora do lock, gravar o cache sob `Lock` no final; `InvalidateProvider`/`SetCredentialStore`/`RegisterBuilder` seguem com `Lock` curto. `ResolveCredential`: lookup do meta → env normalizada de `envCreds` → `resolveEffectiveCredential` → quando token vazio: `stored.Unavailable` + policy `required` → erro `"AI provider %s credential is unavailable; replace or remove it"`; policy `required` → erro `"AI provider %s requires an API token"`; policy `optional` → sem erro (unavailable logado como warn, sem token). `Get`, nesta ordem: (1) provedor registrado no mapa legado → lógica idêntica à atual (`IsAvailable()` → devolve; senão erro `"AI provider not available: <x>"`) — preserva `TestAIProviderFactory_Get` subteste `"not found"`/`"not available"`; (2) sem builder registrado para o provider → erro `"AI provider not found: <x>"` (mensagem legada preservada para provider que o deployment não configura; `GetForBot` segue a mesma precedência legado→builder→credencial — **exceto `ListModelsForValidation`, que não consulta o mapa legado nem o cache**: valida exatamente a credencial dada, ver adiante); (3) `ResolveCredential(context.Background(), providerType, "")`; (4) cache hit → devolve; senão constrói com `ProviderBuildInput{Credential: token, Env: f.envConfig}`, cacheia e devolve. `GetForBot`: custom → lógica atual intacta; override indisponível (`bot.Config.ProviderAPIKeyUnavailable`) → erro claro ANTES de qualquer lookup; (2) mapa legado → mesma lógica do item 1 do `Get`; (3) sem builder → `"AI provider not found: <x>"`; (4) `ResolveCredential(context.Background(), bot.Provider, bot.Config.ProviderAPIKey)`; (5) builder/cache iguais ao `Get`. `ProviderCredentialStatus(ctx context.Context, provider entity.AIProviderType) (source CredentialSource, configured bool, hasStoredToken bool, err error)`: resolve SOMENTE o estado da credencial (store + env, sem builder/construção) para o endpoint de configurações (Task 10). `ListModelsForValidation`: builder do provider (custom → erro `"custom provider uses its own discovery endpoint"`), constrói com `ProviderBuildInput{Credential: credential, Env: f.envConfig}` **fora do cache** (validação usa exatamente a credencial dada), type-assert `ModelLister`. `ListProviders`: itera `AIProviderRegistry()`; custom → campos zerados/none; demais → `ProviderCredentialStatus` (source/configured/has_stored_token) e, para `Available`/`Models`/`DefaultModel`, usa a instância registrada no mapa legado quando houver, senão constrói via builder/cache (sem builder ou erro de resolução → `Available: false`, `Models: nil`). `List`/`ListAvailable`/`Register` mantidos sem alteração de semântica.

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/application/service/ -count=1`
Expected: PASS (todo o pacote service; casos de bot que exigirem credencial são tratados na Task 8).

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/application/service/ai_provider.go internal/application/service/ai_provider_test.go
git commit -m "feat(ai): factory com resolução sob demanda, cache por credencial e metadados de provedores"
```

---

### Task 8: `BotServiceImpl` — política de credencial e override não herdado

**Files:**
- Modify: `internal/application/service/bot.go`
- Modify: `internal/api/handlers/bot_test.go` (helper `setupBotTest` ~191 — fixture) e `internal/api/handlers/bot_custom_config_test.go` (helper `setupPreservingBotHandler` ~79 — fixture)
- Test: `internal/application/service/bot_test.go`

**Depends on:** [7]

**Interfaces:**
- Consumes: `AIProviderFactory.ResolveCredential` (Task 7), campos `BotConfig` (Task 2).
- Produces (Tasks 9, 11 consomem): `CreateBotInput.ProviderAPIKey string`; `UpdateBotInput.ProviderAPIKey *string` + `UpdateBotInput.ClearProviderAPIKey bool`; nova validação exportada `ValidateProviderAPIKeyInput(raw string) error` (espelha `ValidateCustomAPIKeyInput` com `egress.NormalizeAPIKey` + mínimo de 8 caracteres, mensagens `"provider_api_key must not be blank"` / `"provider_api_key must be at least 8 characters"`).

- [ ] **Step 1: Escrever os testes falhando** (`bot_test.go`; setup com factory real + fake store + `SetEnvCredentials` para os casos de fallback)

  **Fixtures obrigatórias dos testes existentes** (a política `required` quebra os testes abaixo, que criam/testam bots com provider required sem credencial; a correção é adicionar `factory.SetEnvCredentials(map[entity.AIProviderType]string{...fixture...})` no factory do teste — ou store fake com token — EXCETO quando a intenção do teste for justamente a ausência de credencial, caso em que a asserção passa a esperar 400):
  - `internal/application/service/bot_test.go`: `TestBotCreate_AllowsUnavailableProvider` (linha 373 — intenção substituída pela decisão 6: passa a esperar `ErrCodeBadRequest` com `"AI provider openai requires an API token"`; renomear para `TestBotCreate_RequiredProviderWithoutCredentialBlocked`), `TestBotUpdate_Success` (470), `TestBotService_Update_AcceptsDedicatedProviders` (1092), `TestBotService_UnrelatedEditsAllowedWithLegacyBlankModel` (1541), `TestProcessAIMessage_PopulatesConversationID` (1623), `TestBotService_TestBot_PropagatesSanitizedDiagnostic` (1661), `TestBotService_TestBot_GenericErrorUnchanged` (1688), `TestBotService_TestBot_DedicatedProviderUnavailableMessage` (1715 — com credencial de env no factory, a checagem 400 prévia passa e a intenção original é preservada: `"not registered"` → `"AI provider not found: opencode-go"`; `"registered but unavailable"` → `"AI provider not available: opencode-go"`), `TestBotService_TestBot_LegacyProviderUnavailableMessageUnchanged` (1759), e os demais testes do arquivo que montam factory sem credencial para provider required (varredura: todo `NewAIProviderFactory()` do arquivo que chega a `Create`/`Update`/`TestBot` com provider required).
  - `internal/api/handlers` (helpers compartilhados — **posse desta task**, para o commit manter a suíte de handlers verde; ver observação do revisor): `setupBotTest` (`bot_test.go:191`) e `setupPreservingBotHandler` (`bot_custom_config_test.go:79`) constroem `service.NewAIProviderFactory()` sem credencial — adicionar `aiFactory.SetEnvCredentials(map[entity.AIProviderType]string{openai/anthropic/openrouter/opencode-go/opencode-zen: "test-key-fixture"})` nos dois helpers, senão `TestBotHandler_Update` (`bot_test.go:324`) e os testes de create/update de config que usam os helpers quebram com o 400 de política.

  Testes novos:

  - `TestBotService_Create_RequiredProviderWithoutCredential`: openai sem credencial → erro `ErrCodeBadRequest` com `"AI provider openai requires an API token"`.
  - `TestBotService_Create_OllamaWithoutCredentialOK`: ollama sem token → criado.
  - `TestBotService_Create_ProviderAPIKeyOnCustomRejected`: custom + `ProviderAPIKey` → 400 `"provider_api_key is not accepted for the custom provider; use custom_api_key"`.
  - `TestBotService_Create_WithProviderAPIKey`: token validado e persistido (`botRepo.Create` recebe `Config.ProviderAPIKey` plaintext em memória — cifragem é do repo).
  - `TestBotService_Create_ProviderAPIKeyTooShort`: `< 8` chars → 400.
  - `TestBotService_Update_ProviderSwitchClearsOverride`: bot com override openai → update para anthropic sem token novo → repo recebe `ClearProviderAPIKey: true` (override antigo não é herdado).
  - `TestBotService_Update_ProviderSwitchToRequiredBlockedWithoutFallback`: anthropic→openrouter sem token/override/global/env → 400.
  - `TestBotService_Update_ProviderSwitchWithNewTokenOK`: troca com token novo → override novo vale, sem clear.
  - `TestBotService_Update_RedactedProviderAPIKeyPreserves`: `__redacted__` → preserva (flag de preserve; repo recebe valor redigido, nunca claro).
  - `TestBotService_Update_ClearProviderAPIKey`: flag → `ClearProviderAPIKey` no bot entregue ao repo; junto com token novo → 400.
  - `TestBotService_Update_ProviderAPIKeyOnCustomRejected`: custom → 400.
  - `TestBotService_Test_RequiredWithoutCredential400BeforeProvider`: `TestBot` em bot required sem credencial → 400 **antes** de chamar o provedor (fake provider conta `Complete` — não é chamado).
  - `TestBotService_Test_RequiredUnavailableOverrideBlocks`: override `ProviderAPIKeyUnavailable` → erro claro.
  - `TestBotService_UpdateConfig_ProviderAPIKey`: `UpdateConfig` com `config.ProviderAPIKey`/`ClearProviderAPIKey` coerentes (mesmas regras).

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/application/service/ -run "TestBotService" -count=1`
Expected: FAIL — campos/insumos inexistentes.

- [ ] **Step 3: Implementar em `bot.go`**

`Create`: após `validateProvider`, rejeitar `ProviderAPIKey` em custom; `ValidateProviderAPIKeyInput`; policy `required` → `s.aiFactory.ResolveCredential(ctx, input.Provider, input.ProviderAPIKey)` e erro → `errors.New(ErrCodeBadRequest, err.Error())`; atribuir `bot.Config.ProviderAPIKey`. `Update`: validar/rejeitar como no Create; aplicar `input.ProviderAPIKey` (novo token quando != vazio/`__redacted__`), `input.ClearProviderAPIKey` (400 junto com token novo); **troca de provider** (`input.Provider != nil && *input.Provider != loaded.Provider`): sem token novo e sem clear → marcar clear do override (decisão 5); checagem final de política com a credencial efetiva resultante (override preservado conta como efetivo); bloqueio quando required sem fallback. `UpdateConfig`: mesmas regras via `config.ProviderAPIKey`/`config.ClearProviderAPIKey`. `TestBot`: antes do `GetForBot`, quando policy `required`, chamar `ResolveCredential(ctx, bot.Provider, bot.Config.ProviderAPIKey)`; erro → `errors.New(ErrCodeBadRequest, ...)` (decisão 6: 400 com a mesma causa antes de chamar o provedor). `applyCustomToken` e as regras custom permanecem intactas. **Fixtures dos helpers de handlers** (posse desta task): `SetEnvCredentials` de fixture em `setupBotTest` (`internal/api/handlers/bot_test.go:191`) e `setupPreservingBotHandler` (`internal/api/handlers/bot_custom_config_test.go:79`), mantendo a suíte de handlers verde no commit da Task 8.

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/application/service/ -count=1`
Expected: PASS.
Run: `go test ./internal/api/handlers/ -run "TestBotHandler" -count=1`
Expected: PASS (suíte de handlers verde no commit da Task 8, graças às fixtures dos helpers `setupBotTest`/`setupPreservingBotHandler`; sem os casos novos da Task 9).

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/application/service/bot.go internal/application/service/bot_test.go internal/api/handlers/bot_test.go internal/api/handlers/bot_custom_config_test.go
git commit -m "feat(ai): bloqueio por política de credencial e override não herdado no bot service"
```

---

### Task 9: Handlers de bot — `provider_api_key`/`clear_provider_api_key`

**Files:**
- Modify: `internal/api/handlers/bot.go` (`CreateBotRequest` ~45–57, `UpdateBotRequest` ~60–76, `UpdateBotConfigRequest` ~79–96, mapeamento em `Create` ~193, `Update` ~280, `UpdateConfig` ~516)
- Test: `internal/api/handlers/bot_provider_key_test.go` (create)

**Depends on:** [8]

**Interfaces:**
- Consumes: `service.CreateBotInput.ProviderAPIKey`, `service.UpdateBotInput.ProviderAPIKey`/`ClearProviderAPIKey`, `service.ValidateProviderAPIKeyInput` (Task 8).
- Produces (Tasks 20, 21 consomem via API): campos JSON `provider_api_key` e `clear_provider_api_key` nos três requests.

- [ ] **Step 1: Escrever os testes falhando** (`bot_provider_key_test.go`; padrão `bot_custom_config_test.go`: `mockBotRepository` + `service.BotServiceImpl` real com factory que tem credencial de env configurada)

  Os helpers compartilhados `setupBotTest` (`bot_test.go:191`) e `setupPreservingBotHandler` (`bot_custom_config_test.go:79`) já têm `SetEnvCredentials` de fixture desde a Task 8 (posse lá, para manter cada commit verde) — reutilizá-los sem alteração.

  Testes novos:

  - `TestBotHandler_Create_ProviderAPIKeySaved`: POST `/bots` openai com `provider_api_key` → 2xx; resposta JSON tem `provider_api_key: "__redacted__"` e nunca o token claro.
  - `TestBotHandler_Create_ProviderAPIKeyOnCustom400`: custom + token → 400.
  - `TestBotHandler_Create_RequiredWithoutCredential400`: openai sem credencial (factory sem env/store) → 400 com a mensagem de política.
  - `TestBotHandler_Update_ClearProviderAPIKey`: PUT com `clear_provider_api_key: true` → repo recebe `ClearProviderAPIKey: true`.
  - `TestBotHandler_UpdateConfig_ProviderAPIKeyPreserved`: PUT config com `provider_api_key: "__redacted__"` → token salvo preservado (mock mirror de `preservingBotRepository`).

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/api/handlers/ -run "TestBotHandler_" -count=1`
Expected: FAIL — campos JSON inexistentes.

- [ ] **Step 3: Implementar em `bot.go` (handlers)**

`CreateBotRequest.ProviderAPIKey string` (`json:"provider_api_key"`); `UpdateBotRequest`/`UpdateBotConfigRequest`: `ProviderAPIKey *string` (`json:"provider_api_key"`) + `ClearProviderAPIKey bool` (`json:"clear_provider_api_key"`); mapear nos `CreateBotInput`/`UpdateBotInput`/`UpdateConfig` nos handlers correspondentes. Comentários Swagger dos campos novos no estilo existente.

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/api/handlers/ -count=1`
Expected: PASS (todos os testes de handlers, incluindo `bot_custom_models_test.go` — contratos legados intactos).

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/api/handlers/bot.go internal/api/handlers/bot_provider_key_test.go
git commit -m "feat(ai): provider_api_key e clear_provider_api_key nos handlers de bot"
```

---

### Task 10: Handler de credenciais globais (GET/PUT/DELETE + auditoria)

**Files:**
- Create: `internal/api/handlers/ai_provider_credentials.go`
- Test: `internal/api/handlers/ai_provider_credentials_test.go`

**Depends on:** [7]

**Interfaces:**
- Consumes: `service.AIProviderRegistry`/`LookupProviderMeta` (Task 1), `service.GlobalCredentialStore` (Task 5), `AIProviderFactory` (Task 7), `service.AuditService.Record` (`internal/application/service/audit.go:33`), `CurrentActor` (`internal/api/handlers/audit.go:26`), `middleware.GetTenantID`.
- Produces (Task 15 registra as rotas; Tasks 19, 20, 21 consomem via API):

```go
type AIProviderCredentialHandler struct { /* factory, creds service.GlobalCredentialStore, audit *service.AuditService */ }

func NewAIProviderCredentialHandler(factory *service.AIProviderFactory, creds service.GlobalCredentialStore, audit *service.AuditService) *AIProviderCredentialHandler

func (h *AIProviderCredentialHandler) List(c *gin.Context)        // GET /settings/ai-providers
func (h *AIProviderCredentialHandler) SetToken(c *gin.Context)    // PUT /settings/ai-providers/:provider/token
func (h *AIProviderCredentialHandler) DeleteToken(c *gin.Context) // DELETE /settings/ai-providers/:provider/token
```

Shape do item de status (decisão 7, verbatim): `{name, label, credential_policy, global_credential, configured, source, has_stored_token}` — **nunca** o token, nem mascarado.

- [ ] **Step 1: Escrever os testes falhando** (`httptest + gin`, fake store com contador, factory real com `SetEnvCredentials`, fake/observer de auditoria capturando chamadas de `Record`)

  - `TestAIProviderCredentialHandler_List_SevenProvidersNoToken`: 7 itens na ordem do registro; resposta serializada `NotContains` nenhum token fixture (claro ou cifrado); custom → `global_credential: false`, `source: "none"`, `has_stored_token: false`.
  - `TestAIProviderCredentialHandler_List_Sources`: stored decifrável → `source: "ui"`, `configured: true`, `has_stored_token: true`; sem stored + env → `source: "env"`; sem nada → `"none"`; stored indecifrável → `configured: false`, `has_stored_token: true`.
  - `TestAIProviderCredentialHandler_SetToken_RejectsCustomUnknownBlank`: custom → 400; provider desconhecido → 400; token `""`/`"   "` → 400; store.Set **não** chamado.
  - `TestAIProviderCredentialHandler_SetToken_StoredAuditedWithoutToken`: PUT válido → 200 com o item de status; store.Set chamado com o token; `audit.Record` chamado com `action == "ai_provider_credential.set"`, `resourceType == "ai_provider_credential"`, `resourceID == "openai"`, `changes == map[string]interface{}{"provider": "openai"}` (sem token); resposta `NotContains` token.
  - `TestAIProviderCredentialHandler_DeleteToken_IdempotentAndEnvFallback`: DELETE sem linha → 200 status atual; DELETE com stored + env → `source: "env"`; auditoria `ai_provider_credential.delete`; `factory.InvalidateProvider` chamado (observável via reconstrução do builder fake).

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/api/handlers/ -run TestAIProviderCredentialHandler -count=1`
Expected: FAIL — handler indefinido.

- [ ] **Step 3: Implementar `ai_provider_credentials.go`**

`List`: itera `service.AIProviderRegistry()`; para custom devolve o status fixo (global_credential false, source none, configured false, has_stored_token false); para os demais chama `factory.ProviderCredentialStatus(ctx, provider)` (Task 7) — resolve SOMENTE o estado da credencial (store + env), **sem construir providers**: o `ListProviders()` da factory constrói instâncias quando há credencial (catalog fetch best-effort de ~5s nos dedicados no cold start) e não pode ser arrastado para este endpoint. `SetToken`: valida provider conhecido + `GlobalCredential` + `strings.TrimSpace(token) != ""` → senão 400 (`RespondValidationError`); `creds.SetGlobalCredential(ctx, provider, token, actor.Email)`; `factory.InvalidateProvider(provider)`; `h.audit.Record(ctx, tenantID, CurrentActor(c), "ai_provider_credential.set", "ai_provider_credential", provider, map[string]interface{}{"provider": provider})`; responde `RespondSuccess` com o item de status do provider. `DeleteToken`: mesmas validações de provider; `creds.DeleteGlobalCredential` (idempotente); `factory.InvalidateProvider`; auditoria `ai_provider_credential.delete`; responde status atual (env visível quando houver).

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/api/handlers/ -run TestAIProviderCredentialHandler -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/api/handlers/ai_provider_credentials.go internal/api/handlers/ai_provider_credentials_test.go
git commit -m "feat(ai): endpoints de credenciais globais de provedores com auditoria sem token"
```

---

### Task 11: Endpoint `POST /ai/providers/:provider/validate`

**Files:**
- Modify: `internal/api/handlers/ai.go` (campos de `AIHandler`, `NewAIHandler`, novo `ValidateProviderModels`)
- Modify: `internal/api/handlers/bot.go` (extrair helper de resolução custom do `CustomModels`, linhas 733–783; comportamento inalterado)
- Test: `internal/api/handlers/ai_validate_test.go` (create)

**Depends on:** [7]

**Interfaces:**
- Consumes: `AIProviderFactory.ResolveCredential`/`ListModelsForValidation`/`ModelLister` (Task 7), `fetchCustomModels` (`internal/api/handlers/bot.go:797`), `service.ValidateProviderAPIKeyInput` (Task 8), `middleware.GrantedScopes`/`HasScope`/`ScopeBotsRead` (padrão de `bot.go:741-746`).
- Produces (Task 15 registra a rota; Tasks 19–21 consomem): `AIHandler.ValidateProviderModels(c *gin.Context)`; `NewAIHandler` ganha `botService *service.BotServiceImpl` e `egressPolicy egress.Policy` (call site em `cmd/server/main.go:612` atualizado nesta task para manter o build verde). **Struct própria do body** — não reutilizar `CustomModelsRequest`: o campo `BaseURL` dele tem `binding:"required"` (`bot.go:693`) e `base_url` é opcional no endpoint novo (só obrigatório para custom sem destino salvo). Nova struct em `ai.go`:

```go
// ValidateProviderModelsRequest is the body of POST /ai/providers/:provider/validate.
// Same JSON fields as CustomModelsRequest (decision 9) but base_url is NOT
// required: only custom uses it, and only when there is no stored destination.
type ValidateProviderModelsRequest struct {
	BaseURL   string `json:"base_url"`
	APIKey    string `json:"api_key"`
	BotID     string `json:"bot_id"`
	Tokenless bool   `json:"tokenless"`
}
```

- [ ] **Step 1: Escrever os testes falhando** (`ai_validate_test.go`; factory real com builder fake registrando a credencial recebida e um `ModelLister` fake que conta chamadas; `botService` com `mockBotRepository`; store fake)

  - `TestValidateProviderModels_UsesTypedKey`: `api_key` digitado → lister recebe exatamente esse token (builder fake).
  - `TestValidateProviderModels_Precedence`: salvo do bot > global > env (três subcasos sem `api_key`); `api_key` vence tudo.
  - `TestValidateProviderModels_RequiredWithoutCredential400NoUpstream`: openai sem credencial → 400 `"AI provider openai requires an API token"`; contador de listagem == 0.
  - `TestValidateProviderModels_OptionalWithoutTokenCallsUpstream`: ollama sem token → listagem chamada com credencial `""` (sem header Authorization — regra do adapter, Task 14).
  - `TestValidateProviderModels_BotIDOtherTenant404NoUpstream`: `bot_id` de outro tenant → 404; nenhum token de outro tenant chega ao lister; listagem não chamada.
  - `TestValidateProviderModels_BotIDDifferentProviderIgnoresStoredToken`: bot de provedor diferente de `:provider` → token salvo não usado (cai para global/env).
  - `TestValidateProviderModels_BotStoredUnavailable400`: override do bot `ProviderAPIKeyUnavailable` → 400 `"stored provider_api_key is unavailable; provide a new api_key"`.
  - `TestValidateProviderModels_BotIDAPIKeyRequiresBotsRead`: chamador API key sem `bots:read` → 403.
  - `TestValidateProviderModels_MutuallyExclusive`: `api_key` + `tokenless` → 400; `tokenless` em não-custom → 400; `base_url` em não-custom → 400.
  - `TestValidate_CustomSameDestinationRule`: token salvo do bot custom só quando `base_url` normalizado == destino salvo; URL nova sem `api_key`/`tokenless` → 400 (regra de `bot.go:770-782` preservada).
  - `TestValidate_UnknownProvider400`.
  - `TestValidate_NoPersistence`: nenhuma chamada de `SetGlobalCredential`/escrita de bot em todo o fluxo (contador do store == 0).
  - `TestValidate_ResponseShape`: `data.provider` + `data.models`; corpo `NotContains` token fixture.
  - Regressão: `go test ./internal/api/handlers/ -run TestBotHandler_CustomModels -count=1` permanece PASS sem alteração de asserção (extração do helper).

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/api/handlers/ -run TestValidateProviderModels -count=1`
Expected: FAIL — `ValidateProviderModels` indefinido.

- [ ] **Step 3: Implementar**

Em `bot.go` (handlers): extrair de `CustomModels` a função `resolveCustomDiscoveryToken(c *gin.Context, tenantID, baseURL, apiKey, botID string, tokenless bool) (normalizedURL, token string, err error)` com a lógica atual (normalização da URL, gate `bots:read`, validação do `api_key` digitado, regra de mesmo destino/tokenless) — **escolha registrada:** o `*gin.Context` entra como primeiro parâmetro (o gate usa `middleware.GrantedScopes(c *gin.Context)`, `middleware/scopes.go:79`, hoje inline em `bot.go:741-746`; mantê-lo dentro do helper evita duplicar o gate nos dois callers e usa `c.Request.Context()` para o ctx); params separados de struct para ser consumido tanto por `CustomModels` (`CustomModelsRequest`) quanto pelo validate (`ValidateProviderModelsRequest`); `CustomModels` passa a consumi-la com mensagens/códigos idênticos — comportamento já pinado por `TestBotHandler_CustomModels_BotIDRequiresBotsScope` e `TestValidateProviderModels_BotIDAPIKeyRequiresBotsRead`. Em `ai.go`: adicionar campos + parâmetros no `AIHandler`/`NewAIHandler` (atualizar `cmd/server/main.go:612`); `ValidateProviderModels`: bind de `ValidateProviderModelsRequest`; provider do param → `LookupProviderMeta` (desconhecido → 400 `"unknown provider: <x>"`); exclusividades (`api_key`+`tokenless`, `tokenless` não-custom, `base_url` não-custom) → 400; `bot_id` → `GetByTenantAndID` (o gate `bots:read` para chamadores API key já está dentro do helper no ramo custom; no ramo não-custom o gate é feito inline antes, mesmo código de `bot.go:741-746`); custom → `resolveCustomDiscoveryToken(c, ...)` + `fetchCustomModels(c.Request.Context(), h.egressPolicy, baseURL, apiKey)` mapeando `customModel`→`string`; demais → `service.ValidateProviderAPIKeyInput(req.APIKey)` quando digitado, `botToken` do bot quando `bot.Provider == provider` (indisponível → 400), depois `ResolveCredential` (required sem credencial → 400 **sem chamar upstream**) e `ListModelsForValidation(ctx, provider, credencial)`; erros → `RespondError` (já sanitizados por `upstreamerr`/`fetchCustomModels`); sucesso → `RespondSuccess(c, gin.H{"provider": provider, "models": models})`.

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/api/handlers/ -count=1`
Expected: PASS (incluindo os testes legados de `/ai/custom-models` e `GET /ai/providers/:provider/models`).

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/api/handlers/ai.go internal/api/handlers/bot.go internal/api/handlers/ai_validate_test.go cmd/server/main.go
git commit -m "feat(ai): endpoint de validação e listagem de modelos por provedor"
```

---

### Task 12: `ListModels` nos adapters openai e anthropic

**Files:**
- Modify: `internal/adapters/ai/openai/provider.go`
- Test: `internal/adapters/ai/openai/provider_test.go`
- Modify: `internal/adapters/ai/anthropic/provider.go`
- Test: `internal/adapters/ai/anthropic/provider_test.go`

**Depends on:** [7]

**Interfaces:**
- Consumes: `service.ModelLister` (Task 7), `upstreamerr.NewKeyForms` (`internal/adapters/ai/upstreamerr/upstreamerr.go:206`), `entity.MaxBotModelLength`.
- Produces (Task 7 `ListModelsForValidation` consome via type-assert):

```go
func (p *openai.Provider) ListModels(ctx context.Context) ([]string, error)
func (p *anthropic.Provider) ListModels(ctx context.Context) ([]string, error)
```

- [ ] **Step 1: Escrever os testes falhando** (httptest no padrão dos `provider_test.go` existentes — `BaseURL` apontando para `srv.URL`; o handler captura `r.Header.Clone()`)

  openai:
  - `TestOpenAIProvider_ListModels_RequestShape`: GET path `/models`, `Authorization: Bearer <key>`; `OpenAI-Organization` presente quando `OrgID` configurado, **ausente** quando vazio.
  - `TestOpenAIProvider_ListModels_ParsesDataIDs`: payload `{"data":[{"id":"a"},{"id":""},{"id":<101 runas>}]}` → `["a"]` (vazio e > `MaxBotModelLength` descartados).
  - `TestOpenAIProvider_ListModels_FiltersKeyForms`: IDs contendo a chave crua, JSON-escaped e URL-encoded → descartados (`KeyForms.Contains`).
  - `TestOpenAIProvider_ListModels_ErrorOnNonOK`: 401 → erro; `err.Error()` `NotContains` a chave.
  - `TestOpenAIProvider_ListModels_ErrorOnInvalidJSON`.

  anthropic:
  - `TestAnthropicProvider_ListModels_RequestShape`: GET path `/models` com `x-api-key: <key>` e `anthropic-version` (mesmo valor do client).
  - `TestAnthropicProvider_ListModels_Paginates`: página 1 `{"data":[{"id":"a"}],"has_more":true,"last_id":"a"}` → request seguinte busca a próxima página (param `after` com o `last_id`) até `has_more: false`; resultado `["a","b"]`.
  - `TestAnthropicProvider_ListModels_PaginationCap`: servidor sempre `has_more: true` → para no limite de segurança (constante `maxModelPages = 50`) sem loop infinito.
  - `TestAnthropicProvider_ListModels_ErrorOnNonOK` (sem chave no erro) e `TestAnthropicProvider_ListModels_FiltersKeyForms`.

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/adapters/ai/openai/ ./internal/adapters/ai/anthropic/ -run ListModels -count=1`
Expected: FAIL — `ListModels` indefinido (compilação).

- [ ] **Step 3: Implementar**

Ambos: leitura limitada (`io.LimitReader` com `egress.MaxResponseBytes`, 4 MiB); parse `{"data":[{"id":...}]}`; descartar IDs vazios ou > `entity.MaxBotModelLength`; filtrar `upstreamerr.NewKeyForms(key).Contains(id)`; não-2xx/transporte/JSON inválido → erro sanitizado via `upstreamerr` (a key efetiva normalizada já é o que o adapter usa para redação); timeout do provider. OpenAI: `GET {baseURL}/models` + Bearer + `OpenAI-Organization` quando `OrgID != ""`. Anthropic: além dos headers do client, paginação com `after=<last_id>` enquanto `has_more`, cap `maxModelPages = 50`. Godoc em inglês; token nunca em erro/log.

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/adapters/ai/openai/ ./internal/adapters/ai/anthropic/ -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/adapters/ai/openai/provider.go internal/adapters/ai/openai/provider_test.go internal/adapters/ai/anthropic/provider.go internal/adapters/ai/anthropic/provider_test.go
git commit -m "feat(ai): listagem de modelos nos adapters openai e anthropic"
```

---

### Task 13: `ListModels` nos adapters openrouter e opencode

**Files:**
- Modify: `internal/adapters/ai/openrouter/provider.go`
- Test: `internal/adapters/ai/openrouter/provider_test.go`
- Modify: `internal/adapters/ai/opencode/provider.go`
- Test: `internal/adapters/ai/opencode/provider_test.go`

**Depends on:** [7]

**Interfaces:**
- Produces: `func (p *openrouter.Provider) ListModels(ctx context.Context) ([]string, error)` e `func (p *opencode.Provider) ListModels(ctx context.Context) ([]string, error)`.

- [ ] **Step 1: Escrever os testes falhando** (httptest com o override não exportado `baseURL` já existente nos configs)

  openrouter:
  - `TestOpenRouterProvider_ListModels_ValidatesKeyFirst`: `GET /key` acontece **antes** de `GET /models` (ordem capturada pelo handler); `/key` recebe `Authorization: Bearer <key>` + `HTTP-Referer`/`X-Title` quando configurados.
  - `TestOpenRouterProvider_ListModels_KeyRejected`: `/key` non-200 → erro (token rejeitado); `/models` **não** é chamado.
  - `TestOpenRouterProvider_ListModels_ParsesModels`: `/key` 2xx → `/models` (público, sem auth) `{"data":[{"id":"a"}]}` → `["a"]`, com filtro de `KeyForms` e de IDs vazios/longos.

  opencode (Go e Zen — table-driven):
  - `TestOpencodeProvider_ListModels_RequestShape`: `Authorization: Bearer <key>` + `User-Agent: linktor/1.0`; path `/models`.
  - `TestOpencodeProvider_ListModels_ParsesAndFilters`: IDs ecoando a chave (formas) descartados.
  - `TestOpencodeProvider_ListModels_RejectsNon200`: non-200 → erro sem a chave no texto.

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/adapters/ai/openrouter/ ./internal/adapters/ai/opencode/ -run ListModels -count=1`
Expected: FAIL — `ListModels` indefinido.

- [ ] **Step 3: Implementar**

OpenRouter (E1 — reaproveitar `modelcatalog`, `internal/adapters/ai/modelcatalog/modelcatalog.go`): `GET {baseURL}/key` (Bearer + headers de atribuição já configurados no provider) → non-2xx = token rejeitado (erro sanitizado, sem corpo cru); depois o passo público `/models` via `modelcatalog.NewCatalog(modelsURL, "").Refresh(ctx)` + `ModelsWithoutKey(key)` (reusa parse `data[].id`, filtro de vazio/formas da chave e `FetchError` sanitizado — sem duplicar parse/filtro); **após `ModelsWithoutKey`, descartar IDs > `entity.MaxBotModelLength`** (o `modelcatalog` só descarta IDs vazios, `modelcatalog.go:160-165`, e o teste `TestOpenRouterProvider_ListModels_ParsesModels` exige o filtro de IDs longos). Opencode: request direto `GET {baseURL}/models` com Bearer + `User-Agent: linktor/1.0` (UA já usado no adapter) — `modelcatalog` **não** é reutilizável aqui porque nunca envia credenciais e o gateway exige `Authorization` (decisão 10 da spec); parse `data[].id` com filtro de `KeyForms`/vazios/longos. Timeout/leitura limitada como na Task 12.

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/adapters/ai/openrouter/ ./internal/adapters/ai/opencode/ -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/adapters/ai/openrouter/provider.go internal/adapters/ai/openrouter/provider_test.go internal/adapters/ai/opencode/provider.go internal/adapters/ai/opencode/provider_test.go
git commit -m "feat(ai): listagem de modelos nos adapters openrouter e opencode"
```

---

### Task 14: `ListModels` no adapter ollama (+ `APIKey` no config/client)

**Files:**
- Modify: `internal/adapters/ai/ollama/provider.go`, `internal/adapters/ai/ollama/client.go`
- Test: `internal/adapters/ai/ollama/provider_test.go`, `internal/adapters/ai/ollama/client_test.go`

**Depends on:** [7]

**Interfaces:**
- Consumes: `service.ModelLister` (Task 7); o `Client.ListModels` **já existente** (`internal/adapters/ai/ollama/client.go:222-249`: `GET {baseURL}/tags` parseando `TagsResponse.Models[].Name`); a Task 15 passa `APIKey: in.Credential` no `ollama.ProviderConfig`.
- Produces: `ollama.ClientConfig.APIKey string` e `ollama.ProviderConfig.APIKey string` (campos novos); `Authorization: Bearer <token>` injetado pelo client **somente quando não vazio** nas requests (chat, embeddings, `/tags`) — inference com token de bot/global e token opcional (critério "token por bot funciona para todos os provedores, incluindo Ollama"); `func (p *ollama.Provider) ListModels(ctx context.Context) ([]string, error)` como wrapper de `Client.ListModels` (satisfaz `service.ModelLister`).
- **Convenção de URL (achado do revisor):** `defaultBaseURL = "http://localhost:11434/api"` (`client.go:17`) — a base configurada **já inclui** `/api` no default; NUNCA concatenar `/api` de novo (produziria `/api/api/tags` → 404). A listagem é `GET {baseURL}/tags` (ou seja, `.../api/tags` na configuração default), como o client já faz.

- [ ] **Step 1: Escrever os testes falhando** (httptest com `BaseURL` = `srv.URL` — o client acrescenta `/tags`/`/chat` ao path; padrão dos arquivos existentes, lembrando que `NewClient` dispara `checkAvailability` em goroutine, best-effort)

  - `TestOllamaClient_AuthorizationSentWhenKeySet` / `TestOllamaClient_NoAuthHeaderWithoutToken`: requests do client (`/chat`, `/tags`) enviam `Authorization: Bearer` só com key; sem key **nenhum** header (não enviar `Bearer ` vazio).
  - `TestOllamaProvider_ListModels_TagsShape`: `Provider.ListModels` → request no path `/tags` (não `/api/tags` duplicado); payload `{"models":[{"name":"llama3.1:8b"},{"name":""}]}` → `["llama3.1:8b"]` (nomes vazios descartados); com token → header Bearer presente.
  - `TestOllamaProvider_ListModels_FiltersKeyForms`: nome contendo a chave (formas) descartado via `upstreamerr.NewKeyForms`.
  - `TestOllamaProvider_ListModels_NoAuthHeaderWithoutToken`: sem token → request sem `Authorization`.
  - `TestOllamaProvider_ListModels_ErrorOnUnreachable`: servidor parado/5xx → erro de validação genérico (não "token rejeitado" — decisão 10 da spec), sem token no texto.

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./internal/adapters/ai/ollama/ -count=1`
Expected: FAIL — `APIKey`/`Provider.ListModels` inexistentes.

- [ ] **Step 3: Implementar**

`ollama.ClientConfig`/`ProviderConfig` ganham `APIKey string` (normalizado com `egress.NormalizeAPIKey`, mesmo padrão dos adapters dedicados); o client guarda a key efetiva e injeta `Authorization: Bearer` apenas quando não vazia em todas as requests existentes (Chat/CreateEmbedding/ListModels). `Provider.ListModels` (o `ModelLister`) embrulha `Client.ListModels` existente — sem novo HTTP: mapeia `[]ModelInfo`→`[]string`, descarta nomes vazios e filtra `KeyForms` quando houver token. Nenhum path novo: a listagem continua `GET {baseURL}/tags` (default `http://localhost:11434/api` + `/tags`). Inference existente inalterada além do header condicional.

- [ ] **Step 4: Rodar e ver passar**

Run: `go test ./internal/adapters/ai/ollama/ -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add internal/adapters/ai/ollama/provider.go internal/adapters/ai/ollama/client.go internal/adapters/ai/ollama/provider_test.go internal/adapters/ai/ollama/client_test.go
git commit -m "feat(ai): listagem de modelos no adapter ollama com token opcional"
```

---

### Task 15: Wiring do `cmd/server/main.go` (builders, store, rotas)

**Files:**
- Modify: `cmd/server/main.go`
- Modify: `cmd/server/dedicated_providers_test.go`

**Depends on:** [6, 7, 8, 10, 11, 12, 13, 14]

**Interfaces:**
- Consumes: `database.NewAIProviderCredentialRepository` (Task 6), setters/builder da factory (Task 7), `handlers.NewAIProviderCredentialHandler` (Task 10), `AIHandler.ValidateProviderModels` (Task 11), `ListModels` dos adapters (Tasks 12–14).
- Produces: rotas registradas; registro condicional manual dos provedores substituído por builders (env vira apenas fonte da configuração não secreta + snapshot de credencial, decisão 4/escope backend).

- [ ] **Step 1: Escrever o teste falhando** (substituir o conteúdo de `dedicated_providers_test.go`, mantendo a intenção de cobertura — env efetiva → `Get` funciona)

  - `TestBuildAIProviderBuilders_ResolvesAllRegistered`: factory com os builders de produção (função extraível `registerAIProviderBuilders(factory, ...)` no `main.go`), env credentials de fixture via `SetEnvCredentials` → `Get` resolve openai/anthropic/openrouter/opencode-go/opencode-zen/ollama; sem credencial, required → erro de política; ollama resolve sem credencial.
  - Manter asserções de `DefaultModel` vindas de env (`OPENROUTER_DEFAULT_MODEL` etc.) agora via `SetProviderEnvConfig`.

- [ ] **Step 2: Rodar e ver falhar**

Run: `go test ./cmd/server/ -count=1`
Expected: FAIL — `registerAIProviderBuilders` inexistente.

- [ ] **Step 3: Implementar em `cmd/server/main.go`**

Após a inicialização do encryptor (linhas 192–208) e do `aiFactory` (linha 239):
1. `aiCredRepo := database.NewAIProviderCredentialRepository(db, encryptor)`; `aiFactory.SetCredentialStore(aiCredRepo)`.
2. `aiFactory.SetEnvCredentials(map[entity.AIProviderType]string{openai: os.Getenv("OPENAI_API_KEY"), anthropic: os.Getenv("ANTHROPIC_API_KEY"), openrouter: os.Getenv("OPENROUTER_API_KEY"), opencode-go/opencode-zen: os.Getenv("OPENCODE_API_KEY")})`.
3. `aiFactory.SetProviderEnvConfig(service.ProviderEnvConfig{...})` com todas as envs não secretas atuais (`OPENAI_ORG_ID`, `*_DEFAULT_MODEL`, `OLLAMA_BASE_URL`, `OPENROUTER_SITE_URL`, `OPENROUTER_APP_TITLE`, `LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS` → `AllowLocalEndpoints`).
4. Extrair `registerAIProviderBuilders(aiFactory *service.AIProviderFactory)` com um `RegisterBuilder` por provedor global (openai, anthropic, ollama, openrouter, opencode-go, opencode-zen) usando `in.Credential` + `in.Env`; **remover** o registro condicional manual (linhas 255–295) e a função `registerDedicatedAIProviders` (linhas 2353–2380). `service.SetCustomProviderBuilder` (linha 251) permanece.
5. Atualizar a chamada de `handlers.NewAIHandler` (linha 612) já feita na Task 11 (botService + egressPolicy).
6. `aiProviderCredentialHandler := handlers.NewAIProviderCredentialHandler(aiFactory, aiCredRepo, auditService)` (ao lado de `settingsHandler`, linha 742).
7. Rotas: no grupo `settings` (linha 1784): `settings.GET("/ai-providers", authMiddleware.RequireRole("admin", "owner"), aiProviderCredentialHandler.List)`; `settings.PUT("/ai-providers/:provider/token", authMiddleware.RequireRole("admin", "owner"), aiProviderCredentialHandler.SetToken)`; `settings.DELETE("/ai-providers/:provider/token", authMiddleware.RequireRole("admin", "owner"), aiProviderCredentialHandler.DeleteToken)`. No grupo `ai` (linhas 1550–1562): `ai.POST("/providers/:provider/validate", aiHandler.ValidateProviderModels)`.

- [ ] **Step 4: Rodar e ver passar**

Run: `go build ./... && go test ./cmd/... -count=1`
Expected: PASS. Rodar `go vet ./cmd/...` — sem erros novos.

- [ ] **Step 5: Commit**

```bash
code-review-graph update
git add cmd/server/main.go cmd/server/dedicated_providers_test.go
git commit -m "feat(ai): builders de provedores, store de credenciais e rotas no cmd/server"
```

---

### Task 16: Admin — tipos e i18n

**Files:**
- Modify: `web/admin/src/types/index.ts` (linha 650 `AIProvider`; `BotConfig` ~673; `CreateBotInput` ~720; `UpdateBotInput` ~724)
- Modify: `web/admin/src/i18n/locales/pt-BR.json`, `web/admin/src/i18n/locales/en.json`, `web/admin/src/i18n/locales/es.json`

**Depends on:** []

**Interfaces:**
- Produces (Tasks 19–21 consomem):

```ts
export type AICredentialPolicy = 'required' | 'optional' | 'none'
export type AICredentialSource = 'ui' | 'env' | 'none'

export interface AIProviderInfo {
  name: AIProvider
  label: string
  available: boolean
  default_model: string
  models: string[]
  credential_policy: AICredentialPolicy
  global_credential: boolean
  configured: boolean
  source: AICredentialSource
  has_stored_token: boolean
}

export interface AIProviderValidateResponse { provider: AIProvider; models: string[] }
```

`BotConfig` += `provider_api_key?: string`; `CreateBotInput` += `provider_api_key?: string`; `UpdateBotInput` += `provider_api_key?: string` + `clear_provider_api_key?: boolean`.

- [ ] **Step 0: Instalar dependências do admin (pré-requisito do type-check)**

Run (raiz do repo): `npm ci --prefix web/admin --no-audit --no-fund`
Expected: exit 0; `web/admin/node_modules/typescript/bin/tsc` existe. `git status --short -- web/admin/package-lock.json` não imprime nada (lockfile intacto).

- [ ] **Step 1: Adicionar os tipos em `types/index.ts`** (acrescentivo — não quebra código existente).

- [ ] **Step 2: Adicionar as chaves i18n nos 3 locales** (decisão 13 da spec; valores pt-BR verbatim, en/es traduzidos):

  Em `settings`: `aiProviders: { title: "Provedores de IA", description: "Credenciais globais deste deployment. A precedência efetiva é token do bot > credencial global > ambiente.", policyRequired: "Obrigatório", policyOptional: "Opcional", statusUi: "Configurado na UI", statusEnv: "Configurado via ambiente", statusNone: "Ausente", statusCustomBot: "Credencial por bot", tokenPlaceholderSet: "digite para definir/atualizar", tokenPlaceholderConfigured: "configurado — deixe em branco para manter", save: "Salvar", remove: "Remover" }` (en: "AI Providers"…, es: "Proveedores de IA"…).

  Em `bots`: `providerToken: "Token do provedor"`, `providerTokenOptional: "opcional"`, `validate: "Validar"`, `validating: "Validando..."`, `tokenAccepted: "Token aceito pelo provedor"`, `tokenRejected: "Token não aceito pelo provedor"`, `botTokenSaved: "Token próprio salvo"`, `useGlobalCredential: "Usar credencial global"`, `clearBotToken: "Remover token do bot"`, `modelPlaceholder: "Selecione um modelo"`, `noModelsFound: "Nenhum modelo encontrado"`, `clearModel: "Limpar modelo"`. O `ProviderTokenField` recebe o texto "opcional" pela prop `optionalLabel` (as telas de bot passam `t('providerTokenOptional')`; a tela de configurações passa `t('aiProviders.policyOptional')`).

- [ ] **Step 3: Verificar**

Run (em `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0.
Run: `node -e "['pt-BR','en','es'].forEach(l=>JSON.parse(require('fs').readFileSync('src/i18n/locales/'+l+'.json','utf8')))"` (em `web/admin`)
Expected: sem erro (JSON válido).

- [ ] **Step 4: Commit**

```bash
code-review-graph update
git add web/admin/src/types/index.ts web/admin/src/i18n/locales/pt-BR.json web/admin/src/i18n/locales/en.json web/admin/src/i18n/locales/es.json
git commit -m "feat(admin): tipos e i18n de credenciais e modelos dos provedores de IA"
```

---

### Task 17: Componente `ProviderTokenField`

**Files:**
- Create: `web/admin/src/components/provider-token-field.tsx`

**Depends on:** [16]

**Interfaces:**
- Produces (Tasks 19, 20, 21 consomem):

```ts
export interface ProviderTokenFieldProps {
  label: string
  optionalLabel?: string
  value: string
  onValueChange: (value: string) => void
  onValidate: () => void
  validating: boolean
  optional?: boolean
  disabled?: boolean
  placeholder: string
  statusText?: string
  savedTokenLabel?: string
  onClearSavedToken?: () => void
  clearSavedTokenLabel?: string
}
```

Layout (decisão 11): linha de label (label + tag `optionalLabel` quando `optional` + `savedTokenLabel` quando presente + botão de limpar token salvo quando `onClearSavedToken` definido, com `clearSavedTokenLabel`); abaixo, `div className="flex gap-2"` com `Input type="password" className="flex-1"` e o botão **[Validar]** imediatamente à direita (estado loading quando `validating`). Reutilizar `Input`/`Button` existentes do admin (mesmos usados nas páginas de bot). Sem dependência nova.

- [ ] **Step 1: Implementar o componente** (godoc/JSDoc curto em inglês explicando o contrato write-only: o valor nunca é prefilled com token salvo; mudança de texto chama `onValueChange` para o pai invalidar modelos/seleção).

- [ ] **Step 2: Verificar**

Run (em `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0. (Sem runner de componentes no repo — verificação por type-check; comportamento coberto pelo checklist manual da Task 23.)

- [ ] **Step 3: Commit**

```bash
code-review-graph update
git add web/admin/src/components/provider-token-field.tsx
git commit -m "feat(admin): componente ProviderTokenField com botão Validar"
```

---

### Task 18: Componente `ModelCombobox`

**Files:**
- Create: `web/admin/src/components/model-combobox.tsx`

**Depends on:** [16]

**Interfaces:**
- Produces (Tasks 20, 21 consomem):

```ts
export interface ModelComboboxProps {
  models: string[]
  value: string
  onChange: (model: string) => void
  placeholder: string
  emptyText: string
  clearLabel: string
  loading?: boolean
  disabled?: boolean
}
```

Comportamento (decisão 11): trigger mostra o modelo selecionado ou `placeholder`; ao abrir, Popover (Radix existente) com input de filtro case-insensitive substring sobre `models`, lista de opções e estado vazio `emptyText` ("Nenhum modelo encontrado"); selecionar fecha e chama `onChange`; ação de limpar/desmarcar (ícone X/botão com `clearLabel`) chama `onChange('')` e fecha, resetando ao estado inicial; **sem texto livre** (só seleção da lista); teclado (setas, Enter, Escape), foco e `role="combobox"`/`listbox`/`option`, `aria-expanded`, `aria-controls`, `aria-activedescendant`; estados `loading` e `disabled`. Sem dependência nova.

- [ ] **Step 1: Implementar o componente.**

- [ ] **Step 2: Verificar**

Run (em `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0.

- [ ] **Step 3: Commit**

```bash
code-review-graph update
git add web/admin/src/components/model-combobox.tsx
git commit -m "feat(admin): componente ModelCombobox com autocomplete pesquisável"
```

---

### Task 19: Seção Configurações → Provedores de IA

**Files:**
- Create: `web/admin/src/components/ai-providers-settings.tsx`
- Modify: `web/admin/src/app/(dashboard)/settings/page.tsx` (`settingsNav` ~786, `renderSection` ~795)

**Depends on:** [16, 17]

**Interfaces:**
- Consumes: `AIProviderInfo`/`AIProviderValidateResponse` (Task 16), `ProviderTokenField` (Task 17), `api.get/post/put/delete` (`web/admin/src/lib/api.ts`), `@tanstack/react-query`, toast existente (`use-toast`).
- Produces: componente `AIProvidersSettings` renderizado na nova seção; chaves i18n `settings.aiProviders.*`.

- [ ] **Step 1: Implementar `ai-providers-settings.tsx`** (decisão 8)

  - `useQuery` em `/settings/ai-providers` → `{providers: AIProviderInfo[]}`; renderizar na ordem do registro.
  - Por provedor: label, policy (obrigatório/opcional via `policyRequired`/`policyOptional`) e status (`statusUi`/`statusEnv`/`statusNone`; custom → `statusCustomBot`).
  - Para `global_credential: true`: `ProviderTokenField` write-only (nunca prefilled; placeholder `tokenPlaceholderSet` quando `!has_stored_token`, `tokenPlaceholderConfigured` quando `has_stored_token`); botão **Salvar** envia `PUT /settings/ai-providers/:name/token` **somente quando há texto digitado** (em branco não apaga); botão **Remover** quando `has_stored_token` → `DELETE /settings/ai-providers/:name/token`; invalidar/revalidar a query após mutação (status reflete sem restart).
  - `[Validar]` do `ProviderTokenField` nesta tela: `POST /ai/providers/:name/validate` com o `api_key` digitado (sem `bot_id`); sem combobox de modelos — sucesso/falha mostram toast `tokenAccepted`/`tokenRejected`.
  - Custom: sem input de token (credencial por bot); exibe apenas `statusCustomBot`.

- [ ] **Step 2: Integrar em `settings/page.tsx`**

`settingsNav` ganha `{ id: 'ai-providers', label: t('aiProviders.title'), icon: Bot }` (ícone `Bot` do `lucide-react`, junto dos imports existentes) e `renderSection` ganha `case 'ai-providers': return <AIProvidersSettings />`.

- [ ] **Step 3: Verificar**

Run (em `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0. Comportamento coberto pelo checklist manual da Task 23 (itens de configurações).

- [ ] **Step 4: Commit**

```bash
code-review-graph update
git add web/admin/src/components/ai-providers-settings.tsx "web/admin/src/app/(dashboard)/settings/page.tsx"
git commit -m "feat(admin): seção Configurações → Provedores de IA"
```

---

### Task 20: Formulário de criar bot — token + combobox + validate

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx` (`providerConfigs` ~96, fluxo custom ~319–340, select de modelo ~472, opções de provider ~488, botão "Ver modelos" ~575, mutation de criação ~352)

**Depends on:** [16, 17, 18]

**Interfaces:**
- Consumes: `AIProviderInfo` (Task 16), `ProviderTokenField` (Task 17), `ModelCombobox` (Task 18), `POST /ai/providers/:provider/validate`, `GET /ai/providers`, toasts `tokenAccepted`/`tokenRejected`.
- Produces: fluxo de criação único para todos os provedores (decisão 12).

- [ ] **Step 1: Carregar provedores do registro**

`useQuery` em `/ai/providers` → `AIProviderInfo[]`; o select de provedor usa label/lista/regra de credencial do registro (remover `providerConfigs` estático ~96; nada de fallback estático). Trocar de provedor limpa token digitado, modelos e seleção.

- [ ] **Step 2: Auto-carga silenciosa de modelos**

Ao abrir o modal e ao trocar o provedor: disparar `POST /ai/providers/:provider/validate` sem `api_key` (global/env via backend) sem toast; sucesso → popular o `ModelCombobox`; falha ou credencial obrigatória ausente → combobox vazio (estado inicial) sem toast; o usuário usa [Validar].

- [ ] **Step 3: `ProviderTokenField` + `ModelCombobox` no formulário**

Token ao lado/abaixo dos campos de provedor + modelo para **todos** os provedores (mesmo visual/comportamento — decisão 12); em custom, campo de URL no mesmo bloco. `ModelCombobox` substitui o Select estático de modelo. Remover o botão **Ver modelos** (~575, handler ~319–340) e o tratamento visual separado do custom; a ação de limpar token do `ProviderTokenField` em custom envia `tokenless: true` no save (preservando o contrato existente).

- [ ] **Step 4: [Validar] e gating de save**

[Validar]: `POST /ai/providers/:provider/validate` com `api_key` digitado (em custom, aparar como hoje); sucesso → toast `tokenAccepted` + atualizar lista de modelos (manter seleção se o modelo ainda estiver na lista; senão resetar); falha → toast `tokenRejected` + limpar lista e seleção (estado inicial). Alterar token/URL/provedor limpa lista e seleção. Salvar/testar bloqueados com modelo vazio; bloqueados/pendentes quando o provedor é `required` e `!configured` (backend é a autoridade).

- [ ] **Step 5: Persistência**

Enviar `provider_api_key` somente quando o usuário digitou token para provider não-custom; em custom, manter `custom_api_key`/`custom_base_url`/`tokenless` existentes; trocar de provedor não herda token (UI já limpou o campo; backend limpa o override — Task 8).

- [ ] **Step 6: Verificar**

Run (em `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0. Comportamento: checklist manual da Task 23.

- [ ] **Step 7: Commit**

```bash
code-review-graph update
git add "web/admin/src/app/(dashboard)/bots/page.tsx"
git commit -m "feat(admin): formulário de criação de bot com token validado e combobox de modelos"
```

---

### Task 21: Página de editar bot — token salvo + combobox + validate

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` (`providerConfigs` ~73, catálogo ~365–393, "Ver modelos" ~533, select de provider ~741, botão "Ver modelos" ~896)
- Modify: `web/admin/src/i18n/locales/pt-BR.json`, `en.json`, `es.json` (remoção das chaves `customViewModels` — 2 ocorrências por arquivo, linhas ~1251/1294 etc.; remover somente após confirmar zero usos restantes com `grep customViewModels web/admin/src`)

**Depends on:** [16, 17, 18]

**Interfaces:**
- Consumes: iguais à Task 20, mais `bot_id` no validate e status de token salvo (`config.provider_api_key === "__redacted__"` vindo da API).
- Produces: fluxo de edição único para todos os provedores (decisão 12); remoção das chaves "Ver modelos".

- [ ] **Step 1: Integrar `ProviderTokenField` + `ModelCombobox` + registro** (mesmos passos 1–3 da Task 20 adaptados à edição; remover `providerConfigs` estático ~73 e o tratamento separado do custom; remover o botão/fluxo **Ver modelos** ~533/~896).

- [ ] **Step 2: Auto-carga com credencial efetiva**

Ao abrir a edição/trocar de provedor: limpar token digitado, modelos e seleção; auto-carregar via `POST /ai/providers/:provider/validate` com `bot_id` (credencial salva do bot + global/env via backend) sem toast; falha/credencial ausente → combobox vazio sem toast. **O modelo já salvo do bot continua selecionável mesmo se a listagem falhar** (incluir `bot.model` nas opções do combobox enquanto for o modelo salvo); ao desmarcá-lo, só é possível salvar/testar após escolher um modelo listado.

- [ ] **Step 3: [Validar] com precedência da UI**

Enviar `api_key` digitado (quando houver; em custom aparar como hoje), senão `bot_id` na edição; `base_url` e `tokenless` em custom quando for o modo sem autenticação. Sucesso → toast `tokenAccepted` + atualizar lista (manter seleção se ainda listada, senão resetar); falha → toast `tokenRejected` + limpar lista/seleção.

- [ ] **Step 4: Status e limpar token**

`ProviderTokenField.statusText` exibe `botTokenSaved` quando `config.provider_api_key === "__redacted__"` (token próprio salvo — valor redigido vindo da API, nunca claro), senão `useGlobalCredential` quando `configured` via global/env, senão ausente. Ação de limpar: `clear_provider_api_key: true` no update para não-custom; em custom, `tokenless: true` (contrato existente). Trocar de provedor não herda o token antigo (backend limpa; UI já limpou o campo).

- [ ] **Step 5: Persistência + gating** (igual à Task 20 passo 5; salvar/testar bloqueados com modelo vazio ou credencial obrigatória ausente).

- [ ] **Step 6: Remover chaves `customViewModels`** dos 3 locales (depois do grep confirmar zero usos) e verificar.

Run (em `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false` → exit 0.
Run: `node -e "['pt-BR','en','es'].forEach(l=>JSON.parse(require('fs').readFileSync('src/i18n/locales/'+l+'.json','utf8')))"` → sem erro.
Run (raiz): `grep -rn "customViewModels" web/admin/src` → sem resultados.

- [ ] **Step 7: Commit**

```bash
code-review-graph update
git add "web/admin/src/app/(dashboard)/bots/[id]/page.tsx" web/admin/src/i18n/locales/pt-BR.json web/admin/src/i18n/locales/en.json web/admin/src/i18n/locales/es.json
git commit -m "feat(admin): página de edição de bot com token validado, combobox e remoção de Ver modelos"
```

---

### Task 22: Documentação

**Files:**
- Modify: `.env.example`
- Modify: `README.md`
- Modify: `web/docs/docs/implantar/configuracao.md`
- Modify: `web/docs/docs/implantar/producao.md`

**Depends on:** [15]

**Interfaces:**
- Consumes: comportamento final das Tasks 1–15 (precedência, tabela, tela, envs existentes).

- [ ] **Step 1: Atualizar `.env.example`** — comentário no bloco das AI keys (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENROUTER_API_KEY`, `OPENCODE_API_KEY`) documentando: env é bootstrap/fallback lido uma vez no boot (mudança exige restart); tokens globais também são gerenciáveis pela UI admin (Configurações → Provedores de IA, tabela `ai_provider_credentials`, cifrados); precedência efetiva `token do bot > credencial global da UI > env`; `ollama`/`custom` têm token opcional, `custom` só por bot.

- [ ] **Step 2: Atualizar `README.md` e `web/docs/docs/implantar/configuracao.md` + `producao.md`** — mesma mensagem + a migration 00021 é aplicada automaticamente por `RunMigrations`; a tela de credenciais exige role admin/owner; a env não pode ser "desconectada" pela UI (remover o token da UI volta a usar a env).

- [ ] **Step 3: Verificar** — ler os 4 arquivos alterados; garantir consistência de nomes de env/tabela/endpoint com o código.

- [ ] **Step 4: Commit**

```bash
code-review-graph update
git add .env.example README.md web/docs/docs/implantar/configuracao.md web/docs/docs/implantar/producao.md
git commit -m "docs(ai): precedência de credenciais bot > UI > env e gestão pela admin"
```

---

### Task 23: Verificação final

**Files:** nenhum (gate de verificação; correções, se necessárias, entram em commits `fix(ai): ...` na própria task que as originou).

**Depends on:** [1–22]

- [ ] **Step 1: Build e testes Go**

Run (raiz): `go build ./...`
Expected: exit 0.
Run (raiz): `go test ./internal/... ./cmd/... -count=1`
Expected: PASS.

- [ ] **Step 2: Testes de integração (quando houver Postgres de teste)**

Run (raiz): `go test -tags integration ./internal/infrastructure/database/ -run "TestAIProviderCredentialRepository|TestBotRepository_ProviderAPIKey|TestBotRepository_CustomAPIKey|TestBotSecrets" -count=1`
Expected: PASS (regra de preserve/clear do `custom_api_key` e o isolamento por tenant seguem verdes — regresão da Tasks 3/4/6).

- [ ] **Step 3: Type-check do admin**

Run (em `web/admin`): `node node_modules/typescript/bin/tsc --noEmit --incremental false --pretty false`
Expected: exit 0.

- [ ] **Step 4: Checklist manual (admin)** — a spec não tem runner de componentes no admin; executar e registrar o resultado:

  1. Configurações → Provedores de IA: status/fonte corretos (ui/env/ausente; custom "Credencial por bot"); salvar token → status muda sem restart; remover com env configurada → `source: env`; [Validar] sucesso/falha com toasts; nenhum token retorn/exibido.
  2. Criar bot, para cada um dos 7 provedores: campo de token com [Validar] à direita junto de provedor+modelo; [Validar] sucesso → toast "Token aceito pelo provedor" + combobox atualizado; falha → toast "Token não aceito pelo provedor" + lista/seleção limpas.
  3. Combobox: filtra conforme digita (case-insensitive); desmarcar reseta ao estado inicial; sem texto livre; salvar/testar bloqueados com modelo vazio; salvar/testar bloqueados/pendentes quando required sem credencial.
  4. Editar bot: token salvo preservado (campo em branco), limpar envia clear; modelo salvo selecionável mesmo com listagem falha; trocar de provedor limpa token/modelos/seleção (sem herança); custom sem "Ver modelos", com o mesmo [Validar]/combobox dos demais; Ollama/Custom sem token validam/salvam.
  5. Nenhum token em resposta/erro visível no devtools durante o fluxo.

- [ ] **Step 5: Estado da branch**

Run (raiz): `git status --short` → sem arquivos não intencionais; `git log --oneline c0a7511..HEAD` → um commit por task das Tasks 1–22 (a Task 23 não commita se nada mudou).

---

## Mapa de cobertura da spec

| Seção da spec | Tasks |
|---|---|
| Decisão 1 — registro estático dos 7 provedores | 1, 7 (ListProviders/List), 15 (builders), 16/19/20/21 (UI genérica via API) |
| Decisão 2 — tabela `ai_provider_credentials` + cifragem/indisponível | 6, 5, 10, 7 (bloqueio required indecifrável) |
| Decisão 3 — precedência bot > UI > env | 5, 7, 8, 11 |
| Decisão 4 — resolução sob demanda + cache + invalidação | 7, 10 (invalidação no PUT/DELETE), 15 |
| Decisão 5 — override `BotConfig.ProviderAPIKey` | 2, 3, 4, 8, 9, 20, 21 |
| Decisão 6 — bloqueio por política (5 required) | 8, 11, 7 (GetForBot runtime) |
| Decisão 7 — endpoints globais + auditoria | 10, 15 (rotas), 7 (metadados em `/ai/providers`) |
| Decisão 8 — tela Configurações → Provedores de IA | 19, 16, 17 |
| Decisão 9 — endpoint de validação genérico | 11, 15 (rota) |
| Decisão 10 — listagem real por provedor | 12, 13, 14, 11 (custom via `fetchCustomModels`) |
| Decisão 11 — `ProviderTokenField` + `ModelCombobox` | 17, 18 |
| Decisão 12 — fluxo do formulário de bot | 20, 21 |
| Decisão 13 — i18n nos 3 locales | 16, 21 (remoção de `customViewModels`) |
| Escopo Backend | Tasks 1–15 |
| Escopo Frontend | Tasks 16–21 |
| Escopo Testes (unit/int/handler/adapter/frontend) | Distribuído: 1, 5, 7, 8 (unit service), 3, 4, 6 (repo/DB), 9, 10, 11 (handlers), 12, 13, 14 (adapters httptest), 16–21 (type-check + checklist da Task 23) |
| Critérios de aceite | 1–17 cobertos pelas tasks acima; verificação consolidada na Task 23 (build, testes, type-check, checklist manual) |
| Fora de escopo | Nada implementado além do pedido (YAGNI): sem credencial por tenant, sem desconexão de env, sem token por modelo, sem streaming/retry/cache persistente, sem testes de componente React |



