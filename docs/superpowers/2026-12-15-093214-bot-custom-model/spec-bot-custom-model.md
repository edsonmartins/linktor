# Spec — Modelo Custom por bot

## Contexto

Hoje o `Bot` só usa providers globais registrados no startup (`openai`, `anthropic`, `ollama`) com credenciais vindas de variáveis de ambiente (`cmd/server/main.go:239-269`). O usuário quer configurar, por bot, um modelo em endpoint próprio: URL, id do modelo e token, com botão **Ver modelos** para listar os modelos disponíveis na URL antes de salvar.

## Decisões

- Protocolo **OpenAI-compatible**: `GET {base_url}/models` e `POST {base_url}/chat/completions` com `Authorization: Bearer <token>` quando houver token.
- Configuração **por bot** (sem catálogo/CRUD separado nem nova tabela).
- Token **opcional** (endpoints locais podem não exigir autenticação).
- Token **criptografado em repouso** e **redigido** nas respostas da API, seguindo o padrão de `Channel` (`sensitiveConfigKeys`, `MarshalJSON` com `__redacted__`).

## Escopo

### 1. Modelo de dados

`Bot.Provider = "custom"`, `Bot.Model = <id do modelo>`.

Novos campos em `entity.BotConfig` (persistidos no JSONB `bots.config` existente):

| Campo JSON | Tipo | Descrição |
|---|---|---|
| `custom_base_url` | string | URL base OpenAI-compatible (ex.: `https://api.exemplo.com/v1`) |
| `custom_api_key` | string | Token (opcional) |

- `custom_api_key` entra na lista de chaves sensíveis do bot: criptografada na persistência via encryptor existente (`EncryptKeys`/`DecryptKeys`) e redigida para `__redacted__` em `MarshalJSON` de `entity.Bot` quando preenchida.
- `BotRepository` passa a aceitar o encryptor opcional (mesmo padrão de `ChannelRepository`); sem encryptor configurado, comportamento atual inalterado. Atualizar os chamadores de `NewBotRepository` (`cmd/server/main.go` e testes).
- Em update, `custom_api_key` vazio ou `__redacted__` preserva o token já salvo; qualquer outro valor substitui.

### 2. API

**Descoberta de modelos:** `POST /api/v1/ai/custom-models` (grupo `/ai`, handler em `bot.go`).

Request:
```json
{ "base_url": "https://api.exemplo.com/v1", "api_key": "opcional", "bot_id": "opcional" }
```
- Se `api_key` ausente e `bot_id` informado, usa o `custom_api_key` salvo do bot (busca tenant-scoped); permite **Ver modelos** em edição sem reenviar o token.
- `api_key` fornecido explicitamente deve ter no mínimo 8 bytes após a normalização (espaços/tabs à direita removidos, a mesma do save) e não pode ficar em branco; senão retorna `400` sem chamar o endpoint. Tokens legados recuperados via `bot_id` não são revalidados. O mínimo evita falsos positivos do filtro de reflexão (ids de modelo ou respostas contendo o token como substring são descartados).
- Valida `base_url` (`http` ou `https`, não vazia); retorna `400` se inválida.
- Chama `GET {base_url}/models` (remove `/` final), timeout de 10s; resposta OpenAI-compatible `{ "data": [{ "id": "..." }] }` normalizada para:
```json
{ "models": [{ "id": "modelo-1" }] }
```
- Erros externos (401/403, conexão recusada, timeout, JSON inválido) retornam erro legível (502 ou 400 conforme o caso) sem expor o token.

**Create/Update de bot:** `CreateBotRequest` aceita `provider:"custom"` e os campos `custom_base_url`, `custom_api_key`; `UpdateBotRequest` aceita também `provider` e os mesmos campos custom; `UpdateBotConfigRequest` (`PUT /bots/:id/config`) aceita os mesmos campos custom (e `model` quando o formulário do detalhe salvar o modelo escolhido).
- Quando `provider == "custom"`: exige `custom_base_url` válida (http/https) e `model` não vazio na criação, na alteração explícita do `model` e na conversão para `custom`; token opcional (mínimo de 8 bytes quando fornecido, vazio/`__redacted__` preserva o salvo). Edições não relacionadas de bots legados com `model` vazio/whitespace seguem permitidas. Senão `400`.
- A resposta de bot (Get/List/Create/Update) redige `custom_api_key`.

### 3. Runtime de inferência

- `AIProviderFactory.GetForBot(bot)`: quando `bot.Provider == "custom"`, instancia `openai.NewProvider` com `BaseURL = bot.Config.CustomBaseURL` e `APIKey = bot.Config.CustomAPIKey` (o adapter OpenAI já suporta `BaseURL`); para os demais providers mantém o lookup atual por tipo.
- Usos que resolvem provider a partir do bot passam a usar `GetForBot`: `generate_ai_response.go:92`, `service/bot.go:329` e `service/bot.go:553` (teste de bot). Usos que recebem apenas o tipo do provider não mudam.

### 4. UI admin

- `web/admin/src/types/index.ts`: `AIProvider` inclui `'custom'`; `Bot`/`CreateBotInput` incluem os campos custom.
- Formulário de criar/editar bot (lista `bots/page.tsx` e detalhe `bots/[id]/page.tsx`): opção "Custom" no select de provider; ao selecionar, exibir campos URL, Token (`type=password`, placeholder indicando preservar em edição) e botão **Ver modelos**.
- **Ver modelos** chama `POST /ai/custom-models` com a URL e token digitados (ou `bot_id` em edição quando o token estiver em branco); preenche um select de modelos disponíveis; o usuário escolhe e salva o bot.
- Se a chamada falhar, exibir toast com a mensagem de erro e manter o formulário editável.

## Fora de escopo

- Protocolo Anthropic ou outros dialetos; catálogo de provedores por tenant; listagem de modelos para providers existentes; alterar credenciais globais por env; rtk/pipelines.

## Critérios de aceite

1. É possível criar/editar bot com provider `custom`, URL, token opcional e modelo escolhido via **Ver modelos**.
2. `POST /api/v1/ai/custom-models` retorna os ids de modelos para endpoint OpenAI-compatible, usando token informado ou salvo (`bot_id`).
3. Bot custom executa inferência no `base_url`/token/modelo configurados.
4. Token nunca aparece em respostas de API, é criptografado no banco quando encryptor existe e é preservado em update com valor vazio/`__redacted__`.
5. Providers `openai`, `anthropic` e `ollama` mantêm comportamento atual.

## Testes

- Go (unitário): validação de create/update custom; redação e criptografia/preservação do token no repo/handler; `GetForBot` custom; endpoint de descoberta com `httptest` (sucesso, 401, URL inválida, `bot_id` com token salvo).
- Frontend: sem testes automatizados existentes; verificação manual do fluxo do formulário (URL, token, Ver modelos, selecionar, salvar).

## Verificação

- `go test ./...` nos pacotes afetados (`internal/domain/entity`, `internal/application/service`, `internal/application/usecase`, `internal/infrastructure/database`, `internal/api/handlers`).
