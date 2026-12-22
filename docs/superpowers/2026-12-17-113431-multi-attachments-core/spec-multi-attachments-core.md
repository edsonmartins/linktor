# Spec — Núcleo de múltiplos anexos: modelo canônico, contratos e entrega adaptativa

Issue: https://github.com/LeonardoDiasRR/linktor/issues/9

**Decomposição da issue #9** (decisão do dono da issue): a issue cobre quatro frentes grandes
e foi dividida em três sub-specs, cada uma com seu ciclo spec → plano → PR:

1. **Esta spec** — modelo canônico (ordem dos anexos), contratos (webhook, REST, SDK, MCP) e
   entrega de saída adaptativa por canal (com limites por canal).
2. Recebimento e consolidação de grupos de mídia inbound (ex.: `media_group_id` do Telegram).
3. IA multimodal (anexos no `CompletionRequest` e respostas com anexos).

## Contexto

A issue #9 pede que o Linktor suporte múltiplos anexos de diferentes tipos em uma única
mensagem lógica, abstraindo as particularidades de cada canal. Este primeiro recorte entrega
a base de tudo: modelo persistido ordenado, contrato de saída dos eventos para bots e o funil
único de envio entregando todos os anexos conforme as capacidades do canal (envio conjunto,
agrupado por tipo compatível ou individual), sem descartar arquivo.

## Estado atual do código (base: `main` = `c0a7511`)

- **Domínio**: `entity.MessageAttachment` (`internal/domain/entity/message.go`) tem
  `ID, MessageID, Type, Filename, MimeType, SizeBytes, URL, ThumbnailURL, Metadata, CreatedAt`
  — **não há coluna/ordem**. A tabela `message_attachments` não tem `position`; o repositório
  (`internal/infrastructure/database/message_repo.go`) insere colunas fixas e
  `FindAttachmentsByMessage` ordena por `created_at` (todos os anexos da mesma mensagem são
  inseridos com o mesmo timestamp → ordem não determinística).
- **Criação de anexos**: `MessageService.Send` (`internal/application/service/message.go`),
  `SendMessageUseCase.Execute` (`internal/application/usecase/send_message.go`) e
  `MessageNormalizer.normalizeAttachments` (`internal/application/service/message_normalizer.go`,
  usado pelo `ReceiveMessageUseCase`). Todos constroem `MessageAttachment` por laço.
- **Outbound**: o funil único (`outbound.Worker` → `Resolver.For` → `Sender.Send`;
  `internal/outbound/`) trabalha com `outbound.Message.Content` **único** (`Text`, `Template`,
  `Media`, `Interactive`, `Reaction`). `translate()` (`internal/outbound/worker.go`) usa apenas
  `raw.Attachments[0]` (ou `meta["media_url"]`/`media_id` legado); os demais anexos são
  descartados. `plugin_sender.go` (`toPluginMessage`) também mapeia só um `Media` para
  `plugin.OutboundMessage.Attachments`. `nats.AttachmentData`
  (`internal/infrastructure/nats/producer.go`) não carrega o ID do anexo.
- **Capacidades**: `plugin.ChannelCapabilities` (`pkg/plugin/types.go`) já tem
  `SupportedContentTypes`, `SupportsMedia`, `MaxMessageLength`, `MaxMediaSize`,
  `MaxAttachments`, `SupportedMediaTypes`. Cada adapter de plugin (WhatsApp, WhatsApp Official,
  Telegram, SMS, RCS, Facebook, Instagram, Email, Webchat) declara uma instância estática em
  `NewAdapter()` (`GetCapabilities()`). Canais sem plugin adapter — **Slack, Teams, Mattermost
  e Direto** — não têm capacidades declaradas (são só `Sender` no resolver outbound). Nada no
  envio aplica `MaxMediaSize`/`MaxAttachments`/`SupportedMediaTypes` (backlog #13 do
  CONSTITUTION, INV-014: degradação silenciosa). `outbound.FetchMedia`
  (`internal/outbound/fetch.go`) já impõe teto de 64 MiB por download.
- **Webhook `linktor-channel-v1`**: `MessageContent` (`internal/infrastructure/webhook/envelope.go`)
  tem `Text` + `Media *MediaPayload` (**um** anexo). O evento `message.received` gerado em
  `ReceiveMessageUseCase.buildMessageReceivedOutboxEvent` (`attachmentsPayload`) já carrega a
  lista `attachments` no payload, mas só com `url, mime_type, filename, size_bytes` (sem
  `type`/ordem explícita) e o dispatcher (`internal/infrastructure/webhook/dispatcher.go`,
  `media()`) extrai apenas o primeiro.
- **REST/Admin**: `POST /conversations/{id}/messages` e `POST /messages/send` já aceitam
  `attachments[]` (`handlers/message.go`, `handlers/message_direct.go`); a resposta expõe
  `entity.Message.Attachments`. `POST /conversations/{id}/attachments`
  (`handlers/attachment.go`) tem teto fixo de 25 MiB e só verifica `file`/tamanho; não consulta
  o canal/capability. No admin (`web/admin/src/app/(dashboard)/conversations/chat-view.tsx`),
  o composer envia `attachments[]` e exibe `message.attachments`; o `handleSubmit` limpa texto e
  anexos **antes** da resposta do envio; erros caem no `onError` global do React Query
  (`lib/query.tsx` → `toastError('Error', error.message)`).
- **SDK/MCP/CLI**: `sdks/go/types/conversation.go` tem `MessageContent.Media` único e
  `SendMessageInput` sem lista; `DirectSendInput` (`types/message_send.go`) não tem anexos;
  `sdks/go/webhook.go` é genérico (`Data map[string]interface{}`). MCP
  (`mcp/linktor-mcp-server/src/api/types.ts`) já tem `attachments?: MessageAttachment[]`.
  CLI (`cmd/cli/cmd/send.go`) só envia texto direto.
- **Proto**: `proto/message/message.proto` já tem `repeated Attachment attachments` em
  `Message` e `SendMessageRequest`; `Attachment` não tem `position`.

## Decisões

1. **Escopo desta spec**: modelo canônico + contratos + saída adaptativa. Entrada com
   agrupamento e IA multimodal ficam para as specs 2 e 3 (seção "Fora de escopo").
2. **Ordem persistida**: nova coluna `position` em `message_attachments` (0-based, índice do
   array recebido); backfill determinístico dos legados; `FindAttachmentsByMessage` passa a
   ordenar por `position, created_at, id`.
3. **Webhook `linktor-channel-v1`: mudança incompatível deliberada** — `content.media` é
   **removido** e substituído por `content.attachments[]` (lista ordenada). Consumidores
   existentes do envelope (VendaX/DeskLenz, integrações externas) precisam migrar em conjunto;
   `omitempty` quando não há anexos.
4. **Capacidades centralizadas em `plugin.ChannelCapabilities`**: estender o struct com
   limites por tipo de mídia (`MediaRules`), teto somado por entrega (`MaxTotalMediaSize`) e
   regras de agrupamento nativo (`MediaGroupRules`). Definições centralizadas em `pkg/plugin`
   (`CapabilitiesFor(channelType)`), consumidas por adapters (`GetCapabilities`), validação
   síncrona e planejador outbound. Canais sem plugin adapter (slack, teams, mattermost,
   direto) ganham definição na mesma tabela. Sem endpoint público de descoberta (backlog #12
   fora desta spec).
5. **Teto operacional do Linktor: 64 MiB por arquivo** (alinhado a `outbound.FetchMedia`).
   Limites de provedor acima disso ficam limitados a 64 MiB.
6. **Planejamento no funil único (INV-006)**: o `outbound.Worker` calcula as unidades de
   entrega a partir dos anexos + `plugin.ChannelCapabilities`; um novo `outbound.Content`
   (`MediaGroup`) transporta lote/álbum; cada unidade é uma chamada `Sender.Send`. Agrupamento
   só de **trechos contíguos** compatíveis — nunca reordena.
7. **Progresso durável por unidade**: o worker registra o resultado de cada unidade nos anexos
   persistidos (`delivery_status`, `delivery_external_id`, `delivery_error`). Retry do NATS
   reenvia apenas o que falta; falha permanente de uma unidade marca-a e continua as demais;
   a mensagem lógica termina `failed` se alguma unidade falhar em definitivo.
8. **Limite violado = falha visível, sem descarte e sem transcodificação**: validação síncrona
   no envio/upload (`MessageService.Send`, `SendMessageUseCase`, `AttachmentHandler.Upload`)
   retorna erro 400/413 com mensagem clara (arquivo, limite, canal); o worker revalida como
   defesa em profundidade (legado/campanha/capability alterada) e falha a unidade
   permanentemente. A UI admin mostra a mensagem em toast e preserva o rascunho no erro.
9. **Observabilidade (INV-014/INV-021)**: toda decisão de agrupar/dividir emite log
   estruturado + log de canal e incrementa
   `linktor_outbound_adaptive_delivery_total{channel_type,mode}` (sem label de tenant).
10. **Validação de tamanho usa `size_bytes` declarado**: o Linktor não baixa o arquivo para
    medir. Upload sempre preenche o tamanho; chamadas REST que omitirem `size_bytes`
    (`0`) não conseguem ser validadas por tamanho (o provedor rejeita e o erro 4xx vira falha
    permanente).

## Capacidades e limites por canal

### Extensão de `plugin.ChannelCapabilities`

```go
// MediaRule define os limites de um tipo de mídia no canal.
type MediaRule struct {
    Type         ContentType // image | video | audio | document | sticker
    MimeTypes    []string    // MIME aceitos (comparação case-insensitive sem parâmetros)
    MaxSizeBytes int64       // tamanho máximo por arquivo
}

// MediaGroupRule define um agrupamento nativo: tipos que podem dividir a mesma entrega.
type MediaGroupRule struct {
    Types    []ContentType
    MaxItems int
}

type ChannelCapabilities struct {
    // ... campos atuais mantidos (SupportedContentTypes, flags Supports*, MaxMessageLength,
    // MaxMediaSize, MaxAttachments, SupportedMediaTypes) para compatibilidade e gRPC ...
    MediaRules        []MediaRule      `json:"media_rules,omitempty"`
    MaxTotalMediaSize int64            `json:"max_total_media_size,omitempty"`
    MediaGroupRules   []MediaGroupRule `json:"media_group_rules,omitempty"`
}
```

- `MaxAttachments` existente continua sendo o teto de anexos numa entrega nativa (1 nos canais
  individuais; 5 webchat; 10 e-mail/sms/slack/mattermost/teams).
- `MediaGroupRules` **vazio** + `MaxAttachments > 1` = uma entrega única com até
  `MaxAttachments` anexos de tipos suportados.
- `MediaGroupRules` **preenchido** = agrupar apenas conforme a regra compatível (Telegram,
  Facebook, Instagram); anexos fora de regra de grupo ainda podem sair individualmente.
- `MediaRules` é a fonte fina de MIME/tamanho; `MaxMediaSize`/`SupportedMediaTypes` continuam
  preenchidos (resumo/gRPC) com os valores gerais do canal. `MimeTypes` vazio em uma
  `MediaRule` significa "qualquer MIME desse `Type`" (usado por slack/mattermost, que aceitam
  upload genérico).
- `pkg/plugin/grpc.go` (`GetChannelInfo`/`GetCapabilities`) mapeia os campos novos de forma
  aditiva.

### Definições centralizadas

Novo arquivo em `pkg/plugin` (ex.: `capabilities.go`) com `CapabilitiesFor(channelType string) *ChannelCapabilities`
(string para cobrir também tipos fora de `plugin.ChannelType`, como `direto`, e
`whatsapp_unofficial`, que compartilha a entrada de `whatsapp`). Os `NewAdapter()` dos
adapters de plugin passam a usar essas definições em `GetChannelInfo()`; canais sem adapter
(slack, teams, mattermost, direto) também têm entrada. `whatsapp_remote` mantém as capacidades
dinâmicas do adapter remoto.

### Tabela pesquisada (2026-12-17)

| Canal | Limite por arquivo | Anexos por entrega | Agrupamento | Total por entrega | Fontes |
|---|---|---|---|---|---|
| `whatsapp` / `whatsapp_unofficial` (não oficial) | image/video/audio 16 MiB; document 100 MiB (efetivo 64 MiB) | 1 | — | — | WhatsApp Help/consumidor; capability atual |
| `whatsapp_official` | image 5 MiB; video 16 MiB; audio 16 MiB; document 64 MiB (doc: 100 MiB, teto Linktor) | 1 | — | — | Meta Cloud API Media guide |
| `telegram` | image 5 MiB; video/audio/document 20 MiB (envio por URL) | 1 por mensagem simples | álbum 2–10: image+video mistos; document só com document; audio só com audio | — | Telegram Bot API `sendMediaGroup`/`getFile` |
| `email` | 18 MiB brutos por anexo | 10 | todos no mesmo e-mail (corpo + anexos) | 25 MiB da mensagem (overhead base64) | Gmail/Mailgun/SendGrid/Postmark/SES |
| `sms` (Twilio MMS) | — | 10 | todos na mesma MMS | 5 MiB (corpo + anexos) | Twilio MMS limits |
| `rcs` (Google RBM) | 64 MiB (doc: 100 MiB, teto Linktor) | 1 | — | 64 MiB | Google RBM send messages |
| `facebook` (Messenger) | image 8 MiB; video/audio/file 25 MiB | 1 (não-imagem) | lote de imagens até 30 na mesma mensagem | — | Meta Send API / Saving assets |
| `instagram` | image 8 MiB; audio/video/file 25 MiB | 1 (não-imagem) | lote de imagens até 10 na mesma mensagem | — | Meta Instagram Messaging |
| `webchat` | 10 MiB (capability atual; widget tem limite próprio) | 5 | todos num frame | — | capability atual + widget |
| `teams` | 64 MiB (teto operacional; Bot Framework não documenta limite de arquivo via URL; payload da activity ~40 KB) | 10 (teto operacional, sem número documentado) | todos na mesma activity (array `attachments`) | — | Microsoft Bot Framework/Teams |
| `slack` | 64 MiB (provedor 1 GiB; teto de fetch do Linktor) | 10 | todos na mesma mensagem (múltiplos `file_ids`) | — | Slack files docs |
| `mattermost` | 64 MiB (default server 100 MiB) | 10 | todos no mesmo post (`file_ids`) | — | Mattermost docs |
| `direto` | 25 MiB (teto operacional; sem doc pública) | 1 | — | — | RFC-009 interno |

Tipos MIME aceitos ficam em `MediaRules[].MimeTypes` por canal, corrigindo divergências
atuais (ex.: Instagram áudio/vídeo 25 MiB; WhatsApp official documento 100 MiB→64 MiB;
Telegram documento 50 MiB→20 MiB via URL). Onde o provedor não publica número (teams, direto),
o valor é teto operacional documentado como tal.

## Escopo

### 1. Domínio, migration e repositório

- `internal/domain/entity/message.go`: `MessageAttachment` ganha
  `Position int \`json:"position"\``, `DeliveryStatus string \`json:"delivery_status,omitempty"\``,
  `DeliveryExternalID string \`json:"delivery_external_id,omitempty"\``,
  `DeliveryError string \`json:"delivery_error,omitempty"\``.
- Migration `00021_message_attachments_multi.sql`:
  - `position integer NOT NULL DEFAULT 0` + backfill determinístico
    (`row_number() OVER (PARTITION BY message_id ORDER BY created_at, id) - 1`);
  - `delivery_status text NOT NULL DEFAULT 'pending'` (valores `pending|sent|failed`),
    `delivery_external_id text`, `delivery_error text`.
- `MessageRepository.CreateAttachment`: grava todas as colunas novas.
- `FindAttachmentsByMessage`: seleciona as colunas novas e ordena por
  `position, created_at, id`.
- Todos os pontos de criação preenchem `Position` pelo índice da fatia:
  `MessageService.Send`, `SendMessageUseCase.Execute`, `MessageNormalizer.normalizeAttachments`.
- Round-trip dos campos novos testado contra banco real (G-005).
- `proto/message/message.proto`: campo aditivo `int32 position = 9` em `Attachment` (o
  `SendMessageRequest` já usa `repeated Attachment`).

### 2. Contratos

- **Webhook `linktor-channel-v1`** (`internal/infrastructure/webhook/envelope.go`,
  `dispatcher.go`; e envio em `internal/application/usecase/receive_message.go`):
  - `MessageContent` passa a ser `Text string` + `Attachments []AttachmentPayload` (substitui
    `Media *MediaPayload`).
  - `AttachmentPayload`: `url` (obrigatório), `type`, `mimeType`, `filename`, `size`
    (`omitempty` nos opcionais); ordem = ordem dos anexos persistidos (`position`).
  - `attachmentsPayload` (`receive_message.go`) inclui `type` e percorre `message.Attachments`
    em ordem; `dispatcher.buildContent` monta todos os anexos (remove `media()` que lê só o
    primeiro).
  - Eventos sem anexos omitem `attachments`.
  - Testes de envelope/fixtures existentes atualizados (nenhuma referência a `content.media`
    sobra no repo). Impacto de quebra em consumidores externos (VendaX/DeskLenz) registrado
    como nota de release/migração.
- **REST** (`handlers/message.go`, `handlers/message_direct.go`): shape inalterado
  (`attachments[]` no request, `entity.Message.Attachments` ordenado na resposta com `position`
  e campos de entrega).
- **SDK Go** (`sdks/go`): `types/conversation.go` `MessageContent` ganha
  `Attachments []AttachmentContent` (e remove `Media`); `SendMessageInput` e
  `DirectSendInput` ganham `attachments[]`; `sdks/go/README.md`/exemplos refletem o novo shape
  do webhook (`sdks/go/webhook.go` é genérico em `Data`, sem tipo de conteúdo a quebrar).
- **MCP** (`mcp/linktor-mcp-server/src/api/types.ts`): `MessageAttachment` alinhado ao JSON
  da entidade (`size_bytes`, `thumbnail_url`, `position`, `delivery_*`; corrige o `size` atual)
  e `MessageContent`/resposta com anexos.
- **CLI**: sem mudança funcional de mídia (envio direto continua texto).
- **Admin UI** (`web/admin/src/types/index.ts`): tipo `MessageAttachment` alinhado ao JSON da
  entidade (`size_bytes`, `thumbnail_url`, `position`, `delivery_*`).

### 3. Capacidades centralizadas (`pkg/plugin`)

- Estender `ChannelCapabilities`/`types.go` com `MediaRule`, `MediaGroupRule`,
  `MediaRules`, `MaxTotalMediaSize`, `MediaGroupRules` (seção "Capacidades e limites por
  canal").
- `CapabilitiesFor(channelType ChannelType) *ChannelCapabilities` em `pkg/plugin` com as
  definições da tabela; adapters de plugin (whatsapp, whatsapp_official, telegram, email, sms,
  rcs, facebook, instagram, webchat) passam a referenciar essa definição; slack, teams,
  mattermost e direto também.
- `pkg/plugin/grpc.go`: incluir os campos novos no mapeamento de `GetChannelInfo`.
- Testes de capability por canal (valores da tabela fixados em teste para detectar regressão).

### 4. Planejador de entrega no `outbound.Worker`

- `outbound.Message`/`Content`: novo `MediaGroup{ Items []Media; Caption string }` com
  `KindMediaGroup` (`internal/outbound/message.go`).
- `nats.AttachmentData` ganha `ID string \`json:"id,omitempty"\``; `toNATSAttachments`
  (`send_message.go`), `toOutboundAttachments` (`service/message.go`) e o `ToOutbound` do
  normalizador preenchem o ID. Payload legado sem `id` degrada para envio sem tracker (alerta
  em log) — nota de compatibilidade.
- `planDelivery(raw, caps, deliveredIDs) ([]DeliveryUnit, error)` (nova unidade em
  `internal/outbound`, testável sem NATS/banco), `DeliveryUnit{ Content Content; AttachmentIDs []string }`:
  - **Sem anexos**: comportamento atual (1 unidade; legado `meta["media_url"]`/`media_id`
    preservado).
  - **Com anexos**, usando os anexos ainda não entregues em ordem:
    - `MediaGroupRules` presente (Telegram, Facebook, Instagram): percorre os anexos e forma
      grupos de **trechos contíguos** compatíveis com uma regra (`Types` contém os tipos do
      trecho), limitados por `MaxItems`; trecho de 1 vira `Media`; anexo sem regra de grupo vira
      `Media` individual se suportado.
    - `MaxAttachments > 1` sem regras (e-mail, webchat, teams, slack, mattermost, sms): lotes
      de até `MaxAttachments`, quebrando também quando a soma dos `size_bytes` ultrapassar
      `MaxTotalMediaSize` (SMS 5 MiB).
    - `MaxAttachments <= 1` (WhatsApp, RCS, Direto, demais): uma unidade por anexo.
  - Texto/corpo (`raw.Content`) acompanha **somente a primeira unidade** (caption do primeiro
    item no grupo/`Media`; corpo em e-mail/post/frame); unidades seguintes só levam anexos.
  - Ordem preservada: unidades e itens dentro de grupos seguem `position`; grupo nunca
    reordena anexos.
  - Validação de capability (defesa em profundidade): MIME/tipo fora de `MediaRules` ou
    tamanho acima de `MaxSizeBytes`/`MaxTotalMediaSize` → erro permanente da unidade com
    mensagem clara identificando arquivo/limite; `MimeType` vazio valida só pelo `Type`.
- `worker.handle`:
  - calcula as unidades com as capacidades do canal (`CapabilitiesFor(raw.ChannelType)`;
    ausência de capability conhecida mantém o comportamento atual de 1 mídia, com log warn);
  - executa unidade a unidade; sucesso → marca anexos da unidade `sent` + id do provedor;
    erro permanente → marca `failed` + erro e **continua** as unidades restantes; erro
    transitório → retorno de erro (NATS NAK); redelivery recalcula o plano apenas com anexos
    pendentes.
  - status agregado: `sent` quando todas as unidades saem; `failed` se qualquer unidade falhar
    em definitivo (erro agrega arquivo/unidade + motivo); external id da mensagem = provedor da
    primeira unidade; anexos guardam o seu. Mensagem sem anexos mantém o comportamento atual.
  - campanhas: mesmo plano de unidades; sem tracker (não há linha em `messages`), status do
    destinatário atua sobre o conjunto.
- Observabilidade: log estruturado + `logActivity` quando a mensagem vira >1 unidade;
  métrica `linktor_outbound_adaptive_delivery_total{channel_type,mode}` com
  `mode ∈ {single, combined, grouped, split}` (sem tenant — INV-021).

### 5. Senders multi-anexo

Cada sender cuja capability permite lote/álbum trata `MediaGroup` (os demais só recebem
`Media` individual):

- **Telegram**: `MediaGroup` → `sendMediaGroup` (2–10 itens; `InputMedia*` por item; caption
  só no primeiro).
- **E-mail**: `MediaGroup` → baixa cada URL via `FetchMedia` e anexa todos ao mesmo
  `OutboundEmail`; para cada item cujo fetch falhar, o link vai para o corpo do e-mail e os
  demais itens seguem anexados (mesmo critério atual por item — sem descarte).
- **Webchat**: `pluginSender`/`toPluginMessage` repassa todos os itens em
  `plugin.OutboundMessage.Attachments` na ordem; `ContentType` do primeiro item.
- **Teams**: `MediaGroup` → array `attachments` na mesma `Activity`, texto = caption.
- **Slack**: upload de cada arquivo + `completeUploadExternal` com a lista de `file_ids` e um
  comentário inicial; fallback de link compartilhado preservado.
- **Mattermost**: upload de cada arquivo + `CreatePostWithFiles` com todos os `file_ids`.
- **SMS**: `MediaGroup` → múltiplas `MediaUrl` na mesma mensagem.
- **Facebook/Instagram**: lote de imagens (`MediaGroup` só de imagens) → array de anexos na
  mesma mensagem; áudio/vídeo/arquivo seguem uma unidade por anexo.
- Senders individuais (WhatsApp official, WhatsApp plugin, RCS, Direto) não mudam de
  comportamento: recebem um `Media` por unidade.

### 6. Progresso durável e repositório

- `MessageRepository` (§1) expõe `MarkAttachmentsDelivered(ctx, messageID, attachmentIDs, externalID)`
  e `MarkAttachmentsFailed(ctx, messageID, attachmentIDs, errMsg)`, ambos idempotentes
  (atualizam somente linhas `delivery_status='pending'` do `message_id`).
- Interface `DeliveryTracker` no pacote `outbound`; implementação no repositório; injetada no
  `Worker` no composition root (`cmd/server/main.go`). Nil continua válido (campanhas/testes
  legados).

### 7. Validação síncrona e UI

- Helper compartilhado de validação de anexo contra `plugin.ChannelCapabilities` (usado por
  `MessageService.Send`, `SendMessageUseCase.Execute` e `AttachmentHandler.Upload`):
  - tipo/MIME não suportado → erro de validação (HTTP 400) com mensagem identificando arquivo,
    canal e motivo;
  - arquivo acima do limite do tipo (ou do total indivisível) → erro (HTTP 400; upload 413)
    com mensagem clara (ex.: `"foto.png" (7,2 MB) excede o limite de 5 MB para imagens no
    canal WhatsApp`);
  - rejeição não persiste mensagem nem publica no NATS.
- `AttachmentHandler.Upload`: resolve a conversa do tenant → canal → capability; remove o teto
  fixo de 25 MiB e usa o limite da capability (teto global 64 MiB); valida MIME/tamanho.
- Admin UI (`chat-view.tsx`): o envio só limpa texto/anexos em sucesso (mantém rascunho e
  anexos quando a mutation falha) e o toast exibe `error.message` da API (fluxo global já
  existente; garantir que a mutation de envio não o silencie). O upload já mostra toast
  `attachFailed` com `error.message`.

### 8. Testes

- Repositório: round-trip de `position`/`delivery_*`; backfill da migration (ordem legada
  determinística).
- `planDelivery` unitário: cada formato de capability (individual, combinado, álbum/grupo
  contíguo, lote de imagens Meta), ordem, caption na primeira unidade, validação MIME/tamanho,
  quebra por `MaxTotalMediaSize` (SMS), legado `media_url`.
- Worker: sucesso multi-unidade; falha permanente no meio continua as demais; falha transitória
  → retry sem duplicar já entregues; status agregado; tracker nil (campanha).
- Senders: caminho `MediaGroup` por canal batchável com servidor/cliente fake (ordem dos
  anexos, caption no primeiro, lista de ids no post).
- Service/handlers: rejeição síncrona com mensagem clara; upload por capability; `attachments[]`
  da API com `position`.
- Contratos: envelope `message.received` com `attachments[]` ordenado, sem `media`; API
  round-trip; MCP types.
- Admin e2e (Playwright existente): toast de erro de limite + rascunho/anexos preservados.

## Fora de escopo

- Consolidação de grupos de mídia inbound (spec 2): esta spec só propaga todos os anexos que
  já chegam hoje, sem agrupamento novo.
- IA multimodal (spec 3): anexos no `CompletionRequest` e respostas com anexos.
- Endpoint/API de descoberta de capabilities (backlog #12 do CONSTITUTION).
- Transcodificação, compressão, conversão de formato ou redimensionamento.
- Alteração de backoff/retry do NATS.
- UI de campanha e suporte a múltiplos anexos no envio direto do CLI.

## Critérios de aceite

1. Migração aplica `position`/`delivery_*`; anexos de uma mensagem persistem e retornam em
   ordem determinística (índice do array recebido); dados legados recebem ordem determinística.
2. `message.received` no webhook `linktor-channel-v1` traz `content.attachments[]` completo e
   ordenado, incluindo `type`, e não traz mais `content.media`; IDs do SDK/MCP compilam e
   refletem o contrato.
3. `CapabilitiesFor` cobre todos os canais da tabela; adapters de plugin retornam os mesmos
   valores; testes fixam a tabela.
4. Envio de uma mensagem lógica com N anexos por canal individual (WhatsApp) gera N envios na
   ordem; por canal combinado (e-mail/webchat/teams/slack/mattermost/sms) gera uma entrega
   única respeitando `MaxAttachments`/`MaxTotalMediaSize`; Telegram agrupa trechos contíguos
   compatíveis em álbuns até 10 sem reordenar; caption/corpo só na primeira unidade.
5. Falha permanente numa unidade marca seus anexos `failed`, continua as demais e marca a
   mensagem `failed` com motivo identificável; retry transitório não reenvia anexos já `sent`.
6. Anexo com MIME não suportado ou tamanho acima do limite do canal é rejeitado
   sincronamente (400/413) com mensagem clara contendo arquivo/limite/canal; nada é persistido
   nem publicado; admin mostra toast com essa mensagem e mantém o rascunho.
7. Worker revalida capability e nunca descarta anexo em silêncio; agrupar/dividir gera log e
   métrica `linktor_outbound_adaptive_delivery_total`.
8. `go test ./...` verde nos pacotes afetados; `golangci-lint run` limpo; testes de round-trip
   de banco verdes.

## Riscos e notas

- **Quebra do contrato `linktor-channel-v1`**: `content.media` → `content.attachments[]` exige
  atualização coordenada de consumidores externos (VendaX/DeskLenz); o PR deve destacar a
  mudança.
- **Escritas extras no worker**: progresso por unidade adiciona update por unidade entregue;
  aceitável para conversas (não há envio em massa de anexos por campanha hoje).
- **Payloads NATS sem `id` de anexo** (enfileirados antes do deploy) degradam para retry da
  mensagem inteira, com log warn.
- **Limites sem número publicado** (teams, direto) são tetos operacionais e podem ser revistos
  quando o provedor publicar limites.
