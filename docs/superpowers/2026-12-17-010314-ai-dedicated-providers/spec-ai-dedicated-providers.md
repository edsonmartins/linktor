# Spec — Provedores dedicados OpenRouter, Opencode Go e Opencode Zen

Issue: https://github.com/LeonardoDiasRR/linktor/issues/8

## Contexto

A issue #8 nasce da validação da issue #6 (fechada): o gateway `https://opencode.ai/zen/go/v1`
exige o header `x-opencode-session` **por request**, identificando a conversa
(`conversation_id` = session id para routing/estado no gateway). O caminho
`provider=custom` com headers estáticos (PR #7, descartado) não expressa esse
requisito — todas as conversas compartilhariam a mesma sessão. A direção acordada
é **provedores dedicados**, no mesmo moldar de OpenAI, Anthropic e Ollama (valor
em `AIProviderType`, factory e adapter próprios), com credenciais globais via env
como os providers globais atuais.

### Estado atual do código (base: `main` = 7c7e9c9)

- `entity.AIProviderType` (`internal/domain/entity/bot.go`): `openai`, `anthropic`,
  `ollama`, `custom`. `validateProvider` (`internal/application/service/bot.go`)
  rejeita qualquer outro valor no create/update de bot.
- Providers globais são registrados em `cmd/server/main.go` a partir de env vars
  (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `OLLAMA_BASE_URL`); bots resolvem o
  provider via `AIProviderFactory.GetForBot` (`internal/application/service/ai_provider.go`),
  que para providers não-custom cai no `f.Get(bot.Provider)` — sem mudança necessária.
- `AIProvider.Complete(ctx, *CompletionRequest)` (`internal/application/service/ai_provider.go`)
  **não recebe a conversa**. Call sites com conversa disponíveis:
  - `BotServiceImpl.processAIMessage` (`internal/application/service/bot.go`) — tem `conversation.ID`;
  - `GenerateAIResponseUseCase.Execute` (`internal/application/usecase/generate_ai_response.go`) — tem `input.ConversationID`.
  Call sites sem conversa: `BotServiceImpl.TestBot` e `IntentService`
  (ClassifyIntent/AnalyzeSentiment/AnalyzeMessage — chamados pelos handlers `/ai/*`
  e pelo use case analyze-message, que só repassam `bot.Provider`).
- `internal/adapters/ai/openai/client.go`: `ClientConfig` (APIKey, OrgID, BaseURL,
  Timeout, RateLimit, CustomEndpoint, AllowLocalEndpoints), `setHeaders` (Content-Type
  + Authorization + OpenAI-Organization), rate limiter interno (default 60 req/min),
  erros do caminho não-custom já incluem o corpo (`API error (<status>): <corpo>`),
  **sem** truncamento nem redação de credencial. A sanitização da issue #6
  (`SanitizedUpstreamDiagnostic`) existe apenas na branch fechada do PR #7.
- Allowlist `allowedProviders` (`internal/api/handlers/ai.go`) controla quem pode
  chamar `POST /ai/complete` (gasta as chaves globais); valida modelo contra
  `provider.Models()` e limita `max_tokens` a 4096.
- Admin UI: tipo `AIProvider` em `web/admin/src/types/index.ts` e
  `providerConfigs: Record<AIProvider, {label, models}>` em duas páginas
  (`bots/page.tsx` e `bots/[id]/page.tsx`) — TypeScript força atualização das duas.
  O form de bots já tem fluxo de descoberta de modelos para `custom` via
  `POST /ai/custom-models`. Endpoint existente `GET /ai/providers/:provider/models`
  (handler `AIHandler.GetModels`) ainda não é usado pelo admin.
- Paridade de contrato no SDK MCP: `mcp/linktor-mcp-server/src/api/types.ts`
  (`AIProviderType` union).
- `TestBot` (`internal/application/service/bot.go`) na main retorna erro genérico
  ("AI generation failed") sem diagnóstico upstream. O duck-typing de
  `SanitizedUpstreamDiagnostic() string` (≈8 linhas) existe só na branch do PR #7.
- IDs de conversa são UUIDs (`uuid.New().String()`, ver `seed.go` e repositórios);
  `github.com/google/uuid v1.6.0` já está no `go.mod`.

### Pesquisa dos provedores (2026-12-17)

Fontes: docs oficiais OpenRouter (`openrouter.ai/docs`), OpenCode Go
(`opencode.ai/docs/go`, `opencode.ai/docs/console/go`), OpenCode Zen
(`opencode.ai/docs/zen`, doc Docker Agent "OpenCode Zen"), catálogos reais
verificados via `GET /models` (público nos três gateways).

#### OpenRouter

- **Base URL**: `https://openrouter.ai/api/v1`. **Auth**: `Authorization: Bearer <OPENROUTER_API_KEY>`.
- **OpenAI-compatible**: `POST /chat/completions` (schema normalizado; `choices`
  sempre presente; `finish_reason` normalizado: stop/length/tool_calls/content_filter/error;
  `usage` sempre retornado no non-streaming, com custo em créditos em `usage.cost`).
  Também expõe `/responses`, `/embeddings` (`POST /api/v1/embeddings`), decisions,
  images, tts/stt — fora de escopo daqui, exceto embeddings (herdados do cliente OpenAI).
- **Catálogo**: `GET /api/v1/models` público; **473 modelos** verificados na data.
  IDs no formato `author/model` (ex.: `openai/gpt-6.3-astra`,
  `deepseek/deepseek-v4.1-flash-1214`), com variantes `:free`, `:batch`, `:tee`.
- **Headers opcionais de atribuição** (afetam apenas rankings/analytics no site):
  `HTTP-Referer` (URL do app) e `X-OpenRouter-Title` (aceita também `X-Title`);
  `X-OpenRouter-Categories` fora de escopo.
- **Erros**: corpo `{"error":{"code":N,"message":"...","metadata":{...}}}`; o status
  HTTP espelha `error.code` em erros de request. Códigos documentados: 400 request
  inválido; 401 credencial inválida; **402 créditos esgotados**; 403 permissões/
  guardrail/budget; 408 timeout; **429 rate limit (header `Retry-After` em segundos)**;
  502/503/504 upstream. **Erros mid-generation podem chegar com HTTP 200** e corpo
  contendo `error` (top-level ou em `choices[0].error`) — sem choices válidas o
  tratamento existente ("no choices") já cobre.
- **Sem sessão/requisição por request**; rate limiting é do servidor (429).

#### Opencode Go

- **Base URL**: `https://opencode.ai/zen/go/v1` (OpenAI-compatible:
  `POST /chat/completions`, `GET /models`). A doc também descreve a família
  `/inference/go` (`/v1/models`, `/v1/usage`, `/openai/v1/embeddings`,
  `/openai/v1/decisions`, `/systemone/v1/systemone`) — fora de escopo.
- **Auth**: `Authorization: Bearer <OPENCODE_API_KEY>` (chave pessoal ou de service
  account do Console). **A mesma chave vale para Go e Zen** (mesma plataforma).
- **`x-opencode-session` (obrigatório em chat completions)**: sem ele, HTTP 400
  `{"type":"error","error":{"type":"MissingSessionID","message":"Request is missing x-opencode-session and cannot be routed efficiently."}}`.
  A doc pede **um ID estável por conversa** ("Send a stable session ID in
  x-opencode-session for each conversation so we can optimize routing and prompt
  caching"). Decisions e embeddings **não** precisam do header.
- **User-Agent**: a doc manda o cliente "identify itself with its own user agent,
  such as `my-coding-agent/1.0`, rather than a generic SDK or HTTP-library name" —
  o default do Go (`Go-http-client/1.1`) é explicitamente não recomendado.
- **Erros**: envelope `{"type":"error","error":{"type":"<Tipo>","message":"..."}}`;
  401 chave inválida; 403 `EntitlementError` (ex.: "OpenCode Go subscription
  required."); 400 `MissingSessionID`.
- **Limites de uso** (planos Go/Go Plus/Go Teams): limite mensal com janela rolling
  de 5h (20%) e semanal (50%, reset segunda 00:00 UTC); excedeu → modelo free ou
  saldo ("Use balance"). Endpoint `GET /v1/usage` (fora de escopo). Sem rate limiter
  client-side: os limites viram erro upstream, exibido sanitizado.
- **Catálogo**: `GET /models` público; **37 modelos** verificados (ex.:
  `deepseek-v4.1-flash`, `deepseek-v4-pro`, `glm-5.3`, `kimi-k3`, `qwen3.8-max`).
- **Privacidade/regiões**: alguns modelos exigem opt-in do workspace (Settings ›
  Privacy) — concern operacional, fora do código.

#### Opencode Zen

- **Base URL**: `https://opencode.ai/zen/v1` (OpenAI-compatible chat completions;
  modelos GPT também via `/responses`, fora de escopo). Dialectos Anthropic/Google
  em `https://opencode.ai/zen` — fora de escopo.
- **Auth**: mesma `OPENCODE_API_KEY` do Go; billing pay-per-use; há modelos free.
- **Sessão**: **não exigida** (validado empiricamente na issue #8: 200 sem header).
  A recomendação da doc do Go (e a implementação do Docker Agent) é enviar quando
  houver conversa, por cache affinity — header opcional e benéfico.
- **Erros**: mesmo envelope do Go.
- **Catálogo**: `GET /models` público; **132 modelos** verificados (ex.:
  `deepseek-v4.1-flash-free`, `claude-sonnet-4-6`, `big-pickle`).

## Decisões

1. **Três novos valores** em `AIProviderType`: `openrouter`, `opencode-go`,
   `opencode-zen` (hífens seguem os nomes de produto e a URL do gateway). Sem
   mudança em `BotConfig`: credenciais são globais via env, como OpenAI/Anthropic.
2. **Branch e base**: branch `feat/ai-dedicated-providers` a partir de `main`
   (regra do AGENTS.md). A sanitização da #6 **não** é cherry-pickada (issue #6 já
   está fechada; PR #7 ficou descartado): os adapters novos implementam diagnósticos
   sanitizados autocontidos, exigidos pelos critérios de aceite da #8.
3. **OpenRouter reutiliza `openai.Client`** (chat completions, embeddings, rate
   limiter, parsing e erro com corpo). Extensões do cliente:
   `ExtraHeaders map[string]string` em `openai.ClientConfig`, aplicado em
   `setHeaders` **antes** dos fixos (fixos vencem colisão); `nil` = no-op byte a
   byte para os providers atuais. Por ele entram os headers de atribuição.
   `ErrorBodyReadLimit int64`, positivo só no OpenRouter, habilita leitura
   limitada e best-effort de respostas não-200 (§3); zero mantém o legado.
4. **Opencode tem client dedicado** (não reutiliza `openai.Client`): precisa
   injetar `x-opencode-session` **por request** e o envelope de erro é diferente.
   Um package `internal/adapters/ai/opencode` com um client compartilhado e duas
   instâncias de provider: `opencode-go` (sessão obrigatória) e `opencode-zen`
   (sessão opcional).
5. **Sessão por conversa**: `service.CompletionRequest` ganha
   `ConversationID string` (`json:"conversation_id,omitempty"`). Call sites com
   conversa preenchem com o UUID da conversa (estável durante a conversa — exatamente
   o que o gateway quer para routing/cache). Chamadas sem conversa (TestBot,
   IntentService): **Opencode Go** gera sessão sintética documentada — UUID
   aleatório por request (`google/uuid`, já no go.mod); **Opencode Zen** omite o
   header quando não há conversa e envia quando há (cache affinity).
6. **Catálogo dinâmico** (decisão do dono da issue): `Models()` dos três providers
   novos reflete `GET /models` via helper compartilhado com cache e retry guard
   (seção 5). Falha de fetch não quebra startup nem disponibilidade; lista vazia →
   `/ai/complete` rejeita modelos (fail-closed) e o dropdown do admin usa fallback
   estático. Bots continuam aceitando qualquer string de modelo (validação só por
   tamanho, como hoje).
7. **Headers de atribuição OpenRouter via env** (decisão do dono): `OPENROUTER_SITE_URL`
   → `HTTP-Referer`; `OPENROUTER_APP_TITLE` → `X-Title`. Enviados somente quando
   configurados.
8. **Embed no Opencode**: erro explícito "não suportado" (caminho de embeddings do
   Go documentado em path diferente `/openai/v1/embeddings` e não validado no Zen;
   RAG continua no provider default OpenAI). Upgrade path: implementar quando o
   caminho for validado. OpenRouter tem Embed funcionando via `openai.Client`.
9. **`allowedProviders`**: os três novos entram na allowlist do `POST /ai/complete`
   (decisão do dono), mantendo os guardas existentes (modelo ∈ `Models()`, teto
   `max_tokens` 4096).
10. **User-Agent próprio** `linktor/1.0` em toda request do adapter Opencode
    (exigência da doc do Go; o default `Go-http-client/1.1` é desencorajado).
11. **Duplicação aceita** nos métodos de provider (Complete/ClassifyIntent/
    AnalyzeSentiment dos adapters novos espelham o adapter OpenAI com prompts e
    conversão próprios) em vez de refatorar o adapter OpenAI (mudança cirúrgica);
    extração futura se um terceiro provider OpenAI-dialect aparecer.
12. **Duck-typing de diagnóstico no `TestBot`**: portar o bloco de ≈8 linhas da
    branch do PR #7 para a main (erro com `SanitizedUpstreamDiagnostic() string` →
    mensagem + log), para que os erros sanitizados dos novos providers apareçam no
    teste de bot. Único ponto da spec que altera comportamento existente fora dos
    adapters novos; para os providers atuais o comportamento é idêntico (nenhum
    erro atual implementa a interface).

## Escopo

### 1. Domínio e validação

- `internal/domain/entity/bot.go`: constantes novas
  `AIProviderOpenRouter AIProviderType = "openrouter"`,
  `AIProviderOpenCodeGo AIProviderType = "opencode-go"`,
  `AIProviderOpenCodeZen AIProviderType = "opencode-zen"` (comentários godoc no
  estilo das existentes).
- `validateProvider` (`internal/application/service/bot.go`): aceitar os três.
- `GetForBot`/factory: sem mudança (fallback `f.Get` existente). Bot criado com
  provider novo sem a key configurada → erro claro "AI provider not available: ..."
  no GetForBot/TestBot (comportamento já existente para providers globais).

### 2. Fluxo de sessão

- `service.CompletionRequest` (`internal/application/service/ai_provider.go`): novo
  campo `ConversationID string \`json:"conversation_id,omitempty"\``. Providers
  atuais ignoram o campo (omitempty; nenhum wire change).
- Preencher em `processAIMessage` (`conversation.ID`) e
  `GenerateAIResponseUseCase.Execute` (`input.ConversationID`).
- Adapter Opencode resolve o valor do header (seção 4). TestBot e IntentService não
  mudam de assinatura (sem conversa → política sintética/omissão do adapter).
- `generateSummary` do escalonamento continua com a cadeia openai→anthropic→ollama
  (fora de escopo).

### 3. Adapter `internal/adapters/ai/openrouter`

- `openai.ClientConfig` ganha `ExtraHeaders map[string]string`; `NewClient` armazena;
  `setHeaders` aplica os extras antes dos fixos (`Content-Type`, `Authorization`,
  `OpenAI-Organization` vencem colisão). Nil → nenhuma mudança de request.
- Com `ErrorBodyReadLimit` positivo, `CreateChatCompletion` e `CreateEmbedding`
  limitam a leitura do corpo não-200 antes de alocá-lo por inteiro e preservam
  status e bytes lidos em caso de interrupção para o diagnóstico da seção 5.
  O OpenRouter ativa o limite mesmo sem headers de atribuição; sem opt-in,
  falha de leitura continua retornando `read response: %w`. Respostas 200,
  `postCustom` e requests permanecem inalterados.
- `ProviderConfig`: APIKey, DefaultModel, SiteURL, AppTitle, Timeout.
  `Provider` guarda `*openai.Client` + default/model list dinâmica.
- `Name()=openrouter`; `DefaultModel()` via `OPENROUTER_DEFAULT_MODEL` (default
  interno: `openai/gpt-4o-mini`); `Models()` via helper de catálogo (seção 5) com
  base `https://openrouter.ai/api/v1/models`.
- `Complete`: converte `service.CompletionRequest` → `openai.ChatCompletionRequest`
  (mesma construção do adapter OpenAI: system prompt, mensagens, defaults
  max_tokens=1024/temperature=0.7 quando zero). `Embed`: delega ao client.
  `ClassifyIntent`/`AnalyzeSentiment`: espelham o adapter OpenAI (prompt +
  `response_format: json_object` + fallback de parsing).
- Atribuição: `HTTP-Referer`/`X-Title` via `ExtraHeaders` quando as envs existem.
- Erros: embrulhar falhas do client em erro tipado sanitizado (seção 5) — o corpo
  do OpenRouter (`{"error":{"code","message"}}` já vem na mensagem do client) entra
  truncado/redigido no diagnóstico.

### 4. Adapter `internal/adapters/ai/opencode`

- **Client dedicado** (~150 linhas): `POST {base}/chat/completions` e
  `GET {base}/models` (público); timeout default 60s (configurável); sem rate
  limiter client-side (limites do gateway viram erro upstream).
  Headers fixos: `Content-Type`, `Authorization: Bearer <key>`,
  `User-Agent: linktor/1.0`. Base URLs constantes: Go
  `https://opencode.ai/zen/go/v1`, Zen `https://opencode.ai/zen/v1`; override
  interno apenas para testes httptest.
- **Sessão** em toda request de chat: `x-opencode-session = ConversationID` se
  presente; senão, provider Go → UUID aleatório por request (godoc documenta:
  "sem conversa, cada chamada é sua própria sessão no gateway"); provider Zen →
  omite.
- **Erros**: parse do envelope `{"type":"error","error":{"type","message"}}`
  (fallback: corpo bruto); erro tipado com `SanitizedUpstreamDiagnostic() string`
  (seção 5). Casos documentados: 400 `MissingSessionID`, 401, 403
  `EntitlementError`, limites de uso (429-equivalente) — mensagens sanitizadas
  aparecem no teste de bot.
- **Provider**: struct com `providerType` + flag de sessão obrigatória; duas
  construções (`NewGoProvider`/`NewZenProvider` ou construtor único com config —
  decisão do plano). `Models()` via helper de catálogo. `Embed` retorna erro
  explícito. `ClassifyIntent`/`AnalyzeSentiment` espelham o adapter OpenAI
  (chat + JSON + fallback de parsing), passando pela política de sessão do client.
- `Name()` retorna o tipo correspondente; `IsAvailable()` = key configurada.

### 5. Catálogo dinâmico + diagnósticos sanitizados (compartilhados)

- Helper novo `internal/adapters/ai/modelcatalog` (~60 linhas), usado por
  openrouter e opencode:
  - `Fetch(ctx, modelsURL) ([]string, error)`: GET com timeout, parse
    `{"data":[{"id":...}]}`, ids não vazios.
  - Cache com mutex: fetch no registro (startup, timeout 5s, warn no log se
    falhar) + retry preguiçoso em `Models()` quando a lista está vazia, com guard
    de 1 min entre tentativas (evita hammering com gateway fora; recupera sem
    restart). Cache só de sucesso.
- Erro tipado sanitizado (padrão conceitual da branch do PR #7, reimplementado
  autocontido por adapter ou helper pequeno compartilhado — decisão do plano):
  status HTTP + corpo limitado (~512 runas, leitura best-effort) + ocorrências da
  API key substituídas por `[redacted]` + expor `SanitizedUpstreamDiagnostic() string`.
- `TestBot` (`internal/application/service/bot.go`): portar o duck-typing da branch
  do PR #7 — `var upstream interface{ SanitizedUpstreamDiagnostic() string }`;
  presente → log com diagnóstico + mensagem "AI generation failed: <diagnostic>";
  ausente → mensagem genérica atual (idêntica hoje para os providers existentes).

### 6. Registro, env e superfícies de API

- `cmd/server/main.go`: registro condicional à key, com warn quando ausente (padrão
  OpenAI): `OPENROUTER_API_KEY` → openrouter (com `OPENROUTER_DEFAULT_MODEL`,
  `OPENROUTER_SITE_URL`, `OPENROUTER_APP_TITLE`); `OPENCODE_API_KEY` → registra
  **os dois** providers opencode (mesma chave; `OPENCODE_GO_DEFAULT_MODEL`,
  `OPENCODE_ZEN_DEFAULT_MODEL`).
- `allowedProviders` (`internal/api/handlers/ai.go`): + os três novos.
- `.env.example`: novas vars com comentário (OPENCODE_API_KEY: mesma chave p/ Go e
  Zen).
- godoc dos handlers tocados; regeneração do swagger (ferramenta manual `swag`,
  sem automação no repo — executar se os godocs de API mudarem).
- `web/docs/docs/api/bots-e-ia.md`: lista de providers aceita (+ os três novos).

### 7. Admin UI e paridade MCP

- `web/admin/src/types/index.ts`: `AIProvider` += `'openrouter' | 'opencode-go' | 'opencode-zen'`.
- `providerConfigs` nas duas páginas de bots: entradas novas com label e modelos
  fallback (2-3 sugestões cada — o catálogo dinâmico vem do backend).
- Dropdown de modelo dinâmico para os três novos: ao selecionar o provider,
  `GET /ai/providers/:provider/models` (api já existe no admin); falha/vazio →
  fallback estático do `providerConfigs`. Mesma mecânica do fluxo custom existente
  (estado local + invalidate ao trocar de provider).
- `mcp/linktor-mcp-server/src/api/types.ts`: union `AIProviderType` += os três
  (paridade de contrato; 1 linha).

## Fora de escopo

- Streaming; retry/backoff automático (429/`Retry-After` do OpenRouter);
  parâmetros de routing do OpenRouter (`provider`, `models[]`, `route`, plugins);
  endpoint `/usage` e decisions do Opencode; embeddings do Opencode; dialectos
  Anthropic/Google do Zen; `custom_headers` (PR #7 descartado); cadeia de fallback
  do resumo de escalonamento; testes de UI (repo não tem infra de componentes);
  criptografia/redação de novas credenciais além do padrão existente (env only).

## Critérios de aceite

1. `validateProvider` aceita os três novos; factory resolve por tipo quando a key
   existe; `GetForBot` devolve erro claro quando não registrada.
2. Bot `opencode-go` em conversa: toda request de inferência leva
   `x-opencode-session: <conversation_id>` — o mesmo valor durante toda a conversa.
3. Chamada sem conversa no Go (teste de bot, classify/sentiment): header presente
   com UUID aleatório por request (sessão sintética documentada no godoc).
4. Zen: sem header quando não há conversa (200 sem regressão, cenário validado na
   issue #8); com header quando há conversa.
5. OpenRouter: `HTTP-Referer`/`X-Title` presentes quando as envs existem; ausentes
   quando não; demais requests inchangadas.
6. `Models()` dos três reflete `GET /models` (cache + retry guard testados com
   httptest); falha no fetch → lista vazia + warn, sem quebrar startup nem
   disponibilidade; `/ai/complete` com catálogo vazio rejeita modelos (fail-closed).
7. Erros upstream (400 MissingSessionID, 401, 402, 403 EntitlementError, 429…)
   chegam sanitizados: status + corpo truncado + key redigida, visíveis no
   `TestBot` e no log.
8. `POST /ai/complete` aceita os três providers com modelo válido; rejeita modelo
   fora do catálogo.
9. Providers atuais (openai, anthropic, ollama, custom) inchangados byte a byte:
   `ExtraHeaders` nil = no-op; requests sem `ConversationID` idênticas; testes de
   regressão existentes passam sem alteração de asserção.
10. Admin: os três aparecem no formulário (create e detalhe) com dropdown dinâmico
    + fallback estático; seleção persiste e o bot funciona.
11. `golangci-lint run` limpo; `go test ./...` verde nos pacotes afetados.

## Testes

- **entity/service**: `validateProvider` aceita os três; `TestBot` propaga
  diagnóstico sanitizado quando o erro implementa a interface (e mantém a mensagem
  genérica quando não implementa).
- **openrouter** (`internal/adapters/ai/openrouter`): attribution headers enviados
  quando configurados/ausentes; `Complete` mapeia resposta e defaults; `Embed`
  delega; erro upstream sanitizado (status + corpo + redação) via httptest.
- **opencode** (`internal/adapters/ai/opencode`): Go envia `x-opencode-session` =
  ConversationID; sintético (UUID) quando vazio; Zen omite quando vazio e envia
  quando presente; UA `linktor/1.0`; parse do envelope de erro + sanitização
  (sem vazar a key); `Embed` retorna erro explícito; base URLs corretas por
  variante.
- **modelcatalog**: parse do payload real (`data[].id`); cache; retry guard
  (segunda tentativa dentro do intervalo não refaz fetch); falha → vazio + retry
  posterior.
- **openai** (regressão): `ExtraHeaders` nil → requests idênticas; extras aplicados
  antes dos fixos (fixos vencem colisão).
- **handlers**: `allowedProviders` inclui os três; `/ai/complete` rejeita modelo
  fora do catálogo; `GetModels` responde para os novos.
- **cmd/server**: registro dos novos providers a partir das envs (padrão do
  `custom_provider_test.go` existente) — helper de registro testável se o plano
  precisar extrair.
- **Admin/MCP**: tipagem (compilação TypeScript) cobre os novos valores; sem
  testes de runtime (infra inexistente).

## Verificação

- `go test ./...` (pacotes afetados: `internal/domain/entity`,
  `internal/application/service`, `internal/application/usecase`,
  `internal/adapters/ai/...`, `internal/api/handlers`, `cmd/server`).
- `golangci-lint run` (config existente `.golangci.yml`).
- `go build ./...` + typecheck do admin (`web/admin`: build/lint existentes).
- Teste manual opcional (dono): bot `opencode-go` contra `https://opencode.ai/zen/go/v1`
  com `OPENCODE_API_KEY` responde 200 no teste de bot; bot `openrouter` com
  `OPENROUTER_API_KEY` idem.