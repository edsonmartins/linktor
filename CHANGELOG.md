# Changelog

Todas as mudanças notáveis deste projeto são documentadas aqui.

O formato é baseado em [Keep a Changelog](https://keepachangelog.com/pt-BR/1.1.0/)
e o projeto adere ao [Versionamento Semântico](https://semver.org/lang/pt-BR/).

## [Não lançado]

### Cliente do WhatsApp oficial sem telefone

- **Duas pessoas sem telefone deixam de cair na mesma conversa.** A Meta omite o
  telefone de quem usa nome de usuário; o contato era gravado com identificador
  vazio, e a pessoa seguinte entrava nele.
- **A pessoa é reconhecida pelo id de usuário da Meta (BSUID)**, que vence o
  telefone. Quando o telefone aparece, entra no mesmo contato. A resposta sai para
  o endereço da última mensagem recebida.
- **Número que passou para outra pessoa não leva à conversa de quem o tinha**
  quando um BSUID ou o aviso de troca da Meta mostra a mudança. Esse telefone
  também deixa de ser usado para responder: a resposta sai pelo BSUID. Sem BSUID,
  só é respondido ali quem escreveu por ele desde a mudança; senão é recusada.
- `message.received` leva `metadata.waUserId` e `metadata.waUsername`. Sem
  telefone, `senderId` é o BSUID (por exemplo `BR.1349...`): não é um número e
  não deve ser normalizado como um.
- Migração `00025` recusa identidade vazia nova. As antigas não são alteradas.

### Grupos do WhatsApp não-oficial

- **`GET /channels/:id/groups`** lista os grupos de que o número do canal
  participa, com o id que a rota de envio a grupo aceita e se dá para escrever
  neles.

### Fila volta a andar depois de uma queda do servidor

- **Consumidor à frente do stream é recriado na inicialização.** Numa queda sem
  desligamento, o NATS pode perder o estado do stream e recomeçar a numeração
  do 1, enquanto os consumidores duráveis guardam a posição antiga. O Linktor
  aceitava as mensagens e não processava nenhuma, na entrada e na saída, e
  reiniciar não resolvia.
- Métrica `linktor_consumer_stranded` e alerta `LinktorConsumerStranded`: nesse
  estado o consumidor informa zero pendentes, e nenhum alerta existente disparava.
- A API de filas informa `delivered_seq` e `stranded` em cada consumidor.

### "Entregue" e "lido" no WhatsApp não-oficial (sessão embutida)

- **Os recibos voltam a atualizar a mensagem.** O id do WhatsApp ia no campo do
  id do Linktor, a gravação falhava e o recibo terminava na DLQ: a mensagem
  parava em "enviada".
- **Ler a conversa marca todas as mensagens do recibo**, não só a primeira.
- Recibo dos próprios aparelhos e aviso de falha ao abrir a mensagem (`retry`)
  não contam mais como entrega.

### Botões no WhatsApp não-oficial

- **Opções de resposta chegam ao cliente** nos canais `whatsapp` /
  `whatsapp_unofficial`: até 3 opções saem como botões nativos, e o toque volta
  com o id da opção (`selected_id`). Antes o envio mandava só o texto da
  pergunta, sem nenhuma das respostas.
- **4 opções ou mais saem como texto numerado** (`[ 1 ] Vendas`…). A lista
  nativa foi testada em aparelho real em 2026-11-13: o WhatsApp aceita, marca
  como entregue e não mostra nada — então ela não é mais usada no envio.
- **O fluxo aceita o número como resposta**: "2" escolhe a segunda opção do nó.

### Custo do WhatsApp oficial no status da mensagem

- **`data.pricing` em `message.sent` / `message.delivered` / `message.read`** do
  canal `whatsapp_official`: o objeto `pricing` que a Meta manda no status da
  Cloud API (`billable`, `pricingModel`, `category`, valores dela sem tradução).
  Antes ele era lido e descartado no webhook. Sem `pricing` da Meta, o campo não
  vem — nem `null`, nem objeto vazio.
- O status com `pricing` tem id de entrega próprio: o `message.sent` que o
  Linktor anuncia no ack do envio e o `sent` da Meta com o pricing deixam de
  colidir na deduplicação do stream (que descartava o segundo).
- SDKs TypeScript e Python: `pricing` opcional no evento de status.

### Foto do contato do WhatsApp

- **`GET /api/v1/channels/:id/contacts/:contact/avatar`** — a foto de perfil de
  um contato (`:contact` = telefone em dígitos, `número@s.whatsapp.net` ou
  `id@lid`), consultada na sessão do canal e baixada no ato do CDN do WhatsApp.
  Vale para `whatsapp`, `whatsapp_unofficial` e `whatsapp_remote` (pelo bridge).
  `200` com os bytes, `X-Picture-Id` e `ETag`; `304` quando o `If-None-Match`
  ainda é a foto atual; `404` com `reason` `not_set` (sem foto) ou `hidden` (o
  contato esconde a foto deste número); `409` sem sessão viva; `429` com
  `Retry-After` pelo ritmo por canal (`LINKTOR_CONTACT_AVATAR_INTERVAL`, padrão
  1s); `501` para outro tipo de canal; `502` se o CDN recusar.
- Nada é guardado: nem a URL do CDN nem a imagem. Pede `contacts:read` além do
  `channels:read` do grupo de canais.
- Bridge: frames `avatar_request` / `avatar_result` no protocolo; o bridge devolve
  a URL e o Linktor baixa, só de `https://*.whatsapp.net` e `*.fbcdn.net`. Bridge
  antigo, que não responde, vira `409` em 15s.

### Bridge de WhatsApp (gateway em device)

Novo subsistema `internal/gateway` que permite hospedar a sessão WhatsApp
Multi-Device **no device do usuário** (Android/PC) e conectar de volta ao
Linktor via WebSocket — resolvendo o bloqueio de localização/geolocalização de
APIs não-oficiais.

- **`Hub` de bridges**: mantém `channelID → bridge` conectada; roteia outbound
  com ack correlacionado (`correlation_id`, timeout 60s).
- **`RemoteAdapter`**: implementa `plugin.ChannelAdapter`; registrado por canal
  no registry global enquanto a bridge está online, então o `outbound.Worker`
  resolve o envio pelo device sem mudanças no pipeline de entrega.
- **Inbound reutiliza o pipeline**: `internal/gateway` publica mensagens
  recebidas no subject `linktor.messages.inbound.<tipo>` (consumidor wildcard já
  existente processa sem alterações).
- **Endpoints**:
  - `POST /api/v1/channels/:id/bridge-token` (admin/owner) — gera/rotaciona o
    token do canal, armazenado cifrado em `credentials.bridge_token`.
  - `GET /api/v1/gateways/ws?channel_id=..&token=..` — conexão da bridge
    (autenticada pelo token do canal, não por JWT).
- **Texto e mídia nos dois sentidos**: `outbound` leva `media{type,url,mime_type,
  filename,ptt}` com a URL já assinada pelo worker (o device baixa e envia);
  `inbound` traz `attachments[]` em base64, que o gateway re-hospeda no object
  store antes de publicar no NATS (mesmo caminho do e-mail e do WhatsApp
  embutido, `rehostInboundMedia`); acima de 32 MB ou sem download só o
  registro do anexo segue, com `download_error`. Interativos e reações ficam
  como próximos milestones (falha permanente até lá).
- **Helpers compartilhados**: `storage.AttachmentTypeFromMime` (antes copiado
  no upload do atendente e no do widget) e `nats.TrimInlineAttachments` (antes
  privado do e-mail) passam a ser usados também pelo gateway.
- **Heartbeat e saúde da bridge**: frame de aplicação `ping`/`pong` (a bridge
  envia status + timestamp a cada 20s; o servidor registra `last_seen`).
  `GET /api/v1/channels/:id/bridge-health` expõe `online`, `platform`, `version`,
  `connected_at`, `last_seen_ping`, `stale` (sem heartbeat > 90s) e o último
  status da sessão reportado pelo device.
- **Saúde embutida na API de canais**: `GET /api/v1/channels` e
  `GET /api/v1/channels/:id` retornam `bridge_health` inline (quando há bridge)
  para o admin ver online/stale/last_seen sem chamada extra.
- **Identidade de contato no inbound da bridge**: `sender_id` só com os dígitos
  (JID.User) + `sender_jid`/`chat_jid` em metadata, igual ao adapter embutido;
  `sender_name` (pushName) propagado para o contato não nascer como
  "Unknown Contact".

- **Chamadas pelo bridge (sinalização)**: o WhatsApp só sinaliza e o áudio
  fica no aparelho principal; o Linktor registra a chamada na conversa do
  contato como mensagem `content_type: call` (`metadata.call_id`,
  `call_state`, `call_video`) e guarda o desfecho, um por chamada: `ringing`
  → `answered`, `missed` ou `rejected`. O bridge é um aparelho pareado: quando
  o principal atende, o WhatsApp encerra a participação dele no mesmo
  instante, então não há fim de conversa nem duração observáveis. Sem
  desfecho em 90s a chamada vira `missed`. O desfecho chega ao admin por
  `message_updated` e sai como webhook `call.answered`, `call.missed` ou
  `call.rejected` (a chegada é o `message.received` da própria mensagem).
  `POST /api/v1/channels/:id/bridge-calls/:callId/reject` recusa pelo painel
  (`call_command` → `call_ack`, endereçado ao LID quando a chamada veio por
  LID); `reject_call`/`reject_call_msg` do canal recusam sozinhos e mandam a
  mensagem configurada pela conversa. Admin: bolha de chamada com botão
  **Recusar**, card "Chamadas" na tela do bridge e os três eventos no
  webhook de saída.
- **Chamadas também sem o bridge**: o registro saiu do gateway para
  `internal/callsignal` e serve as duas origens. A sessão whatsmeow embutida
  (canal "WhatsApp não oficial") passa a traduzir os sinais de chamada
  (inclusive o aviso de oferta, `CallOfferNotice`, que é o que um aparelho
  conectado recebe) na mesma fila das mensagens, com a mesma identidade
  (número, LID em metadata), e recusa direto pelo whatsmeow. Sai a recusa
  automática antiga do adaptador, que dependia do motor de voz ver a oferta
  completa e por isso nunca disparava. A rota de recusa vira
  `POST /api/v1/channels/:id/calls/:callId/reject`.
- **Admin religa o WebSocket** depois que o backend reinicia (antes desistia
  em 15s e a tela parava de atualizar até um F5).

Protocolo documentado em `bridges/docs/PROTOCOL.md` (repo bridges).

### Próximos milestones (bridge)

- Interativos (botões/listas) e reações pelo protocolo;
- Mensagem de voz (OGG/Opus) a partir de áudios em outros formatos;
- Registro de chamadas também no canal não-oficial embutido (mesmo sink);
- Áudio da chamada pelo Linktor (motor de voz no bridge + WebRTC no admin).

### Canais — WhatsApp não-oficial (whatsmeow)

Enriquecimento do canal não-oficial (`internal/adapters/whatsapp`) e novo motor
de chamadas (`internal/voip`), aproveitando código do projeto wacalls-chat.

- **Mensagens interativas native-flow:** botões de resposta rápida e listas de
  seleção que renderizam no WhatsApp Web multi-device (com o AdditionalNode
  `<biz>`), fallback automático para texto e parsing das respostas para
  `selected_id`. `SupportsInteractive=true`.
- **Unwrap de envelopes no inbound:** desembrulho recursivo de mensagens
  efêmeras, view-once (v1/v2/v2ext), device-sent, editadas e protocol antes de
  classificar; fallback de texto para anúncios CTWA (matchedText), live-location
  e contacts-array; flag de edição.
- **O webhook diz de quem é a fala:** `message.senderType` e `message.direction`
  passam a carregar o valor real em vez das constantes `"contact"` / `"inbound"`.
  Era o buraco que sobrava do item abaixo — a mensagem do operador entrava na
  conversa e saía para o integrador carimbada como se fosse do cliente. Evento
  sem `sender_type` (enfileirado antes desta versão, ou canal sem aparelho de
  operador) mantém `contact`/`inbound` exatamente como antes.
- **Mensagens enviadas do próprio aparelho entram na conversa:** o inbound
  descartava tudo com `IsFromMe`, tratando como eco do que o Linktor mandou.
  Mas o celular pareado continua na mão do operador, e o que ele digita ali
  chega com o mesmo flag — metade de cada conversa era jogada fora. Eco agora é
  identificado pelo id que o próprio Linktor emitiu (registro com TTL); o resto
  é encaminhado com `is_from_me` em metadata, gravado como `sender_type: user`,
  endereçado à conversa do cliente (e não à conta consigo mesma) e sem elevar o
  não-lido.
- **Edit / revoke / forward** de mensagens. `SupportsForwarding=true`.
- **Resolução LID↔PN:** senders com identidade `@lid` resolvidos para número de
  telefone no inbound (cache TTL), com o LID preservado em metadata; avatar com
  `ExistingID` para pular download inalterado.
- **Chamadas de voz/vídeo nativas (VoIP):** motor portado (CallManager, codec
  **mlow**, media/SRTP, signaling, transport) atrás de uma interface
  `VoipSocket` sobre o whatsmeow; `PlaceCall`/`AcceptCall`/`RejectCall`/`EndCall`,
  eventos de ciclo de vida via `SetCallHandler` e hook de stream via
  `SetCallAudioSink`.
- **Gravação de chamadas em WAV**, ligável por config (`record_calls`,
  `recordings_dir`): estéreo (esquerda = interlocutor, direita = local) ou mono
  para escuta; a captura só copia PCM em memória e escreve no fim da ligação, sem
  interferir na chamada. O evento `ended` carrega `recording_path`.
- **SQLite pure-Go** (`modernc.org/sqlite`) no store de sessão em vez do driver
  cgo — o binário compila com `CGO_ENABLED=0`.
- Dependências: `go.mau.fi/whatsmeow` atualizado (2026-01 → 2026-06) e
  `github.com/pion/webrtc/v4` adicionado (apenas para o subsistema de VoIP).

### Canais — WhatsApp oficial (ligações via Business Calling API)

Ligações de voz no canal **oficial** da Meta
([WhatsApp Business Calling API](https://developers.facebook.com/documentation/business-messaging/whatsapp/calling)),
em novo pacote `internal/whatsapp/officialcalls` acoplado ao adapter oficial
(`internal/adapters/whatsapp_official`). Diferente do não-oficial, usa **WebRTC
padrão** (ICE/DTLS/SRTP, OPUS) via `github.com/pion/webrtc/v4`.

- **Sinalização (Graph API):** `POST /{phone_number_id}/calls` com as ações do
  protocolo — `connect`/`pre_accept`/`accept`/`reject`/`terminate` — carregando
  `session {sdp_type, sdp}`; habilitação do recurso via `POST /settings`
  (`EnableCalling`, best-effort no `Connect`).
- **Webhook `calls`:** `ParseWebhookCalls` + `Gateway` roteiam `event=connect`
  (SDP offer) e `event=terminate`; fases `ringing` → `connected` → `ended`.
  Com `auto_answer_calls` o gateway negocia o answer e aceita automaticamente
  (bot/IVR); senão a chamada fica pendente até `AcceptCall`/`RejectCall`.
- **Mídia e gravação:** `CallSession` (pion `PeerConnection` + track OPUS)
  negocia o SDP; com `call_recordings_dir` grava o RTP recebido **direto em
  Ogg/Opus sem decodificar** (pure-Go), sem interferir na chamada. O evento
  `ended` carrega `recording_path`.
- Config do canal oficial: `enable_calls`, `auto_answer_calls`,
  `call_recordings_dir`.
- Cobertura de testes na sinalização, parse de webhook e mídia (loopback pion);
  o caminho ponta-a-ponta contra a Meta exige número com calling habilitado e só
  se confirma em teste ao vivo.

### Segurança — prazo e revogação na URL de mídia

Pedido do VendaX Core (18/09/2026). O proxy `/api/v1/media/<key>` resolveu a URL
que quebrava depois de gravada, mas ficou sem prazo e sem revogação — mais
durável que a pré-assinada que substituiu. Agora é durável **e** com prazo:

- **URL assinada:** `?exp=<unix>&sig=<hex hmac-sha256(key + "." + exp)>` com
  `MEDIA_SIGNING_SECRET`, validade de dias (`MEDIA_URL_TTL`, padrão 7d). Continua
  carregando em `<img>` sem cabeçalho nem sessão. Vencida → **410**; assinatura
  inválida → 403. O cache do navegador fica limitado à validade restante.
- **A URL gravada não muda:** segue sem assinatura, como referência. A assinatura
  é aplicada na saída — respostas de `GET /conversations/:id/messages` e
  `GET /messages/:id`, eventos `new_message` do WebSocket e o envio ao provedor
  (que busca a mídia sem sessão). Webhooks de saída mantêm a referência.
- **`POST /api/v1/media/sign`:** até 100 `keys`/`urls` do próprio tenant por
  chamada (`conversations:read`); para quem guarda a referência e assina na
  leitura. Chave de outro tenant responde "not found", sem oráculo.
- **`POST /api/v1/media/revoke`:** bloqueia uma `key` ou um prefixo de tenant/canal
  (`attachments/<tenant>/`, `inbound/<tipo>/<canal>/`), inclusive URLs já
  assinadas → 403. Lista em Redis, sem TTL; admin/owner ou API key com
  `conversations:write`.
- **Sessão do dono:** o Admin continua abrindo mídia do próprio tenant pelo cookie
  de sessão, sem assinatura.
- **Transição:** URLs sem assinatura seguem respondendo 200 (com `Deprecation:
  true`) até `MEDIA_UNSIGNED_UNTIL`; depois, 401. Sem a variável, a janela fica
  aberta — a data de corte é combinada, nunca implícita.

### Segurança / Correções (hardening dos conectores Teams/Slack/Mattermost)

- **Teams — exfiltração de token bloqueada:** o `serviceUrl` recebido na Activity
  só é persistido/usado como destino de saída se apontar para um host confiável do
  Bot Framework/Teams (`*.botframework.com`, `smba.trafficmanager.net`, `*.skype.com`)
  via `teams.IsTrustedServiceURL`. Antes, um `serviceUrl` envenenado vazaria o bearer
  AAD do bot para um host arbitrário.
- **Teams — endpoint compartilhado:** documentado o limite de confiança do modelo
  multi-tenant (o JWT do Bot Connector prova só `app_id`, não o tenant AAD); para
  isolamento estrito use o endpoint por canal com app registration distinto.
- **Webhook de saída — assinatura forjável:** entregas com `webhook_secret` vazio
  não são mais enviadas (fail-closed) em vez de emitir HMAC com chave vazia.
- **Webhook de saída — dedup:** o id de entrega passa a ser determinístico
  (`message_id`+tipo), evitando POSTs duplicados ao DeskLenz em redelivery.
- **Webhook de saída — canal removido:** entrega para canal deletado é descartada
  (ack) em vez de inundar a DLQ; só erros transitórios redelivram.
- **Download de mídia inbound (Slack/Teams/Mattermost):** limitado a 64 MiB para
  evitar OOM com anexos hostis/gigantes.
- **Mattermost:** corrigido vazamento de goroutine por reconexão (watcher de
  cancelamento agora encerra com a conexão) e posts só-anexo não viram mais
  mensagem vazia quando não há media store (metadados do anexo são preservados).
- **Facebook/Instagram:** `messaging_type` agora sobreponível por metadata
  (`messaging_type`/`message_tag`), default `RESPONSE` — permite envios fora da
  janela de 24h (UPDATE/MESSAGE_TAG) que antes ficavam travados.
- **Webhook producer:** corrigido off-by-one no backoff de retry (clamp no índice;
  sem panic de índice fora do range para `MaxRetries` > nº de delays).

### Adicionado

#### Entrega outbound unificada
- Subsistema `internal/outbound`: modelo de conteúdo tipado (Text/Template/Media),
  `Sender`/`Factory` por canal, `Resolver` (channelID → Sender, com cache TTL e
  invalidação) e um **worker NATS genérico** (resolve → envia → ack/nak).
- **Senders stateless** (HTTP) para WhatsApp Cloud API, Telegram, SMS (Twilio),
  Facebook Messenger, Instagram DM, RCS e Email.
- **Caminho stateful** (`PluginSender`) para WebChat e WhatsApp não-oficial
  (whatsmeow), entregando pela sessão/conexão viva no mesmo worker.
- **Dead-letter queue** (`LINKTOR_DLQ`): mensagens que esgotam as tentativas em
  qualquer consumer são dead-lettered (não mais loop ou descarte silencioso) e
  ficam retidas 14 dias para inspeção/replay; visível no monitor de fila.
- Rate-limit por canal e classificação de erro permanent/transient (4xx falha
  rápido; 429/5xx → retry/DLQ).
- Assunto de email configurável via metadata (`subject`/`email_subject`).

#### Funcionalidades de produto
- **Campanhas em massa**: entidade + repositório + serviço (modelo de fila:
  enfileira → worker entrega/retry), correlação de status por destinatário,
  sweep de `queued` órfão, e UI (lista, criação, progresso ao vivo, filtro,
  paginação, retry/cancel).
- **RBAC granular**: papéis customizados por tenant (`resource × action`),
  papéis de sistema seedados, cache no Redis, middleware `RequirePermission`,
  e UI com matriz recurso×ação.
- **Atribuição automática** de conversas (manual/round-robin/load-balanced) e
  **SLA + auto-close** via ticker, com UI de Operações.
- **Respostas rápidas** (canned) com atalho `/comando`, placeholders e contador.
- **Trilha de auditoria** via middleware (deriva ação/recurso da rota) +
  registros explícitos nos handlers especializados, com UI read-only filtrável.

#### Conectores de canal Teams / Slack / Mattermost
- **Webhook de saída `linktor-channel-v1`** (`internal/infrastructure/webhook`):
  envelope assinado (HMAC-SHA256, headers `X-Linktor-Signature`/`X-Linktor-Timestamp`,
  tolerância anti-replay 300s) entregue por canal ao consumidor externo (DeskLenz).
  `Dispatcher` consome eventos NATS (`message.received` + `message.{sent,delivered,
  read,failed}`), resolve o endpoint do canal (`channel.WebhookURL` +
  `credentials.webhook_secret`) e entrega via `WebhookProducer` (retry/backoff).
- **Microsoft Teams** (`internal/adapters/teams`): Bot Framework / Bot Connector.
  Inbound via webhook (`POST /webhooks/teams/:channelId`) com validação de JWT do
  Bot Connector (JWKS + issuer/audience); outbound `POST {serviceUrl}/v3/
  conversations/{id}/activities` com bearer AAD (token de app cacheado/renovado).
  Persiste a *conversation reference* (`service_url`) no 1º inbound para
  mensageria proativa. Suporta os dois modelos de propriedade do bot
  (single-tenant e multi-tenant) — distinção por `tenant_id` da Activity.
- **Slack** (`internal/adapters/slack`): Events API (inbound) + Web API (outbound).
  Handshake `url_verification`, verificação `X-Slack-Signature`
  (`v0:timestamp:body`, anti-replay), filtro de eco do próprio bot;
  outbound via `chat.postMessage` (bot token `xoxb-`).
- **Mattermost** (`internal/adapters/mattermost`): self-hosted. Inbound via
  WebSocket persistente (`{base_url}/api/v4/websocket`, evento `posted`, anti-eco
  por `bot_user_id`, reconexão com backoff). `Manager` inicia os listeners no boot
  e reage a connect/disconnect em runtime (via `ChannelLifecycleHooks`), iniciando/
  parando o listener por canal sem reinício; outbound REST `POST /api/v4/posts` com PAT.
- Enum `ChannelType` estendido (`teams=11`, `slack=12`, `mattermost=13`) no proto,
  entidade e `pkg/plugin`; senders registrados no `outboundResolver`.
- **Admin (web/admin)**: tipo `ChannelType` + ícones/labels/descrições (en/pt-BR/es),
  cards na lista de canais e telas de configuração (`teams-config.tsx`,
  `slack-config.tsx`, `mattermost-config.tsx`) com os campos de credencial exatos do
  backend (tudo em `credentials`) + seção opcional de webhook de saída (DeskLenz:
  `webhook_url` top-level + `webhook_secret`); E2E (`e2e/channels.spec.ts`) cobrindo
  criação + envio por canal. Paridade visual nos demais mapas por canal (dashboard,
  tabela de analytics, variantes de badge, opções de identidade de contato).
- **API de canal**: `webhook_url` aceito no create/update (`CreateChannelRequest` +
  `CreateChannelInput`/`UpdateChannelInput`), persistido na coluna `webhook_url`.
- **Mídia inbound re-hospedada**: anexos atrás de URLs autenticadas — Slack
  (`url_private`, baixado com bearer do bot token) e Mattermost (`/api/v4/files/{id}`
  via PAT) — são baixados com autenticação e re-hospedados num *media store*
  (`storage.Client.Upload`) para o consumidor externo (DeskLenz) conseguir buscá-los.
  Opt-in por `MEDIA_UPLOAD_DIR`/`MEDIA_UPLOAD_BASE_URL`; sem store configurado, mantém
  a URL do provedor (best-effort, sem regressão). Ligado no `WebhookHandler` (Slack) e
  no `mattermost.Manager`/listener. Store de mídia agora também suporta **MinIO/S3**
  (preferido quando `MINIO_ENDPOINT` setado; senão dir local; senão desligado).

#### Conectores — endurecimento (contrato + robustez)
- **Auth `X-API-Key` (DeskLenz → Linktor)**: o endpoint de envio
  (`POST /conversations/:id/messages`) e demais rotas protegidas passam a aceitar
  uma chave de API de tenant via header `X-API-Key`, além do JWT Bearer/cookie.
  `APIKeyService.Authenticate` resolve a chave por prefixo público + comparação
  bcrypt em tempo constante (chaves expiradas excluídas no SQL), registra
  `last_used_at` (best effort) e injeta o contexto de tenant. Papel `api` —
  passa nas rotas comuns, mas barrado de rotas admin-only.
- **Webhook de saída durável**: a entrega ao DeskLenz deixou de ser
  fire-and-forget em goroutine e passou pelo **stream durável NATS
  `LINKTOR_WEBHOOKS`**. O `Dispatcher` serializa o envelope e **enfileira** (carregando
  os bytes exatos + `channel_id`); um `DeliveryWorker` consome, **resolve o canal,
  assina com timestamp fresco** (mantém o retry dentro da janela anti-replay de 300s,
  sem o segredo trafegar no stream) e faz 1 tentativa HTTP — NATS cuida de
  retry/backoff e DLQ. Crash entre evento e entrega não perde mais o webhook.
- **Teams multi-tenant (1 app Azure → N clientes)**: novo endpoint compartilhado
  `POST /webhooks/teams` (sem `channelId`). Resolve o canal pela audiência do token
  (app id, lida sem verificar) + `tenant_id` AAD da Activity (`MatchSharedChannel`:
  match exato de org vence; fallback p/ canal multi-tenant), e **só então valida o
  JWT (JWKS)** contra o `app_id` do canal resolvido. Novo
  `ChannelRepository.FindAllByType` (cross-tenant, credenciais descriptografadas).
- **Mídia inbound do Teams re-hospedada**: anexos do Bot Connector (atrás de URL com
  bearer) são baixados com o token AAD e re-hospedados no media store
  (`teams.Client.DownloadAttachment`), com fallback para a URL do provedor.
- **Mattermost — validação do handshake WebSocket**: a resposta ao
  `authentication_challenge` passa a ser validada (status `seq_reply`); PAT inválido
  retorna erro explícito (backoff/log) em vez de aguardar posts em silêncio, e posts
  só são processados após o handshake autenticado.
- **Mattermost — auto-detecção de `bot_user_id`**: como o anti-eco depende
  inteiramente do `bot_user_id`, se ele não for configurado o listener resolve o id
  do próprio bot via `/api/v4/users/me` no connect (best effort), evitando que o bot
  reprocesse os próprios posts (loop de eco).
- **Edição de canal — prefill de campos não-secretos**: a resposta de
  `GET/List /channels` passa a expor os campos **não-secretos** das credenciais
  (whitelist por tipo — ex.: Teams `app_id`/`tenant_id`/`service_url`, Slack `app_id`/
  `bot_user_id`, Mattermost `base_url`/`bot_user_id`) dentro de `config`, para o
  formulário de edição preencher. Segredos (`*_token`, `*_password`, `signing_secret`,
  `webhook_secret`) continuam `json:"-"` e nunca são retornados (cópia defensiva, sem
  mutar a entidade).
- **Edição de canal — merge de credenciais**: `ChannelService.Update` passou de
  *replace* para *merge* nas credenciais — um campo de segredo em branco na edição
  (não redigitado) **preserva** o valor armazenado em vez de apagá-lo. Valores não
  vazios sobrescrevem; chaves novas são adicionadas.
- **Upload nativo de mídia outbound**: Slack (fluxo external upload —
  `files.getUploadURLExternal` → POST bytes → `files.completeUploadExternal`) e
  Mattermost (`POST /api/v4/files` multipart → post com `file_ids`) passam a enviar
  mídia como **arquivo nativo** (caption como comentário/corpo) em vez de link. A
  mídia (hospedada no Linktor) é baixada via `outbound.FetchMedia` (cap de 64 MiB);
  qualquer falha faz **fallback para o link** (entrega nunca é perdida).
- **Test connection (ao vivo) dos 3 canais**: endpoints `POST /channels/test-{teams,
  slack,mattermost}` validam as credenciais contra o provedor de verdade — Teams
  (token AAD client-credentials), Slack (`auth.test`), Mattermost (`/api/v4/users/me`)
  — com timeout de 10s, além da validação de forma dos campos obrigatórios. Botão
  "Testar conexão" nas 3 telas de configuração do admin.

#### Segurança
- **Criptografia de credenciais em repouso** (AES-256-GCM, prefixo `enc:v1:`,
  retrocompatível com texto puro), com validação obrigatória em release.
- **Rotação de chave sem downtime**: chave primária + `crypto.previous_keys`
  (decrypt com fallback) e endpoint `POST /api/v1/channels/reencrypt`.

### Alterado
- `ChannelService.Delete` carrega o canal para o hook `OnDeleted` (invalidação
  de cache do sender), preservando a idempotência do delete.
- Email: config building extraído em `ConfigFromMap`, compartilhado pelo adapter
  e pelo novo sender.

### Testes
- Mocks dos novos repositórios em `pkg/testutil` e testes unitários para
  criptografia (round-trip + rotação), RBAC, tradução/resolver de outbound,
  classificação de erro, plugin sender, e os serviços de campanha, atribuição,
  SLA, papéis e canned.
- Conectores: golden do envelope `linktor-channel-v1` (inbound/status + assinatura
  HMAC), e por canal — Teams (build de Activity, classificação de erro, conversation
  reference), Slack (assinatura `v0`, anti-eco, render), Mattermost (URL WS, parse de
  post, frame de auth).

### Documentação
- README: seções de funcionalidades 9–15, diagramas/mockups SVG e config de
  `crypto`. Novo `CHANGELOG.md`.
