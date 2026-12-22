# Spec — Padrão da API (Chat Completions | Responses) para o provedor custom

Feature: `bot-custom-api-style` · Branch: `feat/bot-custom-api-style`
Issue: #16 — https://github.com/LeonardoDiasRR/linktor/issues/16
Protótipo aprovado: `proto-bot-custom-api-style.html` (nesta pasta)

## Contexto

- O provedor `custom` é um endpoint OpenAI-compatible por bot (`custom_base_url` +
  `custom_api_key` em `BotConfig`). Hoje o backend sempre chama
  `POST {baseURL}/chat/completions` (`internal/adapters/ai/openai/client.go`).
- A validação de custom (`POST /ai/providers/custom/validate`) lista modelos via
  `GET {baseURL}/models` (`fetchCustomModels`, `internal/api/handlers/bot.go`).
- A UI de criação (`web/admin/src/app/(dashboard)/bots/page.tsx`) e de edição
  (`bots/[id]/page.tsx`) exibem, para custom: URL do endpoint, token + [Validar] e
  (edição) tokenless.

## Requisitos (aprovados pelo usuário)

- **R1** — Campo **“Padrão da API”** nas duas telas, exibido somente quando o provedor
  é `custom`, **logo abaixo do campo Provedor** (acima da URL do endpoint), com as duas
  opções **na mesma linha**: `Chat Completions` e `Responses`. Sem selo “novo”.
- **R2** — Bot novo (criação): padrão pré-selecionado = **Responses**.
- **R3** — Bot existente sem padrão salvo: permanece **Chat Completions**
  (compatibilidade com o comportamento atual).
- **R4** — A escolha fica salva na config do bot e determina o endpoint de inferência:
  `chat_completions` → `POST {baseURL}/chat/completions` (caminho atual);
  `responses` → `POST {baseURL}/responses` (OpenAI Responses API).
- **R5** — O botão **[Validar]** valida de acordo com o padrão escolhido.
- **R6** — Escopo: somente o provedor `custom`. Nenhum outro provedor muda.

## Contrato de dados

- `BotConfig.custom_api_style` (string): `"chat_completions"` | `"responses"`.
  Ausente ou vazio = `chat_completions` (legado, R3). Serialização `omitempty`
  como os campos custom vizinhos em `internal/domain/entity/bot.go`.
- Requests `CreateBotRequest`, `UpdateBotRequest`/`UpdateBotConfigRequest`
  (`internal/api/handlers/bot.go`) ganham `custom_api_style` (string, somente
  custom). Escrita custom-only com presença: em Create, `custom_api_style` não
  vazio com provedor resultante diferente de `custom` → 400; em Update, campo
  presente (`*string != nil`) com provedor resultante diferente de `custom` → 400;
  em UpdateConfig, campo presente (`CustomAPIStyleSet`) com bot não-custom → 400
  (`custom_api_style is only supported by the custom provider`); para `custom`,
  valor fora do conjunto → 400 em `validateCustomBotConfig`. Vazio = legado.
- `PUT /bots/:id/config` não altera o estilo quando o campo é omitido. Se
  `PUT /bots/:id` mudou o estilo depois da leitura usada para montar a config,
  o snapshot obsoleto é rejeitado atomicamente com 409. A mesma guarda atômica
  vale para toda escrita que carrega e regrava o JSONB (`Update`,
  `UpdateConfig`, `AddEscalationRule`): regra de escalonamento salva após um PUT
  que mudou o estilo não restaura o estilo antigo (`OriginalCustomAPIStyle`/`Set`
  transitórios `json:"-"`; divergência → 409 sem sobrescrever). O handler
  propaga URL, estilo e provedor lidos no `PUT /config` (snapshots
  `OriginalCustomBaseURL`, `OriginalCustomAPIStyle` e `OriginalProvider`) e o
  service compara os snapshots de estilo e provedor contra a leitura fresca
  antes das validações, cobrindo a corrida entre a leitura do handler e a do
  service (409). A guarda atômica do `UPDATE` compara também o provedor lido
  (`OriginalProvider`/`OriginalProviderSet`, transitórios `json:"-"`;
  preenchidos por `Update`, `UpdateConfig` e `AddEscalationRule`): um
  `PUT /config` obsoleto que leria um bot `custom` antes de outro `PUT /bots/:id`
  convertê-lo para não-custom (URL e estilo dormente inalterados) recebe 409 e
  não restaura o provedor antigo.
- `PUT /bots/:id/config` (e `Update`) com `custom_api_style` **presente** em bot
  não-custom → 400 (mesmo quando o valor é igual ao estilo dormente ou vazio);
  omissão no `UpdateConfig` é aceita e preserva o valor dormente.
- `ValidateProviderModelsRequest` (`internal/api/handlers/ai.go`) ganha `api_style`
  (`json.RawMessage`; distingue omissão de `null`). Qualquer presença em
  provedor não-custom → 400; em custom, só as strings
  `"chat_completions"`/`"responses"` são válidas (`""`, `null` e demais valores
  → 400). Ausente → padrão salvo do bot
  referenciado por `bot_id` **somente se o provedor desse bot é `custom`**
  (estilo e credencial derivados de leitura autorizada do bot); senão
  `chat_completions`. Estilo salvo em bot de outro provedor não é herdado.
- `BotConfig.custom_api_key_revision` (int, `omitempty`, não-secreto): contador da credencial salva. O service inicia em 1 no Create com token e faz o bump (`+1`) sempre que a credencial armazenada muda de valor (token novo ou tokenless). `UpdateBotRequest` ganha `custom_api_key_revision` (`*int`, presença custom-only): presente em bot não-custom → 400 `"custom_api_key_revision is only supported by the custom provider"`; presente junto de `custom_api_key` novo (não vazio/não redigido) ou `tokenless` → 400 `"custom_api_key_revision is only valid when preserving the stored credential"`; ausente → sem guarda. Em modo preservação, o valor ecoado divergente da revisão armazenada (lida pelo service) → 409; a guarda atômica do `UPDATE` (`$20`/`$21`) cobre a janela entre a leitura do service e o commit, ativa apenas em modo preservação. Create/Update de outros clientes sem o campo não são afetados.
- Tipos admin (`web/admin/src/types/index.ts`): `BotConfig.custom_api_style`,
  `BotConfig.custom_api_key_revision`, `CreateBotInput.custom_api_style`,
  `UpdateBotInput.custom_api_style`, `UpdateBotInput.custom_api_key_revision`,
  `UpdateBotConfigInput.custom_api_style`.

## Comportamento

### Inferência (runtime)

- `chat_completions`: caminho atual, inalterado.
- `responses`: novo método no client do adapter OpenAI que chama
  `POST {baseURL}/responses` com corpo `{"model", "input": [...], "max_output_tokens"}`
  e lê o texto de `output[].content[].type == "output_text"` (fallback: campo
  `output_text`), mapeando para o mesmo `CompletionResponse` interno.
  `max_output_tokens` tem **mínimo 16** também na inferência: um `MaxTokens` salvo
  menor (ex.: 8) é elevado a 16 somente em `responses`; Chat Completions continua
  enviando o `max_tokens` configurado, inclusive valores < 16. O client valida o
  formato com a mesma validação compartilhada da sonda (`custombody.ScanJSON` +
  `ValidateResponses`): `status: "failed"` ou `error` não nulo em HTTP 200 → erro;
   chaves duplicadas (folding Unicode equivalente ao `encoding/json`, para que
   variantes de caixa não escondam um `error` ou `status` anterior) e credencial
   em strings são rejeitadas pelo scan, inclusive em Responses tokenless. O
   caminho legado de Chat Completions e Embeddings mantém comparação literal de
   chaves e scan apenas quando há chave (`custombody.ScanLegacyJSON`).
  Cada parte `output_text` precisa de `text` string, e deve existir texto em
  uma parte ou no campo `output_text` de nível superior. Ausência ou `null`
  não equivale a `""` explícito. Resposta parcial válida (`status: "incomplete"`)
  é preservada (finish reason `length`). O texto final já
  concatenado é verificado contra a credencial antes de retornar (fragmentos que só
  formam o token após a concatenação são rejeitados).
- Ambas as chamadas passam pelo egress policy existente (`egress.BuildEndpoint` +
  `egress.NewHTTPClient`), como hoje.

### Validação ([Validar])

1. `GET {baseURL}/models` — inalterado; continua sendo a fonte da lista de modelos.
2. Sonda mínima no endpoint do padrão escolhido, usando o primeiro modelo da lista.
   Se a lista estiver vazia, usa o modelo salvo do `bot_id` autorizado, somente
   se esse bot já for `custom` e tiver modelo. A leitura autorizada do bot
   (modelo salvo e estilo) é independente da escolha de credencial: o bot é
   carregado também com `api_key` digitado ou `tokenless` (o admin envia
   `bot_id` nesses casos), sem mudar `/ai/custom-models` (que continua sem
   carregar o bot quando há `api_key` explícita). Nesse caso, devolve `200` com
   `models: []` somente após sucesso da sonda; sem modelo para sondar, devolve 502.
   `chat_completions` → `POST {baseURL}/chat/completions` com `max_tokens: 1` e
   mensagem `ping`; `responses` → `POST {baseURL}/responses` com
   `max_output_tokens: 16` (mínimo aceito pela OpenAI Responses API; `1` é rejeitado)
   e input equivalente (`role: "user"`, `content: "ping"`).
   A sonda usa `custombody.ScanJSON` nos dois padrões e exige HTTP 200. No
   Chat, decodifica as mensagens como `openai.ChatMessage` (como na inferência;
   `content` numérico é inválido), exige `choices` não vazio com a primeira
   `message` sendo objeto e rejeita `error` não nulo no topo ou nas escolhas.
   Em Responses, usa a mesma validação da inferência, incluindo
   `ValidateResponses` (`status: "failed"`, `error` em HTTP 200, `text`
   ausente/`null`, falta de texto). Corpo inválido, erro em HTTP 200,
   falha da sonda ou resposta de erro → 502.
   A consulta do bot autorizado, o `GET {baseURL}/models` e a sonda compartilham
   um único deadline total de 12 s (`customValidationTimeout`), abaixo do
   `WriteTimeout` de 15 s do servidor (`cmd/server/main.go:1834`), com margem
    para serializar a resposta. Prazo esgotado ou contexto cancelado → 502
    sanitizado, mesmo após a leitura do corpo, durante a interpretação da
    sonda ou a montagem da lista. Verificar o contexto após cada etapa e
    imediatamente antes de responder 200. Se o GET esgotar o prazo, não sondar.
   `POST /ai/custom-models` permanece inalterado: após as verificações existentes,
   uma `api_key` explícita tem precedência sobre a busca do bot (com `api_key`
   explícito o bot não é carregado).

### UI (criação e edição)

- Trocar o provedor esconde/mostra o campo junto com o bloco custom; trocar para
  `custom` na criação reseta o padrão para `responses` (R2); na edição carrega o
  padrão salvo (ausente → `chat_completions`, R3). Ao retornar para `custom`
  numa reconversão, um rascunho divergente do padrão é descartado e o padrão
  salvo volta a ser exibido.
- Trocar o padrão limpa a lista de modelos (mesma reação de URL/token) e exige
  nova validação. Na edição, Salvar fica desabilitado até uma validação
  bem-sucedida do padrão sempre que o padrão muda, ao converter para `custom` ou
  ao reconverter (custom → outro → custom); continua bloqueado antes da sonda,
   após falha/502 e após nova mudança de URL/token/padrão. Uma alteração real
   da URL normalizada, da credencial digitada ou do modo tokenless exige sonda
   bem-sucedida mesmo antes da primeira validação e sem mudar o padrão ou o
   provedor. O sucesso fica vinculado aos dados sondados (URL normalizada,
   credencial ou tokenless, e padrão); mudar qualquer um desses dados depois
   do sucesso exige nova validação. Em modo manter-credencial-salva, a chave
   sondada inclui também a revisão da credencial salva carregada com o bot
   (`custom_api_key_revision`), e o PUT em modo preservação ecoa essa revisão:
   um token trocado por outra sessão depois da sonda nunca é persistido por
   cima de um sucesso antigo (o backend responde 409 e a UI exige recarregar e
   revalidar). Esse bloqueio incide apenas sobre
  Salvar (e `handleSave`); o botão Testar bot testa a configuração persistida
  e permanece habilitado enquanto `canSaveModel` permitir.
   O token salvo não pode validar um destino diferente: editar só a URL
   mantém Salvar desabilitado antes de [Validar]; sem nova chave ou tokenless,
   a primeira validação retorna 400 e não libera Salvar.
  Validação bem-sucedida com lista de modelos vazia libera Salvar mantendo o
  fallback do modelo salvo; edições comuns (sem mudar padrão nem provedor) mantêm
  o fallback do modelo salvo.
- Converter para `custom` na edição também exige [Validar] explícito com o
  padrão exibido, mesmo quando coincide com o estilo salvo dormente. Não há
  carga automática ao converter para `custom` (nem ao reconverter custom →
  outro → custom): o auto-load é pulado nesses casos.
- Na edição o padrão é enviado no primeiro PUT (`PUT /bots/:id`) junto com
  URL/token/modelo (sem separar a escolha da URL/modelo em um segundo PUT);
  `PUT /bots/:id/config` mantém o contrato para outros clientes. Trocar o provedor
  para não-custom não envia `custom_api_style`. Conversão de bot não-custom para
  `custom` envia explicitamente `custom_api_style` com o padrão exibido
  (`chat_completions` quando não há estilo dormente; o estilo dormente quando há).
  Em modo preservação (sem token digitado nem tokenless), o PUT também ecoa
  `custom_api_key_revision` (revisão carregada com o bot); com token digitado ou
  tokenless o campo não é enviado (a credencial nova é explícita e o backend faz
  o bump).
- [Validar] envia `api_style` e `bot_id` (quando o bot existe) para custom,
  inclusive com token digitado ou tokenless.
- O campo usa `RadioGroup` Radix
  (`web/admin/src/components/ui/radio-group.tsx`), duas opções na mesma linha, com
  entrada por Tab, foco visível no segmento e navegação por setas do teclado.
- Layout/reações conforme o protótipo aprovado.

## Tratamento de erros

- `custom_api_style` inválido em criação/edição/validação → 400; `custom_api_style`
  presente para provedor não-custom → 400 (presença; omissão aceita no
  UpdateConfig); `api_style` presente em validação não-custom (inclusive `""`
  e `null`) → 400; presente vazio/inválido/`null` em custom → 400.
  Mudança concorrente de estilo em `Update`/`UpdateConfig`/`AddEscalationRule`
  → 409 sem sobrescrever; conversão concorrente de provedor detectada pela
  guarda atômica (`PUT /config` obsoleto) → 409 sem restaurar o provedor antigo.
  `custom_api_key_revision` presente em bot não-custom, ou junto de token
  novo/tokenless → 400; revisão ecoada divergente da armazenada em modo
  preservação → 409 sem aplicar (o sucesso de sonda antigo nunca testou a
  credencial nova), inclusive na janela entre a leitura do service e o commit
  (guarda atômica `$20`/`$21`, ativa apenas em modo preservação).
- Sonda com corpo 200 inválido, chaves duplicadas, `message` não objeto no chat,
  `text` ausente/`null` ou erro embutido em HTTP 200 → 502; falha em HTTP 200 na
  inferência Responses (`status: "failed"`/`error`, chaves duplicadas) ou resposta
  sem texto → erro; limite de tokens Responses abaixo de 16 é elevado a 16 na
  inferência.
- Prazo total da validação custom (12 s) esgotado ou contexto cancelado → 502
  sanitizado, mesmo após I/O bem-sucedida e antes da resposta 200.
- Endpoint custom sem suporte ao padrão escolhido na inferência → erro propagado
  pelos caminhos de erro atuais (o adapter não tenta o outro endpoint).
- Token redigido/indisponível e regras tokenless permanecem exatamente como hoje.

## Testes

- Go: serialização do `BotConfig` (`custom_api_style` omitempty + default legado) e
  campos transitórios `json:"-"`; validação 400 nos handlers (incl. escritas
  custom-only com presença e `api_style: null` em custom e não-custom);
  guarda atômica de estilo e provedor
  (409) com regressão de `AddEscalationRule` (service com fake + integração SQL,
  incl. `PUT /config` obsoleto após conversão sem restaurar o provedor);
  adapter OpenAI com `httptest`: corpo da requisição `responses`, parse da
  resposta (incl. fallback `output_text`, parcial válida, `failed`/`error` em HTTP
  200, chaves duplicadas inclusive variantes Unicode, `text` ausente/`null` e
  token fragmentado rejeitado, também em Responses tokenless),
  clamp de `max_output_tokens` mínimo 16 (Chat Completions inalterado);
  teste de comparação literal em Chat Completions e Embeddings autenticados; sonda da
  validação por padrão (`max_tokens: 1` no chat, `max_output_tokens: 16` no
  Responses), com paridade de corpo em Responses nos modos com chave e tokenless;
  formato inválido/erro em HTTP 200 → 502 (incluindo `message` escalar,
  `content` numérico no Chat, `error` não nulo no topo/escolha e `output_text`
   sem `text`); deadline compartilhado (override curto) → 502 sanitizado se
   a consulta do bot esgotar o prazo, se GET `/models` esgotar o prazo
   (servidor observa o cancelamento do GET e não recebe a sonda), ou se a
   sonda iniciada após GET bem-sucedido for cancelada durante a leitura do
   corpo; cancelamento tardio após sonda válida com leitura completa → 502
   sanitizado, provado de forma determinística via override do seam
   `validationCtxExpired` (sem dependência de wall-clock na janela CPU-only);
   lista vazia com sonda
  usando modelo salvo do bot custom autorizado (inclusive com `api_key` digitado
  ou `tokenless`) e falha (502, sem sonda) sem modelo; default legado ao carregar
  bot sem o campo e sem herdar estilo de bot de outro provedor; corrida de
  `/config` omitindo estilo com `PUT /bots/:id`, inclusive entre a leitura do
  handler e a do service (409, estilo e provedor); serialização e bump de
  `custom_api_key_revision` (Create com token inicia 1; token novo/tokenless
  fazem bump; preservação mantém), 400 de presença (não-custom; junto de token
  novo/tokenless), 409 de revisão obsoleta no service e na guarda atômica SQL
  (integração, sem sobrescrever a credencial nova); precedência de chave explícita
  em `/ai/custom-models`.
- Admin: extensão de `web/admin/e2e/bots-custom.spec.ts` — campo visível só para
  custom (Tab com foco visível e setas), default `responses` na criação,
  `chat_completions` em bot legado na edição, troca de padrão limpa modelos e exige
  validação bem-sucedida antes de salvar (bloqueado antes da sonda e após 502),
  inclusive com lista vazia; conversão envia `custom_api_style` no `PUT /bots/:id`
  (`chat_completions` no bot sem estilo dormente, `responses` quando há estilo
  dormente) e exige validação explícita sem carga automática; reconversão com
  `responses` exige validação explícita e, com rascunho divergente, restaura o
  padrão salvo; editar URL/token após validação re-bloqueia Salvar; validar bot
  existente sem troca de estilo e editar o token re-bloqueia Salvar até
  revalidar; Test Bot permanece habilitado enquanto Salvar está bloqueado por
   validação pendente; editar só a URL antes da primeira validação
   bem-sucedida bloqueia Salvar, sem trocar estilo ou provedor; [Validar] sem
   chave nova nem tokenless retorna 400 e não desbloqueia Salvar, até uma
   sonda com credencial válida; lista vazia com token digitado/tokenless mantém
   `bot_id`;
  [Validar] envia `api_style` e `bot_id`, padrão salvo no `PUT /bots/:id` junto
  com URL/modelo; save em modo preservação ecoa `custom_api_key_revision`, um
  409 de revisão obsoleta (token trocado por outra sessão) é exibido e o save
  é liberado após o reload com a revisão nova (e sem o campo quando há token
  digitado/tokenless).

## Fora de escopo

- Outros provedores OpenAI-compatible (openrouter, opencode-go, opencode-zen).
- Migração de bots existentes (o default legado resolve).
- Qualquer mudança em prompts, fluxo, canais ou escalonamento.
