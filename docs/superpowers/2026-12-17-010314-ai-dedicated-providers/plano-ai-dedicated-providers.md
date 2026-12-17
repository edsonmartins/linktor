# AI Dedicated Providers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Adicionar três provedores de IA dedicados — `openrouter`, `opencode-go` e `opencode-zen` — com credenciais globais via env, catálogo dinâmico de modelos, sessão por conversa no Opencode Go e diagnósticos upstream sanitizados.

**Architecture:** Novos valores em `entity.AIProviderType` aceitos por `validateProvider`; `service.CompletionRequest` ganha `ConversationID` (preenchido nos call sites com conversa); o OpenRouter **reutiliza `openai.Client`** com `ExtraHeaders` para atribuição (nil = no-op, fixos reservados) e opt-in independente para leitura limitada e best-effort em respostas não-200; o Opencode tem **client dedicado** em `internal/adapters/ai/opencode` (sessão `x-opencode-session` por request, timeout configurável com default 60s, UA `linktor/1.0` no chat e no GET público do catálogo, envelope de erro próprio com tipo retido); as chaves dos caminhos dedicados são normalizadas (`egress.NormalizeAPIKey`, trim de espaços/tabs finais) para envio **e** redação, e o registro em `cmd/server/main.go` avalia a chave efetiva antes de registrar; um helper compartilhado `internal/adapters/ai/modelcatalog` faz o `GET /models` (cache + retry guard atômico de 1 min, UA opcional) e um package folha `internal/adapters/ai/upstreamerr` constrói erros tipados com `SanitizedUpstreamDiagnostic() string`, propagados no `TestBot` via duck-typing (≈8 linhas, portado conceitualmente da branch `fix/custom-provider-headers` — **sem cherry-pick**). Registro condicional à key efetiva em `cmd/server/main.go`, allowlist em `internal/api/handlers/ai.go`, admin/MCP e docs alinhados.

**Tech Stack:** Go 1.26 + Gin + zap (`pkg/logger`) + `github.com/google/uuid` (backend); Next.js + TypeScript (`web/admin`); TypeScript (`mcp/linktor-mcp-server`); `github.com/stretchr/testify` nos testes.

**Spec:** `docs/superpowers/2026-12-17-010314-ai-dedicated-providers/spec-ai-dedicated-providers.md` (issue #8)

## Global Constraints

- Valores exatos dos novos providers: `openrouter`, `opencode-go`, `opencode-zen` (hífens seguem os nomes de produto/URL do gateway).
- Credenciais **globais via env** (sem `BotConfig` novo): `OPENROUTER_API_KEY` (+ `OPENROUTER_DEFAULT_MODEL`, `OPENROUTER_SITE_URL`, `OPENROUTER_APP_TITLE`); `OPENCODE_API_KEY` registra os **dois** providers Opencode (mesma chave; `OPENCODE_GO_DEFAULT_MODEL`, `OPENCODE_ZEN_DEFAULT_MODEL`). Key ausente **ou que normaliza para vazia** (`egress.NormalizeAPIKey` → `""`, ex.: só espaços/tabs) → warn no log, provider **não** registrado (padrão OpenAI; R6-4). O helper de registro (`cmd/server/main.go`, Task 40) avalia `egress.NormalizeAPIKey` da env antes de registrar; os adapters normalizam por defesa.
- **Chave efetiva nos dedicados (B5-1):** `net/http` remove espaços/tabs finais do valor do header (`internal/egress/policy.go:82–88` documenta o helper existente `egress.NormalizeAPIKey`). Nos caminhos dedicados (OpenRouter e Opencode), a chave é normalizada com `egress.NormalizeAPIKey` (trim de espaços/tabs finais) **uma vez** e o mesmo valor efetivo é usado no header `Authorization` **e** na redação do diagnóstico (`upstreamerr.New`/`Wrap` também normalizam a key recebida antes do `ReplaceAll`). O legado não muda: `openai.Client` não-custom continua com a key bruta; `custom` já normaliza via `egress.NormalizeAPIKey` (`openai/client.go:64–71`); os testes cobrem o gateway ecoando a chave efetiva e a chave vazia usa fixture que normaliza para vazio (`" \t "` — `normalize("sk \t ")` devolve `"sk"`, não vazio; R6-4).
- Base URLs: OpenRouter `https://openrouter.ai/api/v1`; Opencode Go `https://opencode.ai/zen/go/v1`; Opencode Zen `https://opencode.ai/zen/v1`. Overrides de base URL existem **apenas** como campo não exportado para testes in-package.
- Atribuição OpenRouter: `HTTP-Referer` ← `OPENROUTER_SITE_URL`; `X-Title` ← `OPENROUTER_APP_TITLE`; enviados somente quando configurados.
- `x-opencode-session` obrigatório em todo chat completion do Go: = `ConversationID` quando há conversa; senão UUID aleatório por request (godoc documenta: "sem conversa, cada chamada é sua própria sessão no gateway"). Zen: omite sem conversa, envia com conversa (cache affinity). Decisions/embeddings não precisam do header.
- User-Agent `linktor/1.0` em toda request do adapter Opencode — tanto o chat quanto o `GET {base}/models` público (default `Go-http-client/1.1` é desencorajado pela doc do Go). Sem rate limiter client-side no Opencode (limites do gateway viram erro upstream).
- Envelope de erro Opencode: `{"type":"error","error":{"type":"<Tipo>","message":"..."}}` (fallback: corpo bruto); o diagnóstico retém o tipo (`MissingSessionID`, `EntitlementError`). Casos documentados: 400 `MissingSessionID`, 401, 403 `EntitlementError`, limites de uso.
- Diagnóstico sanitizado: em não-200 dos clientes dedicados, ler no máximo 8 KiB (best-effort, mantendo status e bytes já lidos). Substituir ocorrências da API key **efetiva** por `[redacted]` antes de truncar o texto a ~512 runas; expor via `SanitizedUpstreamDiagnostic() string` no `TestBot` e no log.
- Catálogo: `GET {base}/models` público (sem auth; UA `linktor/1.0` no Opencode via `NewCatalog(..., userAgent)`); parse `{"data":[{"id":...}]}`, ids não vazios; fetch no registro (startup, timeout 5s, warn no log se falhar) + retry preguiçoso em `Models()` com guard de 1 min (reserva atômica da tentativa; GET fora do mutex); cache **só de sucesso**; falha → lista vazia, `/ai/complete` rejeita modelos (fail-closed), dropdown do admin usa fallback estático. Bots continuam aceitando qualquer string de modelo (validação só por tamanho).
- `ExtraHeaders` nil = no-op **byte a byte** para os providers atuais; nomes fixos (`Content-Type`, `Authorization`, `OpenAI-Organization`) vencem colisão e ficam reservados mesmo quando o fixo é omitido (ex.: `OpenAI-Organization` sem `OrgID`). Providers atuais (openai, anthropic, ollama, custom) inchangados; testes de regressão existentes passam **sem alteração de asserção**.
- `allowedProviders` (`POST /ai/complete`): + os três novos; guardas existentes mantidos (modelo ∈ `provider.Models()`, teto `max_tokens` 4096). Catálogo vazio nos dedicados = fail-closed escopado aos três; Ollama/legado mantêm o escape hatch de lista vazia.
- Embed no Opencode: erro explícito "não suportado" (upgrade path: implementar quando o caminho `/openai/v1/embeddings` for validado). RAG continua no provider default OpenAI.
- Embed no OpenRouter: delega ao `openai.Client` (endpoint `/embeddings` existe).
- `service.CompletionRequest.ConversationID string` com `json:"conversation_id,omitempty"` — providers atuais ignoram (nenhum wire change).
- `internal/application/service` **não importa** `internal/adapters/ai/*` (ciclo: adapters importam service). `upstreamerr` e `modelcatalog` são packages folha importados apenas pelos adapters (`upstreamerr` pode importar `internal/egress` para `NormalizeAPIKey`; `egress` só importa a stdlib).
- Duplicação aceita nos métodos de provider (Complete/ClassifyIntent/AnalyzeSentiment espelham o adapter OpenAI com prompts próprios) em vez de refatorar o adapter OpenAI (decisão 11 da spec; extração futura se um terceiro provider OpenAI-dialect aparecer).
- Fora de escopo (spec): streaming; retry/backoff automático (429/`Retry-After`); parâmetros de routing OpenRouter (`provider`, `models[]`, `route`, plugins); `/usage` e decisions do Opencode; embeddings do Opencode; dialectos Anthropic/Google do Zen; `custom_headers` (PR #7 descartado); cadeia de fallback do resumo de escalonamento; testes de UI (repo sem infra de componentes); criptografia/redação de novas credenciais além do padrão existente (env only).
- **Contrato de grafo SDD (R6-1/R6-2):** cada task grava **exatamente um arquivo** (`Files:` com um único caminho; código **ou** teste). Task sem arquivo gravável não existe como task de grafo: a verificação global e os roteiros manuais de UI são gates do controlador após o DAG. Tasks de teste escrevem o teste (vermelho esperado, sem alterar produção) e a task de implementação dependente o faz passar; arquivos compartilhados são serializados por dependência. Fases = `1 + max(fases das dependências)`; `Depends on:` só aponta para IDs menores.
- **Gate do índice de código (B5-3; AGENTS.md:7–9) e commits do controlador (R6-2):** implementadores **nunca** executam `git add`, `git commit`, `git stash`, `git checkout` ou qualquer escrita no índice. O **controlador** commita serialmente, apenas o arquivo de `Files:` da task, com `git add -N -- <arquivo>` (novos) e `git commit --only -m "Task N: <mensagem>" -- <arquivo>` (nunca `git add -A`, nunca `git commit -a`, nunca bare `git commit`). Antes de **cada** commit do controlador — inclusive commits de rodada de correção —, na raiz do repo, rodar `code-review-graph update`; se a saída informar que o índice foi construído em outra branch, rodar `code-review-graph build`. Protocolo completo e mensagens na seção "Commits do controlador".
- AGENTS.md: TDD obrigatório (no plano de grafo: teste escrito na task de teste e verde na task de implementação dependente); DRY/KISS/YAGNI; mudanças cirúrgicas; arquivos ≤150–300 linhas; godoc/código em **inglês** (código existente é inglês); commits seguem o padrão do repo `Task N: <descrição>` (histórico da branch em português), feitos exclusivamente pelo controlador.
- Nada é cherry-picked da branch `fix/custom-provider-headers` — apenas o padrão conceitual (duck-typing ≈8 linhas do `TestBot`) é portado.
- Frontend/MCP sem testes de runtime: verificação = typecheck **do admin com `npm exec -- tsc --noEmit --incremental false` executado em `web/admin`** (R6-5: resolve o TypeScript local; R7-4: não grava `tsconfig.tsbuildinfo`) e **do MCP com `npm run typecheck --prefix mcp/linktor-mcp-server`**, mais roteiro manual consolidado no "Gate final de UI" (executado pelo controlador após todas as tasks, incluindo o registro no backend; não é pré-condição de commit).

## Review Focus

As cinco classes de entrada/falha mais prováveis de morder um usuário, e onde cada uma fica pinada:

1. **Gateway fora do ar no startup** (os três): registro não pode falhar nem travar; `Models()` vazio; retry preguiçoso recupera sem restart e dispara **um único GET** sob concorrência. → pinado em `TestCatalog_Refresh_ErrorOnNonOK`, `TestCatalog_Models_LazyRetryGuard`, `TestCatalog_Models_ConcurrentRetrySingleFetch` (Tasks 6/12) e nos testes de construção com catálogo quebrado dos providers (Tasks 21 e 35).
2. **Chamada sem conversa no Opencode Go** (`TestBot`, ClassifyIntent/AnalyzeSentiment): header `x-opencode-session` sempre presente com UUID **aleatório por request** (ausência = 400 `MissingSessionID` do gateway). → pinado em `TestGoProvider_SessionPolicy` (Task 35).
3. **Corpo de erro upstream enorme, interrompido ou ecoando a API key** (401/402/403/429): limitar a leitura nos dedicados, normalizar a chave efetiva (`egress.NormalizeAPIKey`) para envio e redação, e preservar status e diagnóstico redigido; a key não aparece no `TestBot`, no log nem em `EscalateReason`. → pinado em testes de leitura limitada, interrupção e regressão legada (Tasks 18/25), truncamento/redação e eco da chave efetiva (`TestUpstreamError_New_RedactsEffectiveKey` na Task 5; `TestOpenRouterProvider_RedactsEchoedEffectiveKey` na Task 21; `TestClient_Chat_NormalizesEffectiveKeyAndRedactsEcho` na Task 22; Tasks 35/37 e `TestBotService_TestBot_PropagatesSanitizedDiagnostic` na Task 36).
4. **Colisão/nil de `ExtraHeaders`**: fixos vencem colisão — nomes fixos reservados mesmo quando omitidos; nil = requests idênticas ao baseline equivalente (`nil` vs `{}`) para openai/anthropic/ollama/custom. → pinado nos testes das Tasks 7/13.
5. **Fetch dinâmico do catálogo falhando/vazio/atrasado no admin**: fallback estático mantém o formulário utilizável; resposta obsoleta é descartada (request id). Escolha feita durante a carga fica visível e não é trocada; só pode ser enviada se válida ao concluir a carga (exceção: modelo salvo inalterado). No detalhe, o modelo salvo é preservado/editável sem trocar de provider e o catálogo carregado **não é limpo nem perdido após salvar no mesmo provider** — nem em save sem alteração efetiva (B5-2), nem em save com PUT de configuração que troca a referência de `bot` (R6-3); a carga é vinculada a `bot.id` + provider efetivo. → typecheck das Tasks 3/9/16/23/24 + roteiro manual consolidado no **Gate final de UI** (itens 1–9, incluindo os casos B5-2 e R6-3).

## Decisões do plano

Decisões que a spec delegou ao plano (YAGNI — nada além do pedido):

1. **Construtores do Opencode**: `NewGoProvider`/`NewZenProvider` públicos sobre uma implementação interna compartilhada (`requireSession bool`). Justificativa: registro explícito e auto-documentado no `main.go`; a política de sessão é fixa por variante (sem opção em runtime — YAGNI); espelha o naming `openai.NewProvider`/`anthropic.NewProvider`. A spec abriu as duas opções (§4).
2. **Localização do erro sanitizado**: package folha novo `internal/adapters/ai/upstreamerr` com `New(statusCode, body, apiKey)` (para o client dedicado do Opencode, que tem status+corpo) e `Wrap(err, apiKey)` (para o OpenRouter, cujo `openai.Client` embute status+corpo na mensagem `API error (<status>): <corpo>`; `Wrap` extrai o status desse prefixo quando presente). Justificativa: DRY (E1) entre os dois adapters; folha — não cria ciclo (`service` não importa); não polui o `modelcatalog` (responsabilidade única, E5); não altera o tipo de erro do `openai.Client` (critério 9 — providers atuais inchangados). A spec abriu "autocontido por adapter ou helper pequeno compartilhado" (§5).
3. **Default models internos do Opencode**: Go `deepseek-v4.1-flash`, Zen `deepseek-v4.1-flash-free` — modelos verificados no catálogo na pesquisa da spec; as envs `OPENCODE_GO_DEFAULT_MODEL`/`OPENCODE_ZEN_DEFAULT_MODEL` sobrepõem. A spec fixou o default interno só do OpenRouter (`openai/gpt-4o-mini`); este é o único ponto não fixado pela spec → **sinalizado ao revisor**.
4. **Override de base URL para testes**: campo **não exportado** `baseURL` no `ProviderConfig` dos dois adapters (preenchido só por testes in-package). A spec autorizou "override interno apenas para testes" para o Opencode (§4); o OpenRouter precisa do mesmo mecanismo para capturar headers via httptest (critério 5).
5. **GET do catálogo sem autenticação** (`/models` é público nos três gateways, pesquisa da spec). Efeito colateral aceito: o teste de registro em `cmd/server` executa um GET real contra endpoint público (nenhuma credencial é enviada; asserções não dependem do resultado; latência pior-caso ~15s se o endpoint black-holar). Alternativa rejeitada: env de override de URL (YAGNI). **Aceito pelo revisor.**
6. **O client Opencode não implementa `GET /models`**: a spec §4 cita o endpoint na descrição da superfície do gateway, mas também manda `Models()` via helper de catálogo; o `modelcatalog` compartilhado já faz o GET — implementar no client seria código morto (YAGNI).
7. **Teste do call site do usecase**: `GenerateAIResponseUseCase.Execute` exige mocks de 4 interfaces + fake provider para chegar ao `Complete`; custo aceito para pinar o caminho `/ai/generate-response` (critério 2) — sem ele, só o `processAIMessage` estaria coberto.
8. **Paridade MCP sem `custom`**: a union `AIProviderType` do SDK MCP hoje não inclui `custom` (gap pré-existente); a spec pede só os três novos → não adiciona `custom` (S3: reportar, não consertar). **Sinalizado ao revisor.**
9. **Docs sem `custom`**: as listas de providers em `bots-e-ia.md` também omitem `custom` hoje; a spec pede "+ os três novos" → adicionar só os três (S3). Gap **sinalizado ao revisor**.
10. **Helper de registro**: `registerDedicatedAIProviders(aiFactory)` extraído no `cmd/server/main.go` (a spec antecipou "helper de registro testável se o plano precisar extrair"). O registro existente de OpenAI/Anthropic/Ollama não é tocado. O helper avalia a **chave efetiva** (`egress.NormalizeAPIKey(os.Getenv(...))`): env só com espaços/tabs normaliza para `""` → warn e não registra (R6-4; spec §6).
11. **Embed do OpenRouter**: delega `req.Model` ao `openai.Client` sem default de embedding (RAG continua no OpenAI, decisão 8 da spec) — um default inventado seria requisito fora da spec.
12. **Opt-in de diagnóstico no `openai.Client`** (decisão 3/§3 da spec): `ErrorBodyReadLimit` positivo habilita leitura limitada e best-effort em não-200 de chat/embedding. Só o OpenRouter ativa, mesmo sem atribuição. Sem opt-in, falha de leitura continua `read response: %w`; 200, `postCustom` e requests inalterados. O teto compartilhado de 8 KiB dá margem ao JSON/UTF-8 antes do corte do diagnóstico em 512 runas e não depende de `Content-Length`.
13. **UA no catálogo compartilhado**: `modelcatalog.NewCatalog(modelsURL, userAgent)` envia `User-Agent` apenas quando `userAgent != ""`, nunca credenciais; o Opencode passa `linktor/1.0` (decisão 10 exige UA em toda request do adapter, inclusive o `GET /models` público) e o OpenRouter passa `""` (sem exigência de UA próprio).
14. **Normalização da chave efetiva nos dedicados (B5-1)**: reusar `egress.NormalizeAPIKey` (já existente; `internal/egress/policy.go:82–88`; mesmo helper usado pelo caminho `custom`). O OpenRouter normaliza `config.APIKey` em `NewProvider` antes de passar ao `openai.Client` e guarda a chave efetiva para `upstreamerr.Wrap`; o client Opencode normaliza em `newClient` e usa a chave efetiva no `Authorization` e em `upstreamerr.New`; `upstreamerr.New`/`Wrap` normalizam a key recebida antes do `ReplaceAll` (defesa em profundidade); o helper de registro normaliza a env antes de decidir registrar (R6-4). Justificativa: `net/http` remove espaços/tabs finais do header; sem isso, uma key configurada com espaço/tab final e ecoada pelo gateway não seria encontrada pela redação. Nenhum caminho legado é alterado (OpenAI não-custom continua com a key bruta; `custom` já normaliza).
15. **Catálogo preservado no detalhe em save no mesmo provider (B5-2 + R6-3)**: a carga do catálogo é vinculada à identidade do bot carregado e ao provider efetivo — o `useEffect` depende de `loadedBotId` (`bot?.id`) e `activeProvider`, não do objeto `bot` inteiro, e o fetch só limpa `customModels` quando a chave `loadedBotId:provider` muda (`loadedCatalogKeyRef`). O `botId` da rota permanece na query e nas mutations. Um PUT de configuração no backend troca `bot` (`service/bot.go:658–680`) e refaz o GET do detalhe (`bots/[id]/page.tsx:348–368`), mas `bot.id` e `activeProvider` continuam iguais: o efeito não reexecuta, o catálogo já carregado não é limpo e um GET que falhe não deixa só o fallback. `resetModelDraft` só chama `invalidateCustomModels()` quando o provider efetivo mudou (`activeProvider !== bot?.provider`) ou quando o provider não é dinâmico (fluxo custom preservado). Assim, tanto o save sem alterações efetivas (payloads vazios, sem PUT; React Query devolve o mesmo objeto `bot`) quanto o save com PUT de configuração mantêm o catálogo carregado. Alternativa rejeitada: refazer o GET dentro do `onSuccess` (poderia buscar o provider antigo durante o refetch do bot). Coberto no Gate final de UI item 9.
16. **Reescrita em subtasks de responsabilidade única (r5)**: o design aprovado não mudou; o plano foi reparticionado em 20 tasks pequenas com write sets disjuntos/serializados e DAG sem ciclos. Mapa das tasks antigas (13) → (20): 1→1; 2→2; 3→3+4 (ExtraHeaders / opt-in ErrorBodyReadLimit); 4→5; 5→6+7+8 (tipos+fallback / criação / detalhe+B5-2); 6→9+10 (service / usecase); 7→11; 8→12+13 (allowlist+fail-closed / pin GetModels); 9→14; 10→15+16 (client / providers Go-Zen); 11→17; 12→18+19 (docs markdown / Swagger); 13→20. O gate `code-review-graph` (B5-3) aparece em todos os passos de commit. *(Histórico; a numeração vigente após R6 está na Decisão 17.)*
17. **Repartição por arquivo para o contrato SDD (r6)**: cada task grava exatamente um arquivo (código **ou** teste), com tasks de teste antes das de implementação (o teste falha pelo motivo declarado; a implementação dependente o faz passar) e arquivos compartilhados serializados por dependência. As 20 tasks da reescrita r5 viraram 42 tasks: `1→1+2+10+17; 2→5+11; 3→7+13; 4→18+25; 5→6+12; 6→3+4+9+16; 7→24; 8→23; 9→8+27+33; 10→15+20; 11→36+38; 12→14+19; 13→26; 14→21+34; 15→22+28; 16→35+37; 17→39+40+41; 18→29+42; 19→30+31+32; 20→Gate de verificação do controlador (não numerado)`. Os roteiros manuais de UI saíram das tasks 7/8 e viraram o "Gate final de UI". Commits, pathspec `--only`, gate do índice (inclusive em rodadas de correção) e mensagens estão em "Commits do controlador". R6-3 (carga do catálogo por `bot.id` + provider efetivo), R6-4 (registro pela chave efetiva; fixture `" \t "`) e R6-5 (typecheck executado em `web/admin`) aplicados nas Tasks 23, 39, 40 e em todos os gates de typecheck do admin.

## File Structure

Cada arquivo abaixo é gravado por task(s) cujo `Files:` nomeia exatamente esse caminho (uma task grava um só arquivo; arquivos compartilhados são serializados por dependência).

| Arquivo | Responsabilidade | Tasks |
|---|---|---|
| `internal/domain/entity/bot.go` | constantes `AIProviderOpenRouter/OpenCodeGo/OpenCodeZen` + comentário do campo `Provider` | 1 |
| `internal/api/handlers/bot.go` | comentário do campo `Provider` de `CreateBotRequest` (somente comentário) | 2 |
| `web/admin/src/types/index.ts` | union `AIProvider` += 3 | 3 |
| `mcp/linktor-mcp-server/src/api/types.ts` | union `AIProviderType` += 3 | 4 |
| `internal/adapters/ai/upstreamerr/upstreamerr_test.go` | testes do erro tipado/diagnóstico sanitizado (inclui eco da chave efetiva) | 5 |
| `internal/adapters/ai/modelcatalog/modelcatalog_test.go` | testes de fetch/cache/retry guard atômico/UA sem auth | 6 |
| `internal/adapters/ai/openai/client_test.go` | testes de `ExtraHeaders` (Task 7) e de `ErrorBodyReadLimit`/leitura limitada (Task 18) | 7, 18 |
| `internal/application/service/ai_provider.go` | `CompletionRequest.ConversationID` | 8 |
| `web/admin/src/app/(dashboard)/bots/page.tsx` | `providerConfigs` fallback estático (Task 9); criação: dropdown dinâmico + regras de seleção/envio (Task 24) | 9, 24 |
| `internal/application/service/bot_test.go` | testes de validateProvider (Task 10), `ConversationID` (Task 27), `TestBot` diagnóstico/causa dedicada (Task 36) | 10, 27, 36 |
| `internal/adapters/ai/upstreamerr/upstreamerr.go` | erro tipado com diagnóstico sanitizado (`Wrap` recupera status; key efetiva normalizada) | 11 |
| `internal/adapters/ai/modelcatalog/modelcatalog.go` | helper de catálogo (fetch/cache/retry guard; UA opcional) | 12 |
| `internal/adapters/ai/openai/client.go` | `ExtraHeaders` fixos reservados (Task 13); opt-in `ErrorBodyReadLimit` + leitura limitada/best-effort (Task 25) | 13, 25 |
| `internal/api/handlers/ai_test.go` | matriz dos três dedicados + fail-closed + regressão Ollama (Task 14); pin `GetModels` (Task 26) | 14, 26 |
| `internal/application/usecase/generate_ai_response_conversation_test.go` | teste do `Execute` (ConversationID propagado, fixtures completos) | 15 |
| `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` | `providerConfigs` fallback estático (Task 16); detalhe: catálogo do dedicado na abertura/troca, preserva modelo salvo, edita sem trocar provider, preserva catálogo em save sem troca de provider (B5-2/R6-3) (Task 23) | 16, 23 |
| `internal/application/service/bot.go` | `validateProvider` (+3) (Task 17); `processAIMessage` preenche `ConversationID` (Task 33); `TestBot` duck-typing e causa pública de provider dedicado ausente (Task 38) | 17, 33, 38 |
| `internal/adapters/ai/openrouter/provider_test.go` | testes do provider OpenRouter | 21 |
| `internal/adapters/ai/opencode/client_test.go` | testes do client HTTP dedicado | 22 |
| `internal/api/handlers/ai.go` | `allowedProviders` += 3, godoc, fail-closed escopado em `modelAllowed` | 19 |
| `internal/application/usecase/generate_ai_response.go` | preenche `ConversationID` no `completionReq` | 20 |
| `internal/adapters/ai/opencode/client.go` | client HTTP dedicado: sessão, UA, timeout, envelope com tipo, leitura limitada, redação da chave efetiva | 28 |
| `web/docs/docs/api/bots-e-ia.md` | lista de providers aceita | 29 |
| `docs/docs.go` | artefato Swagger regenerado (gate baseline/feature) | 30 |
| `docs/swagger.json` | artefato Swagger regenerado (gate baseline/feature) | 31 |
| `docs/swagger.yaml` | artefato Swagger regenerado (gate baseline/feature) | 32 |
| `internal/adapters/ai/openrouter/provider.go` | adapter OpenRouter (chave efetiva normalizada, atribuição, catálogo, diagnóstico sanitizado) | 34 |
| `internal/adapters/ai/opencode/provider_test.go` | testes dos providers Go/Zen | 35 |
| `internal/adapters/ai/opencode/provider.go` | providers Go/Zen: política de sessão, catálogo (UA sem auth), Complete/Classify/Sentiment/Embed | 37 |
| `cmd/server/dedicated_providers_test.go` | teste do registro por env (com/sem key; whitespace-only não registra; `GetForBot`) | 39 |
| `cmd/server/main.go` | `registerDedicatedAIProviders` (chave efetiva via `egress.NormalizeAPIKey`) + chamada no `main()` | 40 |
| `.env.example` | novas vars documentadas + nota do repasse no Compose de produção | 41 |
| `web/docs/docs/implantar/producao.md` | tabela de variáveis não repassadas pelo Compose: novos provedores | 42 |

**Contrato do grafo (resumo):** 42 tasks, IDs 1–42, todas com `Depends on:` apontando só para IDs menores; fases = `1 + max(fases das dependências)` (Fase 1: Tasks 1–8; Fase 2: 9–15; Fase 3: 16–22; Fase 4: 23–32; Fase 5: 33–35; Fase 6: 36–37; Fase 7: 38–39; Fase 8: 40; Fase 9: 41; Fase 10: 42). Tasks de teste (5, 6, 7, 10, 14, 15, 18, 21, 22, 27, 35, 36, 39) escrevem o teste (vermelho pelo motivo declarado); a task de implementação dependente o faz passar. Tasks sem teste próprio (1, 2, 3, 4, 8, 9, 13, 16, 17, 19, 20, 23–26, 28–34, 37, 38, 40–42) verificam com teste existente, teste de task anterior ou probe sem escrita. Nenhuma task grava zero arquivos.

## Setup (controller — executar uma vez antes de despachar a Fase 1)

- [ ] Instalar dependências do admin a partir do lockfile, sem alterá-lo.

Run (raiz do repo): `npm ci --prefix web/admin --no-audit --no-fund`
Expected: PASS. Verificar lockfile intacto: `git status --short -- web/admin/package-lock.json` não imprime nada.

- [ ] Instalar dependências do SDK MCP a partir do lockfile, sem alterá-lo.

Run (raiz do repo): `npm ci --prefix mcp/linktor-mcp-server --no-audit --no-fund`
Expected: PASS. `git status --short -- mcp/linktor-mcp-server/package-lock.json` não imprime nada.

- [ ] Confirmar toolchain.

Run: `go version; golangci-lint --version`
Expected: ambos imprimem versão (golangci-lint com a config `.golangci.yml` da raiz).

- [ ] Confirmar os comandos de typecheck (R6-5/R7-4).

Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false`
Expected: exit 0 (o bin?rio `tsc` vem de `web/admin/node_modules`; a raiz n?o ? pacote npm, ent?o o compilador instalado n?o ? resolvido a partir dela).
Run (raiz do repo): `npm run typecheck --prefix mcp/linktor-mcp-server`
Expected: exit 0 (`tsc --noEmit`).

- [ ] Confirmar o gate de índice de código antes de cada commit do controlador (AGENTS.md:7–9; B5-3).

Run (raiz do repo): `code-review-graph update`
Expected: índice atualizado para a branch atual (worktree `feat/ai-dedicated-providers`). Se a saída informar que o índice foi construído em outra branch, run `code-review-graph build`; Expected: índice reconstruído na branch atual. Este gate é repetido pelo controlador imediatamente antes de cada `git commit --only` (incluindo commits de rodada de correção), conforme a seção "Commits do controlador".

---

## Fase 1: Fundações e contratos iniciais (Tasks 1–8)

> **Execution:** non-blocking — level 1 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 8 tasks, one subagent each, dispatched as they become available.

### Task 1: Domínio — constantes de provider dedicados

**Goal:** adicionar as constantes dos três provedores dedicados em `entity.AIProviderType` e atualizar o comentário do campo `Provider` de `Bot` (base do critério 1 da spec; os comentários alimentam o Swagger regenerado nas Tasks 30–32).

**Depends on:** []

**Files:**
- Modify: `internal/domain/entity/bot.go` (bloco de constantes `AIProviderType` ~linhas 23–28; comentário do campo `Provider` na struct `Bot`)

**Verify:** `go build ./internal/domain/entity/` — Expected: PASS; `Select-String -Path internal/domain/entity/bot.go -Pattern "AIProviderOpenRouter|AIProviderOpenCodeGo|AIProviderOpenCodeZen"` imprime as três constantes. O comportamento é verificado nas Tasks 10/17.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: nada.
- Produces: `entity.AIProviderOpenRouter AIProviderType` (`"openrouter"`), `entity.AIProviderOpenCodeGo AIProviderType` (`"opencode-go"`), `entity.AIProviderOpenCodeZen AIProviderType` (`"opencode-zen"`), cada um com godoc no estilo das existentes; comentário do campo `Provider`. Consumidos por Tasks 10, 14, 17, 19, 27, 34, 35, 37, 39, 40 (e Swagger 30–32).

- [ ] **Step 1: Atualizar o bloco de constantes** (`internal/domain/entity/bot.go`, gofmt alinha)

```go
const (
	AIProviderOpenAI      AIProviderType = "openai"
	AIProviderAnthropic   AIProviderType = "anthropic"
	AIProviderOllama      AIProviderType = "ollama"
	AIProviderCustom      AIProviderType = "custom"      // OpenAI-compatible endpoint configured per bot
	AIProviderOpenRouter  AIProviderType = "openrouter"  // OpenRouter gateway (OpenAI-compatible, global key)
	AIProviderOpenCodeGo  AIProviderType = "opencode-go" // Opencode Go gateway (x-opencode-session required)
	AIProviderOpenCodeZen AIProviderType = "opencode-zen" // Opencode Zen gateway (session optional)
)
```

- [ ] **Step 2: Atualizar o comentário do campo `Provider` na struct `Bot`**

`// openai, anthropic, ollama, custom, openrouter, opencode-go, opencode-zen`

- [ ] **Step 3: Verificar**

Run: `go build ./internal/domain/entity/`
Expected: PASS.
Run: `Select-String -Path internal/domain/entity/bot.go -Pattern "AIProviderOpenRouter|AIProviderOpenCodeGo|AIProviderOpenCodeZen"`
Expected: imprime as três constantes.
Run: `gofmt -l internal/domain/entity/bot.go`
Expected: sem saída.

- [ ] **Step 4: Entregar (sem commit)**

Relatar: caminho entregue, resumo do diff, comandos e saídas. Não executar `git add`/`git commit`/`git stash` — staging e commit são do controlador.

**Critério de pronto:** constantes com os valores exatos da spec e comentário do campo `Provider` atualizado; o pacote compila; o comportamento de `validateProvider` é coberto nas Tasks 10/17 e os comentários do Swagger nas Tasks 30–32.

### Task 2: Handlers — comentário de provider em `CreateBotRequest`

**Goal:** atualizar o comentário do campo `Provider` de `CreateBotRequest` para a lista com os sete providers (somente comentário; alimenta o schema Swagger regenerado nas Tasks 30–32).

**Depends on:** []

**Files:**
- Modify: `internal/api/handlers/bot.go` (comentário do campo `Provider` de `CreateBotRequest`, linha 48 — somente comentário)

**Verify:** `go test ./internal/api/handlers/ -run '^TestBotHandler_'` — Expected: PASS (comportamento inalterado); `Select-String -Path internal/api/handlers/bot.go -Pattern "openrouter, opencode-go, opencode-zen"` imprime a linha do comentário.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: lista dos sete providers (Task 1).
- Produces: comentário atualizado para o Swagger (Tasks 30–32).

- [ ] **Step 1: Atualizar o comentário**

Em `internal/api/handlers/bot.go:48`, trocar o comentário do campo `Provider` de `CreateBotRequest` por:
`// openai, anthropic, ollama, custom, openrouter, opencode-go, opencode-zen`

- [ ] **Step 2: Verificar**

Run: `go test ./internal/api/handlers/ -run '^TestBotHandler_'`
Expected: PASS nos testes de `BotHandler`, sem executar os casos de AI da Task 14, que podem estar vermelhos até a Task 19.
Run: `Select-String -Path internal/api/handlers/bot.go -Pattern "openrouter, opencode-go, opencode-zen"`
Expected: imprime a linha do comentário.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e verificações. Sem staging/commit.

**Critério de pronto:** somente o comentário alterado; testes de `BotHandler` verdes; comentário em sincronia com a lista de providers das Tasks 1 e 19.

### Task 3: Admin — union `AIProvider` com os provedores dedicados

**Goal:** `AIProvider` em `web/admin/src/types/index.ts` ganha `'openrouter' | 'opencode-go' | 'opencode-zen'` (spec §7).

**Depends on:** []

**Files:**
- Modify: `web/admin/src/types/index.ts` (linha 650)

**Verify:** Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false` — Expected: FAIL — `providerConfigs` nas duas páginas está tipado como `Record<AIProvider, ...>` e faltam as chaves `openrouter`, `opencode-go`, `opencode-zen` (`Property 'openrouter' is missing...`). Vermelho esperado até as Tasks 9 e 16 (entradas de `providerConfigs`); nenhum outro arquivo alterado.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: nada.
- Produces: `export type AIProvider = 'openai' | 'anthropic' | 'ollama' | 'custom' | 'openrouter' | 'opencode-go' | 'opencode-zen'` (Tasks 9, 16, 24, 23 consomem).

- [ ] **Step 1: Atualizar a union**

```ts
export type AIProvider = 'openai' | 'anthropic' | 'ollama' | 'custom' | 'openrouter' | 'opencode-go' | 'opencode-zen'
```

- [ ] **Step 2: Verificar (vermelho TDD de tipos)**

Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false`
Expected: FAIL — somente diagnósticos de `providerConfigs` faltando as três chaves nas duas páginas (`bots/page.tsx` e `bots/[id]/page.tsx`), fechados nas Tasks 9 e 16.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída do typecheck. Sem staging/commit.

**Critério de pronto:** union com os sete valores; o typecheck falha apenas pela ausência das entradas de `providerConfigs` nas Tasks 9/16 (verde na Task 16).

### Task 4: MCP — union `AIProviderType` com os provedores dedicados

**Goal:** `AIProviderType` do SDK MCP ganha os três novos valores (paridade de contrato; NÃO adiciona `custom` — decisão 8).

**Depends on:** []

**Files:**
- Modify: `mcp/linktor-mcp-server/src/api/types.ts` (linha 238)

**Verify:** Run (raiz do repo): `npm run typecheck --prefix mcp/linktor-mcp-server` — Expected: exit 0 (`tsc --noEmit`).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: nada.
- Produces: `export type AIProviderType = 'openai' | 'anthropic' | 'ollama' | 'openrouter' | 'opencode-go' | 'opencode-zen'`.

- [ ] **Step 1: Atualizar a union** (sem `custom`)

```ts
export type AIProviderType = 'openai' | 'anthropic' | 'ollama' | 'openrouter' | 'opencode-go' | 'opencode-zen'
```

- [ ] **Step 2: Verificar**

Run (raiz do repo): `npm run typecheck --prefix mcp/linktor-mcp-server`
Expected: exit 0.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** union MCP em paridade com os três novos (gap pré-existente de `custom` preservado, decisão 8); typecheck do MCP verde.

### Task 5: upstreamerr — testes do erro tipado e diagnóstico sanitizado

**Goal:** task de teste (TDD): escrever `upstreamerr_test.go` com o contrato do erro tipado sanitizado (status + corpo ~512 runas + key efetiva redigida; `Wrap` recupera status; B5-1 no eco da chave efetiva). O package é criado na Task 11.

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/upstreamerr/upstreamerr_test.go`

**Verify:** Run: `go test ./internal/adapters/ai/upstreamerr/ -v` — Expected: FAIL — package/símbolos indefinidos (vermelho TDD; a Task 11 cria `upstreamerr.go`).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: contrato descrito na Task 11 (`New`, `Wrap`, `MaxDiagnosticRunes`, `MaxErrorBodyBytes`, `UpstreamError`, `Error()`, `SanitizedUpstreamDiagnostic()`).
- Produces: 7 testes que a Task 11 deve deixar verdes.

- [ ] **Step 1: Escrever os testes** (`upstreamerr_test.go`; task de teste não altera produção nem cria `upstreamerr.go`)

- `TestUpstreamError_New_RedactsAPIKey`: `New(401, `{"error":{"message":"invalid key sk-test-123"}}`, "sk-test-123")` → `SanitizedUpstreamDiagnostic()` contém `[redacted]` e **não** contém `sk-test-123`.
- `TestUpstreamError_New_RedactsEffectiveKey` (B5-1): `New(401, `{"error":{"message":"invalid key sk-test-123"}}`, "sk-test-123 \t ")` (key bruta com espaços/tabs finais; o gateway ecoa a chave efetiva sem o whitespace) → `SanitizedUpstreamDiagnostic()` contém `[redacted]` e **não** contém `sk-test-123`.
- `TestUpstreamError_New_TruncatesBody`: body de 1000 runas → `utf8.RuneCountInString(e.Body) == 512`.
- `TestUpstreamError_Error_IncludesStatus`: `New(402, "credits exhausted", "")` → `Error() == "API error (402): credits exhausted"` e `SanitizedUpstreamDiagnostic() == Error()`.
- `TestUpstreamError_Wrap_RedactsAndSanitizes`: `Wrap(fmt.Errorf("API error (401): invalid key %s", "sk-or-secret"), "sk-or-secret")` → `StatusCode == 401`; `Body` contém `invalid key [redacted]` e não contém `sk-or-secret`; `Error()`/`SanitizedUpstreamDiagnostic()` == `"API error (401): invalid key [redacted]"`.
- `TestUpstreamError_Wrap_WithoutStatusPrefix`: `Wrap(errors.New("connection reset by peer"), "sk-or-secret")` → `StatusCode == 0` e `Error() == Body == "connection reset by peer"`.
- `TestUpstreamError_Wrap_Truncates`: erro de 1000 runas (sem prefixo de status) → `RuneCountInString(e.Body) == 512`.

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/ai/upstreamerr/ -v`
Expected: FAIL — package/símbolos indefinidos (vermelho TDD; Task 11 implementa).

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, testes escritos e saída. Não alterar produção; sem staging/commit.

**Critério de pronto:** os 7 testes escritos, incluindo o eco da chave efetiva (`"sk-test-123 \t "`); vermelho pelo motivo declarado; verde exigido na Task 11.

### Task 6: modelcatalog — testes do helper de catálogo

**Goal:** task de teste (TDD): escrever `modelcatalog_test.go` (fetch/cache/retry guard atômico determinístico por canais/UA sem auth). O package é criado na Task 12.

**Depends on:** []

**Files:**
- Create: `internal/adapters/ai/modelcatalog/modelcatalog_test.go`

**Verify:** Run: `go test ./internal/adapters/ai/modelcatalog/ -v` — Expected: FAIL — package/símbolos indefinidos (vermelho TDD; Task 12 cria `modelcatalog.go`).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: contrato da Task 12 (`NewCatalog(modelsURL, userAgent string) *Catalog`, `Refresh(ctx) error`, `Models() []string`; campos internos `lastAttempt`, `retryInterval`, `httpClient` acessíveis por teste in-package; package `modelcatalog`).
- Produces: 7 testes que a Task 12 deve deixar verdes.

- [ ] **Step 1: Escrever os testes** (`modelcatalog_test.go`, package `modelcatalog`, httptest)

- `TestCatalog_Refresh_ParsesDataIDs`: payload `{"data":[{"id":"a"},{"id":""},{"id":"b"}]}` → após `Refresh`, `Models() == []string{"a","b"}`.
- `TestCatalog_Refresh_ErrorOnNonOK`: servidor 500 → `Refresh` devolve erro; `Models()` vazio (slice não-nil).
- `TestCatalog_Refresh_CachesSuccessOnly`: 1ª chamada 500 (erro), 2ª 200 → ids em cache.
- `TestCatalog_Models_LazyRetryGuard`: handler devolve 500 no primeiro GET e 200 no segundo; `Refresh` falha (hits=1); `Models()` → hits continua 1 (guard). Antes do próximo `Models()`, ajustar `c.lastAttempt = time.Now().Add(-2 * c.retryInterval)` sob `c.mu` → hits=2 e lista populada. Manter `time.Minute`; sem `Sleep`.
- `TestCatalog_Models_CachedNoRefetch`: após sucesso, 3 chamadas de `Models()` → hits continua 1.
- `TestCatalog_Models_ConcurrentRetrySingleFetch`: contador atômico no handler `httptest`; o 1º GET (`Refresh`) responde 500, o 2º fecha `retryStarted`, espera `releaseRetry` e responde 200 com `{"data":[{"id":"a"}]}`, e GETs extras incrementam o contador e retornam 500. Expirar só a tentativa inicial sob `mu` (`lastAttempt = time.Now().Add(-2 * c.retryInterval)`); manter o guard em `time.Minute`. Iniciar um `Models()` em goroutine e, **após** `<-retryStarted`, liberar N=10 callers por canal de largada; colher as N respostas em canal bufferizado **antes** de soltar o handler. Todas devem ser vazias não-nil e `hits == 2` enquanto o GET está em andamento. Liberar `releaseRetry`, conferir que o primeiro caller e o cache devolvem `["a"]` e `hits` continua 2. No fixture, desativar só o timeout HTTP do cliente (`c.httpClient.Timeout = 0` antes das chamadas), soltar o canal uma única vez no cleanup, antes de fechar o servidor, e usar watchdog nos waits apenas para falhar em caso de deadlock. A ordem vem dos eventos, sem `Sleep` nem janela de milissegundos.
- `TestCatalog_Refresh_SendsUserAgentWithoutAuth`: `NewCatalog(srv.URL, "linktor/1.0")` → request do GET tem `User-Agent: linktor/1.0` e nenhum header `Authorization`; `NewCatalog(srv.URL, "")` → também sem `Authorization` (UA default do transporte não é asserido).

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/ai/modelcatalog/ -v`
Expected: FAIL — package/símbolos indefinidos (vermelho TDD; Task 12 implementa).

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, testes e saída. Não alterar produção; sem staging/commit.

**Critério de pronto:** os 7 testes escritos; concorrência por canais sem `Sleep`; vermelho pelo motivo declarado; verde exigido na Task 12.

### Task 7: openai client — testes de `ExtraHeaders` (fixos reservados)

**Goal:** task de teste (TDD): cobrir `ExtraHeaders` aplicado antes dos fixos, nomes fixos reservados mesmo quando omitidos e nil = no-op (spec decisão 3/§3; critérios 5 e 9). A implementação é a Task 13.

**Depends on:** []

**Files:**
- Modify: `internal/adapters/ai/openai/client_test.go`

**Verify:** Run: `go test ./internal/adapters/ai/openai/ -run "ExtraHeaders" -v` — Expected: FAIL na compilação (`unknown field ExtraHeaders`) (vermelho TDD; Task 13 implementa).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: campos existentes de `openai.ClientConfig` (`APIKey`, `OrgID`, `BaseURL`) e padrão httptest do arquivo.
- Produces: 4 testes que a Task 13 deve deixar verdes.

- [ ] **Step 1: Escrever os testes** (em `client_test.go`, padrão httptest existente do arquivo — servidor captura `r.Header.Clone()`; não adicionar o campo em produção)

- `TestClient_CreateChatCompletion_ExtraHeadersApplied`: `ExtraHeaders: map[string]string{"HTTP-Referer": "https://app.example", "X-Title": "Linktor"}` → request capturada tem os dois headers com os valores.
- `TestClient_CreateChatCompletion_ExtraHeadersLoseToFixedHeaders`: `ExtraHeaders: {"Content-Type": "text/plain", "Authorization": "Bearer evil", "OpenAI-Organization": "evil-org"}` com `APIKey: "sk-test"`, `OrgID: "org-real"` → Content-Type `application/json`, Authorization `Bearer sk-test`, OpenAI-Organization `org-real`.
- `TestClient_CreateChatCompletion_ExtraHeadersCannotSetReservedHeaders`: mesmos extras com `APIKey: "sk-test"` e `OrgID: ""` → `OpenAI-Organization` **ausente** (nome fixo reservado mesmo quando o valor fixo é omitido), Content-Type `application/json`, Authorization `Bearer sk-test`.
- `TestClient_CreateChatCompletion_NilExtraHeadersUnchanged` (regressão): capturar `r.Header.Clone()` de duas requests equivalentes — uma com `ExtraHeaders: nil` e outra (baseline) com `ExtraHeaders: map[string]string{}` — e comparar os mapas inteiros por igualdade (o transporte adiciona os mesmos headers nas duas; **não** comparar o `r.Header` inteiro apenas com os headers da aplicação); além disso conferir `Content-Type == application/json`, `Authorization == Bearer sk-test` e `OpenAI-Organization` ausente com `OrgID: ""`.

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/ai/openai/ -run "ExtraHeaders" -v`
Expected: FAIL na compilação (`unknown field ExtraHeaders`) (vermelho TDD; Task 13 implementa).

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, testes e saída. Não alterar produção; sem staging/commit.

**Critério de pronto:** os 4 testes escritos; vermelho pelo motivo declarado; verde exigido na Task 13.

### Task 8: Service — campo `ConversationID` em `CompletionRequest`

**Goal:** `service.CompletionRequest` ganha `ConversationID string` com `json:"conversation_id,omitempty"` — contrato base para o call site do service (Task 33), do usecase (Task 20) e do adapter Opencode (Task 37).

**Depends on:** []

**Files:**
- Modify: `internal/application/service/ai_provider.go` (struct `CompletionRequest`, ~linhas 18–26)

**Verify:** Run: `go test ./internal/application/service/ -run '^TestAIProviderFactory_'` — Expected: PASS nos testes da factory. Conferir a tag `json:"conversation_id,omitempty"` no diff; o teste de propagação vem na Task 27.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: nada.
- Produces: campo `ConversationID string` (`json:"conversation_id,omitempty"`, godoc abaixo) — consumido pelas Tasks 27, 33 e 35. Providers atuais ignoram o campo (nenhum wire change).

- [ ] **Step 1: Adicionar o campo ao final de `CompletionRequest`**

```go
	// ConversationID is the stable id of the conversation driving this
	// completion (empty for conversation-less calls: bot test, intent/sentiment
	// analysis). Gateways that route by session (Opencode Go) consume it.
	ConversationID string `json:"conversation_id,omitempty"`
```

- [ ] **Step 2: Verificar**

Run: `go test ./internal/application/service/ -run '^TestAIProviderFactory_'`
Expected: PASS nos testes da factory, sem executar os casos de `BotService` da Task 10, que podem estar vermelhos até a Task 17.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** campo presente com tag `conversation_id,omitempty`; pacote compila e testes da factory verdes; Tasks 27/33/35 consomem o campo.

---

## Fase 2: Contratos implementados e primeiros testes (Tasks 9–15)

> **Execution:** non-blocking — level 2 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 7 tasks, one subagent each, dispatched as they become available.

### Task 9: Admin — fallback estático de modelos na criação de bot

**Goal:** `providerConfigs` da página de criação ganha as entradas dos três dedicados com label e modelos fallback estáticos (2–3 sugestões cada), mantendo o formulário compilando (spec §7; critério 10). Sem lógica dinâmica nesta task.

**Depends on:** [3] ? `AIProvider` com os tr?s novos valores (Task 3).

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx` (somente `providerConfigs` ~linhas 96–113)

**Verify:** Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false` — Expected: FAIL — restam apenas diagnósticos em `src/app/(dashboard)/bots/[id]/page.tsx` (`Property 'openrouter' is missing...`), nenhum em `bots/page.tsx`. Verde na Task 16.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: union `AIProvider` (Task 3).
- Produces: fallback estático `providerConfigs[provider]` na criação (Task 24 consome).

- [ ] **Step 1: Adicionar as entradas em `providerConfigs`** (o restante de `providerConfigs` inalterado; chaves com hífen entre aspas)

```ts
  openrouter: {
    label: 'OpenRouter',
    models: ['openai/gpt-4o-mini', 'openai/gpt-6.3-astra', 'deepseek/deepseek-v4.1-flash-1214'],
  },
  'opencode-go': {
    label: 'Opencode Go',
    models: ['deepseek-v4.1-flash', 'deepseek-v4-pro', 'glm-5.3'],
  },
  'opencode-zen': {
    label: 'Opencode Zen',
    models: ['deepseek-v4.1-flash-free', 'claude-sonnet-4-6'],
  },
```

Modelos = sugestões fallback validadas na pesquisa da spec; o catálogo dinâmico vem das Tasks 24/23.

- [ ] **Step 2: Verificar (vermelho residual só no arquivo da Task 16)**

Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false`
Expected: FAIL — somente diagnósticos de `providerConfigs` faltando chaves em `src/app/(dashboard)/bots/[id]/page.tsx`; nenhum diagnóstico em `bots/page.tsx`.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída do typecheck. Sem staging/commit.

**Critério de pronto:** as três entradas fallback presentes na criação; `bots/page.tsx` sem diagnóstico de tipo; admin fecha verde na Task 16.

### Task 10: Service — testes de `validateProvider` para os provedores dedicados

**Goal:** task de teste (TDD): cobrir `Create`/`Update` aceitando `openrouter`, `opencode-go` e `opencode-zen` (critério 1 da spec). A implementação é a Task 17.

**Depends on:** [1] ? constantes `entity.AIProviderOpenRouter/OpenCodeGo/OpenCodeZen` (Task 1).

**Files:**
- Modify: `internal/application/service/bot_test.go`

**Verify:** Run: `go test ./internal/application/service/ -run "AcceptsDedicatedProviders" -v` — Expected: FAIL — `"unsupported provider: openrouter"` (e demais) (vermelho TDD; Task 17 implementa).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: constantes da Task 1; `newTestBotService`, `NewMockBotRepository`, `CreateBotInput`, `UpdateBotInput` existentes.
- Produces: 2 testes que a Task 17 deve deixar verdes.

- [ ] **Step 1: Escrever os testes que falham** (em `bot_test.go`, junto dos testes de provider existentes; não alterar produção)

```go
func TestBotService_Create_AcceptsDedicatedProviders(t *testing.T) {
	ctx := context.Background()
	for _, provider := range []entity.AIProviderType{
		entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen,
	} {
		botRepo := NewMockBotRepository()
		svc := newTestBotService(botRepo, nil, nil)
		bot, err := svc.Create(ctx, &CreateBotInput{
			TenantID: "tenant-1", Name: "Bot", Type: entity.BotTypeAI,
			Provider: provider, Model: "modelo-1",
		})
		if err != nil {
			t.Fatalf("provider %q: expected no error, got %v", provider, err)
		}
		if botRepo.Bots[bot.ID].Provider != provider {
			t.Fatalf("provider %q: not persisted with the right provider", provider)
		}
	}
}
```

E o análogo `TestBotService_Update_AcceptsDedicatedProviders`: bot openai existente em `MockBotRepository`; para cada um dos três providers, `svc.Update(ctx, "bot-1", &UpdateBotInput{Provider: &p})` deve persistir sem erro (mesmo padrão do existente `TestBotService_Update_UnsupportedProviderRejected`, que deve continuar verde).

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/application/service/ -run "AcceptsDedicatedProviders" -v`
Expected: FAIL — `"unsupported provider: openrouter"` (e demais) (vermelho TDD; Task 17 implementa).

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, testes e saída. Sem staging/commit.

**Critério de pronto:** os 2 testes escritos; vermelho pelo motivo declarado; verde exigido na Task 17.

### Task 11: upstreamerr — erro tipado com diagnóstico sanitizado

**Goal:** erro tipado compartilhado (`status + corpo ~512 runas + key efetiva redigida`) com `SanitizedUpstreamDiagnostic() string` e teto de leitura de corpo não-200 para os adapters (spec §5, critério 7; B5-1 na redação).

**Depends on:** [5] ? testes que definem o contrato (Task 5).

**Files:**
- Create: `internal/adapters/ai/upstreamerr/upstreamerr.go`

**Verify:** Run: `go test ./internal/adapters/ai/upstreamerr/ -v` — Expected: PASS — 7 testes da Task 5.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: biblioteca padrão (`fmt`, `strings`, `unicode/utf8`); `internal/egress` (`egress.NormalizeAPIKey`; sem ciclo — `egress` só importa stdlib).
- Produces (Tasks 34, 35 dependem; o duck-typing da Task 38 depende da forma da interface):

```go
// Package upstreamerr builds sanitized error diagnostics for dedicated AI
// gateways (OpenRouter, Opencode Go/Zen): upstream bodies never expose the API
// key and are truncated before reaching logs or responses.
package upstreamerr

const MaxDiagnosticRunes = 512
const MaxErrorBodyBytes = 8 * 1024 // read budget, including envelope overhead

type UpstreamError struct {
	StatusCode int // HTTP status of the failure; 0 when it carries none
	Body       string // sanitized: API key redacted, truncated to MaxDiagnosticRunes runes
}

// New builds a sanitized upstream error. apiKey is normalized with
// egress.NormalizeAPIKey before redaction so the effective value sent in the
// Authorization header (net/http trims trailing spaces/tabs) is always found.
func New(statusCode int, body, apiKey string) *UpstreamError
// Wrap extracts the status from the "API error (<status>): " prefix produced by
// openai.Client when present; the remaining text (or the whole err.Error()
// when there is no prefix) becomes the sanitized Body. StatusCode is 0 when no
// prefix is present. apiKey is normalized like New.
func Wrap(err error, apiKey string) *UpstreamError
func (e *UpstreamError) Error() string // "API error (<status>): <body>" quando StatusCode != 0; senão Body
func (e *UpstreamError) SanitizedUpstreamDiagnostic() string // == Error()
```

- [ ] **Step 1: Implementar** `upstreamerr.go`

Sanitização: normalizar `apiKey = egress.NormalizeAPIKey(apiKey)` (`strings.TrimRight(raw, " \t")`); se `apiKey != ""`, `strings.ReplaceAll(text, apiKey, "[redacted]")`; depois truncar a ~`MaxDiagnosticRunes` runas (não bytes). Key que normaliza para vazia não redige nada. `New`/`Wrap` chamam um `sanitize(text, apiKey string) string` não exportado (normaliza a key com `egress.NormalizeAPIKey`, redige se não vazia, depois trunca). `Wrap` só envolve erros não-nil (cenário de uso único: falhas do client HTTP): se `err.Error()` começa com `"API error (<status>): "` (formato do `openai.Client`), extrai o inteiro de status para `StatusCode` e sanitiza o restante como `Body`; sem o prefixo, `StatusCode` fica 0 e `Body` é o texto sanitizado inteiro.

- [ ] **Step 2: Rodar e verificar**

Run: `go test ./internal/adapters/ai/upstreamerr/ -v`
Expected: PASS — 7 testes da Task 5.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** spec §5 (parte do erro tipado) — status + corpo ~512 runas + key efetiva (normalizada por `egress.NormalizeAPIKey`) `[redacted]`; `SanitizedUpstreamDiagnostic() string` exposta; testes da Task 5 verdes.

### Task 12: modelcatalog — fetch, cache e retry guard atômico

**Goal:** helper compartilhado de catálogo dinâmico: `GET {modelsURL}` (público, UA opcional, sem credenciais), parse `data[].id`, cache com mutex, fetch no registro (timeout 5s) + retry preguiçoso com guard de 1 min e reserva atômica da tentativa (GET fora do mutex), cache só de sucesso (spec §5; critério 6; B1/R5).

**Depends on:** [6] ? testes que definem o contrato (Task 6).

**Files:**
- Create: `internal/adapters/ai/modelcatalog/modelcatalog.go`

**Verify:** Run: `go test ./internal/adapters/ai/modelcatalog/ -v` — Expected: PASS — 7 testes da Task 6. Repetir `go test ./internal/adapters/ai/modelcatalog/ -run '^TestCatalog_Models_ConcurrentRetrySingleFetch$' -count=50`: PASS, sempre com um retry.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: biblioteca padrão (`net/http`, `encoding/json`, `sync`, `time`, `context`). O package não loga — o warn do fetch no registro é responsabilidade dos construtores dos providers (Tasks 34/37, via `pkg/logger`, padrão já usado em `internal/adapters/whatsapp_official`).
- Produces (Tasks 34, 35, 37 dependem):

```go
// Package modelcatalog fetches and caches the public model catalog of an
// OpenAI-compatible gateway (GET /models), with a startup fetch and a guarded
// lazy retry so a gateway outage degrades to an empty list instead of
// hammering the endpoint.
package modelcatalog

// NewCatalog returns a catalog for modelsURL (public, unauthenticated).
// userAgent, when non-empty, is sent as User-Agent on every GET; no
// credentials or Authorization header are ever sent. The fetch timeout is 5s;
// the lazy retry guard is 1 minute.
func NewCatalog(modelsURL, userAgent string) *Catalog

// Refresh fetches modelsURL and caches the model ids on success only. Payload
// shape: {"data":[{"id":"..."},...]}; empty ids are skipped.
func (c *Catalog) Refresh(ctx context.Context) error

// Models returns the cached ids (empty slice when none). When empty and the
// retry guard elapsed, it reserves the attempt under the mutex, fetches
// outside the lock and stores on success; concurrent callers during an
// attempt return the empty list without issuing another GET.
func (c *Catalog) Models() []string
```

- [ ] **Step 1: Implementar** `modelcatalog.go` (~70 linhas)

Estrutura interna: `modelsURL string`, `userAgent string`, `httpClient *http.Client` (timeout 5s), `mu sync.Mutex`, `models []string`, `lastAttempt time.Time`, `retryInterval time.Duration` (default `time.Minute`; testes in-package simulam expiração de `lastAttempt`, sem encurtar o intervalo). `fetch(ctx)` (não exportado): GET em `modelsURL` com o cliente 5s; define `User-Agent` apenas quando `c.userAgent != ""`; nunca envia `Authorization`; não-200 ou erro de parse → erro (cache inalterado); parse `struct { Data []struct { ID string `json:"id"` } `json:"data"` }`, descartar ids vazios.
`Refresh`: lock → `lastAttempt = time.Now()` → unlock → `fetch(ctx)` **fora do mutex** → em sucesso, lock → grava `models` (slice não-nil) → unlock; devolve o erro do fetch.
`Models`: lock; com modelos → devolver cópia e unlock; sem modelos e `time.Since(lastAttempt) < retryInterval` → devolver slice vazio não-nil e unlock; senão **reservar** `lastAttempt = time.Now()` sob o mutex, unlock, `fetch(context.Background())` silencioso fora do mutex, em sucesso lock → gravar cache → unlock, então lock → devolver cópia → unlock. Nenhum I/O com `mu` preso; a reserva da tentativa sob o mutex garante que chamadas concorrentes disparem um único GET.
`NewCatalog`: `httpClient: &http.Client{Timeout: 5 * time.Second}`, `retryInterval: time.Minute`, `userAgent: userAgent`. `Models()` devolve slice não-nil (vazio quando sem modelos). O Opencode passa `userAgent = "linktor/1.0"` (decisão 10); o OpenRouter passa `""`.

- [ ] **Step 2: Rodar e verificar**

Run: `go test ./internal/adapters/ai/modelcatalog/ -v`
Expected: PASS — 7 testes da Task 6.
Run: `go test ./internal/adapters/ai/modelcatalog/ -run '^TestCatalog_Models_ConcurrentRetrySingleFetch$' -count=50`
Expected: PASS, sempre com um retry.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saídas. Sem staging/commit.

**Critério de pronto:** spec §5 (parte do catálogo) — cache + retry guard testados com httptest, com retry único sob concorrência; GET público sem credenciais e UA opcional; falha → vazio, sem quebrar nada; recupera sem restart.

### Task 13: openai client — `ExtraHeaders` (fixos reservados)

**Goal:** `ExtraHeaders` aplicado antes dos fixos (nomes fixos reservados mesmo quando omitidos, nil = no-op byte a byte). Providers atuais inchangados (spec §3, decisão 3; critérios 5 e 9). A semântica de leitura de respostas não-200 não muda nesta task.

**Depends on:** [7] ? testes que definem o contrato (Task 7).

**Files:**
- Modify: `internal/adapters/ai/openai/client.go` (`ClientConfig` ~linhas 36–45; struct `Client` ~linhas 25–33; `NewClient` ~linhas 48–80; `setHeaders` ~linhas 388–396)

**Verify:** Run: `go test ./internal/adapters/ai/openai/ -v` — Expected: PASS — testes da Task 7 verdes e **todos** os existentes verdes sem alteração de asserção (critério 9).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: nada (testes da Task 7).
- Produces: campo `ExtraHeaders map[string]string` em `openai.ClientConfig` (Task 34 consome; Task 18 usa `ExtraHeaders: nil` no fixture). A chave/requests legadas não mudam (B5-1: normalização fica nos adapters dedicados).

- [ ] **Step 1: Implementar em `ClientConfig`** (o restante dos campos inalterado)

```go
	// ExtraHeaders are applied before the fixed headers in setHeaders; the
	// fixed header names (Content-Type, Authorization, OpenAI-Organization)
	// are reserved and win any collision even when their fixed value is
	// omitted. nil is a no-op: requests stay byte-identical.
	ExtraHeaders map[string]string
```

- [ ] **Step 2: Armazenar no `Client` e aplicar em `setHeaders`**

`Client` ganha `extraHeaders map[string]string`; `NewClient` armazena o campo de config. `setHeaders` aplica os extras **primeiro**, pulando os nomes fixos reservados (comparação por `http.CanonicalHeaderKey`):

```go
func (c *Client) setHeaders(req *http.Request) {
	// Extras go first; the fixed header names stay reserved even when the
	// fixed value itself is omitted (e.g. OpenAI-Organization without OrgID).
	for k, v := range c.extraHeaders {
		switch http.CanonicalHeaderKey(k) {
		case "Content-Type", "Authorization", "Openai-Organization":
			continue
		}
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	// ... restante inalterado ...
}
```

Nada mais muda: `NewClient` continua com a key bruta no caminho não-custom (B5-1 não altera o legado; `custom` já normaliza em `client.go:64–71`), leitura de resposta e `postCustom` inalterados.

- [ ] **Step 3: Rodar e verificar**

Run: `go test ./internal/adapters/ai/openai/ -v`
Expected: PASS — testes da Task 7 verdes e todos os existentes verdes sem alteração de asserção (critério 9).

- [ ] **Step 4: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** spec decisão 3/§3 + critérios 5 e 9 — headers nil = no-op; fixos reservados mesmo quando omitidos; requests legadas e comportamento de resposta intactos (a leitura limitada é a Task 25).

### Task 14: Handlers — testes da allowlist e fail-closed escopado

**Goal:** task de teste (TDD): allowlist com os três novos e fail-closed de catálogo vazio **escopado aos três dedicados** em `modelAllowed` (Ollama mantém o escape hatch de lista vazia — critério 9); guardas existentes (modelo ∈ `Models()`, teto 4096) preservadas (spec §6; critério 8; B1). A implementação é a Task 19.

**Depends on:** [1] ? constantes `entity.AIProvider...` (Task 1).

**Files:**
- Modify: `internal/api/handlers/ai_test.go`

**Verify:** Run: `go test ./internal/api/handlers/ -run "AllowedProviders|Complete_" -v` — Expected: FAIL — allowlist rejeita os novos (`Provider not allowed: ...`); cenários de catálogo vazio falham (`modelAllowed` ainda devolve `true` com lista vazia); `TestComplete_OllamaEmptyCatalogStillAllowed` já passa (pin). (Vermelho TDD; Task 19 implementa.)

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `allowedProviders`/`fakeAIProvider`/`doComplete` existentes no `ai_test.go`; constantes da Task 1.
- Produces: 3 testes que a Task 19 deve deixar verdes (o pin de `GetModels` fica na Task 26).

- [ ] **Step 1: Escrever os testes** (em `ai_test.go`, padrão `fakeAIProvider`/`doComplete` existente; não alterar produção)

- `TestAllowedProviders_IncludesDedicatedProviders`: `allowedProviders["openrouter"]`, `["opencode-go"]`, `["opencode-zen"]` todos verdadeiros.
- `TestComplete_DedicatedProviders_ModelMatrix`: tabela sobre os **três** dedicados (`openrouter`, `opencode-go`, `opencode-zen`), cada um com os três cenários:
  - modelo válido: `fakeAIProvider{name: p, models: []string{"m-1"}}`; `doComplete` com `{Provider: string(p), Model: "m-1", Messages: [...]}` → 200 e `lastReq.Model == "m-1"`;
  - modelo desconhecido: mesmo catálogo, `Model: "m-desconhecido"` → 400 com `Model not allowed`;
  - catálogo vazio: `fakeAIProvider{name: p, models: []string{}}`, `Model: "m-1"` → 400 com `Model not allowed` (fail-closed para os três; hoje `modelAllowed` devolve `true` com lista vazia — escape hatch legado).
- `TestComplete_OllamaEmptyCatalogStillAllowed` (regressão, critério 9): `fakeAIProvider{name: entity.AIProviderOllama, models: []string{}}`, `doComplete` com `{Provider: "ollama", Model: "llama3", ...}` → 200 e `lastReq.Model == "llama3"` (escape hatch de lista vazia preservado para o provider legado).

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/api/handlers/ -run "AllowedProviders|Complete_" -v`
Expected: FAIL — allowlist rejeita os novos; cenários de catálogo vazio falham; `TestComplete_OllamaEmptyCatalogStillAllowed` já passa (pin de comportamento existente). Task 19 implementa.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, testes e saída. Sem staging/commit.

**Critério de pronto:** os 3 testes escritos; vermelho pelo motivo declarado (exceto o pin Ollama); verde exigido na Task 19.

### Task 15: Usecase — teste de propagação de `ConversationID`

**Goal:** task de teste (TDD): cobrir `GenerateAIResponseUseCase.Execute` preenchendo `ConversationID: input.ConversationID` no `completionReq` (spec §2; critério 2; B4). A implementação é a Task 20.

**Depends on:** [8] ? campo `CompletionRequest.ConversationID` (Task 8).

**Files:**
- Create: `internal/application/usecase/generate_ai_response_conversation_test.go`

**Verify:** Run: `go test ./internal/application/usecase/ -run PopulatesConversationID -v` — Expected: FAIL — compila (campo existe pela Task 8), mas `fake.lastReq.ConversationID` está vazio (`expected conv-1, got ""`). (Vermelho TDD; Task 20 implementa.)

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `service.CompletionRequest.ConversationID` (Task 8); `GenerateAIResponseInput.ConversationID` (existente); `github.com/stretchr/testify`; `pkg/testutil`.
- Produces: teste que a Task 20 deve deixar verde.

- [ ] **Step 1: Escrever o teste** (`package usecase_test`, padrão de embed de `generate_ai_response_scope_test.go`; não alterar produção)

Criar `TestGenerateAIResponseUseCase_Execute_PopulatesConversationID`. O `Execute` percorre: `channelRepo.FindByID` → `conversationRepo.FindByID` → `aiFactory.GetForBot` → `contextService.BuildMessagesForAI` (`ctxRepo.FindByConversation`) → `fake.Complete` → `contextService.AddAssistantMessage` (`ctxRepo.FindByConversation` + `ctxRepo.Update`) → `aiResponseRepo.Create` → `producer.PublishEvent`. Mocks (embed da interface `repository.*` + override só dos métodos chamados no caminho; não implementar métodos não exercitados):

- `fakeAIProvider`: implementa `service.AIProvider`; `Name() entity.AIProviderOpenAI`, `IsAvailable() true`, `Complete` grava `lastReq` e devolve `&service.CompletionResponse{Content: "ok", Model: req.Model}`; **registrar** em `factory := service.NewAIProviderFactory(); factory.Register(fake)` (sem registro o `GetForBot` falha antes do `Complete`);
- channel fake: `FindByID` → `&entity.Channel{ID: "ch-1", TenantID: "tenant-1"}`;
- conversation fake: `FindByID` → `&entity.Conversation{ID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1"}`;
- context repo fake: `FindByConversation` → fixture válido `&entity.ConversationContext{ID: "ctx-1", ConversationID: "conv-1", ContextWindow: []entity.ContextMessage{}}` (**nunca** `(nil, nil)` — `conversation_context.go:100–107,233–242` faz `convContext.GetContextMessages()` sem nil-check e entraria em pânico) e `Update` → `nil`;
- AI response repo fake: `Create` → `nil`;
- `testutil.NewMockProducer()` (`pkg/testutil`, já implementa `nats.Publisher`).

Construir `uc := usecase.NewGenerateAIResponseUseCase(factory, nil, aiRespFake, service.NewConversationContextService(ctxRepoFake, nil), nil, testutil.NewMockProducer(), channelFake, conversationFake)`. Input **completo** (`generate_ai_response.go:83–118` exige TenantID/ChannelID/ConversationID e provider resolvível): `&usecase.GenerateAIResponseInput{MessageID: "msg-1", ConversationID: "conv-1", TenantID: "tenant-1", ChannelID: "ch-1", Content: "hi", Bot: bot}` com `bot := &entity.Bot{ID: "bot-1", TenantID: "tenant-1", Status: entity.BotStatusActive, Provider: entity.AIProviderOpenAI, Model: "gpt-4", Channels: []string{"ch-1"}}` (`input.Bot` preenchido dispensa `botRepo`, que fica `nil`). Executar e assertar `err == nil`, `out.Response == "ok"`, `fake.lastReq != nil && fake.lastReq.ConversationID == "conv-1"`.

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/application/usecase/ -run PopulatesConversationID -v`
Expected: FAIL — compila e `fake.lastReq.ConversationID` está vazio (`expected conv-1, got ""`). Task 20 implementa.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, teste e saída. Sem staging/commit.

**Critério de pronto:** teste compila, usa fixtures completos e chega ao `Complete`; vermelho pelo motivo declarado; verde exigido na Task 20.

---

## Fase 3: Implementações e testes (Tasks 16–22)

> **Execution:** non-blocking — level 3 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 7 tasks, one subagent each, dispatched as they become available.

### Task 16: Admin — fallback estático de modelos no detalhe do bot

**Goal:** `providerConfigs` da página de detalhe ganha as entradas dos três dedicados, fechando a compilação do admin (spec §7; critério 10). Sem lógica dinâmica nesta task.

**Depends on:** [3, 9] ? union `AIProvider` (Task 3) e entradas da p?gina de cria??o (Task 9); o typecheck do admin ? ?nico para o projeto e s? fecha verde ap?s as duas p?ginas.

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` (somente `providerConfigs` ~linha 73)

**Verify:** Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false` — Expected: exit 0, sem diagnósticos.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: union `AIProvider` (Task 3) e entradas da Task 9 (typecheck do projeto).
- Produces: fallback estático `providerConfigs[provider]` no detalhe (Task 23 consome).

- [ ] **Step 1: Adicionar as entradas em `providerConfigs`** (o restante de `providerConfigs` inalterado; mesmas entradas da Task 9)

```ts
  openrouter: {
    label: 'OpenRouter',
    models: ['openai/gpt-4o-mini', 'openai/gpt-6.3-astra', 'deepseek/deepseek-v4.1-flash-1214'],
  },
  'opencode-go': {
    label: 'Opencode Go',
    models: ['deepseek-v4.1-flash', 'deepseek-v4-pro', 'glm-5.3'],
  },
  'opencode-zen': {
    label: 'Opencode Zen',
    models: ['deepseek-v4.1-flash-free', 'claude-sonnet-4-6'],
  },
```

- [ ] **Step 2: Verificar**

Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false`
Expected: exit 0, sem diagnósticos.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** as duas páginas compilam com os três fallbacks estáticos; nenhuma lógica dinâmica ainda.

### Task 17: Service — `validateProvider` aceita os provedores dedicados

**Goal:** `validateProvider` aceita `openrouter`, `opencode-go` e `opencode-zen` no create/update de bot (critério 1 da spec).

**Depends on:** [1, 10] ? constantes (Task 1) e testes que definem o comportamento (Task 10).

**Files:**
- Modify: `internal/application/service/bot.go` (`validateProvider`, ~linha 973)

**Verify:** Run: `go test ./internal/application/service/ -run "AcceptsDedicatedProviders" -v` — Expected: PASS; Run: `go test ./internal/application/service/` — Expected: PASS (rejeições de valores inválidos inalteradas).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: constantes da Task 1; testes da Task 10.
- Produces: `validateProvider` aceitando os três novos valores (Tasks 19, 38 e registro da Task 40 dependem do contrato de provider aceito).

- [ ] **Step 1: Ampliar o `case` de `validateProvider`**

```go
case entity.AIProviderOpenAI, entity.AIProviderAnthropic, entity.AIProviderOllama, entity.AIProviderCustom,
	entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen:
```

- [ ] **Step 2: Rodar e verificar**

Run: `go test ./internal/application/service/ -run "AcceptsDedicatedProviders" -v`
Expected: PASS — testes da Task 10 verdes.
Run: `go test ./internal/application/service/`
Expected: PASS — `TestBotService_Create_RejectsUnsupportedProvider`/`TestBotService_Update_UnsupportedProviderRejected` ("" e "garbage") inalterados.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saídas. Sem staging/commit.

**Critério de pronto:** spec critério 1 (validateProvider) — os três providers são aceitos no create/update; rejeições de valores inválidos inalteradas.

### Task 18: openai client — testes do opt-in `ErrorBodyReadLimit`

**Goal:** task de teste (TDD): cobrir `ErrorBodyReadLimit` positivo limitando a leitura do corpo não-200 antes de acumulá-lo e preservando status e bytes parciais em chat/embedding; sem opt-in, comportamento legado `read response: %w`. Só o OpenRouter ativa (decisão 12; R1/R2; spec decisão 3/§3, critérios 7 e 9). A implementação é a Task 25.

**Depends on:** [13] ? campo `ExtraHeaders` no `ClientConfig` (Task 13); mesmo `client_test.go`, cuja escrita anterior ? a Task 7 e precisa estar conclu?da.

**Files:**
- Modify: `internal/adapters/ai/openai/client_test.go`

**Verify:** Run: `go test ./internal/adapters/ai/openai/ -run "InterruptedBody|OversizedBody" -v` — Expected: FAIL na compilação (`unknown field ErrorBodyReadLimit`) (vermelho TDD; Task 25 implementa).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `ClientConfig.ExtraHeaders` (Task 13); padrão httptest do arquivo.
- Produces: 3 testes que a Task 25 deve deixar verdes.

- [ ] **Step 1: Escrever os testes** (em `client_test.go`, padrão httptest do arquivo; não alterar produção)

- `TestClient_NonOK_InterruptedBody` (tabela chat/embedding × limite desligado/ligado): `httptest` devolve 502 com `Content-Length` maior que o trecho escrito. Com `ErrorBodyReadLimit: 0`, exigir prefixo `read response: `, `errors.Is(err, io.ErrUnexpectedEOF)` e ausência de `API error (502)` e do trecho. Com `ErrorBodyReadLimit: 64` e `ExtraHeaders: nil`, escrever trecho menor que 64 e exigir `API error (502): <trecho>`.
- `TestClient_NonOK_OversizedBody` (chat e embedding): `httptest` retorna 429 com corpo texto bem maior que o limite de teste (64 bytes); envolver `resp.Body` via `http.RoundTripper` que delega ao transporte do teste e contabiliza bytes entregues em `Read`, no mesmo goroutine da chamada. Exigir que só 64 bytes sejam lidos e que o erro seja `API error (429): ` seguido dos primeiros 64 bytes; verificar contagem, não apenas a mensagem.
- `TestClient_OK_InterruptedBodyStillReturnsReadError` (chat e embedding, limite positivo): status 200 com `Content-Length` maior que o trecho escrito (trecho abaixo do teto de teste) → exigir prefixo `read response: ` e `errors.Is(err, io.ErrUnexpectedEOF)`.

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/ai/openai/ -run "InterruptedBody|OversizedBody" -v`
Expected: FAIL na compilação (`unknown field ErrorBodyReadLimit`); o fixture legado em não-200 interrompido fixa `read response`, não um novo formato de erro. Task 25 implementa.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, testes e saída. Sem staging/commit.

**Critério de pronto:** os 3 testes escritos; vermelho pelo motivo declarado; verde exigido na Task 25.

### Task 19: Handlers — allowlist e fail-closed escopado em `modelAllowed`

**Goal:** `allowedProviders` += os três novos; fail-closed de catálogo vazio **escopado aos três dedicados** em `modelAllowed` (Ollama mantém o escape hatch de lista vazia — critério 9); guardas existentes (modelo ∈ `Models()`, teto 4096) mantidos (spec §6; critério 8; B1).

**Depends on:** [1, 14] ? constantes (Task 1) e testes que definem o comportamento (Task 14).

**Files:**
- Modify: `internal/api/handlers/ai.go` (`allowedProviders` ~linhas 19–23; godoc do campo `Provider` em `CompletionRequest` ~linha 53; `modelAllowed` ~linhas 98–113)

**Verify:** Run: `go test ./internal/api/handlers/` — Expected: PASS — testes da Task 14 verdes (matriz dos três dedicados + regressão Ollama) e existentes inalterados.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: constantes da Task 1; testes da Task 14.
- Produces: allowlist ampliada + fail-closed de `modelAllowed` para os três dedicados com catálogo vazio (comportamento novo; Ollama/legado inalterados); godoc do campo `Provider` para o Swagger (Tasks 30–32).

- [ ] **Step 1: Ampliar `allowedProviders` e atualizar o godoc**

`allowedProviders` += `string(entity.AIProviderOpenRouter): true,` `string(entity.AIProviderOpenCodeGo): true,` `string(entity.AIProviderOpenCodeZen): true,` (gofmt alinha). Godoc do campo `Provider` em `CompletionRequest`: `// openai, anthropic, ollama, openrouter, opencode-go, opencode-zen`.

- [ ] **Step 2: Recortar `modelAllowed` para os dedicados**

Em `modelAllowed` (~linhas 102–113), quando `len(models) == 0`, devolver `false` **apenas para os três dedicados** — ramo novo antes do `return true` atual:

```go
	// Dedicated providers with a dedicated gateway catalog fail closed: an
	// empty catalog means the fetch failed, and every model must be rejected
	// rather than forwarded unvalidated.
	switch provider.Name() {
	case entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen:
		return false
	}
```

Manter `return true` para os demais providers: o escape hatch de lista vazia é deliberado para Ollama com modelos dinâmicos (`internal/adapters/ai/ollama/provider.go:61-77`) — **não inverter a semântica globalmente**, pois mudaria comportamento de provider existente e violaria o critério 9 da spec. Atualizar o godoc de `modelAllowed` para documentar o recorte (dedicados: catálogo vazio = fail-closed; legado: skip do check). `maxCompletionTokens` inalterado.

- [ ] **Step 3: Rodar e verificar**

Run: `go test ./internal/api/handlers/`
Expected: PASS — matriz dos três dedicados (válido/desconhecido/catálogo vazio) e regressão Ollama verdes; `TestComplete_CapsMaxTokens`, `TestComplete_RejectsDisallowedProvider`, `TestComplete_RejectsUnknownModel`, `TestComplete_AllowsValidRequest` inalterados.

- [ ] **Step 4: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** spec critério 8 — `/ai/complete` aceita os três com modelo válido, rejeita fora do catálogo **e com catálogo vazio (fail-closed escopado aos três dedicados)**; Ollama/legado com lista vazia seguem aceitando modelos (regressão inalterada, critério 9).

### Task 20: Usecase — `ConversationID` propagado em `GenerateAIResponseUseCase.Execute`

**Goal:** `GenerateAIResponseUseCase.Execute` preenche `ConversationID: input.ConversationID` no `completionReq` (spec §2; critério 2; B4).

**Depends on:** [15] ? teste que define o comportamento (Task 15).

**Files:**
- Modify: `internal/application/usecase/generate_ai_response.go` (`completionReq` ~linhas 158–163)

**Verify:** Run: `go test ./internal/application/usecase/` — Expected: PASS — teste da Task 15 verde; suíte existente verde sem alteração de asserção.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `service.CompletionRequest.ConversationID` (Task 8); `GenerateAIResponseInput.ConversationID` (existente); teste da Task 15.
- Produces: propagação de `ConversationID` no caminho `/ai/generate-response`.

- [ ] **Step 1: Implementar**

`GenerateAIResponseUseCase.Execute`: adicionar `ConversationID: input.ConversationID,` ao `completionReq` (~linha 158). Nada mais muda.

- [ ] **Step 2: Rodar e verificar**

Run: `go test ./internal/application/usecase/`
Expected: PASS — teste da Task 15 verde; suíte existente verde.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** spec §2 + critério 2 (call site usecase; B4) — `Execute` chega ao `Complete` com fixtures completos e provider fake registrado; `ConversationID` propagado igual ao input.

### Task 21: OpenRouter — testes do provider

**Goal:** task de teste (TDD): escrever `provider_test.go` com o contrato do adapter OpenRouter (chave efetiva normalizada para envio/redação, atribuição via `ExtraHeaders`, catálogo, erro sanitizado, Complete/Embed/Classify/Sentiment). A implementação é a Task 34 (spec §3; critérios 5, 6, 7).

**Depends on:** [1, 11] ? constante `entity.AIProviderOpenRouter` (Task 1) e `upstreamerr` tipado/constantes usadas nas asser??es (Task 11).

**Files:**
- Create: `internal/adapters/ai/openrouter/provider_test.go`

**Verify:** Run: `go test ./internal/adapters/ai/openrouter/ -v` — Expected: FAIL — package indefinido (vermelho TDD; Task 34 cria `provider.go`).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: constantes da Task 1; tipos/constantes de `upstreamerr` (Task 11); contrato `ProviderConfig`/`NewProvider` descrito na Task 34.
- Produces: suíte que a Task 34 deve deixar verde.

- [ ] **Step 1: Escrever os testes** (`provider_test.go`, httptest com `baseURL: srv.URL`; servidor captura headers e corpo; rotas `/chat/completions`, `/embeddings`, `/models`; não alterar produção)

- `TestNewProvider_Defaults`: sem `DefaultModel` → `DefaultModel() == "openai/gpt-4o-mini"`; `Name() == entity.AIProviderOpenRouter`; `IsAvailable()` true com key, false sem; **`APIKey` só com espaços/tabs (`" \t "`) → `IsAvailable()` false (chave efetiva vazia — B5-1/R6-4; NÃO usar `"sk \t "`, que normaliza para `"sk"`)**.
- `TestOpenRouterProvider_AttributionHeadersWhenConfigured`: `SiteURL`/`AppTitle` preenchidos → request de Complete carrega `HTTP-Referer`/`X-Title`.
- `TestOpenRouterProvider_AttributionHeadersAbsentWhenNotSet`: ambos vazios → headers ausentes (e `ExtraHeaders` nil no client).
- `TestOpenRouterProvider_RedactsEchoedEffectiveKey` (B5-1): `ProviderConfig{APIKey: "sk-or-secret \t ", baseURL: srv.URL}`; o handler captura `r.Header.Get("Authorization")` e responde 401 ecoando a chave recebida no corpo (ex.: `{"error":{"code":401,"message":"bad key sk-or-secret"}}`, montado a partir do header recebido sem o prefixo `Bearer`); exigir que o header recebido seja `Bearer sk-or-secret` (valor efetivo sem o whitespace final) e que o erro de `Complete` satisfaça `errors.As` para `*upstreamerr.UpstreamError`, com diagnóstico contendo `API error (401)` e `[redacted]` e **sem** conter `sk-or-secret`.
- `TestOpenRouterProvider_Complete_MapsResponseAndDefaults`: `req` sem model/max_tokens/temperature → corpo enviado tem model=default, `max_tokens: 1024`, `temperature: 0.7`, system prompt como primeira mensagem; resposta mapeada (content/model/usage/finish_reason).
- `TestOpenRouterProvider_Complete_SanitizesUpstreamError`: servidor 402 com corpo `{"error":{"code":402,"message":"credits exhausted for key sk-or-secret"}}` → erro de `Complete` satisfaz `errors.As` para `interface{ SanitizedUpstreamDiagnostic() string }`; diagnóstico contém `API error (402)` e `[redacted]`, não contém `sk-or-secret`.
- `TestOpenRouterProvider_InterruptedBodyKeepsStatusAndRedacts` (chat e embedding, `SiteURL`/`AppTitle` vazios): servidor responde não-200 (402/401) com `Content-Length` maior que o trecho parcial escrito, que contém a key e é menor que o limite → erro satisfaz `errors.As` para o diagnóstico; contém `API error (<status>)`, `[redacted]` e o trecho parcial sanitizado, e **não** contém a key. Prova o opt-in sem atribuição e `Wrap` recuperando status/corpo parcial.
- `TestOpenRouterProvider_OversizedBodyKeepsStatusAndRedacts`: servidor devolve 429 e corpo texto maior que `upstreamerr.MaxErrorBodyBytes`, com a key perto do início → erro tipado com status 429, `[redacted]`, sem a key e `utf8.RuneCountInString(err.Body) == upstreamerr.MaxDiagnosticRunes` (`errors.As` para `*upstreamerr.UpstreamError`). A Task 25 verifica a quantidade de bytes efetivamente lidos.
- `TestOpenRouterProvider_ModelsFromCatalog`: `/models` devolve `{"data":[{"id":"openai/gpt-4o-mini"},{"id":"deepseek/deepseek-v4.1-flash-1214"}]}` → `Models()` == os dois ids (fetch no registro bem-sucedido).
- `TestOpenRouterProvider_CatalogFailureKeepsProviderUsable`: `/models` → 500 → construção não panic; `Models()` vazio; `IsAvailable()` true.
- `TestOpenRouterProvider_Embed_Delegates`: `/embeddings` 200 → embedding mapeado; 401 com key no corpo → erro sanitizado (`errors.As`).
- `TestOpenRouterProvider_ClassifyIntent_AnalyzeSentiment`: respostas JSON parseadas (intent/confidence; sentiment/score); corpo inválido → fallbacks do adapter OpenAI (unknown/neutral).
- `var _ service.AIProvider = (*Provider)(nil)`.

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/ai/openrouter/ -v`
Expected: FAIL — package indefinido (vermelho TDD; Task 34 implementa).

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, testes e saída. Sem staging/commit.

**Critério de pronto:** suíte escrita com o fixture de chave vazia `" \t "` (R6-4); vermelho pelo motivo declarado; verde exigido na Task 34.

### Task 22: Opencode — testes do client dedicado

**Goal:** task de teste (TDD): escrever `client_test.go` do client HTTP dedicado do Opencode (`POST /chat/completions` com sessão, UA, chave efetiva, timeout, envelope de erro com tipo, leitura limitada e redação; spec §4; critérios 3, 7). A implementação é a Task 28.

**Depends on:** [11] ? `upstreamerr.New`/`MaxErrorBodyBytes`/`MaxDiagnosticRunes` usados nas asser??es (Task 11).

**Files:**
- Create: `internal/adapters/ai/opencode/client_test.go`

**Verify:** Run: `go test ./internal/adapters/ai/opencode/ -v` — Expected: FAIL — package indefinido (vermelho TDD; Task 28 cria `client.go`).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `upstreamerr` (Task 11); contrato `newClient`/`chat`/`defaultTimeout`/`userAgent` descrito na Task 28.
- Produces: suíte que a Task 28 deve deixar verde.

- [ ] **Step 1: Escrever os testes** (`client_test.go`, httptest; package `opencode`; não alterar produção)

- `TestClient_Chat_SendsAuthUAAndSession`: headers `Authorization: Bearer sk-oc-test`, `User-Agent: linktor/1.0`; com `sessionID: "conv-1"` → `x-opencode-session: conv-1`; com `""` → header ausente.
- `TestClient_Chat_NormalizesEffectiveKeyAndRedactsEcho` (B5-1): `newClient(srv.URL, "sk-oc-secret \t ", 0)`; o handler captura `r.Header.Get("Authorization")` e responde 401 cujo envelope ecoa a chave recebida (ex.: `{"type":"error","error":{"type":"AuthError","message":"invalid key sk-oc-secret"}}`, montada a partir do header recebido sem `Bearer`); exigir que o header recebido seja `Bearer sk-oc-secret` (chave efetiva sem whitespace final) e que o erro de `chat` contenha `API error (401)`, `AuthError`, `[redacted]` e **não** contenha `sk-oc-secret`.
- `TestClient_Chat_ParsesErrorEnvelope`: tabela 403 `{"type":"error","error":{"type":"EntitlementError","message":"OpenCode Go subscription required."}}` e 400 `{"type":"error","error":{"type":"MissingSessionID","message":"Request is missing x-opencode-session and cannot be routed efficiently."}}` → erro satisfaz `errors.As` para `interface{ SanitizedUpstreamDiagnostic() string }`; diagnóstico contém `API error (403)`/`API error (400)`, o **tipo** (`EntitlementError`/`MissingSessionID`) e a mensagem do envelope.
- `TestClient_Chat_RedactsKeyInErrorBody`: corpo/mensagem do envelope com a key → diagnóstico contém `[redacted]`, não contém a key.
- `TestClient_Chat_FallsBackToRawBody`: 500 com corpo não-JSON → diagnóstico contém o corpo bruto (truncado).
- `TestClient_Chat_InterruptedBodyKeepsStatusAndRedacts`: servidor responde 403 anunciando `Content-Length` maior que o corpo parcial escrito (conexão encerrada no meio), com a key no trecho parcial → diagnóstico contém `API error (403)`, `[redacted]` e o trecho parcial, e não contém a key (leitura best-effort).
- `TestClient_Chat_OversizedBodyLimitsReadAndRedacts`: `httptest` responde 429 com texto maior que `upstreamerr.MaxErrorBodyBytes`, com a key no início. Envolver `resp.Body` no transporte do teste para contar os bytes devolvidos por `Read` (mesma técnica da Task 18); exigir exatamente `MaxErrorBodyBytes` lidos, `errors.As` para `*upstreamerr.UpstreamError` com `StatusCode == 429`, corpo com `[redacted]`, sem a key e com `MaxDiagnosticRunes` runas.
- `TestClient_TimeoutDefaultAndConfigurable`: `newClient(srv.URL, "sk", 0).httpClient.Timeout == 60*time.Second`; `newClient(srv.URL, "sk", 20*time.Millisecond)` contra httptest cujo handler de `/chat/completions` dorme (ex.: 100ms) → `chat` devolve erro de timeout.

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/ai/opencode/ -v`
Expected: FAIL — package indefinido (vermelho TDD; Task 28 implementa).

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, testes e saída. Sem staging/commit.

**Critério de pronto:** suíte escrita; vermelho pelo motivo declarado; verde exigido na Task 28.

---

## Fase 4: UI, pins, client Opencode e Swagger (Tasks 23–32)

> **Execution:** non-blocking — level 4 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 10 tasks, one subagent each, dispatched as they become available.

### Task 23: Admin detalhe — catálogo do dedicado, modelo salvo e preservação após save (B5-2/R6-3)

**Goal:** na página de detalhe (`bots/[id]/page.tsx`), carregar o catálogo do provider dedicado ativo na abertura e na troca de provider, preservar o modelo salvo (mesmo fora do fallback/catálogo), permitir editar o modelo sem trocar de provider e **preservar o catálogo carregado quando um save não troca o provider** — inclusive quando um PUT de configuração troca a referência do objeto `bot` (B5-2 + R6-3) (spec §7; critério 10; R3).

**Depends on:** [16] ? `providerConfigs` fallback est?tico (Task 16).

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/[id]/page.tsx` (`providerConfigs` já atualizado na Task 16; `canSaveModel` ~linhas 314–316; `resetModelDraft` ~linhas 325–331; fetch/estado ~linhas 250–261 e 482; `useEffect` de carga na abertura + `onValueChange` ~linhas 657–662; `disabled` e options do model select ~linhas 677–690; import `useEffect`)

**Verify:** Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false` — Expected: exit 0, sem diagnósticos.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `GET /api/v1/ai/providers/:provider/models` (handler `AIHandler.GetModels` responde `{success, data: {provider, models: string[]}}`); `providerConfigs` (Task 16); estado existente `customModels`/`modelsRequestRef`/`invalidateCustomModels` (linhas 250–261).
- Produces: nenhum exportado (apenas comportamento da página).

- [ ] **Step 1: Const, fetch e carregamento do catálogo vinculado a `bot.id` + provider efetivo**

- Importar `useEffect` de `react` e definir a const de módulo `const DYNAMIC_MODEL_PROVIDERS: AIProvider[] = ['openrouter', 'opencode-go', 'opencode-zen']`.
- Adicionar, junto de `modelsRequestRef` (~linha 253), `const loadedCatalogKeyRef = useRef<string | null>(null)`.
- Fetch próprio da página (não existe `formData` aqui), com guarda por request id; em erro ou lista vazia mantém `null` (fallback estático) **ou o catálogo já carregado** quando a chave não mudou:

```ts
const fetchDynamicModels = async (provider: AIProvider, catalogKey: string) => {
  const requestId = ++modelsRequestRef.current
  if (loadedCatalogKeyRef.current !== catalogKey) {
    // Clear the catalog only when it belongs to another bot or provider; a
    // save that changes the bot object keeps this key.
    loadedCatalogKeyRef.current = catalogKey
    setCustomModels(null)
  }
  setModelsLoading(true)
  try {
    const data = await api.get<{ models: string[] }>(`/ai/providers/${provider}/models`)
    if (requestId !== modelsRequestRef.current) return
    const models = data.models ?? []
    if (models.length > 0) setCustomModels(models)
  } catch {
    // keep the loaded catalog or the static fallback
  } finally {
    if (requestId === modelsRequestRef.current) setModelsLoading(false)
  }
}
```

- **Carregar o catálogo do provider dedicado ativo na abertura e na troca de provider, ligado à identidade do bot carregado e ao provider efetivo** (não ao objeto `bot` inteiro). Manter `const botId = params.id as string` e seus usos na query e nas mutations. Inserir o `useEffect` após a query de `bot`, o cálculo de `activeProvider` e a definição de `fetchDynamicModels`, antes dos early returns. O efeito depende de `loadedBotId` (`bot?.id`) e `activeProvider`: se apenas a referência de `bot` mudar após o save, ele **não** refaz a carga nem limpa o catálogo. O fetch só limpa `customModels` quando a chave `loadedBotId:provider` muda; se um GET já em andamento falhar para a mesma chave, mantém o catálogo carregado.

```ts
const loadedBotId = bot?.id
useEffect(() => {
  if (!loadedBotId || !DYNAMIC_MODEL_PROVIDERS.includes(activeProvider)) return
  void fetchDynamicModels(activeProvider, `${loadedBotId}:${activeProvider}`)
}, [loadedBotId, activeProvider])
```

O fetch em segundo plano não altera `selectedModel`; com `selectedModel` nulo, `activeModel` continua sendo `bot.model` (modelo salvo preservado). No `onValueChange` do provider (~linha 657), manter `setSelectedProvider`, `setSelectedModel(null)`, `invalidateCustomModels()` e `setHasChanges(true)`; a troca de provider muda `activeProvider` e dispara o efeito; `invalidateCustomModels()` incrementa o request id, descartando respostas pendentes do provider anterior. Não duplicar a chamada de fetch dentro do `onValueChange`.

- [ ] **Step 2: Opções do modelo, `canSaveModel` e select editável**

Antes de `canSaveModel`, computar as opções selecionáveis para o select não-custom (~linha 686). Incluir o salvo fora da lista só para o provider dedicado persistido:

```ts
const isDynamicProvider = DYNAMIC_MODEL_PROVIDERS.includes(activeProvider)
const fallbackModelOptions = providerConfigs[activeProvider]?.models ?? []
const dynamicModelOptions =
  isDynamicProvider && customModels?.length
    ? customModels
    : fallbackModelOptions
const modelOptions =
  isDynamicProvider && bot && activeProvider === bot.provider &&
    bot.model && !dynamicModelOptions.includes(bot.model)
    ? [bot.model, ...dynamicModelOptions]
    : dynamicModelOptions
const invalidDynamicModel =
  isDynamicProvider && !modelsLoading && !modelOptions.includes(activeModel)
```

`canSaveModel` (~linhas 314–316): manter os ramos custom e legado; para os dedicados, exigir que o GET tenha concluído e o modelo pertença a `modelOptions`, incluindo apenas a exceção do modelo salvo acima. O botão e `handleSave` já usam `canSaveModel`:

```ts
const canSaveModel = activeProvider === 'custom'
  ? Boolean(activeCustomModel.trim()) && customUrlValid
  : isDynamicProvider
    ? !modelsLoading && !invalidDynamicModel
    : activeProvider === bot?.provider || providerConfigs[activeProvider].models.includes(activeModel)
```

Model select (~linhas 677–690): trocar `disabled={activeProvider === bot.provider}` por `disabled={activeProvider === bot.provider && !isDynamicProvider}`. Renderizar `modelOptions` e, se `invalidDynamicModel && activeModel`, incluir `activeModel` como `SelectItem disabled`, com `aria-invalid={invalidDynamicModel}` no trigger. Assim uma escolha pendente que ficou inválida não some do dropdown nem pode ser salva.

- [ ] **Step 3: Preservar o catálogo em save sem troca de provider (B5-2/R6-3)**

Em `resetModelDraft` (~linhas 325–331), não invalidar o catálogo quando o provider efetivo não mudou e é um provider dinâmico; manter a invalidação para o fluxo custom e para troca de provider:

```ts
const resetModelDraft = () => {
  // Keep the loaded dynamic catalog when the provider did not change: a save
  // with no effective changes produces no bot PUT, and a save that changes
  // config returns a new bot object. In both cases the catalog load effect
  // (keyed by bot id + provider) does not run again, so clearing customModels
  // here would drop the dropdown to the static fallback.
  const providerChanged = activeProvider !== bot?.provider
  setSelectedProvider(null)
  setSelectedModel(null)
  setCustomToken('')
  setCustomTokenless(false)
  if (providerChanged || !DYNAMIC_MODEL_PROVIDERS.includes(activeProvider)) {
    invalidateCustomModels()
  }
}
```

Justificativa (decisão 15): trocar o modelo e voltar ao salvo habilita o botão mas gera mutation com `botPayload`/`configPayload` vazios (sem PUT); sem esta guarda, o `onSuccess` limpava `customModels`, o efeito não refaria o GET (mesma chave `loadedBotId:provider`) e o formulário ficaria só com o fallback. O mesmo vale para um PUT de configuração real no mesmo provider: `bot` muda de referência no refetch, mas o efeito não reexecuta nem limpa o catálogo, e a guarda mantém `customModels` no lugar de cair no fallback (R6-3). Quando o provider realmente muda, a invalidação continua e o efeito refaz o GET para o novo provider (o request id descarta respostas obsoletas).

- [ ] **Step 4: Verificar (typecheck)**

Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false`
Expected: exit 0, sem diagnósticos.

- [ ] **Step 5: Entregar (sem commit)**

Relatar caminho, diff e saída do typecheck. A verificação manual está no **Gate final de UI** (itens 2–9), executado pelo controlador após as tarefas de UI e de registro; não é pré-condição deste commit. Sem staging/commit.

**Critério de pronto:** spec critério 10 (detalhe) + R3 + B5-2 + R6-3 — o catálogo do provider dedicado ativo é carregado na abertura e na troca, ligado a `bot.id` + provider efetivo; o modelo salvo é preservado e editável sem trocar de provider; a escolha explícita durante a carga é validada antes do envio; o catálogo carregado não é limpo quando o provider não muda (inclusive após PUT de configuração no mesmo provider); typecheck limpo; roteiro do Gate final de UI (incluindo os casos B5-2 e R6-3) sem defeito.

### Task 24: Admin criação — dropdown dinâmico e regras de seleção/envio

**Goal:** no formulário de criação (`bots/page.tsx`), os três dedicados usam `GET /ai/providers/:provider/models` com fallback estático e as regras comuns de seleção durante a carga: escolha do fallback permitida durante o GET, envio bloqueado enquanto pendente/inválida, resposta nunca troca a escolha silenciosamente (spec §7; critério 10; R3 da rodada r4).

**Depends on:** [9, 16] ? `providerConfigs` fallback na cria??o (Task 9) e entradas do detalhe (Task 16); o typecheck do admin ? ?nico para o projeto e s? fecha verde com as duas p?ginas.

**Files:**
- Modify: `web/admin/src/app/(dashboard)/bots/page.tsx` (`providerConfigs` já atualizado na Task 9; estado `customModels`/`modelsRequestRef`/`invalidateCustomModels` ~linhas 254–264; `handleSubmit` e `availableModels` ~linhas 354–371; selects ~linhas 425–470; botão de envio ~linha 537)

**Verify:** Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false` — Expected: exit 0, sem diagnósticos.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: endpoint existente `GET /api/v1/ai/providers/:provider/models` (handler `AIHandler.GetModels`; responde `{success, data: {provider, models: string[]}}` — `api.get` já desembrulha `data`); `providerConfigs` (Task 9).
- Produces: `DYNAMIC_MODEL_PROVIDERS` local e `fetchDynamicModels` no componente de criação (não exportados).

- [ ] **Step 1: Const, fetch e gatilho no provider**

Const de módulo junto de `providerConfigs`: `const DYNAMIC_MODEL_PROVIDERS: AIProvider[] = ['openrouter', 'opencode-go', 'opencode-zen']`.

**Regra comum (criação e detalhe):** usar o fallback durante a carga e permitir selecionar nele, mas bloquear envio enquanto o GET dedicado estiver pendente. O GET nunca muda o valor selecionado (nem o default). Ao responder, validar contra o catálogo não vazio ou, em erro/lista vazia, contra o fallback. Se inválido, manter o valor visível como opção desabilitada, marcar o trigger com `aria-invalid` e manter o envio bloqueado até o usuário escolher um modelo válido. Só no detalhe, o modelo salvo do mesmo provider continua válido e selecionável, mesmo ausente do catálogo.

Reusar o estado e a mecânica do fluxo custom existente (`customModels`, `modelsRequestRef`, `invalidateCustomModels`) para os providers dinâmicos (atualizar o comentário do estado: "modelos descobertos: endpoint custom ou catálogo do provider dinâmico"). Fetch (guard de request id existente; erro ou lista vazia → manter o fallback estático: `customModels` permanece vazio — `[]` em `bots/page.tsx`, `null` em `bots/[id]/page.tsx`; a lógica `customModels?.length ? ... : ...` cobre os dois):

```ts
const fetchDynamicModels = async (provider: AIProvider) => {
  const requestId = ++modelsRequestRef.current
  setModelsLoading(true)
  try {
    const data = await api.get<{ models: string[] }>(`/ai/providers/${provider}/models`)
    if (requestId !== modelsRequestRef.current) return
    const models = data.models ?? []
    if (models.length === 0) return // static fallback stays in place
    setCustomModels(models)
  } catch {
    // keep the static fallback
  } finally {
    if (requestId === modelsRequestRef.current) setModelsLoading(false)
  }
}
```

No `onValueChange` do provider (~linha 429): após `invalidateCustomModels()` e o `setFormData` existente, disparar `fetchDynamicModels(value)` quando `DYNAMIC_MODEL_PROVIDERS.includes(value)`.

- [ ] **Step 2: Validação, envio e select**

Calcular antes de `handleSubmit`: `isDynamicProvider = DYNAMIC_MODEL_PROVIDERS.includes(formData.provider)`; `availableModels = isDynamicProvider && customModels.length ? customModels : (providerConfigs[formData.provider]?.models ?? [])`; `invalidDynamicModel = isDynamicProvider && !modelsLoading && !availableModels.includes(formData.model)`. No select não-custom, renderizar `availableModels` e, se `invalidDynamicModel && formData.model`, incluir o valor atual como `SelectItem disabled`, com `aria-invalid={invalidDynamicModel}` no trigger. Tanto no botão de envio quanto no `handleSubmit`, barrar `isDynamicProvider && (modelsLoading || invalidDynamicModel)` antes da mutation (inclusive envio por Enter). Fluxo custom (campos URL/token, "Ver modelos") **inalterado**.

- [ ] **Step 3: Verificar (typecheck)**

Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false`
Expected: exit 0, sem diagnósticos.

- [ ] **Step 4: Entregar (sem commit)**

Relatar caminho, diff e saída do typecheck. A verificação manual está no **Gate final de UI** (item 1), executado pelo controlador após as tarefas de UI e de registro; não é pré-condição deste commit. Sem staging/commit.

**Critério de pronto:** spec critério 10 (criação) + R3 — dropdown dinâmico + fallback na criação; escolha explícita preservada e validada ao concluir a carga; envio bloqueado em carga/inválido; typecheck limpo; roteiro do Gate final de UI (criação) sem defeito.

### Task 25: openai client — opt-in de leitura limitada em não-200

**Goal:** `ErrorBodyReadLimit` positivo limita a leitura do corpo não-200 antes de acumulá-lo e preserva status e bytes parciais em chat/embedding; sem opt-in, nenhum comportamento muda (`read response: %w` legado). Só o OpenRouter ativa (decisão 12; R1/R2; spec decisão 3/§3, critérios 7 e 9).

**Depends on:** [18] ? testes que definem o comportamento (Task 18).

**Files:**
- Modify: `internal/adapters/ai/openai/client.go` (`ClientConfig` ~linhas 36–45; struct `Client` ~linhas 25–33; `NewClient` ~linhas 48–80; leitura do corpo em `CreateChatCompletion` ~linhas 200–211 e `CreateEmbedding` ~linhas 254–265)

**Verify:** Run: `go test ./internal/adapters/ai/openai/ -v` — Expected: PASS — testes da Task 18 verdes e **todos** os existentes verdes sem alteração de asserção (critério 9).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `ClientConfig.ExtraHeaders` (Task 13); testes da Task 18.
- Produces: campo `ErrorBodyReadLimit int64` em `openai.ClientConfig` (Task 34 consome). Com limite positivo, o erro não-200 preserva `API error (<status>): <body>` mesmo se a leitura falhar; zero ou negativo mantém o comportamento de leitura legado. As duas opções (`ExtraHeaders`, `ErrorBodyReadLimit`) são independentes.

- [ ] **Step 1: Adicionar o campo em `ClientConfig`**

```go
	// ErrorBodyReadLimit, when positive, caps non-200 response body reads
	// and keeps partial bytes on read errors. A non-positive value preserves
	// legacy reads. It does not affect successful or custom responses.
	ErrorBodyReadLimit int64
```

- [ ] **Step 2: Armazenar no `Client` e substituir a leitura nas duas rotas**

`Client` ganha `errorBodyReadLimit int64`; `NewClient` armazena o campo de config. Em `CreateChatCompletion` (~200–210) e `CreateEmbedding` (~254–264), substituir o `io.ReadAll` + erro de leitura por uma chamada ao mesmo helper privado após `defer resp.Body.Close()`, preservando o parse existente (erro `API error (<status>): ...` ou JSON de sucesso):

```go
func (c *Client) readResponseBody(resp *http.Response) ([]byte, error) {
	if resp.StatusCode != http.StatusOK && c.errorBodyReadLimit > 0 {
		// Preserve the status and available body even if the read fails.
		body, _ := io.ReadAll(io.LimitReader(resp.Body, c.errorBodyReadLimit))
		return body, nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	return body, nil
}
```

O caminho `postCustom` não chama o helper. Sem opt-in, inclusive em não-200, retorna-se o mesmo erro de leitura com `%w`; com opt-in, o parse de não-200 segue usando o envelope se válido, senão os bytes capturados. Nenhum consumidor legado ativa o campo (só o OpenRouter na Task 34, mesmo sem atribuição).

- [ ] **Step 3: Rodar e verificar**

Run: `go test ./internal/adapters/ai/openai/ -v`
Expected: PASS — testes da Task 18 verdes e todos os existentes verdes sem alteração de asserção (critério 9).

- [ ] **Step 4: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** spec decisão 3/§3 + critérios 7 e 9 — só com opt-in, não-200 tem limite antes da leitura e preserva status/corpo parcial; sem opt-in o erro legado `read response: %w` permanece; 200, `postCustom` e requests intactos.

### Task 26: Handlers — pin de `GetModels` para os três dedicados

**Goal:** fixar o contrato existente de `GET /ai/providers/:provider/models` para os três providers dedicados (seção Testes da spec), sem alterar código de produção.

**Depends on:** [19] ? allowlist/fail-closed implementados (Task 19); mesmo `ai_test.go`, cuja escrita anterior ? a Task 14 e precisa estar conclu?da.

**Files:**
- Modify: `internal/api/handlers/ai_test.go`

**Verify:** Run: `go test ./internal/api/handlers/ -run TestGetModels_RespondsForDedicatedProvider -v` — Expected: PASS — pin de comportamento existente (o handler não muda); sem falha inicial porque não há implementação nova.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `AIHandler.GetModels` existente; `fakeAIProvider`/`newAITestHandler` existentes; constantes da Task 1.
- Produces: pin de regressão (nenhuma mudança de produção).

- [ ] **Step 1: Adicionar o teste de pin** (em `ai_test.go`)

- `TestGetModels_RespondsForDedicatedProvider`: tabela sobre os três dedicados; registra `fakeAIProvider{name: p, models: []string{"m-1"}}` via `newAITestHandler`; contexto gin com a param `provider` (`gin.SetMode(gin.TestMode)`, `w := httptest.NewRecorder()`, `c, _ := gin.CreateTestContext(w)`, `c.Params = gin.Params{{Key: "provider", Value: string(p)}}`); chamar `h.GetModels(c)` → 200 e o corpo JSON traz `models` igual a `[]string{"m-1"}` (formato `{success, data: {provider, models}}`).

- [ ] **Step 2: Rodar e verificar**

Run: `go test ./internal/api/handlers/ -run TestGetModels_RespondsForDedicatedProvider -v`
Expected: PASS — pin de comportamento existente (o handler não muda); sem falha inicial porque não há implementação nova.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, teste e saída. Sem staging/commit.

**Critério de pronto:** `GetModels` respondendo para os três dedicados fica pinado em teste (spec seção Testes); nenhum arquivo de produção alterado.

### Task 27: Service — teste de `ConversationID` em `processAIMessage`

**Goal:** task de teste (TDD): cobrir `processAIMessage` preenchendo `ConversationID` com `conversation.ID` (spec §2; critério 2). A implementação é a Task 33.

**Depends on:** [8, 17] ? campo `CompletionRequest.ConversationID` (Task 8) e serializa??o do mesmo `bot_test.go`/`bot.go` (Task 17; escrita anterior do teste na Task 10).

**Files:**
- Modify: `internal/application/service/bot_test.go`

**Verify:** Run: `go test ./internal/application/service/ -run TestProcessAIMessage_PopulatesConversationID -v` — Expected: FAIL — compila (campo existe pela Task 8), mas `mock.lastReq.ConversationID` está vazio (`expected ConversationID conv-uuid-1, got ""`). (Vermelho TDD; Task 33 implementa.)

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `service.CompletionRequest.ConversationID` (Task 8); `MockBotRepository`, `NewAIProviderFactory`, `mockAIProvider`, `newTestBotService` existentes.
- Produces: teste que a Task 33 deve deixar verde; `mockAIProvider.lastReq` e `newTestBotService` ajustados (consumidos pela Task 36).

- [ ] **Step 1: Ajustar helpers e escrever o teste** (em `bot_test.go`; não alterar produção)

Estender `mockAIProvider` com `lastReq *CompletionRequest` (preenchido em `Complete`). Corrigir o helper `newTestBotService` (bot_test.go:304–310) para não passar `contextService=nil`: construir um `ConversationContextService` real sobre o mock `newMockConversationContextRepository()` (definido em `conversation_context_test.go`, que responde `AppError` NotFound e implementa `Create`/`Update`/`FindByConversation` — o `MockConversationContextRepository` de `bot_test.go` devolve erro comum e não é reconhecido por `errors.IsNotFound`):

```go
func newTestBotService(botRepo *MockBotRepository, channelRepo *testutil.MockChannelRepository, aiFactory *AIProviderFactory) *BotServiceImpl {
	if channelRepo == nil {
		channelRepo = testutil.NewMockChannelRepository()
	}
	contextRepo := newMockConversationContextRepository()
	return NewBotService(botRepo, channelRepo, contextRepo, NewConversationContextService(contextRepo, nil), aiFactory, nil)
}
```

Novo teste com fixture válido (`AddUserMessage` cria e persiste o contexto; `processAIMessage` usa o contexto antes da inferência):

```go
func TestProcessAIMessage_PopulatesConversationID(t *testing.T) {
	ctx := context.Background()
	botRepo := NewMockBotRepository()
	factory := NewAIProviderFactory()
	mock := &mockAIProvider{name: entity.AIProviderOpenAI, available: true}
	factory.Register(mock)
	svc := newTestBotService(botRepo, nil, factory)

	if err := svc.contextService.AddUserMessage(ctx, "conv-uuid-1", "hi", "msg-1"); err != nil {
		t.Fatalf("seed context: %v", err)
	}
	bot := entity.NewBot("tenant-1", "Bot", entity.BotTypeAI, entity.AIProviderOpenAI, "gpt-4")
	bot.ID = "bot-1"
	botRepo.Bots["bot-1"] = bot
	_, err := svc.processAIMessage(ctx,
		&entity.Message{Content: "hi"},
		&entity.Conversation{ID: "conv-uuid-1"},
		bot, &entity.ConversationContext{})
	if err != nil {
		t.Fatalf("processAIMessage: %v", err)
	}
	if mock.lastReq == nil || mock.lastReq.ConversationID != "conv-uuid-1" {
		t.Fatalf("expected ConversationID conv-uuid-1, got %+v", mock.lastReq)
	}
}
```

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/application/service/ -run TestProcessAIMessage_PopulatesConversationID -v`
Expected: FAIL — compila e `mock.lastReq.ConversationID` está vazio (`expected ConversationID conv-uuid-1, got ""`). Task 33 implementa.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, teste e saída. Sem staging/commit.

**Critério de pronto:** teste compila, usa contexto real com fixture válido e chega ao `Complete`; vermelho pelo motivo declarado; verde exigido na Task 33.

### Task 28: Opencode — client HTTP dedicado

**Goal:** client dedicado do Opencode (`client.go`): `POST {base}/chat/completions` com sessão `x-opencode-session`, UA `linktor/1.0`, `Authorization` com chave efetiva normalizada (B5-1), timeout configurável com default 60s, sem rate limiter, envelope de erro próprio com tipo retido, leitura não-200 limitada a 8 KiB e best-effort, diagnóstico sanitizado com redação da chave efetiva (spec §4; critérios 3, 7).

**Depends on:** [11, 22] ? `upstreamerr.New`/`MaxErrorBodyBytes` (Task 11) e testes que definem o contrato (Task 22).

**Files:**
- Create: `internal/adapters/ai/opencode/client.go`

**Verify:** Run: `go test ./internal/adapters/ai/opencode/ -v` — Expected: PASS — testes da Task 22.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `upstreamerr.New`, `upstreamerr.MaxErrorBodyBytes` (Task 11); `egress.NormalizeAPIKey` (existente); biblioteca padrão (`net/http`, `encoding/json`, `io`, `time`, `context`, `fmt`).
- Produces (Task 35/37 consomem; mesmo package):

```go
const (
	userAgent      = "linktor/1.0"
	defaultTimeout = 60 * time.Second
)

// newClient returns a dedicated Opencode HTTP client. apiKey is normalized
// with egress.NormalizeAPIKey (trim trailing spaces/tabs) so the effective
// Authorization value is used both on the wire and for diagnostic redaction.
// timeout <= 0 uses defaultTimeout.
func newClient(baseURL, apiKey string, timeout time.Duration) *client

// chat posts to {baseURL}/chat/completions with Content-Type, Authorization:
// Bearer <effective key>, User-Agent linktor/1.0, and x-opencode-session only
// when sessionID is non-empty. Non-200 responses are read up to
// upstreamerr.MaxErrorBodyBytes (best-effort) and returned as a sanitized
// *upstreamerr.UpstreamError retaining the envelope error.type when present.
func (c *client) chat(ctx context.Context, req *chatRequest, sessionID string) (*chatResponse, error)
```

- [ ] **Step 1: Implementar `client.go`** (~180 linhas)

`client.go` (não exportado): `client` com `httpClient` (timeout de `timeout`; `<= 0` → `defaultTimeout` 60s), `baseURL`, `apiKey` (já normalizada); tipos mínimos do subconjunto OpenAI-compatible usado (`chatMessage`, `chatRequest` com `response_format`, `chatResponse`/`chatChoice`/`chatUsage`). Sem rate limiter nem `GET /models` no client (decisão 6 — catálogo no `modelcatalog`).
Comportamento detalhado:
- `newClient`: `apiKey = egress.NormalizeAPIKey(apiKey)`; guarda o valor efetivo.
- `chat`: monta `POST {base}/chat/completions` com `Content-Type: application/json`, `Authorization: Bearer <apiKey efetiva>`, `User-Agent: linktor/1.0`; `x-opencode-session: <sessionID>` **somente quando `sessionID != ""`**.
- Após `defer resp.Body.Close()`, verificar o status antes de ler. Em não-200, `raw, _ := io.ReadAll(io.LimitReader(resp.Body, upstreamerr.MaxErrorBodyBytes))`; tentar o parse do envelope `{"type":"error","error":{"type":"<Tipo>","message":"..."}}` apenas sobre `raw`. Diagnóstico = `"<Tipo>: <mensagem>"` quando `error.type` não vazio, só `error.message` quando apenas a mensagem existe, senão os bytes brutos capturados (incluindo prefixo em corpo interrompido/maior que o teto). Sempre devolver `upstreamerr.New(resp.StatusCode, body, c.apiKey)` (redação antes do truncamento de saída; `upstreamerr.New` normaliza a key novamente por defesa).
- Só no 200, usar `io.ReadAll(resp.Body)` sem teto do diagnóstico; erro de leitura → `fmt.Errorf("read response: %w", err)`, senão parse JSON.

- [ ] **Step 2: Rodar e verificar**

Run: `go test ./internal/adapters/ai/opencode/ -v`
Expected: PASS — testes de `client_test.go` (Task 22).

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** spec §4 (client; critérios 7) + B5-1 — headers de auth/UA/sessão; chave efetiva normalizada para envio e redação (eco da chave em teste); envelope com tipo retido; leitura não-200 limitada e best-effort; timeout default/configurável; sem credenciais em erro após sanitização.

### Task 29: Docs — lista de providers em `bots-e-ia.md`

**Goal:** `web/docs/docs/api/bots-e-ia.md` lista os providers aceitos incluindo os três novos (sem `custom`, decisão 9 — spec §6).

**Depends on:** [19] ? contrato final da allowlist `/ai/complete` (Task 19).

**Files:**
- Modify: `web/docs/docs/api/bots-e-ia.md` (linha ~98: tabela de campos do create; linha ~691: restrição de provider do `/ai/complete`)

**Verify:** Run (raiz do repo): `Select-String -Path web/docs/docs/api/bots-e-ia.md -Pattern "openrouter.*opencode-go.*opencode-zen"` — Expected: imprime as linhas atualizadas; `git diff --stat -- web/docs/docs/api/bots-e-ia.md` lista só esse arquivo.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: conjunto final de providers aceitos (`openai`, `anthropic`, `ollama`, `custom`, `openrouter`, `opencode-go`, `opencode-zen` — a doc hoje omite `custom`; decisão 9: adicionar só os três e reportar o gap).
- Produces: docs de API alinhadas.

- [ ] **Step 1: Atualizar a lista de providers**

Linha ~98: `| provider | sim | openai, anthropic, ollama |` → `| provider | sim | openai, anthropic, ollama, openrouter, opencode-go ou opencode-zen |`.
Linha ~691: "`provider` precisa ser `openai`, `anthropic` ou `ollama` e estar disponível" → incluir os três novos na enumeração.
Não mexer no resto da página (exemplos, `GET /ai/providers`, limites).

- [ ] **Step 2: Verificar**

Run (raiz do repo): `Select-String -Path web/docs/docs/api/bots-e-ia.md -Pattern "openrouter.*opencode-go.*opencode-zen"`
Expected: imprime as linhas atualizadas.
Run: `git diff --stat -- web/docs/docs/api/bots-e-ia.md`
Expected: lista apenas esse arquivo, somente as linhas alteradas.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** spec §6 (docs) — lista de `/bots` e `/ai/complete` atualizada com os três novos (sem `custom`, decisão 9); nenhuma outra alteração na página.

### Task 30: Swagger — regeneração de `docs/docs.go`

**Goal:** regenerar `docs/docs.go` com os comentários atualizados nas Tasks 1, 2 e 19, aceitando apenas o drift conhecido da base e o delta da feature (spec §6; B8/R4). Esta task grava somente `docs/docs.go`; `docs/swagger.json` e `docs/swagger.yaml` são as Tasks 31 e 32, independentes (cada uma com seu próprio diretório temporário).

**Depends on:** [1, 2, 19] ? coment?rio `entity.Bot.Provider` (Task 1), coment?rio `handlers.CreateBotRequest.Provider` (Task 2) e godoc `handlers.CompletionRequest.Provider` (Task 19).

**Files:**
- Modify: `docs/docs.go`

**Verify:** Run A/B do Step 1 com `$name = 'docs.go'` — Expected: drift A (baseline) e delta B (feature) somente nas listas esperadas; `git status --short -- docs/docs.go` mostra ` M docs/docs.go`; nenhum outro artefato é escrito por esta task.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: comentários de provider atualizados nas Tasks 1, 2 e 19; CLI `swag v1.16.4`; comando documentado em `VERIFICACAO_FINAL.md:91`.
- Produces: `docs/docs.go` em sincronia com os schemas Go.

- [ ] **Step 1: Regenerar em dois runs (em diretórios temporários) e isolar o delta de `docs/docs.go`**

A ausência de `@Router` em `internal/api/handlers/ai.go` **não** dispensa a regeneração: a Task 1 alterou o comentário de `entity.Bot.Provider` (schema publicado e referenciado pelo `POST /bots`, junto com `handlers.CreateBotRequest`), a Task 2 o de `handlers.CreateBotRequest.Provider` e a Task 19 o de `handlers.CompletionRequest.Provider`.

Usar a mesma CLI `swag v1.16.4` nos dois runs (versão de `github.com/swaggo/swag` no `go.mod`; `swag --version`). O comando vem de `VERIFICACAO_FINAL.md:91` e usa os overrides de `.swaggo`. Rodar da raiz do worktree; a geração da feature escreve em um diretório temporário e só o artefato desta task é copiado para `docs/`:

```powershell
$name = 'docs.go'   # Task 30; Task 31 usa 'swagger.json'; Task 32 usa 'swagger.yaml'
$base = git merge-base HEAD main
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("linktor-swagger-" + [guid]::NewGuid())
git diff --exit-code $base -- "docs/$name"
if ($LASTEXITCODE -ne 0) { throw "Expected docs/$name to match the base before generation" }
New-Item -ItemType Directory -Path $tmp | Out-Null
git archive --format=tar -o "$tmp/base.tar" $base
if ($LASTEXITCODE -ne 0) { throw 'Cannot archive base' }
tar -xf "$tmp/base.tar" -C $tmp
if ($LASTEXITCODE -ne 0) { throw 'Cannot extract base' }
Push-Location $tmp
try {
    swag init -g cmd/server/main.go -o docs --parseInternal --templateDelims '[[,]]'
    if ($LASTEXITCODE -ne 0) { throw 'Base Swagger generation failed' }
} finally { Pop-Location }
git --no-pager diff --no-index --ignore-cr-at-eol -- "docs/$name" "$tmp/docs/$name"
if ($LASTEXITCODE -ne 1) { throw "Expected baseline drift in docs/$name" }
New-Item -ItemType Directory -Path "$tmp/feature" | Out-Null
swag init -g cmd/server/main.go -o "$tmp/feature" --parseInternal --templateDelims '[[,]]'
if ($LASTEXITCODE -ne 0) { throw 'Feature Swagger generation failed' }
git --no-pager diff --no-index --ignore-cr-at-eol -- "$tmp/docs/$name" "$tmp/feature/$name"
if ($LASTEXITCODE -ne 1) { throw "Expected feature delta in docs/$name" }
Copy-Item "$tmp/feature/$name" "docs/$name"
```

Expected A (artefato publicado → base regenerada; conferido em `385bedc`), em `docs/docs.go`: **somente** o drift de `custom` já presente no código e ainda não publicado:

- `handlers.UpdateBotRequest`: `custom_api_key`, `custom_base_url`, `provider`, `tokenless`; `handlers.UpdateBotConfigRequest`: `custom_api_key`, `custom_base_url`, `model`, `tokenless` (tipos e descrições dos structs existentes, `handlers/bot.go:59–96`; referenciados por `@Param` em `:262` e `:498`);
- `entity.AIProviderType`: `custom` e `AIProviderCustom` em enum, varnames e comentários da constante; descrição de `entity.Bot.provider` e `handlers.CreateBotRequest.provider` passa a incluir `custom`;
- `entity.BotConfig` e `handlers.CreateBotRequest`: propriedades existentes `custom_api_key` e `custom_base_url` (incluindo descrições existentes);
- `POST /ai/custom-models` já anotado em `handlers/bot.go:720` e suas definições `handlers.CustomModelsRequest` e `handlers.customModel`.

Expected B (base regenerada → branch regenerada), em `docs/docs.go`: **somente** as descrições de `entity.Bot.provider` e `handlers.CreateBotRequest.provider` com `openai, anthropic, ollama, custom, openrouter, opencode-go, opencode-zen`, e `entity.AIProviderType` com os três novos valores, varnames e comentários correspondentes (mais eventual descrição do campo `Provider` de `handlers.CompletionRequest` se os schemas anotados a incluírem). Nenhum delta novo nos schemas de update, em outros campos ou em paths/operações. Em ambos os loops o exit 1 do `git diff --no-index` indica diferença, não aprova seu conteúdo. Conferir A e B separadamente e anexar os dois diffs à evidência da revisão; rejeitar qualquer mudança além das listas A/B. Não editar à mão nem commitar a cópia temporária.

- [ ] **Step 2: Verificar**

Run: `git status --short -- docs/docs.go`
Expected: ` M docs/docs.go` (somente este arquivo foi escrito pela task; os demais artefatos não são tocados).
Run: `git diff --stat -- docs/docs.go`
Expected: somente `docs/docs.go` listado.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, os dois diffs (A e B) e verificação. Sem staging/commit.

**Critério de pronto:** spec §6 (regeneração do swagger) — `docs/docs.go` regenerado com o comando documentado; diff aceito apenas como soma do drift de baseline A e das mudanças da feature B; nenhum arquivo além de `docs/docs.go` gravado por esta task.

### Task 31: Swagger — regeneração de `docs/swagger.json`

**Goal:** regenerar `docs/swagger.json` com os comentários atualizados nas Tasks 1, 2 e 19, aceitando apenas o drift conhecido da base e o delta da feature (spec §6; B8/R4). Esta task grava somente `docs/swagger.json`.

**Depends on:** [1, 2, 19] ? coment?rios/godoc que alimentam a gera??o (Tasks 1, 2, 19).

**Files:**
- Modify: `docs/swagger.json`

**Verify:** Run A/B do Step 1 com `$name = 'swagger.json'` — Expected: drift A (baseline) e delta B (feature) somente nas listas esperadas; `git status --short -- docs/swagger.json` mostra ` M docs/swagger.json`; nenhum outro artefato é escrito por esta task.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: comentários de provider atualizados nas Tasks 1, 2 e 19; CLI `swag v1.16.4`; comando documentado em `VERIFICACAO_FINAL.md:91`.
- Produces: `docs/swagger.json` em sincronia com os schemas Go.

- [ ] **Step 1: Regenerar em dois runs (em diretórios temporários) e isolar o delta de `docs/swagger.json`**

A ausência de `@Router` em `internal/api/handlers/ai.go` **não** dispensa a regeneração: a Task 1 alterou o comentário de `entity.Bot.Provider` (schema publicado e referenciado pelo `POST /bots`, junto com `handlers.CreateBotRequest`), a Task 2 o de `handlers.CreateBotRequest.Provider` e a Task 19 o de `handlers.CompletionRequest.Provider`.

Usar a mesma CLI `swag v1.16.4` nos dois runs (versão de `github.com/swaggo/swag` no `go.mod`; `swag --version`). O comando vem de `VERIFICACAO_FINAL.md:91` e usa os overrides de `.swaggo`. Rodar da raiz do worktree; a geração da feature escreve em um diretório temporário e só o artefato desta task é copiado para `docs/`:

```powershell
$name = 'swagger.json'
$base = git merge-base HEAD main
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("linktor-swagger-" + [guid]::NewGuid())
git diff --exit-code $base -- "docs/$name"
if ($LASTEXITCODE -ne 0) { throw "Expected docs/$name to match the base before generation" }
New-Item -ItemType Directory -Path $tmp | Out-Null
git archive --format=tar -o "$tmp/base.tar" $base
if ($LASTEXITCODE -ne 0) { throw 'Cannot archive base' }
tar -xf "$tmp/base.tar" -C $tmp
if ($LASTEXITCODE -ne 0) { throw 'Cannot extract base' }
Push-Location $tmp
try {
    swag init -g cmd/server/main.go -o docs --parseInternal --templateDelims '[[,]]'
    if ($LASTEXITCODE -ne 0) { throw 'Base Swagger generation failed' }
} finally { Pop-Location }
git --no-pager diff --no-index --ignore-cr-at-eol -- "docs/$name" "$tmp/docs/$name"
if ($LASTEXITCODE -ne 1) { throw "Expected baseline drift in docs/$name" }
New-Item -ItemType Directory -Path "$tmp/feature" | Out-Null
swag init -g cmd/server/main.go -o "$tmp/feature" --parseInternal --templateDelims '[[,]]'
if ($LASTEXITCODE -ne 0) { throw 'Feature Swagger generation failed' }
git --no-pager diff --no-index --ignore-cr-at-eol -- "$tmp/docs/$name" "$tmp/feature/$name"
if ($LASTEXITCODE -ne 1) { throw "Expected feature delta in docs/$name" }
Copy-Item "$tmp/feature/$name" "docs/$name"
```

Expected A (artefato publicado → base regenerada; conferido em `385bedc`), em `docs/swagger.json`: **somente** o drift de `custom` já presente no código e ainda não publicado:

- `handlers.UpdateBotRequest`: `custom_api_key`, `custom_base_url`, `provider`, `tokenless`; `handlers.UpdateBotConfigRequest`: `custom_api_key`, `custom_base_url`, `model`, `tokenless` (tipos e descrições dos structs existentes, `handlers/bot.go:59–96`; referenciados por `@Param` em `:262` e `:498`);
- `entity.AIProviderType`: `custom` e `AIProviderCustom` em enum, varnames e comentários da constante; descrição de `entity.Bot.provider` e `handlers.CreateBotRequest.provider` passa a incluir `custom`;
- `entity.BotConfig` e `handlers.CreateBotRequest`: propriedades existentes `custom_api_key` e `custom_base_url` (incluindo descrições existentes);
- `POST /ai/custom-models` já anotado em `handlers/bot.go:720` e suas definições `handlers.CustomModelsRequest` e `handlers.customModel`.

Expected B (base regenerada → branch regenerada), em `docs/swagger.json`: **somente** as descrições de `entity.Bot.provider` e `handlers.CreateBotRequest.provider` com `openai, anthropic, ollama, custom, openrouter, opencode-go, opencode-zen`, e `entity.AIProviderType` com os três novos valores, varnames e comentários correspondentes (mais eventual descrição do campo `Provider` de `handlers.CompletionRequest` se os schemas anotados a incluírem). Nenhum delta novo nos schemas de update, em outros campos ou em paths/operações. Em ambos os loops o exit 1 do `git diff --no-index` indica diferença, não aprova seu conteúdo. Conferir A e B separadamente e anexar os dois diffs à evidência da revisão; rejeitar qualquer mudança além das listas A/B. Não editar à mão nem commitar a cópia temporária.

- [ ] **Step 2: Verificar**

Run: `git status --short -- docs/swagger.json`
Expected: ` M docs/swagger.json` (somente este arquivo foi escrito pela task).
Run: `git diff --stat -- docs/swagger.json`
Expected: somente `docs/swagger.json` listado.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, os dois diffs (A e B) e verificação. Sem staging/commit.

**Critério de pronto:** spec §6 (regeneração do swagger) — `docs/swagger.json` regenerado com o comando documentado; diff aceito apenas como soma do drift de baseline A e das mudanças da feature B; nenhum arquivo além de `docs/swagger.json` gravado por esta task.

### Task 32: Swagger — regeneração de `docs/swagger.yaml`

**Goal:** regenerar `docs/swagger.yaml` com os comentários atualizados nas Tasks 1, 2 e 19, aceitando apenas o drift conhecido da base e o delta da feature (spec §6; B8/R4). Esta task grava somente `docs/swagger.yaml`.

**Depends on:** [1, 2, 19] ? coment?rios/godoc que alimentam a gera??o (Tasks 1, 2, 19).

**Files:**
- Modify: `docs/swagger.yaml`

**Verify:** Run A/B do Step 1 com `$name = 'swagger.yaml'` — Expected: drift A (baseline) e delta B (feature) somente nas listas esperadas; `git status --short -- docs/swagger.yaml` mostra ` M docs/swagger.yaml`; nenhum outro artefato é escrito por esta task.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: comentários de provider atualizados nas Tasks 1, 2 e 19; CLI `swag v1.16.4`; comando documentado em `VERIFICACAO_FINAL.md:91`.
- Produces: `docs/swagger.yaml` em sincronia com os schemas Go.

- [ ] **Step 1: Regenerar em dois runs (em diretórios temporários) e isolar o delta de `docs/swagger.yaml`**

A ausência de `@Router` em `internal/api/handlers/ai.go` **não** dispensa a regeneração: a Task 1 alterou o comentário de `entity.Bot.Provider` (schema publicado e referenciado pelo `POST /bots`, junto com `handlers.CreateBotRequest`), a Task 2 o de `handlers.CreateBotRequest.Provider` e a Task 19 o de `handlers.CompletionRequest.Provider`.

Usar a mesma CLI `swag v1.16.4` nos dois runs (versão de `github.com/swaggo/swag` no `go.mod`; `swag --version`). O comando vem de `VERIFICACAO_FINAL.md:91` e usa os overrides de `.swaggo`. Rodar da raiz do worktree; a geração da feature escreve em um diretório temporário e só o artefato desta task é copiado para `docs/`:

```powershell
$name = 'swagger.yaml'
$base = git merge-base HEAD main
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("linktor-swagger-" + [guid]::NewGuid())
git diff --exit-code $base -- "docs/$name"
if ($LASTEXITCODE -ne 0) { throw "Expected docs/$name to match the base before generation" }
New-Item -ItemType Directory -Path $tmp | Out-Null
git archive --format=tar -o "$tmp/base.tar" $base
if ($LASTEXITCODE -ne 0) { throw 'Cannot archive base' }
tar -xf "$tmp/base.tar" -C $tmp
if ($LASTEXITCODE -ne 0) { throw 'Cannot extract base' }
Push-Location $tmp
try {
    swag init -g cmd/server/main.go -o docs --parseInternal --templateDelims '[[,]]'
    if ($LASTEXITCODE -ne 0) { throw 'Base Swagger generation failed' }
} finally { Pop-Location }
git --no-pager diff --no-index --ignore-cr-at-eol -- "docs/$name" "$tmp/docs/$name"
if ($LASTEXITCODE -ne 1) { throw "Expected baseline drift in docs/$name" }
New-Item -ItemType Directory -Path "$tmp/feature" | Out-Null
swag init -g cmd/server/main.go -o "$tmp/feature" --parseInternal --templateDelims '[[,]]'
if ($LASTEXITCODE -ne 0) { throw 'Feature Swagger generation failed' }
git --no-pager diff --no-index --ignore-cr-at-eol -- "$tmp/docs/$name" "$tmp/feature/$name"
if ($LASTEXITCODE -ne 1) { throw "Expected feature delta in docs/$name" }
Copy-Item "$tmp/feature/$name" "docs/$name"
```

Expected A (artefato publicado → base regenerada; conferido em `385bedc`), em `docs/swagger.yaml`: **somente** o drift de `custom` já presente no código e ainda não publicado:

- `handlers.UpdateBotRequest`: `custom_api_key`, `custom_base_url`, `provider`, `tokenless`; `handlers.UpdateBotConfigRequest`: `custom_api_key`, `custom_base_url`, `model`, `tokenless` (tipos e descrições dos structs existentes, `handlers/bot.go:59–96`; referenciados por `@Param` em `:262` e `:498`);
- `entity.AIProviderType`: `custom` e `AIProviderCustom` em enum, varnames e comentários da constante; descrição de `entity.Bot.provider` e `handlers.CreateBotRequest.provider` passa a incluir `custom`;
- `entity.BotConfig` e `handlers.CreateBotRequest`: propriedades existentes `custom_api_key` e `custom_base_url` (incluindo descrições existentes);
- `POST /ai/custom-models` já anotado em `handlers/bot.go:720` e suas definições `handlers.CustomModelsRequest` e `handlers.customModel`.

Expected B (base regenerada → branch regenerada), em `docs/swagger.yaml`: **somente** as descrições de `entity.Bot.provider` e `handlers.CreateBotRequest.provider` com `openai, anthropic, ollama, custom, openrouter, opencode-go, opencode-zen`, e `entity.AIProviderType` com os três novos valores, varnames e comentários correspondentes (mais eventual descrição do campo `Provider` de `handlers.CompletionRequest` se os schemas anotados a incluírem). Nenhum delta novo nos schemas de update, em outros campos ou em paths/operações. Em ambos os loops o exit 1 do `git diff --no-index` indica diferença, não aprova seu conteúdo. Conferir A e B separadamente e anexar os dois diffs à evidência da revisão; rejeitar qualquer mudança além das listas A/B. Não editar à mão nem commitar a cópia temporária.

- [ ] **Step 2: Verificar**

Run: `git status --short -- docs/swagger.yaml`
Expected: ` M docs/swagger.yaml` (somente este arquivo foi escrito pela task).
Run: `git diff --stat -- docs/swagger.yaml`
Expected: somente `docs/swagger.yaml` listado.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, os dois diffs (A e B) e verificação. Sem staging/commit.

**Critério de pronto:** spec §6 (regeneração do swagger) — `docs/swagger.yaml` regenerado com o comando documentado; diff aceito apenas como soma do drift de baseline A e das mudanças da feature B; nenhum arquivo além de `docs/swagger.yaml` gravado por esta task.

---

## Fase 5: Conversa e adapters (Tasks 33–35)

> **Execution:** non-blocking — level 5 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 3 tasks, one subagent each, dispatched as they become available.

### Task 33: Service — `processAIMessage` preenche `ConversationID`

**Goal:** `processAIMessage` preenche `ConversationID: conversation.ID` no literal de `CompletionRequest` (spec §2; critério 2).

**Depends on:** [17, 27] ? serializa??o do mesmo `bot.go` (Task 17; escrita anterior) e teste que define o comportamento (Task 27).

**Files:**
- Modify: `internal/application/service/bot.go` (`processAIMessage`, literal de `CompletionRequest` ~linhas 431–438)

**Verify:** Run: `go test ./internal/application/service/` — Expected: PASS — teste da Task 27 verde; suíte existente verde sem alteração de asserção.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `service.CompletionRequest.ConversationID` (Task 8); `entity.Conversation.ID`; teste da Task 27.
- Produces: `processAIMessage` preenchendo `ConversationID` (call site do service do critério 2).

- [ ] **Step 1: Implementar**

`processAIMessage`: adicionar `ConversationID: conversation.ID,` ao literal de `CompletionRequest` (~linha 431). `TestBot` e `IntentService` **não preenchem `ConversationID`** (sem conversa → política do adapter; a Task 38 altera o `TestBot` apenas no tratamento de erro).

- [ ] **Step 2: Rodar e verificar**

Run: `go test ./internal/application/service/`
Expected: PASS — teste da Task 27 verde; suíte existente verde.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** spec §2 + critério 2 (call site service) — `processAIMessage` preenche `ConversationID` com o UUID da conversa; sem conversa o campo fica vazio (omitempty); o teste usa contexto real com fixture válido e chega de fato ao `Complete`.

### Task 34: OpenRouter — adapter `internal/adapters/ai/openrouter/provider.go`

**Goal:** provider OpenRouter reutilizando `openai.Client`, com chave efetiva normalizada para envio/redação (B5-1), headers de atribuição via `ExtraHeaders`, catálogo dinâmico, Complete/Embed/ClassifyIntent/AnalyzeSentiment espelhando o adapter OpenAI e erros embrulhados em erro sanitizado (spec §3; critérios 5, 6, 7).

**Depends on:** [1, 11, 12, 13, 21, 25] ? `entity.AIProviderOpenRouter` (Task 1), `upstreamerr.Wrap`/`MaxErrorBodyBytes` (Task 11), `modelcatalog.NewCatalog` (Task 12), `openai.ClientConfig.ExtraHeaders` (Task 13), testes que definem o contrato (Task 21) e `openai.ClientConfig.ErrorBodyReadLimit` (Task 25).

**Files:**
- Create: `internal/adapters/ai/openrouter/provider.go`

**Verify:** Run: `go test ./internal/adapters/ai/openrouter/ -v` — Expected: PASS — testes da Task 21.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `entity.AIProviderOpenRouter` (Task 1); `upstreamerr.Wrap` e `upstreamerr.MaxErrorBodyBytes` (Task 11); `modelcatalog.NewCatalog(modelsURL, userAgent)` (Task 12 — aqui `userAgent` vazio: sem exigência de UA próprio no OpenRouter); `openai.ClientConfig.ExtraHeaders` (Task 13) e `ErrorBodyReadLimit` (Task 25); `egress.NormalizeAPIKey` (existente; `internal/egress/policy.go:86`); `service.CompletionRequest` etc.; `openai.Provider` como espelho de Complete/Embed/ClassifyIntent/AnalyzeSentiment (`internal/adapters/ai/openai/provider.go:84-322`).
- Produces (Task 40 consome):

```go
// ProviderConfig holds configuration for the OpenRouter provider.
// baseURL is an unexported test override; production uses defaultBaseURL.
type ProviderConfig struct {
	APIKey       string
	DefaultModel string        // OPENROUTER_DEFAULT_MODEL; falls back to defaultModelFallback
	SiteURL      string        // → HTTP-Referer (OpenRouter attribution ranking header)
	AppTitle     string        // → X-Title (OpenRouter attribution ranking header)
	Timeout      time.Duration
	baseURL      string        // test-only override (in-package)
}

const defaultBaseURL = "https://openrouter.ai/api/v1"
const defaultModelFallback = "openai/gpt-4o-mini"

func NewProvider(config *ProviderConfig) *Provider // Name() == entity.AIProviderOpenRouter
```

- [ ] **Step 1: Implementar `provider.go`** (~200 linhas)

- `NewProvider`: base = `config.baseURL` ou `defaultBaseURL`; **`apiKey := egress.NormalizeAPIKey(config.APIKey)`** (chave efetiva — B5-1; trim de espaços/tabs finais; o legado `openai.Client` não é alterado); `extraHeaders := map[string]string{}` com `HTTP-Referer`/`X-Title` só quando os campos vierem preenchidos (passar **nil** quando o mapa ficar vazio); passar `APIKey: apiKey`, `BaseURL`, `Timeout`, `ExtraHeaders` e **sempre** `ErrorBodyReadLimit: upstreamerr.MaxErrorBodyBytes` a `openai.NewClient`; `catalog := modelcatalog.NewCatalog(base + "/models", "")` + `Refresh(context.Background())` best-effort com `logger.Warn` quando falhar; guardar `apiKey` (já normalizada, para redação no `Wrap`).
- `Name`/`Models` (catalog)/`DefaultModel`/`IsAvailable` (`client.IsConfigured()`; com a key efetiva normalizada, `APIKey` só de espaços/tabs → false).
- `Complete`: espelhar `openai.Provider.Complete` (`provider.go:84-153`) — mensagens, system prompt, defaults (max_tokens 1024, temperature 0.7, model fallback); erro do client → `fmt.Errorf("OpenRouter completion failed: %w", upstreamerr.Wrap(err, p.apiKey))` (o `Wrap` extrai o status do prefixo `API error (<status>):`, normaliza a key novamente por defesa e o cliente da Task 25 preserva status + corpo parcial mesmo com leitura interrompida); sem choices → `fmt.Errorf("no choices in OpenRouter response")` (erro plain — cobre mid-generation HTTP 200 da spec).
- `Embed`: espelhar `openai.Provider.Embed` delegando `req.Model` **sem default** (decisão 11); erros → `upstreamerr.Wrap(err, p.apiKey)`.
- `ClassifyIntent`/`AnalyzeSentiment`: espelhar `openai.Provider` (`provider.go:184-322`) — mesmos prompts, `response_format: json_object`, max_tokens 256/128, temperature 0.3, fallbacks de parsing; erros → `upstreamerr.Wrap`. (Duplicação aceita — decisão 11 da spec.)

- [ ] **Step 2: Rodar e verificar**

Run: `go test ./internal/adapters/ai/openrouter/ -v`
Expected: PASS — testes da Task 21 (incluindo `TestNewProvider_Defaults` com `" \t "` e os testes de chave ecoada/atribuição/catálogo).

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** critérios 5, 6, 7 da spec (recortes OpenRouter) + B5-1 — attribution headers presentes/ausentes conforme env; catálogo via httptest; erro upstream sanitizado (status + corpo, inclusive parcial/interrompido, + redação da chave efetiva ecoada); chave efetiva vazia (`" \t "`) indisponível.

### Task 35: Opencode — testes dos providers Go e Zen

**Goal:** task de teste (TDD): escrever `provider_test.go` dos dois providers Opencode (Go com sessão obrigatória/sintética, Zen opcional), catálogo com UA `linktor/1.0` sem credenciais, Complete/Classify/Sentiment espelhando OpenAI, Embed explícito e chave efetiva (spec §4; critérios 2, 3, 4, 6, 7; B5-1). A implementação é a Task 37.

**Depends on:** [1, 8, 12, 28] ? constantes `entity.AIProviderOpenCodeGo/OpenCodeZen` (Task 1), `CompletionRequest.ConversationID` (Task 8), `modelcatalog` (Task 12) e client da Task 28 (package `opencode` existe).

**Files:**
- Create: `internal/adapters/ai/opencode/provider_test.go`

**Verify:** Run: `go test ./internal/adapters/ai/opencode/ -v` — Expected: FAIL — `undefined: NewGoProvider`, etc. (vermelho TDD; Task 37 cria `provider.go`).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: constantes da Task 1; `service.CompletionRequest.ConversationID` (Task 8); `modelcatalog` (Task 12); `newClient`/`userAgent`/`defaultTimeout` (Task 28); contrato `ProviderConfig`/`NewGoProvider`/`NewZenProvider` descrito na Task 37.
- Produces: suíte que a Task 37 deve deixar verde.

- [ ] **Step 1: Escrever os testes** (`provider_test.go`, httptest via `baseURL`; package `opencode`; não alterar produção)

- `TestVariantBaseURLs`: `goBaseURL == "https://opencode.ai/zen/go/v1"` e `zenBaseURL == "https://opencode.ai/zen/v1"` (pinam os valores da spec).
- `TestGoProvider_SessionPolicy`: `ConversationID: "conv-1"` em duas chamadas → header `conv-1` nas duas; `ConversationID: ""` → header presente e parseável por `uuid.Parse`, **diferente** entre duas chamadas (UUID por request).
- `TestZenProvider_SessionPolicy`: `""` → header ausente (200 sem regressão, cenário da issue #8); `"conv-1"` → header presente.
- `TestGoProvider_ClassifyIntent_SentimentSessionPolicy`: classify/sentiment sem conversa → Go envia header sintético; Zen omite (captura de headers nas rotas).
- `TestOpencodeProvider_Complete_MapsResponseAndDefaults`: defaults/mapeamento como no OpenAI.
- `TestOpencodeProvider_ClassifyIntent_AnalyzeSentiment`: JSON parseado + fallbacks (espelho OpenAI).
- `TestOpencodeProvider_Embed_NotSupported`: erro contém `embeddings are not supported` (cada variante).
- `TestOpencodeProvider_ModelsFromCatalog` + `TestOpencodeProvider_CatalogFailureKeepsProviderUsable` (mesma mecânica da Task 21).
- `TestProvider_CatalogFetchSendsUAWithoutAuth` (Go e Zen): o GET `/models` disparado na construção chega com `User-Agent: linktor/1.0` e **sem** header `Authorization` (catálogo público, nenhuma credencial enviada).
- `TestProvider_ChatTimeoutConfigurable`: `ProviderConfig{APIKey: "sk", baseURL: srv.URL, Timeout: 20 * time.Millisecond}` contra servidor `/chat/completions` lento → `Complete` devolve erro de timeout.
- `TestOpencodeProvider_IsAvailableUsesEffectiveKey` (B5-1): `ProviderConfig{APIKey: " \t ", baseURL: srv.URL}` → `IsAvailable()` false (chave efetiva vazia); key normal → true.
- `var _ service.AIProvider = (*Provider)(nil)` (mesmo tipo para as duas variantes) + teste de `Name()`: Go → `entity.AIProviderOpenCodeGo`, Zen → `entity.AIProviderOpenCodeZen`.

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/adapters/ai/opencode/ -v`
Expected: FAIL — símbolos de provider indefinidos (`undefined: NewGoProvider`, etc.) (vermelho TDD; Task 37 implementa).

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, testes e saída. Sem staging/commit.

**Critério de pronto:** suíte escrita com `" \t "` como chave vazia; vermelho pelo motivo declarado; verde exigido na Task 37.

---

## Fase 6: Service e provider Opencode (Tasks 36–37)

> **Execution:** non-blocking — level 6 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 36: Service — testes do diagnóstico sanitizado e causa dedicada no `TestBot`

**Goal:** task de teste (TDD): cobrir o duck-typing de `SanitizedUpstreamDiagnostic() string` no `TestBot` (log + mensagem "AI generation failed: <diagnostic>"), a mensagem genérica atual para erros sem a interface e, para os três provedores dedicados, a causa pública de `GetForBot` falhando (`failed to get AI provider: <causa>`) sem mudar os legados (spec §5, decisão 12; critério 7; spec §1). A implementação é a Task 38.

**Depends on:** [33] ? s?rie do `service/bot.go` (Task 33; o mesmo `bot_test.go` foi escrito pela Task 27; `mockAIProvider.lastReq` preservado).

**Files:**
- Modify: `internal/application/service/bot_test.go`

**Verify:** Run: `go test ./internal/application/service/ -run TestBotService_TestBot -v` — Expected: FAIL — `TestBotService_TestBot_PropagatesSanitizedDiagnostic` falha (mensagem genérica hoje) e o teste de provider dedicado ausente falha (causa oculta). (Vermelho TDD; Task 38 implementa.)

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: constantes da Task 1; `mockAIProvider`/`newTestBotService` das Tasks 10/27; `apperrors`/`errors` existentes.
- Produces: 4 testes que a Task 38 deve deixar verdes.

- [ ] **Step 1: Escrever os testes** (em `bot_test.go`)

Tipo de teste:

```go
type sanitizedDiagnosticError struct{ diagnostic string }

func (e *sanitizedDiagnosticError) Error() string                       { return e.diagnostic }
func (e *sanitizedDiagnosticError) SanitizedUpstreamDiagnostic() string { return e.diagnostic }
```

Estender `mockAIProvider` com `err error` (quando não-nil, `Complete` devolve `nil, m.err`), preservando `lastReq` da Task 27. Quatro testes:
- `TestBotService_TestBot_PropagatesSanitizedDiagnostic`: `mock.err = &sanitizedDiagnosticError{diagnostic: "API error (402): credits exhausted"}` → `TestBot` devolve erro; `var appErr *apperrors.AppError; errors.As(err, &appErr)`; `appErr.Message` contém `"AI generation failed: API error (402): credits exhausted"`.
- `TestBotService_TestBot_GenericErrorUnchanged`: `mock.err = errors.New("raw internal details")` → `appErr.Message == "AI generation failed"` (mensagem genérica, sem o diagnóstico).
- `TestBotService_TestBot_DedicatedProviderUnavailableMessage`: bot `opencode-go` no `botRepo` com `factory` sem o provider registrado → `appErr.Message == "failed to get AI provider: AI provider not found: opencode-go"`; variante com `mockAIProvider{name: entity.AIProviderOpenCodeGo, available: false}` registrado → contém `AI provider not available: opencode-go` (spec §1; `response.go:79–89` devolve `appErr.Message`).
- `TestBotService_TestBot_LegacyProviderUnavailableMessageUnchanged`: bot `openai` + `factory` vazio → `appErr.Message == "failed to get AI provider"` (legado idêntico).

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./internal/application/service/ -run TestBotService_TestBot -v`
Expected: FAIL — propagação do diagnóstico e mensagem dedicada falham (mensagens atuais genéricas); o legado já passa. Task 38 implementa.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, testes e saída. Sem staging/commit.

**Critério de pronto:** os 4 testes escritos; vermelho pelo motivo declarado (exceto o legado); verde exigido na Task 38.

### Task 37: Opencode — providers Go e Zen (`provider.go`)

**Goal:** dois providers (`opencode-go` sessão obrigatória/sintética, `opencode-zen` sessão opcional) sobre o client da Task 28; catálogo dinâmico com UA `linktor/1.0` no GET público e sem credenciais; Complete/ClassifyIntent/AnalyzeSentiment espelhando OpenAI com política de sessão; `Embed` = erro explícito (spec §4; critérios 2, 3, 4, 6, 7; B5-1).

**Depends on:** [1, 8, 12, 28, 35] ? `entity.AIProviderOpenCodeGo/OpenCodeZen` (Task 1), `CompletionRequest.ConversationID` (Task 8), `modelcatalog.NewCatalog` (Task 12), `newClient`/`chat`/`defaultTimeout`/`userAgent` (Task 28) e testes que definem o contrato (Task 35).

**Files:**
- Create: `internal/adapters/ai/opencode/provider.go`

**Verify:** Run: `go test ./internal/adapters/ai/opencode/ -v` — Expected: PASS — testes das Tasks 22 e 35.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `entity.AIProviderOpenCodeGo/OpenCodeZen` (Task 1); `service.CompletionRequest.ConversationID` (Task 8); `modelcatalog.NewCatalog(modelsURL, userAgent)` (Task 12 — aqui `userAgent = userAgent`); `newClient`/`chat`/`defaultTimeout`/`userAgent` (Task 28); `egress.NormalizeAPIKey` (existente); `github.com/google/uuid` (go.mod); `openai.Provider` como espelho de Complete/ClassifyIntent/AnalyzeSentiment; testes da Task 35.
- Produces (Task 40 consome):

```go
const (
	goBaseURL  = "https://opencode.ai/zen/go/v1"
	zenBaseURL = "https://opencode.ai/zen/v1"

	goDefaultModel  = "deepseek-v4.1-flash"      // overridden by OPENCODE_GO_DEFAULT_MODEL
	zenDefaultModel = "deepseek-v4.1-flash-free" // overridden by OPENCODE_ZEN_DEFAULT_MODEL
)

// ProviderConfig holds configuration for an Opencode provider.
// Timeout is the chat request timeout; 0 uses defaultTimeout (60s).
// baseURL is an unexported test override; production uses the variant constant.
type ProviderConfig struct {
	APIKey       string
	DefaultModel string
	Timeout      time.Duration // chat timeout; 0 → 60s default
	baseURL      string        // test-only override (in-package)
}

// NewGoProvider builds the Opencode Go provider. The gateway requires
// x-opencode-session on every chat completion: without a conversation, each
// call is its own session at the gateway (a random UUID per request).
func NewGoProvider(config *ProviderConfig) *Provider

// NewZenProvider builds the Opencode Zen provider. The session header is
// optional: sent when a conversation exists (cache affinity), omitted otherwise.
func NewZenProvider(config *ProviderConfig) *Provider
```

`Provider` com `client`, `providerType`, `requireSession`, `defaultModel`, `catalog`, `apiKey` (chave efetiva normalizada).

```go
// sessionFor resolves the x-opencode-session value: the conversation id when
// present; for Go, a random UUID per request when there is no conversation
// (each call is its own session at the gateway); for Zen, empty (omit).
func (p *Provider) sessionFor(conversationID string) string
```

- [ ] **Step 1: Implementar `provider.go`** (~200 linhas)

Construtores: `NewGoProvider`/`NewZenProvider` chamam implementação interna compartilhada (`newProvider(config, providerType, requireSession, variantBaseURL, variantDefaultModel)`), que normaliza `apiKey := egress.NormalizeAPIKey(config.APIKey)` (B5-1: efetiva usada em `IsAvailable()` — `p.apiKey != ""` — e passada ao `newClient`, que normaliza novamente por defesa), usa `config.Timeout` no client e passa `userAgent` ao `modelcatalog`; godocs de sessão conforme os blocos acima (exigência da spec: sessão sintética do Go documentada no godoc). `Complete` espelha `openai.Provider.Complete` (defaults 1024/0.7, system prompt, mapeamento de resposta) e passa `p.sessionFor(req.ConversationID)`; erros → `fmt.Errorf("%s completion failed: %w", p.providerType, err)` (o `*upstreamerr.UpstreamError` já vem do client). `ClassifyIntent`/`AnalyzeSentiment` espelham o adapter OpenAI (mesmos prompts/JSON/fallbacks) passando `p.sessionFor("")`. `Embed` → `fmt.Errorf("%s: embeddings are not supported", p.providerType)`. `Models()`/`DefaultModel()`/`Name()`/`IsAvailable()` como nos adapters existentes; construção: `newClient(base, apiKey, config.Timeout)`, `catalog := modelcatalog.NewCatalog(base+"/models", userAgent)` (GET público com `User-Agent: linktor/1.0` e **sem** credenciais) + `Refresh` best-effort do catálogo + warn via `logger.Warn`.

- [ ] **Step 2: Rodar e verificar**

Run: `go test ./internal/adapters/ai/opencode/ -v`
Expected: PASS — testes de `client_test.go` (Task 22) e `provider_test.go` (Task 35).

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** critérios 2, 3, 4, 6, 7 da spec (recortes Opencode) + B5 — sessão estável por conversa; sintética por request no Go sem conversa; Zen omite/envia conforme; UA próprio no chat e no catálogo público (sem credenciais); timeout configurável com default 60s; envelope com tipo retido + leitura não-200 limitada e best-effort + sanitização; `IsAvailable` usa chave efetiva; catálogo dinâmico; Embed explícito.

---

## Fase 7: TestBot e teste de registro (Tasks 38–39)

> **Execution:** non-blocking — level 7 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 2 tasks, one subagent each, dispatched as they become available.

### Task 38: Service — `TestBot` propaga diagnóstico sanitizado e causa de provider dedicado ausente

**Goal:** duck-typing de ≈8 linhas no `TestBot`: erro com `SanitizedUpstreamDiagnostic() string` → log + mensagem "AI generation failed: <diagnostic>"; ausente → mensagem genérica atual (spec §5, decisão 12; critério 7). Para os três providers dedicados, a mensagem pública do `TestBot` quando `GetForBot` falha inclui a causa clara (spec §1: `AI provider not found/not available: <provider>`), sem mudar os legados (`AI generation failed`/`failed to get AI provider` atuais). Portado conceitualmente do padrão da branch `fix/custom-provider-headers` — **sem cherry-pick**.

**Depends on:** [33, 36] ? serializa??o do mesmo `bot.go` (Task 33; escrita anterior) e testes que definem o comportamento (Task 36).

**Files:**
- Modify: `internal/application/service/bot.go` (ramo de erro do `GetForBot` no `TestBot`, ~linhas 690–694; ramo de erro do `Complete`, ~linhas 710–712; imports)

**Verify:** Run: `go test ./internal/application/service/` — Expected: PASS — testes da Task 36 verdes e suíte existente verde sem alteração de asserção.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `entity.AIProviderOpenRouter/OpenCodeGo/OpenCodeZen` (Task 1); duck-typing via `interface{ SanitizedUpstreamDiagnostic() string }` (o `*upstreamerr.UpstreamError` da Task 11 satisfaz a interface); testes da Task 36.
- Produces: `TestBot` devolve `errors.Wrap(err, ErrCodeInternal, "AI generation failed: "+diagnostic)` quando o erro upstream tem diagnóstico; para bot dos três dedicados cujo `GetForBot` falha, devolve `errors.Wrap(err, ErrCodeInternal, "failed to get AI provider: "+err.Error())` (causa visível em `RespondError`); providers atuais mantêm comportamento idêntico (nenhum erro atual implementa a interface e a mensagem legada de `GetForBot` não muda).

- [ ] **Step 1: Implementar o ramo de erro do `GetForBot` no `TestBot`** (~linhas 690–694)

```go
	provider, err := s.aiFactory.GetForBot(bot)
	if err != nil {
		// Dedicated providers surface the clear GetForBot cause (spec §1);
		// legacy providers keep the historical public message.
		message := "failed to get AI provider"
		switch bot.Provider {
		case entity.AIProviderOpenRouter, entity.AIProviderOpenCodeGo, entity.AIProviderOpenCodeZen:
			message += ": " + err.Error()
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, message)
	}
```

- [ ] **Step 2: Implementar o ramo de erro do `Complete` no `TestBot`** (~linhas 710–712)

```go
	if err != nil {
		// Dedicated providers (openrouter, opencode-go, opencode-zen) expose a
		// sanitized upstream diagnostic (credential redacted, truncated); generic
		// provider errors keep the generic message so internals stay hidden.
		var upstream interface{ SanitizedUpstreamDiagnostic() string }
		if stderrors.As(err, &upstream) {
			diagnostic := upstream.SanitizedUpstreamDiagnostic()
			logger.Error("AI provider request failed",
				zap.String("bot_id", bot.ID), zap.String("diagnostic", diagnostic))
			return nil, errors.Wrap(err, errors.ErrCodeInternal, "AI generation failed: "+diagnostic)
		}
		return nil, errors.Wrap(err, errors.ErrCodeInternal, "AI generation failed")
	}
```

Imports novos no arquivo: `stderrors "errors"`, `"go.uber.org/zap"`, `"github.com/msgfy/linktor/pkg/logger"`. Nada mais muda (`processAIMessage`/`GenerateAIResponseUseCase` já repassam `err.Error()`, que para os adapters novos já é sanitizado/redigido).

- [ ] **Step 3: Rodar e verificar**

Run: `go test ./internal/application/service/`
Expected: PASS — testes da Task 36 verdes; suíte inteira verde.

- [ ] **Step 4: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** spec critério 7 (parte TestBot) + spec §1 (mensagem clara de provider ausente nos três dedicados) + decisão 12 — diagnóstico sanitizado visível no teste de bot e no log; providers atuais com comportamento idêntico.

### Task 39: Server — testes do registro dos provedores dedicados por env

**Goal:** task de teste (TDD): cobrir `registerDedicatedAIProviders` — `OPENROUTER_API_KEY` → openrouter, `OPENCODE_API_KEY` → os dois Opencode, defaults por env; **chave efetiva**: env ausente ou que normaliza para vazia (`" \t "`) → warn e NÃO registra (spec §6; critério 1; R6-4). A implementação é a Task 40.

**Depends on:** [1, 34, 37] ? `entity.AIProvider...` (Task 1), `openrouter.NewProvider` (Task 34) e `opencode.NewGoProvider`/`NewZenProvider` (Task 37).

**Files:**
- Create: `cmd/server/dedicated_providers_test.go`

**Verify:** Run: `go test ./cmd/server/ -run TestRegisterDedicatedAIProviders -v` — Expected: FAIL — `undefined: registerDedicatedAIProviders` (vermelho TDD; Task 40 implementa).

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `service.AIProviderFactory` existente; construtores das Tasks 34/37; constantes da Task 1.
- Produces: testes que a Task 40 deve deixar verdes.

- [ ] **Step 1: Escrever os testes** (`dedicated_providers_test.go`, package `main`)

- `TestRegisterDedicatedAIProviders_RegistersWhenKeysSet`: `t.Setenv` de `OPENROUTER_API_KEY=sk-or-test`, `OPENROUTER_DEFAULT_MODEL=or-model`, `OPENROUTER_SITE_URL`, `OPENROUTER_APP_TITLE`, `OPENCODE_API_KEY=sk-oc-test`, `OPENCODE_GO_DEFAULT_MODEL=go-model`, `OPENCODE_ZEN_DEFAULT_MODEL=zen-model` → `registerDedicatedAIProviders(factory)` → `factory.Get` resolve os três tipos; `factory.GetForBot(&entity.Bot{Provider: p})` resolve o mesmo provider para cada um dos três (`openrouter`, `opencode-go`, `opencode-zen`); `DefaultModel()` casa com as envs.
- `TestRegisterDedicatedAIProviders_SkipsWithoutKeys`: tabela com `{name: "empty", key: ""}` e `{name: "whitespace-only", key: " \t "}`; para cada caso, `t.Setenv("OPENROUTER_API_KEY", tc.key)`, `t.Setenv("OPENCODE_API_KEY", tc.key)` (demais envs vazias via `t.Setenv(name, "")`) → `registerDedicatedAIProviders(factory)` → `factory.Get` e `factory.GetForBot(&entity.Bot{Provider: p})` retornam erro contendo `AI provider not found: <provider>` para os três (critério 1: `GetForBot` com erro claro quando não registrada). O fixture usa a chave que normaliza para vazio (`" \t "`), **não** `"sk \t "` (que normaliza para `"sk"` e seria registrada; R6-4).

Nota aceita (decisão 5): a construção dos providers executa um GET real do catálogo contra endpoint público (sem credencial); as asserções não dependem do resultado. Latência pior-caso do teste ~15s (3 providers × timeout de 5s do `modelcatalog`) se o endpoint black-holar.

- [ ] **Step 2: Rodar e registrar o vermelho**

Run: `go test ./cmd/server/ -run TestRegisterDedicatedAIProviders -v`
Expected: FAIL — `undefined: registerDedicatedAIProviders` (vermelho TDD; Task 40 implementa).

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, testes e saída. Sem staging/commit.

**Critério de pronto:** os 2 testes escritos (incluindo whitespace-only `" \t "` não registrando os três); vermelho pelo motivo declarado; verde exigido na Task 40.

---

## Fase 8: Registro no servidor (Task 40)

> **Execution:** non-blocking — level 8 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 40: Server — `registerDedicatedAIProviders` em `cmd/server/main.go`

**Goal:** registro condicional à **chave efetiva** — `OPENROUTER_API_KEY` → openrouter; `OPENCODE_API_KEY` → os dois providers Opencode; defaults por env; warn quando ausente ou quando a chave normaliza para vazia (padrão OpenAI; spec §6; critério 1; R6-4). As chaves são normalizadas com `egress.NormalizeAPIKey` no helper antes de decidir registrar e repassadas aos adapters (que normalizam novamente por defesa; B5-1).

**Depends on:** [34, 37, 39] ? `openrouter.NewProvider` (Task 34), `opencode.NewGoProvider`/`NewZenProvider` (Task 37) e testes que definem o contrato (Task 39).

**Files:**
- Modify: `cmd/server/main.go` (nova função `registerDedicatedAIProviders` ao lado de `buildCustomAIProvider` ~linha 2336; chamada no `main()` após o registro do Ollama ~linha 289; imports dos adapters e `"github.com/msgfy/linktor/internal/egress"`)

**Verify:** Run: `go test ./cmd/server/ -run TestRegisterDedicatedAIProviders -v` — Expected: PASS.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: `openrouter.NewProvider` (Task 34), `opencode.NewGoProvider`, `opencode.NewZenProvider` (Task 37); `service.AIProviderFactory`; `egress.NormalizeAPIKey`; testes da Task 39.
- Produces: `registerDedicatedAIProviders(aiFactory *service.AIProviderFactory)` (usada só pelo `main()`).

- [ ] **Step 1: Implementar o helper**

```go
// registerDedicatedAIProviders registers the OpenRouter and Opencode Go/Zen
// providers from env. OPENCODE_API_KEY registers both Opencode variants (the
// same key serves Go and Zen). Missing or effectively empty keys (trailing
// spaces/tabs trimmed) only warn (OpenAI pattern).
func registerDedicatedAIProviders(aiFactory *service.AIProviderFactory) {
	if key := egress.NormalizeAPIKey(os.Getenv("OPENROUTER_API_KEY")); key != "" {
		aiFactory.Register(openrouter.NewProvider(&openrouter.ProviderConfig{
			APIKey:       key,
			DefaultModel: os.Getenv("OPENROUTER_DEFAULT_MODEL"),
			SiteURL:      os.Getenv("OPENROUTER_SITE_URL"),
			AppTitle:     os.Getenv("OPENROUTER_APP_TITLE"),
		}))
		logger.Info("OpenRouter provider registered")
	} else {
		logger.Warn("OpenRouter API key not configured - provider unavailable")
	}
	if key := egress.NormalizeAPIKey(os.Getenv("OPENCODE_API_KEY")); key != "" {
		aiFactory.Register(opencode.NewGoProvider(&opencode.ProviderConfig{
			APIKey:       key,
			DefaultModel: os.Getenv("OPENCODE_GO_DEFAULT_MODEL"),
		}))
		aiFactory.Register(opencode.NewZenProvider(&opencode.ProviderConfig{
			APIKey:       key,
			DefaultModel: os.Getenv("OPENCODE_ZEN_DEFAULT_MODEL"),
		}))
		logger.Info("Opencode Go and Zen providers registered")
	} else {
		logger.Warn("OpenCode API key not configured - Opencode providers unavailable")
	}
}
```

- [ ] **Step 2: Chamar no `main()` após o bloco do Ollama** (~linha 289)

```go
	// Register dedicated global-credential providers (openrouter, opencode-go,
	// opencode-zen) when their API keys are configured.
	registerDedicatedAIProviders(aiFactory)
```

- [ ] **Step 3: Rodar e verificar**

Run: `go test ./cmd/server/ -run TestRegisterDedicatedAIProviders -v`
Expected: PASS — testes da Task 39.

- [ ] **Step 4: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** spec critério 1 + §6 + R6-4 — factory resolve por tipo quando a chave efetiva existe; sem key ou key que normaliza para vazia (`" \t "`), warn e provider não registrado (`GetForBot`/`Get` devolvem erro claro `AI provider not found`/`not available`, coberto pelos testes da Task 39).

---

## Fase 9: Env de exemplo (Task 41)

> **Execution:** non-blocking — level 9 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 41: Docs — variáveis no `.env.example`

**Goal:** `.env.example` documenta as novas vars (comentário em português, OPENCODE_API_KEY valendo para Go e Zen) e o repasse no Compose de produção (spec §6).

**Depends on:** [40] ? registro implementado e nomes finais das envs (Task 40).

**Files:**
- Modify: `.env.example` (fim do bloco "Provedores de IA", após `#LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS=false` linha 161 — não dividir o bloco: as linhas 158–161 ainda pertencem a ele)

**Verify:** Run (raiz do repo): `Select-String -Path .env.example -Pattern "OPENROUTER_API_KEY|OPENCODE_API_KEY"` — Expected: imprime as novas vars; `git diff --stat -- .env.example` lista só esse arquivo.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: nomes das envs do registro (Task 40).
- Produces: envs documentadas (Task 42 referencia a tabela de produção).

- [ ] **Step 1: Adicionar o bloco ao `.env.example`** (a nota final documenta o repasse no Compose de produção — `producao.md:275–290`)

```
# Provedores dedicados (globais por env). OPENCODE_API_KEY: a mesma chave vale
# para os dois provedores Opencode (Go e Zen).
# No Compose de produção, além do .env, acrescente estas variáveis ao bloco
# `environment` do backend em deploy/docker-compose.prod.yml (ver
# web/docs/docs/implantar/producao.md).
OPENROUTER_API_KEY=
#OPENROUTER_DEFAULT_MODEL=openai/gpt-4o-mini
#OPENROUTER_SITE_URL=
#OPENROUTER_APP_TITLE=
OPENCODE_API_KEY=
#OPENCODE_GO_DEFAULT_MODEL=deepseek-v4.1-flash
#OPENCODE_ZEN_DEFAULT_MODEL=deepseek-v4.1-flash-free
```

- [ ] **Step 2: Verificar**

Run (raiz do repo): `Select-String -Path .env.example -Pattern "OPENROUTER_API_KEY|OPENCODE_API_KEY"`
Expected: imprime as novas vars.
Run: `git diff --stat -- .env.example`
Expected: lista apenas `.env.example`, somente o bloco adicionado.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** `.env.example` documenta as vars e o repasse no Compose de produção; bloco existente não é dividido; nenhuma outra alteração.

---

## Fase 10: Docs de produção (Task 42)

> **Execution:** non-blocking — level 10 of the dependency graph. Each task here starts as soon as its `Depends on:` tasks are approved and committed and its files are free; it does not wait for the previous phase to finish or for its phase-mates. 1 task, one subagent, dispatched as soon as it is available.

### Task 42: Docs — guia de produção (repasse das envs no Compose)

**Goal:** `web/docs/docs/implantar/producao.md` cita as novas envs na tabela de variáveis não repassadas pelo Compose de produção (spec §6).

**Depends on:** [41] ? envs documentadas no `.env.example`, que a tabela espelha (Task 41).

**Files:**
- Modify: `web/docs/docs/implantar/producao.md` (linha ~284: linha "Bots com IA" da tabela "Variáveis que o Compose de produção não repassa")

**Verify:** Run (raiz do repo): `Select-String -Path web/docs/docs/implantar/producao.md -Pattern "OPENROUTER_API_KEY.*OPENCODE_API_KEY"` — Expected: imprime a linha atualizada; `git diff --stat -- web/docs/docs/implantar/producao.md` lista só esse arquivo.

**Commit (controller only):** O implementador deixa o arquivo sem staging/commit; o controlador commita apenas esse arquivo após o relatório, antes da revisão da task, seguindo "Commits do controlador".

**Interfaces:**
- Consumes: lista de envs documentadas na Task 41.
- Produces: guia de produção alinhado.

- [ ] **Step 1: Atualizar a linha da tabela** (~linha 284)

```markdown
| Bots com IA | `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `OLLAMA_BASE_URL`, `OPENROUTER_API_KEY` ou `OPENCODE_API_KEY` |
```

Não alterar o restante da página (a instrução de aplicar com `docker compose` já está logo abaixo, ~linha 290).

- [ ] **Step 2: Verificar**

Run (raiz do repo): `Select-String -Path web/docs/docs/implantar/producao.md -Pattern "OPENROUTER_API_KEY.*OPENCODE_API_KEY"`
Expected: imprime a linha atualizada.
Run: `git diff --stat -- web/docs/docs/implantar/producao.md`
Expected: lista apenas esse arquivo, somente a linha alterada.

- [ ] **Step 3: Entregar (sem commit)**

Relatar caminho, diff e saída. Sem staging/commit.

**Critério de pronto:** spec §6 (docs) — tabela de produção cita `OPENROUTER_API_KEY` e `OPENCODE_API_KEY`; nenhuma outra alteração na página.

---

## Commits do controlador (não numerado; aplicar após cada task e em cada rodada de correção)

- **Propriedade:** implementadores **nunca** executam `git add`, `git commit`, `git stash`, `git checkout` ou qualquer escrita no índice (`SKILL.md:461–472,522–567`). Cada task termina com o arquivo de `Files:` entregue e o relatório (caminho, diff, comandos/saídas); o controlador faz o staging e o commit.
- **Commits seriais por entrega elegível (SDD §§1–4, 6):** processar cada entrega inicial ou correção quando chegar. Com o relatório elegível (`DONE` ou `DONE_WITH_CONCERNS` após resolver as ressalvas), commitar seu arquivo assim que o controlador estiver livre, sem esperar IDs menores ou o restante da fase, e disparar a revisão dessa entrega. Assim que commit **e** aprovação estiverem registrados, reavaliar e despachar as dependentes que estiverem prontas (demais dependências aprovadas e commitadas, reservas e slot livres). Se a Task 5 entregar primeiro, seu commit e sua revisão não esperam a Task 4, nem a Task 11 espera a Task 4 para ser liberada.
- **Fallback só para harness batch-only:** na ausência de eventos por entrega, processar os resultados retornados pelo lote em ordem crescente de ID e reduzir o lote (até um agente, se preciso) para que o fim do lote não segure commit, revisão ou correção elegível. Registrar no ledger `Harness: batch-only — no arrival order; results in task-ID order`.
- **Gate do índice antes de CADA commit (B5-3; AGENTS.md:7–9):** na raiz do repo, rodar `code-review-graph update`; Expected: índice atualizado para a branch atual. Se a saída informar que o índice foi construído em outra branch, rodar `code-review-graph build`; Expected: índice reconstruído na branch atual. O gate vale também para **todos** os commits de rodada de correção (fix loop de task, achados do revisor da task, ajustes pedidos pelo revisor do PR). Nunca commitar sem rodar o gate.
- **Pathspec escopado (uma task, um arquivo):**
  - Antes de tocar no índice, conferir `git status --porcelain -uall` e `git diff --cached --name-only`, mapear as alterações às reservas e deixar os demais caminhos intactos. Se o caminho da task tiver versões staged e unstaged diferentes, resolver a proveniência antes de commitar (`SKILL.md` §3).
  1. Registrar `BASE_N = git rev-parse HEAD`.
  2. Arquivo novo (Create): `git add -N -- <arquivo>` (intent-to-add, sem conteúdo). Arquivo existente (Modify): não é preciso stage — `--only` usa a árvore de trabalho.
  3. `git commit --only -m "Task N: <mensagem da tabela>" -- <arquivo>` (o único caminho de `Files:`). `--only` registra apenas esse caminho e deixa qualquer outro staged intacto.
  4. Registrar `HEAD_N` — o par `BASE_N..HEAD_N` é o pacote de revisão da task.
  - Proibido: `git add -A`, `git commit -a`, bare `git commit`, `git reset`/`git restore --staged`/`git stash`, inferir range com `HEAD~1`.
- **Rodadas de correção:** rodar o gate do índice de novo e commitar com o mesmo pathspec e mensagem `Task N: <descrição do ajuste>` — o write set continua sendo o único `Files:` da task; um achado que exija escrever outro arquivo é defeito de plano (bloquear e escalar para revisão do plano, sem ampliar o write set).
- **Mensagens por task:**

| Task | Mensagem |
|---|---|
| 1 | `Task 1: Domínio - constantes de provider dedicados no entity.Bot` |
| 2 | `Task 2: Handlers - comentário de provider em CreateBotRequest` |
| 3 | `Task 3: Admin - union AIProvider com os três provedores dedicados` |
| 4 | `Task 4: MCP - union AIProviderType com os três provedores dedicados` |
| 5 | `Task 5: Adapters - testes do erro upstream tipado e diagnóstico sanitizado` |
| 6 | `Task 6: Adapters - testes do helper modelcatalog` |
| 7 | `Task 7: OpenAI client - testes de ExtraHeaders (fixos reservados)` |
| 8 | `Task 8: Service - campo ConversationID em CompletionRequest` |
| 9 | `Task 9: Admin - fallback estático de modelos na criação de bot` |
| 10 | `Task 10: Service - testes de validateProvider para os provedores dedicados` |
| 11 | `Task 11: Adapters - erro upstream tipado com diagnóstico sanitizado` |
| 12 | `Task 12: Adapters - helper modelcatalog com cache, retry guard atômico e User-Agent` |
| 13 | `Task 13: OpenAI client - ExtraHeaders (fixos reservados)` |
| 14 | `Task 14: Handlers - testes da allowlist e fail-closed dos dedicados` |
| 15 | `Task 15: Usecase - teste de propagação de ConversationID no GenerateAIResponse` |
| 16 | `Task 16: Admin - fallback estático de modelos no detalhe do bot` |
| 17 | `Task 17: Service - validateProvider aceita os provedores dedicados` |
| 18 | `Task 18: OpenAI client - testes do opt-in de leitura limitada em erro` |
| 19 | `Task 19: Handlers - allowlist /ai/complete com os três provedores dedicados e fail-closed` |
| 20 | `Task 20: Usecase - ConversationID propagado no GenerateAIResponse` |
| 21 | `Task 21: Adapters - testes do provedor OpenRouter` |
| 22 | `Task 22: Adapters - testes do client dedicado do Opencode` |
| 23 | `Task 23: Admin - catalogo dinamico no detalhe do bot e preservacao no save` |
| 24 | `Task 24: Admin - dropdown dinâmico de modelos na criação de bot` |
| 25 | `Task 25: OpenAI client - opt-in de leitura limitada e best-effort em erro` |
| 26 | `Task 26: Handlers - pin de GetModels para os provedores dedicados` |
| 27 | `Task 27: Service - teste de ConversationID em processAIMessage` |
| 28 | `Task 28: Adapters - client dedicado do Opencode com sessao, UA, timeout e diagnostico` |
| 29 | `Task 29: Docs - lista de providers em bots-e-ia.md` |
| 30 | `Task 30: Docs - regeneracao do Swagger (docs.go)` |
| 31 | `Task 31: Docs - regeneracao do Swagger (swagger.json)` |
| 32 | `Task 32: Docs - regeneracao do Swagger (swagger.yaml)` |
| 33 | `Task 33: Service - processAIMessage preenche ConversationID` |
| 34 | `Task 34: Adapters - provedor OpenRouter com atribuição, catálogo e diagnóstico sanitizado` |
| 35 | `Task 35: Adapters - testes dos provedores Opencode Go/Zen` |
| 36 | `Task 36: Service - testes do diagnóstico sanitizado e causa dedicada no TestBot` |
| 37 | `Task 37: Adapters - provedores Opencode Go/Zen com sessao, catalogo e timeout` |
| 38 | `Task 38: Service - TestBot propaga diagnóstico upstream e causa de provider dedicado ausente` |
| 39 | `Task 39: Server - testes do registro dos provedores dedicados por env` |
| 40 | `Task 40: Server - registro dos provedores dedicados por env (chave efetiva)` |
| 41 | `Task 41: Docs - vars dos provedores dedicados no .env.example` |
| 42 | `Task 42: Docs - repasse das envs no guia de producao` |

## Gate final de UI (controlador; não numerado; executar após todas as tasks — em especial após as Tasks 9, 16, 17, 23, 24 de UI e o registro nas Tasks 39–40; não é pré-condição de commit)

Roteiro manual consolidado das antigas Tasks 7/8 (repo sem infra de testes de UI). Executar com o backend de pé e configurado (ex.: `OPENCODE_API_KEY`/`OPENROUTER_API_KEY`) e o admin rodando; registrar o resultado na evidência da revisão. Falha → volta para a task dona (Task 23 detalhe; Task 24 criação) e é commitada pelo controlador no protocolo acima.

**Criação (`bots/page.tsx`, Task 24):**

1. **Catálogo dinâmico:** com o backend configurado (ex.: `OPENCODE_API_KEY`), abrir o diálogo de criação, selecionar Opencode Go → `GET /ai/providers/opencode-go/models` popula o dropdown; escolher um modelo do catálogo que **não** está no fallback estático (ex.: `kimi-k3`) e salvar. Expected: bot criado com o modelo escolhido (payload usa o ID do catálogo).
2. **Erro/lista vazia:** reabrir o diálogo com a requisição bloqueada no DevTools ou respondendo `models: []` → o dropdown mostra o fallback estático do `providerConfigs`; após concluir a carga, o envio fica habilitado para um modelo do fallback. Expected: formulário utilizável; nenhum modelo some.
3. **Escolha explícita durante a carga (R3):** segurar o GET dedicado com throttling e controlar `data.models` com override da resposta. Antes de concluir, selecionar deliberadamente um modelo do fallback diferente do default; botão bloqueado, nenhum POST. Retomar com catálogo não vazio que **omite** a escolha → o mesmo ID permanece visível, inválido e desabilitado como opção, com `aria-invalid`; não há substituição silenciosa nem envio. Escolher um ID do catálogo → botão habilita e o payload usa o ID escolhido. Repetir com catálogo que **contém** a escolha → a seleção não muda e o envio habilita ao concluir. Repetir o caso de erro/lista vazia para confirmar que a escolha do fallback continua válida ao concluir.
4. **Troca de provider com resposta pendente:** com a requisição do catálogo pendente, trocar o provider antes da resposta chegar → a resposta antiga é descartada pelo request id e o dropdown passa a mostrar as opções/catálogo do novo provider. Expected: nenhuma opção do provider antigo sobrescreve o novo dropdown.

**Detalhe (`bots/[id]/page.tsx`, Task 23):**

5. **Reabrir e salvar modelo fora do fallback:** com o backend configurado (ex.: `OPENCODE_API_KEY`), criar um bot `opencode-go` escolhendo no dropdown um modelo do catálogo que **não** está no fallback estático (`kimi-k3`, vindo de `GET /ai/providers/opencode-go/models`); salvar. Reabrir `/bots/[id]` → o seletor de provider está em Opencode Go, o GET do catálogo é refeito na abertura, o seletor de modelo está **habilitado**, lista o catálogo e exibe o modelo salvo; escolher outro modelo do catálogo e salvar **sem trocar de provider** → 200 e o novo modelo persiste após recarregar. Expected: modelo salvo visível, editável e persistido.
6. **Erro/lista vazia:** reabrir o detalhe com o catálogo falhando (requisição bloqueada no DevTools) ou respondendo `models: []` → o dropdown cai no fallback estático do `providerConfigs`, o modelo salvo continua exibido (incluído nas opções) e o salvar continua habilitado. Expected: formulário utilizável; nenhuma opção some/limpa o modelo salvo.
7. **Troca de provider com resposta pendente:** com a requisição do catálogo pendente (throttling no DevTools), trocar o provider (ex.: `opencode-go` → `openrouter`) antes da resposta chegar → a resposta antiga é descartada pelo request id e o dropdown passa a mostrar as opções/catálogo do novo provider. Expected: nenhuma opção do provider antigo sobrescreve o novo dropdown.
8. **Escolha explícita durante a carga (detalhe):** segurar o GET dedicado com throttling e controlar `data.models` com override da resposta. Antes de concluir a carga, selecionar deliberadamente um modelo do fallback diferente do salvo/atual; o botão fica bloqueado e nenhum PUT é enviado. Retomar com catálogo não vazio que **omite** a escolha → o mesmo ID permanece visível, inválido e desabilitado como opção, com `aria-invalid`; não há substituição silenciosa nem envio. Escolher um ID do catálogo → botão habilita e o payload do PUT usa o ID escolhido. Repetir com catálogo que **contém** a escolha → a seleção não muda e o salvar habilita ao concluir. Repetir o caso de erro/lista vazia para confirmar que a escolha do fallback continua válida ao concluir.
9. **Save sem alterações efetivas e save com PUT de configuração (B5-2/R6-3):** abrir um bot `opencode-go` salvo com modelo do catálogo fora do fallback e confirmar que o dropdown dinâmico lista o catálogo completo.
   - (a) Trocar o modelo para outro e voltar ao modelo salvo; clicar em Salvar → `botPayload` e `configPayload` ficam vazios. Confirmar no log de rede que não houve PUT de bot/config nem novo GET do catálogo; o botão volta a desabilitar e o catálogo dinâmico **continua visível** (não cai no fallback estático), com o modelo salvo selecionado e editável.
   - (b) Após a carga inicial, **bloquear o GET do catálogo no DevTools** e limpar o log de rede; alterar uma configuração real (ex.: temperatura) no mesmo provider e salvar. Confirmar o PUT `/bots/:id/config` e o refetch do detalhe, sem nova tentativa de GET do catálogo: o efeito depende de `loadedBotId` (`bot?.id`) + `activeProvider`, não da referência de `bot`. O catálogo dinâmico, incluindo modelos fora do fallback, **continua visível e selecionável**; `resetModelDraft` não limpa `customModels` no mesmo provider dedicado.
   Expected: catálogo preservado após save sem alterações efetivas e após PUT de configuração no mesmo provider; nenhuma perda para o fallback.

## Gate de verificação do controlador (não numerado; executar após todas as Tasks 1–42)

**Goal:** confirmar os critérios de aceite globais (9, 11), a integridade de toda a branch e a evidência do roteiro manual do admin antes do PR. Não escreve arquivo próprio: achados voltam à task dona e são commitados pelo controlador no protocolo de "Commits do controlador" (gate do índice antes do commit).

- [ ] **Step 1: Build e testes Go (pacotes afetados)**

Run: `go build ./...`
Expected: PASS.

Run: `go test ./internal/domain/entity/ ./internal/application/service/ ./internal/application/usecase/ ./internal/adapters/ai/... ./internal/api/handlers/ ./cmd/server/`
Expected: PASS — os pacotes tocados pela branch (a própria spec "Verificação" lista só estes). Testes de regressão do `openai` passam **sem alteração de asserção** (critério 9).

**Baseline conhecida fora de escopo:** a base limpa já tem 4 falhas pré-existentes em `webchat`, `whatsapp`, `whatsapp_official` e `storage` (confirmadas pelo revisor). O executor **não** conserta pacote alheio; `go test ./...` completo não é critério de pronto.

- [ ] **Step 2: Lint**

Run: `golangci-lint run`
Expected: limpo (critério 11; config `.golangci.yml`).

- [ ] **Step 3: Typecheck frontend/MCP (R6-5/R7-4)**

Run (no diretório `web/admin`): `npm exec -- tsc --noEmit --incremental false`
Expected: exit 0.
Run (raiz do repo): `npm run typecheck --prefix mcp/linktor-mcp-server`
Expected: exit 0.

- [ ] **Step 4: Sanity greps (critérios 1, 8, 9, B5-1 e R6-4)**

Run (raiz do repo):
```powershell
Select-String -Path internal/api/handlers/ai.go -Pattern "AIProviderOpenRouter|AIProviderOpenCodeGo|AIProviderOpenCodeZen"
Select-String -Path .env.example -Pattern "OPENROUTER_API_KEY|OPENCODE_API_KEY"
Select-String -Path internal/application/service/bot.go -Pattern "AIProviderOpenRouter"
Select-String -Path docs/swagger.json -Pattern "opencode-go"
Select-String -Path internal/adapters/ai/upstreamerr/upstreamerr.go, internal/adapters/ai/openrouter/provider.go, internal/adapters/ai/opencode/client.go, internal/adapters/ai/opencode/provider.go, cmd/server/main.go -Pattern "NormalizeAPIKey"
```
Expected: allowlist, `.env.example`, `validateProvider`/`TestBot`, o schema Swagger e os cinco pontos de normalização da chave efetiva (upstreamerr/OpenRouter/Opencode client/provider e registro no `main.go` — B5-1/R6-4) citam os mecanismos esperados.

- [ ] **Step 5: Diff cirúrgico (critério 9)**

Run: `git diff main...HEAD --stat -- internal/adapters/ai/openai/ internal/adapters/ai/anthropic/ internal/adapters/ai/ollama/`
Expected: apenas `internal/adapters/ai/openai/client.go` (+`client_test.go`) modificado; anthropic/ollama intocados. Nenhum outro arquivo de comportamento existente fora do previsto em `File Structure`.

- [ ] **Step 6: Evidência do Gate final de UI (critério 10; B5-2; R6-3)**

Confirmar que o roteiro consolidado do **Gate final de UI** (itens 1–9; executado após todas as tasks, em especial após as Tasks 9, 16, 17, 23, 24 e o registro nas Tasks 39–40) foi rodado sem defeito — em especial o item 9 (save sem alterações efetivas e save com PUT de configuração no mesmo provider mantêm o catálogo dinâmico do detalhe, sem cair no fallback). Expected: resultado registrado na evidência da revisão; qualquer falha volta para a task dona.

- [ ] **Sem commit nesta etapa** — correções eventuais pertencem à task dona do arquivo e seguem o protocolo de "Commits do controlador" (gate `code-review-graph update`/`build` antes do commit).

**Critério de pronto:** critérios 9 e 11 da spec + critério 10 evidenciado; branch pronta para revisão (`revisor-senior` no PR).

---

## Observações para o revisor

> **Correções R7 (segunda rejeição do ciclo reiniciado, `plan-review-r7-verdict.md`):**
> - **R7-1:** "Commits do controlador" processa entregas elegíveis conforme chegam, com commits seriais, pathspec e gate `update`/`build` também nas correções; dependentes saem após commit e aprovação, sem esperar IDs menores. Ordenação por ID só no fallback batch-only do SDD.
> - **R7-2:** Task 23, Step 1, mantém `botId` da rota para a query/mutations e usa `loadedBotId = bot?.id` no efeito e na chave do catálogo. Typecheck do admin mantido; Gate final de UI 9(a)/(b) cobre save sem PUT e PUT real com GET do catálogo bloqueado.
> - **R7-3:** Tasks 2 (`CreateBotRequest`) e 8 (`CompletionRequest`) verificam alvos focados com `-run`, sem depender dos vermelhos das Tasks 14 e 10. Tasks 10/27/36 já executavam apenas os alvos da rodada; as suítes completas ficam nas implementações que fecham os vermelhos, como 19/17/33/38, e no gate global. DAG e fases inalterados.
> - **R7-4:** Global Constraints, Setup, Tasks 3/9/16/23/24 e gate global usam `--noEmit --incremental false` no admin, sem gravar `tsconfig.tsbuildinfo`; comando do MCP inalterado.

> **Correções R6 (primeira rejeição do ciclo reiniciado, veredito `plan-review-r6-verdict.md`) → corrigido:**
> **R6-1 (DAG vs pré-flight SDD):** o plano agora tem 42 tasks, cada uma gravando exatamente um arquivo (código **ou** teste), com IDs 1–42, todas as arestas para IDs menores e fases recalculadas (`1 + max(dep)`): Fase 1 (1–8), Fase 2 (9–15), Fase 3 (16–22), Fase 4 (23–32), Fase 5 (33–35), Fase 6 (36–37), Fase 7 (38–39), Fase 8 (40), Fase 9 (41), Fase 10 (42). Tasks de teste (5, 6, 7, 10, 14, 15, 18, 21, 22, 27, 35, 36, 39) escrevem o teste (vermelho pelo motivo declarado) e a task de implementação dependente o faz passar; tasks sem teste próprio verificam com teste existente/probe sem escrita. A antiga Task 20 (verificação global sem arquivo) virou o "Gate de verificação do controlador" não numerado, após o DAG. Todo arquivo do File Structure está mapeado às tasks que o gravam; nenhum arquivo sem task; nenhuma task sem arquivo. Mapa 20→42 na Decisão 17.
> **R6-2 (commits vs fluxo SDD):** removidos todos os `git add`/`git commit` das tasks; cada task termina com entrega + relatório (o implementador nunca faz staging/commit). A seção "Commits do controlador" documenta ordem serial, pathspec `git add -N -- <novo>` + `git commit --only -m "Task N: ..." -- <arquivo>`, mensagens das 42 tasks e o gate `code-review-graph update` (fallback `build`) antes de CADA commit do controlador, incluindo commits de rodada de correção. Os roteiros manuais das Tasks 7/8 saíram das tasks e viraram o "Gate final de UI" consolidado (itens 1–9), executado após as tasks de UI e o registro (Tasks 39–40), fora do caminho de commit.
> **R6-3 (detalhe perde catálogo após PUT no mesmo provider):** Task 23 vincula a carga ao ID de `bot?.id` (nomeado `loadedBotId` após R7-2) + `activeProvider`, não ao objeto `bot` inteiro. O fetch só limpa `customModels` quando a chave de catálogo muda (`loadedCatalogKeyRef`); um PUT de configuração que troca a referência de `bot` (`service/bot.go:658–680`; refetch em `bots/[id]/page.tsx:348–368`) não reexecuta a carga nem limpa o catálogo, e um GET que falhe não deixa só o fallback. A guarda do `resetModelDraft` (B5-2) permanece e cobre os dois casos (sem PUT e com PUT). O Gate final de UI item 9(b) cobre o save de configuração com o GET bloqueado mantendo o catálogo carregado (spec §7, critério 10). Fecha o B5-2 restante.
> **R6-4 (teste de chave vazia + registro):** fixture da chave vazia no OpenRouter trocado para `" \t "` (Task 21), com nota explícita de que `"sk \t "` normaliza para `"sk"` (`policy.go:82–88`); o helper de registro (Task 40) usa `egress.NormalizeAPIKey(os.Getenv(...))` e só registra/warn conforme a chave efetiva (vazia → warn + NÃO registra; spec §6); os testes da Task 39 cobrem `""` e `" \t "` (whitespace-only) → `AI provider not found` para os três (`openai.Client.IsConfigured` aceita qualquer chave não vazia — `client.go:398–403` — por isso a normalização acontece antes do registro).
> **R6-5 (gate TypeScript):** Setup, Tasks 3, 9, 16, 23, 24 e Gate de verificação resolvem o `tsc` instalado em `web/admin` com `npm exec` nesse diretório (R7-4 acrescenta `--incremental false` aos comandos vigentes); o gate do MCP permanece `npm run typecheck --prefix mcp/linktor-mcp-server`.
> **Retestes preservados:** B1–B8, R1–R5 e B5-1..B5-4 seguem endereçados — reserva atômica/GET fora do mutex/teste por canais (Tasks 6/12); opt-in `ErrorBodyReadLimit` só no OpenRouter com teste legado `read response: %w` e teto antes da leitura (Tasks 17/18/25/34); headers fixos reservados sem `OrgID` (Tasks 7/13); matriz dos três dedicados + fail-closed escopado + regressão Ollama (Tasks 14/19); pin `GetModels` (Task 26); `GetForBot` com/sem chave + whitespace-only (Tasks 39/40); `TestBot` com causa dedicada sem mudar legados (Tasks 36/38); fixtures completos service/usecase (Tasks 27/15); gate de Swagger separando baseline/feature (Tasks 30–32); nota Compose (Tasks 41/42); UA no catálogo e no chat + timeout configurável (Tasks 22/28/35/37); escolha explícita durante a carga (Tasks 23/24); preservação do modelo salvo fora do fallback (Task 23). B5-2 agora cobre também o PUT (R6-3); B5-3 integrado ao fluxo do controlador (R6-2).

> **Reescrita após terceira rejeição (r5, veredito `plan-review-r5-verdict.md`): REJEITADO → plano reescrito em 20 subtasks de responsabilidade única.**
> Reescrita (AGENTS.md passo 4): o design validado não mudou; as 13 tasks antigas foram reparticionadas em 20 tasks com write set pequeno, foco único e DAG sem ciclos (mapa completo na Decisão 16): `1→1; 2→2; 3→3+4; 4→5; 5→6+7+8; 6→9+10; 7→11; 8→12+13; 9→14; 10→15+16; 11→17; 12→18+19; 13→20`. Tasks que compartilham arquivo são serializadas por dependência (1→9→11 em `service/bot.go`; 3→4 em `openai/client.go`; 6→7 e 6→8 em arquivos distintos das duas páginas; 12→13 em `ai_test.go`; 15→16 em `opencode`; 1/12→19). *(Histórico; numeração posterior a r6 na Decisão 17.)*
> B5-1 (redação da chave efetiva): `egress.NormalizeAPIKey` (trim de espaços/tabs finais; `internal/egress/policy.go:82–88`) aplicado nos caminhos dedicados para envio e redação — Global Constraints (item "Chave efetiva nos dedicados"), Decisão 14, Task 11 (`New`/`Wrap` normalizam a key antes do `ReplaceAll` + `TestUpstreamError_New_RedactsEffectiveKey`), Task 34 (`NewProvider` normaliza antes do `openai.Client` e do `Wrap` + `TestOpenRouterProvider_RedactsEchoedEffectiveKey`), Task 28 (`newClient` normaliza para `Authorization` e `upstreamerr.New` + `TestClient_Chat_NormalizesEffectiveKeyAndRedactsEcho`), Task 37 (`IsAvailable`/key efetiva + `TestOpencodeProvider_IsAvailableUsesEffectiveKey`), Task 40 (registro pela chave efetiva), Gate de verificação (grep). Legado intacto: `openai.Client` não-custom continua com key bruta; `custom` já normalizava.
> B5-2 (detalhe perde catálogo após save sem alterações): Task 23 Step 3 altera `resetModelDraft` para só chamar `invalidateCustomModels()` quando `activeProvider !== bot?.provider` ou quando o provider não é dinâmico; com mesmo provider dedicado, `customModels` é preservado; R6-3 acrescenta o efeito ligado a `bot.id` + provider efetivo. Coberto no Gate final de UI item 9(a)/(b).
> B5-3 (gate do índice de código, AGENTS.md:7–9): Global Constraints, Setup e "Commits do controlador" repetem `code-review-graph update` com fallback `build` e Expected; aplicado pelo controlador antes de cada commit (incluindo rodadas de correção).
> B5-4 (evidência do diff `17a1855..68657b3`): item de evidência para o revisor, sem mudança de plano; a spec permanece intocada (o delta mínimo aprovado da decisão 3/§3 já estava em `68657b3`).
> Nada de B1–B8 (r2/r3), R1–R5 (r4), B8 (r4) ou dos acordos anteriores foi regredido: retry guard atômico com teste determinístico por canais (Tasks 6/12); opt-in `ErrorBodyReadLimit` só no OpenRouter com teste legado `read response: %w` (Tasks 18/25/34); teto de leitura antes de acumular corpo (Tasks 18/25/22/28); nomes de header fixos reservados mesmo sem `OrgID` (Tasks 7/13); matriz dos três dedicados + fail-closed escopado + regressão Ollama (Tasks 14/19); pin `GetModels` (Task 26); `GetForBot` com/sem chave (Tasks 39/40); mensagem `TestBot` dedicada sem mudar legados (Tasks 36/38); fixtures completos no service/usecase (Tasks 27/15); gate de Swagger separando baseline/feature (Tasks 30–32); nota Compose (Tasks 41/42); UA no catálogo e no chat + timeout configurável (Tasks 6/12/22/28/35/37); escolha explícita durante a carga (Tasks 23/24); preservação do modelo salvo fora do fallback (Task 23).

> **Segunda rejeição de 2026-12-17 (R2 do ciclo, veredito r4): REJEITADO → corrigido no plano.**
> R1/B2: opt-in `ErrorBodyReadLimit` formalizado na decisão 3/§3 da spec e ativado só no OpenRouter, mesmo sem atribuição; Task 18 cobre `read response: %w` legado e status/corpo parcial no dedicado, Task 11 cobre diagnóstico redigido.
> R2: Tasks 18/25/22/28 limitam bytes antes de acumular a resposta não-200, com testes de leitura excessiva, interrupção, status e redação (constante na Task 11).
> R3: Tasks 23/24 mantêm a escolha explícita durante o GET, validam após a resposta antes de permitir envio e cobrem no roteiro manual (critério 10).
> R4/B8: Tasks 30–32 comparam publicado → base regenerada e base regenerada → feature, com deltas permitidos explícitos. A baseline foi reproduzida com `swag v1.16.4` em `385bedc`, inclusive os dois schemas de update e o drift de `custom`.
> R5: Task 6 expira a tentativa inicial via fixture, mantém guard de 1 min e coordena o GET bloqueado por canais, sem `Sleep`.
> (As referências de número de task deste bloco correspondem ao plano da época; o mapa para a numeração reescrita está nas Decisões 16/17.)

> **Revisão r2/r3 de 2026-12-17 (revisor-senior): REJEITADO → corrigido (8 bloqueios; registro histórico, B2/B8 supersedidos pela revisão acima).**
> B1: retry guard do `modelcatalog` agora reserva a tentativa sob mutex, faz o GET fora do lock e inclui `TestCatalog_Models_ConcurrentRetrySingleFetch` provando um único retry sob concorrência (Task 12).
> B2: leitura best-effort com preservação de status/corpo parcial em respostas não-200 no `openai.Client` (Task 25, alinhada à spec §5/critério 7 — decisão 12), `upstreamerr.Wrap` recupera o status do prefixo `API error (<status>):` (Task 11), envelope Opencode retém `error.type` (`MissingSessionID`/`EntitlementError`) e lê o corpo best-effort (Task 28); testes de corpo interrompido e redação nas Tasks 5/11/18/22/25/28 (cliente legado preservado no caminho 200 e `postCustom`).
> B3: detalhe do bot carrega o catálogo do provider dedicado ativo na abertura (`useEffect`), preserva o modelo salvo (inclusive fora do fallback/catálogo), habilita a edição do modelo sem trocar de provider e inclui roteiro de verificação manual (Task 23 + Gate final de UI).
> B4: Task 27 usa `ConversationContextService` real sobre `mockConversationContextRepository` (fixture válido), inputs completos (`TenantID`/`ChannelID`/`ConversationID`), fake registrado e fakes que respondem aos métodos exercitados no caminho do `Execute` — os testes chegam ao `Complete`.
> B5: `modelcatalog.NewCatalog(modelsURL, userAgent)` envia UA apenas quando configurado (Opencode passa `linktor/1.0`, sem credenciais; OpenRouter passa vazio); `opencode.ProviderConfig.Timeout` configurável com default de 60s para chat; ambos verificados com httptest (Tasks 12/28/37).
> B6: nomes fixos (`Content-Type`, `Authorization`, `OpenAI-Organization`) ficam reservados mesmo quando omitidos (ex.: sem `OrgID`); teste nil compara com baseline equivalente (`nil` vs `{}`) e não com o `r.Header` inteiro (Tasks 7/13).
> B7: matriz dos três dedicados (modelo válido/desconhecido/catálogo vazio) + regressão Ollama com catálogo vazio (Tasks 14/19); `GetForBot` com e sem chave (Tasks 39/40); `TestBot` expõe a causa do `GetForBot` para os três dedicados e mantém a mensagem dos legados (Tasks 36/38).
> B8: Tasks 29/42 atualizam a lista de providers e o guia de produção; Tasks 30–32 regeneram `docs/docs.go`/`swagger.json`/`swagger.yaml` com o comando de `VERIFICACAO_FINAL.md:91` e verificam descrições/enum (`entity.Bot`, `CreateBotRequest`, `AIProviderType`); comentário de `CreateBotRequest.Provider` incluído na Task 2.
> Compose (sugestão aceita): nota no `.env.example` (Task 41) e linha "Bots com IA" da tabela de `producao.md` atualizada na Task 42.
> (As referências de número de task acima correspondem ao plano da época; o mapa para a numeração reescrita está nas Decisões 16/17.)

> **Revisão de 2026-12-17 (revisor-senior): REJEITADO → corrigido (referências de task da época; mapa nas Decisões 16/17).** B1 resolvido: fail-closed de catálogo vazio agora é implementado em `modelAllowed`, **escopado aos três providers dedicados** (Ollama/legado mantêm o escape hatch de lista vazia — critério 9); a premissa "guardas existentes cobrem fail-closed" era falsa (`ai.go:104-106` devolve `true` com lista vazia). M1: teste de pin `GetModels` adicionado (Task 26). M2: `go test` do Gate de verificação escopado aos pacotes afetados + baseline das 4 falhas pré-existentes registrada. M3: inserção no `.env.example` após a linha 161 (fim do bloco; Task 41). M4: redação do estado `customModels` corrigida (Task 24).

1. **Defaults internos do Opencode** (decisão 3): `deepseek-v4.1-flash` (Go) e `deepseek-v4.1-flash-free` (Zen) não vêm da spec — escolhidos da pesquisa de catálogo dela; envs sobrepõem. → **Validados pelo revisor; manter.**
2. **Teste de registro em `cmd/server`** executa GET real contra endpoint público de catálogo (decisão 5; nenhuma credencial enviada, asserções independentes do resultado; latência pior-caso ~15s documentada). → **Aceito pelo revisor**; a alternativa sem rede (extrair só o mapeamento env→config como função pura) fica documentada como opção.
3. **Gaps pré-existentes não corrigidos** (fora do escopo da spec, S3): `custom` ausente da union MCP e das listas de docs; `custom` também não está em `allowedProviders` hoje. → **Confirmado: ficam de fora.**
4. **Spec §4 cita `GET {base}/models` na descrição do client Opencode**, mas também manda `Models()` via helper de catálogo — o plano implementa o fetch só no `modelcatalog` compartilhado (decisão 6; evita código morto). → **Confirmado pelo revisor.**
5. **Leitura best-effort no `openai.Client` além de `ExtraHeaders`** (decisão 12): a decisão 3/§3 da spec agora registra o opt-in exclusivo do OpenRouter para chat/embedding não-200. O teto atua antes da leitura, inclusive quando o corpo não é interrompido. Sem opt-in, mantêm-se o erro de leitura e as requests legadas; 200 e `postCustom` não mudam.
