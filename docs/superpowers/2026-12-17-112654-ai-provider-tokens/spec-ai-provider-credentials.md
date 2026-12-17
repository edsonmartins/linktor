# Spec — Credenciais de provedores de IA

Issue: https://github.com/LeonardoDiasRR/linktor/issues/11

## Contexto

Hoje os tokens dos provedores de IA vêm exclusivamente de variáveis de ambiente
(`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENROUTER_API_KEY`, `OPENCODE_API_KEY`;
Ollama não usa token). O backend só registra o provedor no boot quando a env
existe; sem ela, bots com aquele provedor falham e a UI admin não tem onde
informar a credencial. Só o provedor `custom` aceita credencial por bot
(`custom_api_key`/`custom_base_url` em `BotConfig`).

Decisões do dono da issue que moldam este recorte:

- Os tokens globais são **únicos do deployment** (como as envs atuais), não por tenant.
- **Cada bot tem sua própria credencial do provedor**, com precedência sobre a
  credencial global do deployment. Isso vale para todos os provedores, não só `custom`.
- Os campos de token + botão [Validar] ficam na modal de **Novo bot** e na página
  de configuração do bot, junto dos campos atuais de provedor + modelo (a UI é
  detalhada na spec `spec-bot-model-validation.md`).
- `custom` não ganha credencial global: continua apenas por bot (`custom_api_key`
  e `custom_base_url` existentes, sem duplicar).
- `ollama` e `custom` têm token **opcional**; `openai`, `anthropic`, `openrouter`,
  `opencode-go` e `opencode-zen` têm token **obrigatório**.

### Estado atual do código (base: `main` = c0a7511)

- `AIProviderFactory` (`internal/application/service/ai_provider.go`) registra
  provedores em `map[AIProviderType]AIProvider`; `Get` falha se o provedor não foi
  registrado ou `IsAvailable()` é falso. `GetForBot` só trata `custom` (builder
  injetado em `cmd/server/main.go`).
- `cmd/server/main.go` cria OpenAI/Anthropic/Ollama/dedicados a partir de env;
  sem a env o provedor nem entra no map.
- `entity.BotConfig` (`internal/domain/entity/bot.go`) tem `CustomBaseURL`,
  `CustomAPIKey`, `ClearCustomAPIKey`, `CustomAPIKeyUnavailable` e
  `OriginalCustomBaseURL*`. `Bot.MarshalJSON` redige `CustomAPIKey` para
  `__redacted__`. `BotRepository` (`internal/infrastructure/database/bot_repo.go`
  e `bot_secrets.go`) cifra `CustomAPIKey` com `pkg/crypto.Encryptor`
  (AES-256-GCM, prefixo `enc:v1:`) e preserva o token atomicamente no SQL quando o
  update vem vazio/redigido/ausente.
- `BotServiceImpl.Create/Update` (`internal/application/service/bot.go`) valida
  provider/model e as regras do `custom`; não exige token para os provedores globais.
  `TestBotForTenant` chega em `GetForBot`.
- `GET /ai/providers` (`AIHandler.ListProviders`) devolve só provedores registrados,
  com `name/available/default_model/models`. `POST /ai/complete` usa `f.Get` e
  `allowedProviders` (openai, anthropic, ollama, openrouter, opencode-go,
  opencode-zen; `custom` não entra).
- `audit_logs` (`internal/api/middleware/audit.go`, `service.AuditService`) é
  tenant-scoped (`tenant_id NOT NULL`) e registra mutações autenticadas com
  `tenant_id`, ator, ação, recurso e `changes`; `SettingsHandler` já chama
  `audit.Record` explicitamente para `settings.update`.
- Existe `00020_*.sql` em `internal/infrastructure/database/migrations`; a próxima
  migration é `00021`.
- UI admin: `web/admin/src/app/(dashboard)/settings/page.tsx` tem seções por
  `settingsNav` (profile, notifications, security, appearance, api-keys,
  organization), com `useTranslations('settings')`; locales em
  `web/admin/src/i18n/locales/{pt-BR,en,es}.json`. `web/admin/src/types/index.ts`
  define `AIProvider` e os tipos de bot.

## Decisões

1. **Registro estático de provedores** (fonte da verdade para UI e política), com
   todos os 7 provedores independentemente de estarem configurados:
   `nome`, `label`, `credential_policy` (`required` | `optional` | `none`),
   `global_credential` (bool), `default_model`.
   Matriz inicial:

   | provedor | policy | global_credential |
   |---|---|---|
   | `openai` | `required` | true |
   | `anthropic` | `required` | true |
   | `openrouter` | `required` | true |
   | `opencode-go` | `required` | true |
   | `opencode-zen` | `required` | true |
   | `ollama` | `optional` | true |
   | `custom` | `optional` | false |

   `none` existe para provedores futuros sem credencial. Provedores futuros
   entram no registro com seus metadados e herdam UI/validação/bloqueio sem código
   novo de UI.

2. **Armazenamento global**: nova tabela `ai_provider_credentials`, uma linha por
   provedor (`provider` PK, `token` cifrado, `updated_by`, `created_at`,
   `updated_at`). Escrita usa `EncryptPlaintext` (nunca confia no prefixo
   `enc:v1:` do cliente); leitura usa `Decrypt`. Um ciphertext que não decifra
   (chave errada/tampering) vira credencial **indisponível**: log sem token, não
   é tratado como "sem token" silenciosamente, e provedor obrigatório fica
   bloqueado até substituir/remover. `custom` não aceita credencial global.

3. **Precedência efetiva**: `token do bot` > `credencial global da UI` > `env`.
   Para operações sem bot (`/ai/complete`, `/ai/classify-intent`,
   `/ai/analyze-sentiment`, `/ai/providers`): global da UI > env.
   Remover a credencial da UI volta a usar a env; a env não pode ser
   "desconectada" pela UI. A env é lida uma vez no boot (mudança de env exige
   restart; mudança pela UI/DB é imediata).

4. **Resolução sob demanda**: a factory deixa de depender de registro prévio no
   boot. Cada provedor do registro tem um builder que recebe a credencial efetiva
   (e a configuração não secreta de env: OrgID, default models, BaseURL do Ollama,
   SiteURL/AppTitle do OpenRouter, BaseURLs dos dedicados). Instâncias são
   cacheadas por `(provider, fingerprint da credencial efetiva, configuração não
   secreta)`; salvar/remover credencial global invalida o cache do provedor sem
   reiniciar o backend. Credencial nunca é logada nem serializada.

5. **Override por bot**: `BotConfig` ganha `ProviderAPIKey`
   (`json:"provider_api_key,omitempty"`), `ProviderAPIKeyUnavailable`
   (`json:"-"`) e `ClearProviderAPIKey` (`json:"-"`, instrução write-only). O
   valor segue o mesmo padrão do `custom_api_key`: cifrado em repouso pelo
   `BotRepository`, redigido para `__redacted__` em `Bot.MarshalJSON`, nunca
   retornado em claro, preservado atomicamente no SQL quando o update vem
   vazio/ausente/`__redacted__`, removido quando `clear_provider_api_key: true`
   (400 se junto com token novo). `provider_api_key` é rejeitado para
   `provider == "custom"` (custom continua usando `custom_api_key`/`tokenless`).
   Trocar o provider de um bot existente **não transporta** o override antigo:
   sem token novo, o override é limpo e valem global/env; se o novo provider for
   obrigatório e não houver fallback, o update é bloqueado. Um override
   indiscernível (`ProviderAPIKeyUnavailable`) bloqueia a resolução do bot com
   mensagem clara até ser substituído ou removido.

6. **Bloqueio por política**: existe credencial efetiva quando há override do bot
   decifrável, ou credencial global decifrável, ou env não vazia (normalizada
   quando o provider já normaliza; vazio/só espaços conta ausente). Para
   `required`:
   - `Create`/`Update` de bot sem credencial efetiva → `400 BAD_REQUEST` com
     mensagem clara (`"AI provider <x> requires an API token"`);
   - `TestBotForTenant` sem credencial efetiva → `400 BAD_REQUEST` com a mesma
     causa antes de chamar o provedor;
   - inferência em runtime (`GetForBot`) sem credencial efetiva → erro claro (não
     `provider not found` genérico).

   Para `optional` (`ollama`, `custom`) nada disso bloqueia. `custom` mantém
   integralmente as regras atuais de URL/token/tokenless. O modelo continua
   obrigatório (`validateModel` inalterado).

7. **Endpoints globais** (grupo protegido, `RequireRole("admin", "owner")`):
   - `GET /api/v1/settings/ai-providers` → `{providers: [{name, label,
     credential_policy, global_credential, configured, source, has_stored_token}]}`.
     `source` = `ui` | `env` | `none`; `configured` = credencial efetiva existe;
     `has_stored_token` = existe linha cifrada na UI. Para `custom`:
     `global_credential: false`, `source: "none"`, sem token. **Nunca retornar o
     token**, nem mascarado.
   - `PUT /api/v1/settings/ai-providers/:provider/token` body `{token}`:
     rejeita provider desconhecido, `custom` (sem credencial global) e token
     vazio/só espaços; grava cifrado e responde o status do provedor (mesmo shape
     do GET, sem token). Auditoria `ai_provider_credential.set` com
     `resource_type: "ai_provider_credential"`, `resource_id: <provider>` e
     `changes` sem o token.
   - `DELETE /api/v1/settings/ai-providers/:provider/token`: remove a linha da UI
     (idempotente; se não havia linha responde o status atual), invalida cache e
     audita `ai_provider_credential.delete`; se houver env, o status volta a
     `source: "env"`.
   - `GET /api/v1/ai/providers` passa a listar todos os provedores do registro
     (não só os registrados), mantendo os campos existentes e acrescentando
     `credential_policy`, `global_credential`, `configured`, `source`; sem token.
   - Rotas e tags de auditoria seguem o padrão existente; ator vem de
     `CurrentActor(c)` e `tenant_id` é o tenant do ator.

8. **Tela Configurações → Provedores de IA**: novo item em `settingsNav` com
   componente dedicado. Lista os provedores retornados pelo GET (ordem do
   registro), mostrando label, policy (obrigatório/opcional), status
   (`Configurado na UI`, `Configurado via ambiente`, `Ausente`; para `custom`,
   `Credencial por bot`). Para provedores com `global_credential: true`: input
   tipo password write-only (nunca prefilled; placeholder indica "digite para
   definir/atualizar" ou "configurado — deixe em branco para manter"), botão
   Salvar (envia `PUT` só quando há texto digitado; em branco não apaga), botão
   Remover (quando há token na UI; `DELETE`). O campo de token desta tela será
   o mesmo `ProviderTokenField` da spec 2, incluindo o botão [Validar] à direita
   (validação sem combobox de modelos aqui); a spec 2 o integra. Textos i18n nos
   3 locales.

9. **Auditoria/redação**: token nunca aparece em respostas, logs, erros,
   diagnósticos `upstreamerr`, `changes` de auditoria ou UI. Redação existente
   de `custom_api_key` é estendida a `provider_api_key`. O `BotRepository.Update`
   preserva `provider_api_key` com a mesma proteção atômica usada hoje para
   `custom_api_key`.

## Escopo

### Backend

- `internal/domain/entity/bot.go`: campos novos em `BotConfig`
  (`ProviderAPIKey`, `ClearProviderAPIKey`, `ProviderAPIKeyUnavailable`) e
  redação em `MarshalJSON`.
- Registro de provedores em `internal/application/service` (definição + matriz
  dos 7) e alteração do `AIProviderFactory` para resolução sob demanda, cache
  por credencial efetiva, invalidação por credencial global, resolução
  `bot > global UI > env`, `Get`/`GetForBot`/`List`/`ListAvailable`/
  `ListProviders` ajustados sem quebrar os call sites existentes.
- Repositório de credenciais globais (`internal/domain/repository` +
  `internal/infrastructure/database`) e migration `00021_ai_provider_credentials.sql`
  (e baseline/seed se o padrão exigir).
- `BotRepository`/`bot_secrets.go`: cifrar/decifrar/redigir `provider_api_key`,
  preservar/limpar no update atômico; rejeitar `provider_api_key` em custom no
  service.
- `BotServiceImpl`: validações de política em Create/Update/Test; limpeza do
  override na troca de provider; `UpdateConfig` coerente.
- Handlers: `CreateBotRequest`, `UpdateBotRequest`, `UpdateBotConfigRequest`
  ganham `provider_api_key` e `clear_provider_api_key`; novo handler de
  credenciais de provedores (ou extensão de handler admin) com GET/PUT/DELETE
  acima; rotas em `cmd/server/main.go`; `AIHandler.ListProviders` com metadados.
- `cmd/server/main.go`: builders do registro usando a configuração não secreta
  de env e a credencial resolvida; init do repositório/serviço de credenciais com
  o `encryptor` existente; remover o registro condicional manual atual dos
  provedores (ou mantê-lo apenas como fonte da config não secreta/seed da env).
- `docs` de configuração (`.env.example`, `README.md`,
  `web/docs/docs/implantar/configuracao.md` / `producao.md`): documentar a
  precedência bot > UI > env, a nova tela e que env segue como bootstrap/fallback.

### Frontend (admin)

- Novo item/seção em `web/admin/src/app/(dashboard)/settings/` para
  Provedores de IA, consumindo os endpoints acima; tipos em
  `web/admin/src/types/index.ts`; chaves i18n nos 3 locales.
- Ajustes mínimos em `web/admin/src/app/(dashboard)/bots/` apenas para o
  contrato do bot (exibição/consumo do status quando necessário para a spec 2);
  o token+[Validar] e o combobox autocomplete são entregues pela spec 2.

### Testes

- Unitários de registro/política: matriz completa dos 7 provedores
  (`required`/`optional`/`none`, `global_credential`), provedor novo no registro
  aparecendo na listagem.
- Factory/resolução: precedência `bot > global UI > env`; `Get`/`GetForBot`;
  atualização/remoção de credencial global reflete sem reiniciar; cache
  invalidado; credencial global indecifrável bloqueia provedor obrigatório.
- Repositório/integração: cifragem em repouso (conteúdo da linha não contém o
  token), `EncryptPlaintext` de valor que parece `enc:v1:`, decrypt falho,
  upsert/delete; `provider_api_key` cifrado/redigido/preservado/limpo no SQL;
  isolamento por tenant dos bots mantido.
- Service/handlers: `Create`/`Update`/`Test` bloqueados para os 5 obrigatórios sem
  credencial e liberados para `ollama`/`custom`; custom preserva regras atuais;
  troca de provider não herda override; `provider_api_key` rejeitado em custom;
  GET nunca retorna token; PUT/DELETE registram auditoria sem token; PUT/DELETE
  em custom ou provider desconhecido rejeitados; rotas admin/owner protegidas.
- Frontend: type-check (`node node_modules/typescript/bin/tsc --noEmit
  --incremental false --pretty false` em `web/admin`); verificação manual da
  seção de configurações (status/fonte, salvar, remover, fallback env, Custom
  "por bot"). O repo não tem infra de testes de componente no admin.

## Critérios de aceite

- [ ] `GET /settings/ai-providers` lista os 7 provedores atuais com policy,
      status/fonte e `global_credential`; nunca expõe token.
- [ ] É possível preencher/atualizar/remover o token global pela UI admin sem
      reiniciar o backend; remoção com env configurada exibe `source: env`.
- [ ] Credenciais globais são cifradas em repouso (AES-256-GCM existente) e não
      retornam em texto claro em nenhum endpoint/log/auditoria.
- [ ] Precedência `token do bot > credencial global da UI > env` documentada e
      coberta por testes; `custom` continua somente por bot.
- [ ] Provedor `required` sem credencial efetiva bloqueia criar/atualizar/testar
      bot com mensagem clara; `ollama` e `custom` funcionam sem token global.
- [ ] Token por bot funciona para todos os provedores (incluindo Ollama),
      cifrado/redigido, preservado em update vazio/redigido, removível
      explicitamente e não herdado na troca de provider.
- [ ] Alterações de credencial global entram em vigor sem restart e geram
      trilha de auditoria (quem/quando, sem token).
- [ ] Provedor novo adicionado ao registro aparece na UI com a policy declarada,
      sem mudança de código de UI.
- [ ] Testes cobrindo a matriz obrigatório/opcional dos 7 provedores e a
      precedência UI vs env vs bot.

## Fora de escopo

- Credencial por tenant / múltiplas credenciais globais por provedor.
- Desconectar token de env pela UI (env continua fallback).
- Token por modelo (credencial é por provedor, por bot ou global do deployment).
- Combobox autocomplete, [Validar] e listagem de modelos no formulário de bot
  (spec `spec-bot-model-validation.md`).
- Mudanças de protocolo dos gateways/provedores e refatoração de embeddings/RAG.
- Rotação automática de chave de criptografia (mecanismo existente com
  `previous_keys` permanece como está).
