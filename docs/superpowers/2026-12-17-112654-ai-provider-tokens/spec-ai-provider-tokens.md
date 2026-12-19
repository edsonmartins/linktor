# Spec — Credenciais e seleção de modelos dos provedores de IA

Issue: https://github.com/LeonardoDiasRR/linktor/issues/11

## Contexto

Hoje os tokens dos provedores de IA vêm exclusivamente de variáveis de ambiente
(`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENROUTER_API_KEY`, `OPENCODE_API_KEY`;
Ollama não usa token). O backend só registra o provedor no boot quando a env
existe; sem ela, bots com aquele provedor falham e a UI admin não tem onde
informar a credencial. Só o provedor `custom` aceita credencial por bot
(`custom_api_key`/`custom_base_url` em `BotConfig`).

No admin, o formulário de bot (modal de criar em
`web/admin/src/app/(dashboard)/bots/page.tsx` e página de edição em
`web/admin/src/app/(dashboard)/bots/[id]/page.tsx`) escolhe o modelo num
`Select` estático (`providerConfigs` em cada página) para OpenAI, Anthropic,
Ollama, OpenRouter, Opencode Go e Opencode Zen; os dedicados fazem
`GET /ai/providers/:provider/models` e caem no fallback estático. O provedor
`custom` tem URL, token, um `Select` de modelos e o botão **Ver modelos** que
chama `POST /ai/custom-models`. Não existe campo de token no formulário de bot
para os demais provedores.

Decisões do dono da issue que moldam esta feature:

- Os tokens globais são **únicos do deployment** (como as envs atuais), não por tenant.
- **Cada bot tem sua própria credencial do provedor**, com precedência sobre a
  credencial global do deployment. Isso vale para todos os provedores, não só `custom`.
- Os campos de token + botão [Validar] ficam na modal de **Novo bot** e na página
  de configuração do bot, junto dos campos atuais de provedor + modelo.
- Na modal de **Novo bot** e na página de configuração do bot, o campo de token
  do provedor tem o botão **[Validar] à direita**, com comportamento e visual
  **idênticos para todos os provedores**.
- **[Validar]** envia requisição ao provedor para listar modelos e atualiza a
  lista. Sucesso → toast "Token aceito pelo provedor" e combobox atualizado com
  os modelos; falha → toast "Token não aceito pelo provedor".
- O combobox de modelo é **autocomplete pesquisável**: filtra conforme o usuário
  digita; é possível desmarcar o modelo selecionado, resetando o combobox ao
  estado inicial (sem modelo selecionado). Modelo continua obrigatório para
  salvar/testar.
- O provedor **Custom** usa o mesmo botão [Validar] e o mesmo componente de
  combobox autocomplete dos demais; o botão **Ver modelos** é removido.
- `custom` não ganha credencial global: continua apenas por bot (`custom_api_key`
  e `custom_base_url` existentes, sem duplicar).
- `ollama` e `custom` têm token **opcional**; `openai`, `anthropic`, `openrouter`,
  `opencode-go` e `opencode-zen` têm token **obrigatório**.
- Token por bot prevalece sobre credencial global da UI e env; ao validar sem
  token digitado, a credencial efetiva é `token salvo do bot > global UI > env`.
- Em `custom`, a validação continua respeitando a regra existente: token salvo
  do bot (`bot_id`) só é usado quando a URL (`base_url`) é o mesmo destino
  normalizado do bot; URL nova exige token digitado ou `tokenless: true`.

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
- `POST /ai/custom-models` (`internal/api/handlers/bot.go`) valida/normaliza URL
  com `egress.NormalizeBaseURL`, aplica `egress.Policy` (bloqueio de IP local,
  redirects, leitura limitada), usa `Bearer` só com token, filtra IDs vazios/
  longos/formas do token e preserva o token salvo do bot apenas no mesmo destino.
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
  define `AIProvider` e os tipos de bot. O admin não tem runner de testes de
  componente.

## Decisões

### Credenciais e política por provedor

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
   novo de UI (inclusive a lista/labels/regra de credencial no select de provedor
   do formulário de bot, que deixa de usar `providerConfigs` estático).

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
   Remover (quando há token na UI; `DELETE`). O campo de token desta tela é o
   mesmo `ProviderTokenField` do formulário de bot, incluindo o botão [Validar]
   à direita (validação sem combobox de modelos aqui). Sem combobox de modelos
   nesta tela. Textos i18n nos 3 locales.

### Validação de token e seleção de modelos

9. **Endpoint genérico de validação/listagem**:
   `POST /api/v1/ai/providers/:provider/validate` (grupo `/ai` existente, com o
   mesmo gate de escopo `ScopeAiUse`; quando usar `bot_id` por API key, exigir
   também `bots:read`, como `POST /ai/custom-models` já faz).
   Corpo JSON:

   ```json
   {
     "api_key": "opcional, write-only",
     "base_url": "opcional, obrigatório para custom sem destino salvo",
     "bot_id": "opcional, para usar credencial salva do bot",
     "tokenless": false
   }
   ```

   Regras:
   - `api_key`/`tokenless` são mutuamente exclusivos quando ambos presentes
     (`tokenless` só faz sentido para `custom`; em outro provedor é `400`).
   - `base_url` só é aceito para `custom`; para os demais é `400` se não vazio.
   - `bot_id` deve pertencer ao tenant da requisição; se o provedor do bot não
     bater com `:provider`, o token salvo não é usado (cai para global/env).
     Para `custom`, o token salvo também exige o mesmo destino normalizado.
   - Precedência para escolher a credencial: `api_key` digitado > credencial
     salva do bot (`bot_id`) > credencial global da UI > env. Para `custom`, a
     credencial salva é `custom_api_key`; não há global/env.
   - Provedor `required` sem credencial efetiva → `400 BAD_REQUEST` com mensagem
     clara, **sem chamar o provedor**. `optional` (`ollama`, `custom`) segue sem
     credencial quando não houver token.
   - Sucesso `200 { success: true, data: { provider, models: string[] } }`.
     Falha do provedor/validação retorna erro sanitizado (sem token, sem corpo
     upstream cru que reflita a credencial), com o projeto reutilizando
     `upstreamerr`/erros de `fetchCustomModels`. A UI trata qualquer não-2xx como
     "token não aceito pelo provedor".
   - O token digitado em `api_key` **não é persistido** por este endpoint; a
     persistência acontece ao salvar o bot (`provider_api_key`/`custom_api_key`)
     ou ao salvar a credencial global na tela de configurações.
   - `GET /ai/providers/:provider/models` e `POST /ai/custom-models` continuam
     existindo por compatibilidade (os testes atuais seguem valendo), mas o
     admin deixa de usá-los nos formulários de bot. O endpoint novo é o único
     caminho de validação/descoberta da UI.

10. **Listagem real por provedor** (sem fallback estático na validação): cada
    adapter ganha uma operação de listar modelos com credencial/URL fornecidas
    (interface/extensão do `AIProvider` ou validador por builder no registro).
    A requisição leva a credencial efetiva e os headers do provedor; status
    não-2xx, transporte, JSON inválido ou payload sem `data` (ou array) válido
    viram erro. Tokens nunca aparecem em erro/log; IDs que contenham formas da
    credencial são filtrados (`upstreamerr.NewKeyForms`, padrão já usado nos
    catálogos). Implementação por provedor:

    - **openai**: `GET {baseURL}/models` com `Authorization: Bearer <token>` e
      `OpenAI-Organization` (se configurado); lê `data[].id`.
    - **anthropic**: `GET {baseURL}/models` com `x-api-key` e
      `anthropic-version` (os mesmos do client); lê `data[].id`; segue
      paginação (`has_more`/`last_id`) até o fim com limite de segurança.
    - **openrouter**: valida a credencial em `GET {baseURL}/key` (Bearer +
      headers de atribuição já configurados); se 2xx, lista
      `GET {baseURL}/models` (público) com `data[].id`, filtrando formas da chave.
      Non-200 em `/key` = token rejeitado.
    - **opencode-go** / **opencode-zen**: `GET {baseURL}/models` com
      `Authorization: Bearer <token>` e `User-Agent: linktor/1.0`; lê `data[].id`
      e filtra formas da chave. Non-200 = rejeitado.
    - **ollama**: `GET {OLLAMA_BASE_URL}/api/tags` (base URL atual, sem campo de
      URL no bot); se houver token (bot/global) envia `Authorization: Bearer`;
      sem token, não envia header. Lê `models[].name`. Token é opcional.
    - **custom**: reutiliza a política/lógica de `fetchCustomModels`
      (`internal/api/handlers/bot.go`): valida/normaliza `base_url` via egress
      policy, `GET {base_url}/models`, timeout/limite de leitura/redirects,
      `Bearer` só quando há token, filtra IDs vazios/longos demais e formas do
      token. Token opcional; resposta `data: []` vazia é válida.

    Falha de listagem em provedor opcional sem token (ex.: Ollama fora do ar) é
    erro de validação, não "token rejeitado" no backend; a UI exibe o mesmo toast
    de falha pedido.

11. **Componentes compartilhados de UI** (sem dependência nova; reutilizar
    Radix Popover/Input/Button/ScrollArea existentes):

    - `ProviderTokenField` (ex.: `web/admin/src/components/provider-token-field.tsx`):
      label + input `type="password"` + botão **[Validar]** imediatamente à
      direita, na mesma linha (`flex gap-2`, input `flex-1`). Props para valor,
      mudança, validação (loading/disabled), status do bot (token próprio salvo /
      usando credencial global/ambiente / sem credencial), `optional` (marca
      "opcional" em Ollama/Custom) e ação de limpar token do bot quando aplicável.
      Mudar o texto do token dispara o callback do pai para invalidar
      modelos/seleção. O mesmo componente é usado em todos os provedores e nas
      duas telas de bot (criar e editar) e também no campo de token da seção
      Configurações → Provedores de IA, onde valida o token digitado ou a
      credencial efetiva sem combobox de modelos.
    - `ModelCombobox` (ex.: `web/admin/src/components/model-combobox.tsx`):
      combobox autocomplete pesquisável com trigger mostrando o modelo
      selecionado ou placeholder; ao abrir, Popover com input de filtro que
      filtra os modelos conforme digita (case-insensitive, substring), lista de
      opções e estado vazio ("Nenhum modelo encontrado"). Selecionar opção fecha
      e chama `onChange`. Ação de limpar/desmarcar (ícone X/botão Limpar) chama
      `onChange('')` e fecha, resetando ao estado inicial sem modelo selecionado.
      Sem texto livre: o usuário só seleciona modelos da lista. Suporte a
      teclado (setas, Enter, Escape), foco e `role="combobox"`/`listbox`/`option`,
      `aria-expanded`, `aria-controls`, `aria-activedescendant`; estados loading
      e disabled. Mesmo visual/comportamento em todos os provedores, criar/editar
      e `custom`.

12. **Fluxo do formulário de bot** (modal de criar e página de edição):

    - Layout único para todos os provedores: select de provedor + `ModelCombobox`
      na mesma área; `ProviderTokenField` (token + [Validar]) ao lado/abaixo,
      junto dos campos de provedor/modelo; em `custom`, campo de URL no mesmo
      bloco. A lista/labels/regra de credencial do select de provedor vem do
      registro via API, não de `providerConfigs` estático, para que provedores
      futuros apareçam sem código novo de UI. Remover o Select estático de
      modelo, o tratamento visual separado do Custom, o botão **Ver modelos**
      (`customViewModels`) e o switch/tratamento antigo de tokenless da UI — a
      ação de limpar token do `ProviderTokenField` em `custom` envia
      `tokenless: true` (preservando o contrato existente).
    - Ao abrir a edição/trocar o provedor: limpar token digitado, modelos e
      seleção; auto-carregar modelos silenciosamente usando a credencial efetiva
      (`bot_id` na edição + global/env; em criar, global/env) via endpoint de
      validação, sem toast. Se falhar ou faltar credencial obrigatória, o combobox
      fica vazio (estado inicial) sem toast; o usuário usa [Validar].
    - Ao clicar **[Validar]**: enviar `api_key` digitado (se houver; em custom
      aparar como hoje), `bot_id` na edição quando não houver token digitado,
      `base_url` em custom e `tokenless` quando for o modo sem autenticação.
      Sucesso → toast "Token aceito pelo provedor"; atualizar a lista de modelos
      do combobox; manter a seleção atual se o modelo ainda estiver na nova lista,
      senão resetar para nenhum modelo. Falha → toast "Token não aceito pelo
      provedor"; limpar lista e seleção (estado inicial).
    - Alterar token, URL do custom ou provedor limpa lista e seleção; salvar/testar
      com modelo vazio (ou seleção fora da lista aplicável) fica bloqueado. Na
      edição, o modelo já salvo do bot continua selecionável mesmo se a listagem
      falhar; ao desmarcá-lo, só é possível salvar/testar após escolher um modelo
      listado. Botão de salvar/testar também fica bloqueado/pendente quando o
      provedor é obrigatório e não há credencial efetiva (backend é a autoridade).
    - Persistência: criar/editar envia `provider_api_key` somente quando o usuário
      digitou um token para provider não-custom; campo em branco na edição
      preserva o token salvo; limpar envia `clear_provider_api_key: true`. Em
      `custom`, mantém `custom_api_key`/`custom_base_url`/`tokenless` existentes.
      Trocar de provedor não herda o token antigo (backend limpa o override; UI
      já limpou o campo). Status do campo exibe token próprio salvo (valor
      redigido vindo da API) ou fallback global/ambiente/sem credencial.

13. **Textos/i18n**: chaves novas nos três locales
    (`web/admin/src/i18n/locales/{pt-BR,en,es}.json`) para: título/label do token,
    placeholder (digitar/atualizar vs manter), botão "Validar"/"Validando...",
    toasts "Token aceito pelo provedor" / "Token não aceito pelo provedor",
    "opcional", placeholder do combobox, estado vazio, limpar modelo, status do
    token do bot, "Usar credencial global"/"Remover token do bot" (conforme ação),
    e os textos da seção de provedores globais. Remover chaves de "Ver modelos"
    do Custom quando não forem mais usadas em nenhum lugar (sem tocar em outras
    chaves).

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
  acima; `POST /ai/providers/:provider/validate`; rotas em
  `cmd/server/main.go`; `AIHandler.ListProviders` com metadados.
- Operação de listagem autenticada de modelos em cada adapter (OpenAI,
  Anthropic, OpenRouter, Opencode Go/Zen, Ollama, Custom); reutilização/extração
  da lógica de `fetchCustomModels` sem quebrar `/ai/custom-models`; manter
  `GET /ai/providers/:provider/models` compatível.
- `cmd/server/main.go`: builders do registro usando a configuração não secreta
  de env e a credencial resolvida; init do repositório/serviço de credenciais com
  o `encryptor` existente; remover o registro condicional manual atual dos
  provedores (ou mantê-lo apenas como fonte da config não secreta/seed da env).
- `docs` de configuração (`.env.example`, `README.md`,
  `web/docs/docs/implantar/configuracao.md` / `producao.md`): documentar a
  precedência bot > UI > env, a nova tela e que env segue como bootstrap/fallback.

### Frontend (admin)

- Novo item/seção em `web/admin/src/app/(dashboard)/settings/` para
  Provedores de IA, consumindo os endpoints globais; tipos em
  `web/admin/src/types/index.ts`; chaves i18n nos 3 locales.
- `ProviderTokenField` (usado no token global da seção de provedores e nas duas
  telas de bot) e `ModelCombobox`; integração nas duas páginas de bot (criar e
  editar); provedores/regras carregados do registro via API; remoção de
  **Ver modelos** e do select estático para todos os provedores; i18n.

### Testes

- Unitários de registro/política: matriz completa dos 7 provedores
  (`required`/`optional`/`none`, `global_credential`), provedor novo no registro
  aparecendo na listagem e na UI genérica.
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
- **Adapters/validação** (httptest): cada provedor envia método/path/headers
  corretos (incluindo ausência de header quando Ollama/Custom sem token), parseia
  a resposta e retorna erro em 401/403/5xx/JSON inválido; Anthropic pagina;
  OpenRouter faz `/key` antes de `/models` e rejeita `/key` non-200; Opencode
  envia Bearer e `User-Agent`; Custom mantém egress policy, limite de leitura,
  filtragem de IDs longos/vazios e formas do token; token nunca aparece em
  erro/log/ID.
- **Endpoint de validação**: precedência `api_key > salvo do bot > global > env`;
  provedor `required` sem credencial retorna 400 sem chamar upstream;
  `ollama`/`custom` sem token chamam listagem sem Authorization; `bot_id` de
  outro tenant não resolve/se vaza credencial; `bot_id` com provedor diferente
  não usa token salvo; `bot_id` por API key exige `bots:read`; `tokenless` +
  `api_key` → 400; `base_url` em não-custom → 400; custom mantém regra de mesmo
  destino; provider desconhecido → erro claro; resposta `{provider, models}` sem
  token; contratos legados de `/ai/custom-models` e
  `GET /ai/providers/:provider/models` seguem passando.
- **Frontend**: type-check (`node node_modules/typescript/bin/tsc --noEmit
  --incremental false --pretty false` em `web/admin`) e verificação manual:
  seção de configurações (status/fonte, salvar, remover, fallback env, Custom
  "por bot", [Validar]) e criar/editar bot para todos os provedores ([Validar]
  sucesso/falha com toasts, filtro do combobox conforme digita, limpar seleção
  reseta para estado inicial, salvar/testar bloqueados sem modelo, token salvo
  preservado/limpo, Custom sem "Ver modelos" e com o mesmo visual/comportamento,
  Ollama/Custom sem token validam/salvam). O repo não tem infra de teste de
  componente no admin.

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
- [ ] Modal Novo bot e página do bot exibem, para todos os 7 provedores, campo
      de token com botão [Validar] à direita, junto de provedor + modelo, com o
      mesmo visual e comportamento (incluindo Ollama e Custom).
- [ ] [Validar] chama o provedor para listar modelos; sucesso mostra toast "Token
      aceito pelo provedor" e atualiza o combobox; falha mostra toast "Token não
      aceito pelo provedor".
- [ ] Combobox de modelo é autocomplete pesquisável, filtra conforme digita e
      permite desmarcar o modelo selecionado, voltando ao estado inicial.
- [ ] Modelo vazio bloqueia salvar/testar.
- [ ] Custom usa o mesmo [Validar] e combobox; o botão [Ver modelos] não existe
      mais na UI; regras de URL/token/tokenless preservadas no backend.
- [ ] Precedência de validação `digitado > salvo do bot > global UI > env` e
      token obrigatório/opcional dos 7 provedores cobertos por testes.
- [ ] Token nunca retorna em respostas/erros/logs; nenhuma persistência ocorre
      só por clicar [Validar].

## Fora de escopo

- Credencial por tenant / múltiplas credenciais globais por provedor.
- Desconectar token de env pela UI (env continua fallback).
- Token por modelo (credencial é por provedor, por bot ou global do deployment).
- Streaming, retry/backoff, cache persistente de catálogo por bot, filtros por
  tipo/capacidade de modelo.
- Alterar as regras de negócio de inferência dos adapters ou o contrato de
  `custom_api_key`/`custom_base_url`.
- Rotação automática de chave de criptografia (mecanismo existente com
  `previous_keys` permanece como está).
- Testes automatizados de componentes React (sem runner no admin); validação por
  type-check + checklist manual.
