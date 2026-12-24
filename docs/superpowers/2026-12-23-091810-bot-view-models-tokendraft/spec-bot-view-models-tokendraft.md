# Spec — PR 5: campos de IA unificados e [Ver modelos] sobre o modelo `tokenDraft` do #159

**Origem:** PR 5 do fluxo de port (`docs/superpowers/2026-12-22-200949-port-workflow/spec-port-workflow.md`, seções 2, 6 e 7); fork PR #42 (`25d6efd2`, "unifica campos de IA e [Ver modelos] nos formulários de bot"; spec/plano originais em `docs/superpowers/2026-12-21-113715-bot-view-models/`).
**Branch:** `feat/bot-view-models-upstream` — branch novo, topo da cadeia, criado sobre `feat/owner-chip-name-row-upstream` (PR 14, tip `626b27ac`). O PR no repositório pai (`edsonmartins/linktor`) tem base `main`.
**Escopo técnico:** apenas `web/admin/**` (frontend Next.js). O backend Go não muda.

## 1. Contexto

- O PR #42 do fork unificou os campos de IA do modal de criação (`CreateBotDialog` em
  `web/admin/src/app/(dashboard)/bots/page.tsx`) e da página de edição
  (`web/admin/src/app/(dashboard)/bots/[id]/page.tsx`) em `BotModelFields` +
  `useBotModelDiscovery`, trocou o botão **[Validar]** e o auto-load silencioso por
  **[Ver modelos]** (com toast de erro e descarte de respostas obsoletas) e removeu o switch
  **"Endpoint sem autenticação"**, derivando `tokenless` do custom (URL alterada ou "Limpar token
  do bot").
- O fork nunca teve o upstream **#159** (`939d0493`, "estilo da API custom (Chat Completions |
  Responses)"). O #159 (já presente na cadeia) introduziu, entre outros pontos:
  - o campo **Padrão da API** (`CustomApiStyleField`) e `BotConfig.custom_api_style`;
  - o modelo **`tokenDraft`** em `bots/[id]/page.tsx`: `{ provider, destination, value } | null`,
    com `token` derivado (`''` quando o provedor ou o destino normalizado do custom diverge do
    rascunho), `setToken` gravando o draft e um `useEffect` que descarta o draft quando
    `activeProvider`/`tokenDestination` mudam — um refetch não carrega o token digitado para outro
    provedor/destino;
  - `probeSnapshots`, `validatedProbeKey`, `pendingStyleValidation` e o gating de salvar do custom
    (409 de snapshots/revisão, `custom_api_key_revision`, `original_custom_base_url`/
    `original_custom_api_style`);
  - o estado `customTokenless` controlado pelo **switch** "Endpoint sem autenticação", o
    `useEffect` de auto-load (custom via `POST /ai/custom-models`, demais provedores via
    `POST /ai/providers/:provider/validate`) e o botão **[Validar]** com toasts
    `tokenAccepted`/`tokenRejected`.
- A cadeia também já tem o **PR 6** (`5cccc393`, "padronizar saída em 64.000 tokens e padrão Chat
  Completions"), que fixou `DEFAULT_CUSTOM_API_STYLE = 'chat_completions'` nos quatro pontos da
  criação (`bots/page.tsx`) e o fallback de exibição de `max_tokens` em 64.000. A spec original do
  fork #42 previa default **`responses`** em custom novo/sem estilo salvo; esse ponto foi
  **superado pelo PR 6** no pai e não deve ser revertido.
- O diff do fork #42 foi escrito sobre a base do fork (que tem o estilo da API, mas com estado
  `token` simples — o #42 adiciona `lastDestination` —, sem `tokenDraft`, e com default
  `responses`). Ele não aplica limpo sobre a página de edição da cadeia; o trabalho do PR 5 é
  portar o comportamento do #42 refatorando a região de campos de IA **sobre o `tokenDraft` do
  #159**, preservando #159 + PR 6 + PR 7 (modal de teste) e sem tocar no backend.
- `ProviderTokenField` (`web/admin/src/components/provider-token-field.tsx`) é compartilhado por
  criação, edição e `AIProvidersSettings` (`web/admin/src/components/ai-providers-settings.tsx`).
  Na cadeia ele exige `onValidate`/`validating`, renderiza badge `opcional` via
  `optional`/`optionalLabel`, e aceita `disabled`/`validateDisabled` (usados só pelo switch do
  custom na edição).
- `POST /api/v1/ai/providers/:provider/validate` (`AIHandler.ValidateProviderModels`,
  `internal/api/handlers/ai.go`) já devolve `{ provider, models }` com a precedência de credencial
  `api_key` > override salvo do bot (`bot_id`, somente no mesmo destino normalizado) > credencial
  global > env; no custom aceita `base_url`, `api_style` e `tokenless: true`, e faz o probe do
  estilo escolhido. `CreateBotRequest` não tem `tokenless` (`custom_api_key` vazio cria endpoint
  sem autenticação). `UpdateBotRequest` aceita `tokenless: true`, `custom_api_key` ou
  vazio/`__redacted__` (preserva apenas na mesma URL normalizada), `custom_api_key_revision`,
  `original_custom_base_url` e `original_custom_api_style`.

## 2. Objetivo

Levar ao repositório pai o comportamento entregue pelo fork #42 — campos de IA unificados,
**[Ver modelos]** como única ação de validação/listagem (com erros em toast), remoção do switch
"Endpoint sem autenticação" e derivação de `tokenless` — **refatorando a região de campos de IA
sobre o modelo `tokenDraft` do #159**, com e2e combinado que cobre tanto os comportamentos do #159
(estilo da API, snapshots/409, revisão, token vinculado a provedor/destino) quanto os do #42
(labels unificados, [Ver modelos], toast/fallback, stale guard, `tokenless` derivado, clear
pendente), preservando os defaults atuais do pai (Chat Completions na criação, 64.000 tokens).

## 3. Requisitos

### R1 — Componentes compartilhados e paridade total entre criação e edição

- Extrair um hook/controlador de descoberta `web/admin/src/hooks/use-bot-model-discovery.ts` e um
  componente de campos `web/admin/src/components/bot-model-fields.tsx`, usados tanto pelo
  `CreateBotDialog` quanto pela página de edição.
- As duas telas NÃO podem duplicar: markup e estilos dos campos, labels/hints, montagem do request
  de validação, guarda contra respostas obsoletas, estado de loading, tratamento de sucesso e
  toast de erro.
- Campos, ordem, rótulos, hints, layout e comportamento são idênticos nas duas telas:
  1. **Provedor de IA** (select com os provedores do registry `GET /ai/providers`).
  2. **Padrão da API** (somente `custom`): `CustomApiStyleField` com `Chat Completions` e
     `Responses`. Default do pai: **`chat_completions`** em custom novo/sem estilo salvo (PR 6);
     bot com estilo salvo (ou dormente em `bot.config.custom_api_style`) carrega o estilo salvo
     (ausente = `chat_completions`, legado). A nota de compatibilidade
     (`customApiStyleLegacyNote`) só aparece para bot **originalmente `custom`** sem estilo
     persistido (`bot.provider === 'custom' && !hasSavedCustomApiStyle`); um bot não-custom
     convertido mostra a ajuda normal da opção.
  3. **URL base** (somente `custom`), placeholder `https://api.exemplo.com/v1`, `id="custom-base-url"`.
  4. **Token do provedor** (R2), placeholder único `settings.aiProviders.tokenPlaceholderSet`
     ("type to set/update") nas duas telas.
  5. **Modelo** (combobox pesquisável) com o botão **[Ver modelos]** à direita, na mesma linha.
- As únicas diferenças permitidas entre as telas são de contexto de persistência, nunca de campos
  ou comportamento:
  - na edição há um bot persistido: o request de validação leva `bot_id` quando aplicável e o save
    usa revisão/snapshots (R2, R3);
  - na edição o campo de token pode exibir o status da credencial (`botTokenSaved`/
    `useGlobalCredential`) e a ação **"Limpar token do bot"** quando houver token salvo aplicável;
    na criação esses dados não existem.
- Troca de provedor nas duas telas: limpa token digitado, modelos e seleção pendente, cancela
  rascunhos de clear/tokenless e invalida respostas em voo; ao entrar em `custom`, restaura o
  estilo salvo (ou o default do pai, `chat_completions`). Entrar/sair de custom invalida o probe
  da edição (comportamento atual do #159).
- `ProviderTokenField`:
  - a ação de validação passa a ser opcional: `onValidate?`/`validating?` só renderizam o botão
    [Validar] quando `onValidate` for fornecido. `AIProvidersSettings` continua passando a
    validação e mantém o botão [Validar] exatamente como hoje; criação e edição de bot não passam
    ação de validação;
  - o label passa a ser uma única string, sem badge `opcional`:
    - `credential_policy === 'optional'` (ex.: Ollama, Custom) → **"Token do provedor (opcional)"**
      (`bots.providerTokenOptionalLabel`);
    - credenciais obrigatórias (ex.: OpenAI, Anthropic) → **"Token do provedor"**
      (`bots.providerToken`);
  - props órfãs removidas: `optional`, `optionalLabel`, `disabled` e `validateDisabled` (o único
    caller de `disabled` era o switch removido; `AIProvidersSettings` não as passa); remover
    código/tradução órfãos.

### R2 — Token do provedor, `tokenDraft` e remoção de "Endpoint sem autenticação"

- O seletor/switch **"Endpoint sem autenticação"** (`Switch`, `customTokenless` de estado) e seu
  label são removidos da página de edição; o botão **"Limpar token do bot"** permanece quando há
  token salvo aplicável.
- **Modelo do token digitado:** permanece o `tokenDraft` do #159 em `bots/[id]/page.tsx`
  (`{ provider, destination, value } | null`; `tokenDestination` = destino normalizado do custom ou
  `''`; `token` derivado só devolve o valor se `provider` e `destination` casarem com o render
  atual; `setToken` grava o draft; efeito descarta os drafts quando `activeProvider`/
  `tokenDestination` mudam). Não portar o `lastDestination` do fork para o token.
- **Clear pendente:** os flags de remoção (`clear_provider_api_key` no não-custom; `tokenless` no
  custom) passam a ser um rascunho com o mesmo vínculo do token:
  `clearDraft: { provider, destination, kind: 'provider' | 'custom' } | null`; `clearProviderToken`
  e `clearCustomToken` derivados só valem quando `provider`/`destination` casam com o render atual
  (e `kind` corresponde ao provedor). Um refetch que muda provedor ou destino salvo descarta o
  rascunho (não pode remover o token do provedor/destino novo).
- **Refetch de provedor/destino salvo:** um refetch em segundo plano que muda o provedor (com
  `selectedProvider === null`) ou a URL salva do custom (sem rascunho explícito de URL em
  `config.custom_base_url`) limpa, de forma síncrona (`useLayoutEffect`, antes de um clique
  imediato), os rascunhos de token/clear, a lista de modelos, a seleção pendente e o probe
  (`pendingStyleValidation`/`validatedProbeKey`/`probeSnapshots` via `onClear`). Um rascunho
  explícito de URL ou estilo mantém o baseline do probe (testes existentes de snapshots/409).
- **`__redacted__`:** tratado como credencial vazia em **todos** os provedores (probe, gating de
  credencial obrigatória, save e cancelamento de clear pendente); nunca viaja como `api_key`,
  `custom_api_key` ou `provider_api_key`.
- Semântica do token vazio no provedor `custom`, idêntica nas duas telas:
  - **Criação:** token vazio ⇒ endpoint sem autenticação (`custom_api_key: ''` no payload atual).
  - **Edição, URL normalizada atual igual à URL salva e token vazio (sem "Limpar token do bot"):**
    mantém o token salvo; validação usa `bot_id` (backend resolve token salvo/global/env); save
    ecoa `custom_api_key_revision` (modo preservar atual).
  - **Edição, URL normalizada atual diferente da URL salva e token vazio:** o novo endpoint passa a
    ser sem autenticação ⇒ validação e save enviam `tokenless: true` (o token antigo, vinculado ao
    destino anterior, é descartado). `customTokenless` derivado:
    `activeProvider === 'custom' && !typedToken && (clearCustomToken || customDestinationChanged)`
    (comparação por chaves de URL normalizada com fallback para o raw trim, como
    `currentProbeKey`/`savedProbeKey`).
  - **"Limpar token do bot" (custom):** liga o modo sem autenticação para a URL atual ⇒ validação
    e save enviam `tokenless: true`. O botão só aparece quando há token salvo aplicável e o
    destino não mudou (`savedCustomToken && !customTokenless && !customDestinationChanged`); após
    o clique o modo tokenless ativa e o botão some.
  - **Token digitado sempre vence:** envia `api_key` e cancela o clear/`tokenless` — **somente
    quando é credencial efetiva** (trim não vazio e diferente de `__redacted__`). Espaços em
    branco e `__redacted__` mantêm o clear/`tokenless` pendente.
- Outros provedores (não-custom):
  - criação sem token usa a credencial global/env (bloqueio de salvar quando
    `credential_policy === 'required'` e não há credencial configurada nem token digitado efetivo,
    como hoje);
  - edição com token vazio mantém override salvo/global (`bot_id` na validação e revisão no save
    como hoje);
  - "Limpar token do bot" continua enviando `clear_provider_api_key: true` no save; após o clique
    o botão some; token efetivo digitado cancela a limpeza e volta a exibir o botão;
  - na validação com limpeza pendente e sem token digitado, o `bot_id` é **omitido** (valida a
    credencial global/env que o save deixará ativa); com token digitado, envia só `api_key`.

### R3 — [Ver modelos]: única ação de validação e listagem

- Remover das duas telas de bot o botão [Validar], os handlers associados, o estado local de
  modelos/loading/validação e o `useEffect` de auto-load silencioso (na edição sai também o
  `POST /ai/custom-models`). A lista de modelos começa vazia até o clique em [Ver modelos].
- **[Ver modelos]** fica à direita do campo Modelo, na mesma linha, nas duas telas; estilo
  outline; enquanto a requisição está em andamento o botão fica em loading/desabilitado e um
  segundo clique não dispara outra requisição.
- Request no clique: `POST /ai/providers/{provider}/validate` via `api.post` existente, montado
  pelo hook:
  - `api_key`: token digitado efetivo (trim; `__redacted__` vira vazio) somente quando não vazio;
  - provedores não-custom sem token digitado: sem `api_key` (usa credencial global/env; na
    edição envia `bot_id`, exceto com limpeza pendente);
  - `custom`: sempre `base_url` (input atual com trim; o backend normaliza) e `api_style` atual
    (fallback do hook: `chat_completions`, default do pai); `api_key` se token efetivo; na edição
    `bot_id`; `tokenless: true` conforme R2.
- Sucesso (`data.models`):
  - popula a lista de modelos;
  - criação: mantém o modelo selecionado somente se ele ainda constar na lista; senão limpa a
    seleção;
  - edição: derruba apenas o modelo escolhido pelo usuário que saiu da lista; o modelo salvo do
    bot continua válido e ofertado no combobox (`modelOptions` atual preservado);
  - edição `custom`: marca o probe do conjunto atual de entradas como validado e captura os
    snapshots usados no save (comportamento atual de `pendingStyleValidation`,
    `validatedProbeKey` e `probeSnapshots`); callbacks `onSuccess`/`onError` são capturados no
    momento do clique (um refetch durante a requisição não rebasa os snapshots);
  - **sem toast de sucesso** (a lista no combobox é o retorno);
- Alterações em token, provedor, URL base ou estilo limpam a lista de modelos e a seleção pendente
  (e o probe do custom na edição, comportamento atual). Qualquer mudança incrementa a geração da
  requisição, descartando respostas em voo; apenas a resposta mais recente atualiza
  estado/loading.
- Bloqueios de salvar existentes preservados: `custom` com estilo/URL/token/modo sem-auth
  diferindo do probe validado não salva até um [Ver modelos] bem-sucedido; bot `custom` aberto sem
  alterações de probe continua salvável sem precisar listar modelos; URL inválida continua
  bloqueando o salvar; gating de credencial obrigatória e validade do modelo preservados.
- Ciclo de vida da descoberta: `clearDiscovery()` invalida geração, limpa lista e chama
  `onClear`; `invalidateDiscovery()` invalida geração/libera in-flight/desliga loading sem limpar
  lista nem chamar `onClear` (usado ao salvar na edição); `useEffect` de cleanup no desmonte
  invalida a geração e libera o in-flight; o `CreateBotDialog` (que não desmonta ao fechar) chama
  `clearDiscovery()` num efeito quando `open` vira `false`. Respostas pendentes após fechar,
  desmontar ou salvar nunca restauram modelos/snapshots nem emitem toast.

### R4 — Erros em toast

- Qualquer falha no clique em [Ver modelos] (400/401/403/404/409/502/500, erro de rede ou
  timeout): limpa a lista de modelos e a seleção pendente (via `onError`), encerra o loading e
  exibe um toast de erro (`variant: 'error'`) com:
  - título traduzido **"Não foi possível listar os modelos"** (`bots.modelsFetchFailed`);
  - descrição = mensagem pública do backend (`error.message` ou `message` do envelope em
    `ApiError.data`) quando presente e não vazia;
  - fallback traduzido **"Verifique o token e o endpoint e tente novamente."**
    (`bots.modelsFetchErrorHint`) quando não houver mensagem ou o erro não for `ApiError`
    (rede/timeout). Nunca exibir o texto sintetizado `API Error: <status> ...`.
- Respostas obsoletas (geração antiga) nunca exibem toast nem alteram estado/loading.
- Todos os textos em `pt-BR.json`, `en.json` e `es.json`; nenhuma string hardcoded.
- Novas chaves em `bots` (pt-BR / en / es):
  - `providerTokenOptionalLabel`: "Token do provedor (opcional)" / "Provider token (optional)" /
    "Token del proveedor (opcional)";
  - `viewModels`: "Ver modelos" / "View models" / "Ver modelos";
  - `modelsFetchFailed`: "Não foi possível listar os modelos" / "Could not list models" /
    "No se pudieron listar los modelos";
  - `modelsFetchErrorHint`: "Verifique o token e o endpoint e tente novamente." /
    "Check the token and the endpoint and try again." /
    "Verifique el token y el endpoint e inténtelo de nuevo.".
- Chaves órfãs removidas das três locales: `bots.providerTokenOptional`,
  `bots.detail.customBaseUrl`, `bots.detail.customApiKeyKeepPlaceholder`,
  `bots.detail.customTokenless`, `bots.detail.aiProvider` e `bots.detail.model`. As chaves
  `bots.validate`, `bots.validating`, `bots.tokenAccepted` e `bots.tokenRejected` permanecem
  (usadas por `ProviderTokenField`/`AIProvidersSettings`); as telas de bot deixam de usar
  `tokenAccepted`/`tokenRejected`.

## 4. Decisões de integração (fork #42 × pai #159/PR 6)

| Tema | Fork #42 (original) | Pai (cadeia) | Decisão no PR 5 |
|---|---|---|---|
| Modelo do token digitado | `token` + `lastDestination`/`destinationRefetched` | `tokenDraft` vinculado a provedor + destino normalizado | Manter `tokenDraft`; o `lastDestination` sobrevive apenas como gatilho síncrono de reset de descoberta/seleção/probe no refetch de provedor/URL salva (R2). |
| Clear pendente | dois booleanos `pendingProviderClear`/`pendingCustomClear`, protegidos por `destinationRefetched` | um booleano `clearProviderToken` | `clearDraft` com o mesmo vínculo provider+destination do `tokenDraft`; derivados `clearProviderToken`/`clearCustomToken` (R2). |
| Default do estilo custom | `responses` na criação e ao converter sem estilo salvo | `chat_completions` (PR 6, `DEFAULT_CUSTOM_API_STYLE`) | Preservar `chat_completions` do pai na criação e na conversão sem estilo salvo; estilo salvo/dormente continua respeitado (R1). |
| Nota de legado | `bot.provider === 'custom' && !hasSavedCustomApiStyle` | `!hasSavedCustomApiStyle` | Adotar a restrição do #42: bot convertido mostra a ajuda normal, nunca a nota de legado (R1). |
| `customTokenless` | derivado (`clearCustomToken \|\| destinationChanged) && !typedToken` | estado do switch | Derivado (R2); switch removido. |
| `__redacted__` | vazio para qualquer provedor (`effectiveToken`) | só no custom (`customToken`) | Tratar como vazio em qualquer provedor (`typedToken`, R2). |
| Validação | `[Validar]` + auto-load | `[Validar]` + auto-load + `/ai/custom-models` | Só `[Ver modelos]`; hook compartilhado com fallback `chat_completions` (R3). |
| Placeholder do token | `settings.aiProviders.tokenPlaceholderSet` nas duas telas | edição usava `bots.detail.customApiKeyKeepPlaceholder` | Unificar em `type to set/update` (R1); chave antiga removida. |
| Toast de erro | `modelsFetchFailed` + mensagem pública/fallback | `tokenAccepted`/`tokenRejected` | Adotar o toast do #42; manter `tokenAccepted`/`tokenRejected` só para `AIProvidersSettings` (R4). |
| E2E | `bots-custom.spec.ts` reescrito (50 testes) + `ai-providers-settings.spec.ts` novo | `bots-custom.spec.ts` com 30 testes do #159/PR 6/PR 7 | Arquivo combinado: base do #42 adaptada aos defaults do pai + regressões exclusivas da cadeia (max_tokens, refetch equivalente/provedor, URL inválida bloqueando salvar); `ai-providers-settings.spec.ts` criado; `settings.spec.ts` inalterado. |

## 5. Compatibilidade com o diff do fork #42 — sem bloqueio

Não há bloqueio que torne o refator inviável. O diff do fork #42 conflita textualmente com a
página de edição da cadeia porque o pai tem o #159 (`tokenDraft`, switch `customTokenless`,
auto-load, `[Validar]`), o PR 6 (`DEFAULT_CUSTOM_API_STYLE = 'chat_completions'`,
`effectiveSavedMaxTokens`) e o PR 7 (conteúdo do modal de teste), mas as diferenças são de estado
local e defaults: os requisitos R1–R4 acima e a tabela da seção 4 reconciliam tudo sobre o código
atual, sem reintroduzir `responses` como default, sem reverter #159/#146/#160/#161 e sem alteração
de backend. O arquivo `bots/page.tsx` e o `ProviderTokenField` da cadeia são quase idênticos à base
do fork (o `bots/page.tsx` difere só na constante de default do PR 6; o `ProviderTokenField` difere
pelas props então removidas).

## 6. Erros e mensagens

| Situação | Comportamento |
|---|---|
| Falha no [Ver modelos] | Toast de erro com título traduzido + `ApiError` message do envelope ou fallback; modelos/seleção limpos |
| Falha no [Ver modelos] obsoleta | Ignorada (sem toast, sem mudança de estado/loading) |
| Custom sem token em URL nova / após "Limpar token do bot" | Válido como endpoint sem autenticação (`tokenless: true` em validação e save) |
| Custom alterado sem [Ver modelos] bem-sucedido | Salvar bloqueado pelo gating de probe existente |
| Refetch muda provedor/URL salva do custom | Token/clear/lista/seleção/probe limpos antes de qualquer clique; sem requisição automática |
| Refetch só muda o estilo salvo (URL/provedor iguais) | Probe/snapshots preservados; save segue sujeito ao 409 do backend |
| Erros de salvar/criar bot | Sem mudança (payload existente, com derivação de `tokenless` da R2) |

## 7. Testes

- `web/admin/e2e/bots-custom.spec.ts` (e2e combinado, reescrito):
  - suíte do fork #42 adaptada: criação (labels obrigatório/opcional, ausência de badge/Validate,
    [Ver models] à direita do Modelo, sem auto-load, payload com/sem token, troca de estilo limpa
    lista, seleção mantida só se listada, loading/duplo clique, toast de erro com `invalid
    base_url`/fallback, resposta obsoleta ignorada, fechamento do modal invalida requisição
    pendente) e edição (sem auto-load nem `/ai/custom-models`, `bot_id`/`api_key`/`tokenless`/
    `base_url`/`api_style`, URL nova + token vazio → `tokenless`, URL igual + token vazio →
    `bot_id` + revisão, "Remove bot token" → `tokenless`, espaços/`__redacted__` mantêm clear e
    token efetivo cancela, não-custom com `bot_id`/`clear_provider_api_key`/cancelamento, marcador
    nunca vira `api_key`, ausência do switch, modelo salvo ofertado, falha limpa lista/seleção,
    toast com mensagem do backend, salvar invalida requisição pendente, snapshots/409, refetch que
    limpa token/clear/descoberta, reconversão, conversão, lista vazia, re-bloqueio de save,
    parcial, revisão obsoleta, normalização);
  - regressões exclusivas do pai adaptadas ao [Ver modelos]: `max_tokens` (zero/ausente/positivo +
    limpar/digitar/salvar), refetch preservando token só em destino equivalente, refetch trocando
    provedor descartando o token digitado, URLs inválidas rejeitadas com toast e bloqueando
    salvar, normalização com seleção de modelo;
  - defaults do pai respeitados nos testes de criação/conversão: Chat Completions pré-selecionado
    e enviado; conversão de bot OpenAI sem estilo salvo mostra Chat Completions + ajuda normal
    (sem nota de legado).
- `web/admin/e2e/ai-providers-settings.spec.ts` (novo): acessa `/settings` → "AI Providers",
  confirma o campo de token e o botão `Validate`, o request `POST /ai/providers/openai/validate`
  com `{ api_key }` e os toasts de sucesso/erro — comprova que o [Validar] de
  `AIProvidersSettings` permanece inalterado após `ProviderTokenField` opcional.
- `web/admin/e2e/settings.spec.ts` permanece inalterado; `web/admin/e2e/bots.spec.ts` não é
  editado.
- `npx tsc --noEmit` e `npm run build` em `web/admin` verdes; paridade das chaves `bots.*` em
  pt-BR/en/es; `go vet ./...`, `go build ./...` e `go test` verdes (sem mudança em Go; skips de
  Windows pré-existentes documentados na spec do port).

## 8. Fora de escopo

- Mudanças no backend (Go), contratos HTTP, migrations ou docs Swagger.
- Alterar a validação da tela de configurações de provedores de IA (`AIProvidersSettings`), exceto
  a remoção das props órfãs no componente de campo compartilhado.
- Reintroduzir o default `responses` na criação ou alterar o default `chat_completions` do PR 6.
- Redesenhar os demais campos dos formulários de bot (nome, tipo, temperatura, tokens máximos,
  prompts, canais, conhecimento, escalação) ou a persistência além da derivação de `tokenless`
  descrita.
- Comportamentos do modal de teste do bot (PR 7) ou de qualquer outro PR da cadeia.

## 9. Critérios de sucesso

- R1–R4 implementados em `web/admin/**`, com o plano escrito em
  `docs/superpowers/2026-12-23-091810-bot-view-models-tokendraft/plano-bot-view-models-tokendraft.md`
  revisado/aprovado pelo `revisor-senior` antes da implementação.
- `web/admin/e2e/bots-custom.spec.ts`, `web/admin/e2e/ai-providers-settings.spec.ts` e
  `web/admin/e2e/settings.spec.ts` verdes; `npx tsc --noEmit` e `npm run build` verdes; suíte
  Playwright completa sem regressões.
- Chaves i18n novas presentes nos três locales, órfãs removidas, sem string hardcoded.
- Nenhum commit sem DCO; nenhuma reversão de #146/#160/#161/#159/PR 6/PR 7.
