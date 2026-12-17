# Spec — Validação de token e seleção de modelos no bot

Issue: https://github.com/LeonardoDiasRR/linktor/issues/11

Depende de: `spec-ai-provider-credentials.md` (política de credencial, override
por bot e precedência bot > UI > env).

## Contexto

Hoje o formulário de bot (modal de criar em
`web/admin/src/app/(dashboard)/bots/page.tsx` e página de edição em
`web/admin/src/app/(dashboard)/bots/[id]/page.tsx`) escolhe o modelo num
`Select` estático (`providerConfigs` em cada página) para OpenAI, Anthropic,
Ollama, OpenRouter, Opencode Go e Opencode Zen; os dedicados fazem
`GET /ai/providers/:provider/models` e caem no fallback estático. O provedor
`custom` tem URL, token, um `Select` de modelos e o botão **Ver modelos** que
chama `POST /ai/custom-models`. Não existe campo de token no formulário de bot
para os demais provedores.

A issue #11 + decisões do dono pedem:

- Na modal de **Novo bot** e na página de configuração do bot, campo de token
  do provedor com botão **[Validar] à direita**, junto dos campos atuais de
  provedor + modelo, com comportamento e visual **idênticos para todos os
  provedores**.
- **[Validar]** envia requisição ao provedor para listar modelos e atualiza a
  lista. Sucesso → toast "Token aceito pelo provedor" e combobox atualizado com
  os modelos; falha → toast "Token não aceito pelo provedor".
- Combobox de modelo **autocomplete pesquisável**: filtra conforme o usuário
  digita; é possível desmarcar o modelo selecionado, resetando o combobox ao
  estado inicial (sem modelo selecionado). Modelo continua obrigatório para
  salvar/testar.
- O provedor **Custom** usa o mesmo botão [Validar] e o mesmo componente de
  combobox autocomplete dos demais; o botão **Ver modelos** é removido.
- `ollama` e `custom` têm token opcional; os demais, obrigatório (spec 1).
- Token por bot prevalece sobre credencial global da UI e env; ao validar sem
  token digitado, a credencial efetiva é `token salvo do bot > global UI > env`.
- Em `custom`, a validação continua respeitando a regra existente: token salvo
  do bot (`bot_id`) só é usado quando a URL (`base_url`) é o mesmo destino
  normalizado do bot; URL nova exige token digitado ou `tokenless: true`.

## Decisões

1. **Endpoint genérico de validação/listagem**:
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

2. **Listagem real por provedor** (sem fallback estático na validação): cada
   adapter ganha uma operação de listar modelos com credencial/URL fornecidas
   (interface/extensão do `AIProvider` ou validador por builder no registro da
   spec 1). A requisição leva a credencial efetiva e os headers do provedor;
   status não-2xx, transporte, JSON inválido ou payload sem `data` (ou array)
   válido viram erro. Tokens nunca aparecem em erro/log; IDs que contenham
   formas da credencial são filtrados (`upstreamerr.NewKeyForms`, padrão já usado
   nos catálogos). Implementação por provedor:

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

3. **Componentes compartilhados de UI** (sem dependência nova; reutilizar
   Radix Popover/Input/Button/ScrollArea existentes):

   - `ProviderTokenField` (ex.: `web/admin/src/components/provider-token-field.tsx`):
     label + input `type="password"` + botão **[Validar]** imediatamente à
     direita, na mesma linha (`flex gap-2`, input `flex-1`). Props para valor,
     mudança, validação (loading/disabled), status do bot (token próprio salvo /
     usando credencial global/ambiente / sem credencial), `optional` (marca
     "opcional" em Ollama/Custom) e ação de limpar token do bot quando aplicável.
     Mudar o texto do token dispara o callback do pai para invalidar
     modelos/seleção. O mesmo componente é usado em todos os provedores e nas
     duas telas (criar e editar) e também no campo de token da seção
     Configurações → Provedores de IA (spec 1), onde valida o token digitado ou
     a credencial efetiva sem combobox de modelos.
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

4. **Fluxo do formulário de bot** (modal de criar e página de edição):

   - Layout único para todos os provedores: select de provedor + `ModelCombobox`
     na mesma área; `ProviderTokenField` (token + [Validar]) ao lado/abaixo,
     junto dos campos de provedor/modelo; em `custom`, campo de URL no mesmo
     bloco. A lista/labels/regra de credencial do select de provedor vem do
     registro via API (spec 1), não de `providerConfigs` estático, para que
     provedores futuros apareçam sem código novo de UI. Remover o Select estático
     de modelo, o tratamento visual separado do Custom, o botão **Ver modelos**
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

5. **Textos/i18n**: chaves novas nos três locales
   (`web/admin/src/i18n/locales/{pt-BR,en,es}.json`) para: título/label do token,
   placeholder (digitar/atualizar vs manter), botão "Validar"/"Validando...",
   toasts "Token aceito pelo provedor" / "Token não aceito pelo provedor",
   "opcional", placeholder do combobox, estado vazio, limpar modelo, status do
   token do bot, "Usar credencial global"/"Remover token do bot" (conforme ação).
   Remover chaves de "Ver modelos" do Custom quando não forem mais usadas em
   nenhum lugar (sem tocar em outras chaves).

## Escopo

- Backend: endpoint `POST /ai/providers/:provider/validate`; operação de
  listagem autenticada em cada adapter (OpenAI, Anthropic, OpenRouter, Opencode
  Go/Zen, Ollama, Custom); reutilização/extração da lógica de `fetchCustomModels`
  sem quebrar `/ai/custom-models`; testes de handlers/adapters.
- Frontend: `ProviderTokenField` (usado também no token global da spec 1) e
  `ModelCombobox`; integração nas duas páginas de bot (criar e editar);
  provedores/regras carregados do registro via API; remoção de **Ver modelos** e
  do select estático para todos os provedores; tipos em
  `web/admin/src/types/index.ts`; i18n.
- Manter intocados os contratos existentes de criação/edição de bot (`custom`),
  `/ai/custom-models` e `GET /ai/providers/:provider/models` (compatibilidade).

## Testes

- **Adapters/validação** (httptest): cada provedor envia método/path/headers
  corretos (incluindo ausência de header quando Ollama/Custom sem token), parseia
  a resposta e retorna erro em 401/403/5xx/JSON inválido; Anthropic pagina;
  OpenRouter faz `/key` antes de `/models` e rejeita `/key` non-200; Opencode
  envia Bearer e `User-Agent`; Custom mantém egress policy, limite de leitura,
  filtragem de IDs longos/vazios e formas do token; token nunca aparece em
  erro/log/ID.
- **Endpoint**: precedência `api_key > salvo do bot > global > env`; provedor
  `required` sem credencial retorna 400 sem chamar upstream; `ollama`/`custom`
  sem token chamam listagem sem Authorization; `bot_id` de outro tenant não
  resolve/se vaza credencial; `bot_id` com provedor diferente não usa token
  salvo; `bot_id` por API key exige `bots:read`; `tokenless` + `api_key` → 400;
  `base_url` em não-custom → 400; custom mantém regra de mesmo destino; provider
  desconhecido → erro claro; resposta `{provider, models}` sem token; contratos
  legados de `/ai/custom-models` e `GET /ai/providers/:provider/models` seguem
  passando.
- **Frontend**: type-check (`node node_modules/typescript/bin/tsc --noEmit
  --incremental false --pretty false` em `web/admin`) e verificação manual de
  criar/editar bot para todos os provedores: [Validar] sucesso/falha com toasts,
  filtro do combobox conforme digita, limpar seleção reseta para estado inicial,
  salvar/testar bloqueados sem modelo, token salvo preservado/limpo, Custom sem
  "Ver modelos" e com o mesmo visual/comportamento, Ollama/Custom sem token
  validam/ salvam. O repo não tem infra de teste de componente no admin.

## Critérios de aceite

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

- Streaming, retry/backoff, cache persistente de catálogo por bot, filtros por
  tipo/capacidade de modelo.
- Alterar as regras de negócio de inferência dos adapters ou o contrato de
  `custom_api_key`/`custom_base_url`.
- Testes automatizados de componentes React (sem runner no admin); validação por
  type-check + checklist manual.
