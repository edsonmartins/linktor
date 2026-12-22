# Spec — Inferência de IA multimodal: múltiplos anexos na API de IA (Chat Completions e Responses)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/17
Feature: `ai-multimodal-attachments` · Branch: `feat/ai-multimodal-attachments`

Origem: decomposição da issue #9 (sub-spec 3 — inferência de IA multimodal). O núcleo de múltiplos
anexos (sub-spec 1) foi entregue no PR #14. A consolidação de grupos de mídia inbound (sub-spec 2)
não é tratada aqui.

**Dependência:** feature `bot-custom-api-style` (issue #16), em andamento na branch
`feat/bot-custom-api-style`, que fornece:

- `BotConfig.custom_api_style` (`"chat_completions"` | `"responses"`) e
  `BotConfig.EffectiveCustomAPIStyle()`;
- `openai.Client.CreateResponse` (`POST {baseURL}/responses`) e `custombody.ResponsesResponse`;
- roteamento de `openai.Provider.Complete` para `/chat/completions` ou `/responses` conforme o
  estilo, e `buildCustomAIProvider` propagando o estilo do bot.

Esta spec consome esse contrato; onde a issue #16 ainda não estiver mergeada, o plano deve
aguardar seu merge em `main` e rebasear sobre o SHA verificado de `origin/main`, sem stubs. Base observada antes da #16: `main` (`c7801ed`). Go 1.26 (`go.mod`).

## Contexto

A issue #17 pede que o Linktor encaminhe mensagens com múltiplos anexos de diferentes tipos
(imagens, vídeos, áudios e documentos) ao endpoint de inferência do modelo de IA e processe
respostas contendo múltiplos anexos. A interface de acesso à inferência multimodal deve suportar
os dois tipos de API: **Chat Completions** (`POST {baseURL}/chat/completions`) e **Responses**
(`POST {baseURL}/responses`).

Decisões de escopo do dono da issue:

- **Somente o provedor `custom`** (o bot com `Provider == "custom"`, que usa o adapter OpenAI com
  endpoint próprio). Os dois estilos são selecionados por `custom_api_style` (issue #16).
- Provedores não-custom (OpenAI nativo, Anthropic, Ollama, OpenRouter, OpenCode) não encaminham
  anexos nesta entrega: registram aviso estruturado e seguem com texto.
- Só a **mensagem atual** leva anexos; o histórico da conversa continua apenas texto.
- Anexos não suportados no estilo/API, inacessíveis ou acima do teto **degradam com aviso
  visível**, sem descarte silencioso.
- Rejeição HTTP 4xx do endpoint quando havia partes de anexo faz um **único retry texto-only**
  com aviso/notas.
- A resposta da IA extrai **toda parte multimídia** (imagem, áudio, vídeo, PDF/arquivo/URL) por
  MIME, nos dois estilos, e entrega os anexos pelo pipeline outbound multi-anexo existente;
  anexo incompatível com o canal é descartado individualmente com log e aviso visível ao contato.

## Estado atual do código (base: `main` = `c7801ed`, com issue #16 aplicada)

- **Contrato de IA** (`internal/application/service/ai_provider.go`):
  `Message{Role, Content string}` e `CompletionRequest{Messages, Model, MaxTokens, Temperature,
  SystemPrompt, Tools, ToolChoice, ConversationID}` são só texto. `CompletionResponse` tem
  `Content`, tokens, `FinishReason`, `ToolCalls`; não tem anexos.
- **Adapter OpenAI** (`internal/adapters/ai/openai/`):
  - `ChatCompletionRequest.Messages []ChatMessage` e `ChatMessage.Content string`; respostas
    desserializam `choices[].message.content` como string.
  - `Provider.Complete` monta `messages` texto-only e chama `CreateChatCompletion`; com a issue
    #16, `responses` chama `CreateResponse` com `ResponsesRequest.Input []ChatMessage`.
  - `custombody.ResponsesResponse` desserializa `output[]` apenas com `content[].text`
    (`ValidateResponses` exige `output_text`).
  - `Client.postCustomWithScan` devolve erro genérico `"API error (%d)"` sem tipo/status
    estruturado.
  - O adapter OpenAI é usado tanto pelo provedor `openai` nativo (`CustomEndpoint == false`)
    quanto pelo `custom` (`CustomEndpoint == true`), via `buildCustomAIProvider`
    (`cmd/server/main.go`).
- **Outros provedores** (`anthropic`, `ollama`, `openrouter`, `opencode`): `Complete` texto-only.
- **Geração de resposta** (`internal/application/usecase/generate_ai_response.go`):
  `GenerateAIResponseInput{MessageID, ConversationID, TenantID, ChannelID, Content, Bot}`;
  monta o prompt via `ConversationContextService.BuildMessagesForAI(ctx, conversationID,
  systemPrompt, input.Content, contextSize)` — só texto. Não consulta `MessageRepository`, não
  tem storage de mídia. `GenerateAIResponseOutput` tem `Response`, `Confidence`, `TokensUsed`,
  `LatencyMs`, `Model`, `ShouldEscalate`, `EscalateReason`, `QuickReplies`, `FlowID`,
  `FlowEnded`; sem anexos.
- **Disparo do bot** (`cmd/server/main.go`): `maybeTriggerBot` publica
  `nats.BotResponseRequest` com `Content: out.Message.Content` (os anexos existem em
  `out.Message.Attachments`, mas não são repassados). O callback de `SubscribeBotResponse`
  chama `generateAIResponseUC.Execute` e, se `result.Response != "" && !result.ShouldEscalate`,
  chama `sendMessageUC.Execute` com `ContentType: text` e `Content: result.Response` — sem
  anexos.
- **Persistência de anexos**: core entregue no PR #14 —
  `MessageAttachment` tem `ID, MessageID, Type, Filename, MimeType, SizeBytes, URL,
  ThumbnailURL, Metadata, Position, Delivery*`; `MessageRepository.FindAttachmentsByMessage`
  devolve em ordem `position, created_at, id`; `FindByID` também carrega anexos.
- **Mídia e storage**: `outbound.FetchMedia` (`internal/outbound/fetch.go`) baixa mídia
  limitada a 64 MiB (usado por senders mattermost/email/slack). `AttachmentHandler.Upload`
  grava no `storagelib.Client` (`Upload(ctx, key, data, contentType)`) em
  `attachments/<tenantID>/<uuid><ext>`.
- **Canal/capabilities**: `plugin.DeliveryCapabilitiesFor(channelType)` e
  `plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{Type, MimeType,
  Filename, SizeBytes, URL, BodyBytes})` validam tipo/MIME/tamanho; `plugin.ChannelDisplayName`
  devolve o nome de exibição do canal. `SendMessageUseCase.Execute` já valida
  `input.Attachments` contra a capability e publica o outbound multi-anexo (entrega adaptativa
  do core).
- **Caminho legado**: `BotServiceImpl.processAIMessage` (`internal/application/service/bot.go`)
  chama `BuildMessagesForAI` e `provider.Complete` só com texto.

## Decisões

1. **Escopo**: somente bots `Provider == "custom"`, nos estilos `chat_completions` e `responses`
   da issue #16. Demais provedores: anexos não são encaminhados; log estruturado de aviso e
   inferência segue texto-only.
2. **Contrato canônico aditivo em `service`**: novo `MediaAttachment`; `Message.Attachments` e
   `CompletionResponse.Attachments`. Campos novos com `omitempty`; mensagens sem anexos
   produzem payloads byte a byte iguais aos atuais nos dois estilos.
3. **Tradução no adapter custom**: `openai.Provider` (somente quando `CustomEndpoint == true`)
   traduz `MediaAttachment` para partes de `content` (Chat Completions) ou itens de `input`
   (Responses), e extrai mídia das respostas dos dois estilos para
   `CompletionResponse.Attachments`.
4. **Conteúdo**: envia URL quando a API aceita URL; obtém por download + base64 apenas quando a
   API exige inline, usando helper de fetch compartilhado (extraído de `outbound.FetchMedia`).
   Tetos: 64 MiB binários por arquivo e agregados por direção; 50 MiB para `audio_url` em Responses; 88 MiB de corpo JSON agregado em cada direção, só nas completions de conversa custom (seção 2.5). Partes por URL (imagem nos dois estilos e documento no Responses) também aplicam o teto ao `SizeBytes` conhecido; com tamanho desconhecido (0/ausente) a URL é enviada e o provedor decide — rejeição 4xx entra no retry texto-only com nota por parte removida.
5. **Degradação visível (entrada)**: anexo com tipo/MIME não suportado no estilo, URL
   ausente/inválida, falha de download ou excesso de tamanho não é enviado; gera nota textual no
   prompt e log estruturado. Nunca descarta em silêncio.
6. **Retry texto-only**: se pelo menos uma parte de anexo foi enviada e o endpoint custom
   responde HTTP 4xx, o provider refaz uma única vez sem partes de anexo, preservando as notas anteriores e acrescentando uma por parte removida após o 4xx, com log estruturado. Se o retry também falhar, o erro segue o fallback/escalonamento
   existente do bot. Transporte/5xx não faz retry; 4xx sem anexos não faz retry.
7. **Extração de resposta**: nos dois estilos, extrai por MIME toda parte multimídia de campos de
   mídia conhecidos (imagem, áudio, vídeo, documento/arquivo/URL), em ordem, sem transformar
   citações/anotações em anexos. `ValidateResponses` aceita resposta válida só com mídia. Validador e extrator usam a mesma regra de validade: bytes inline exigem MIME concreto detectável por `mimetype.Detect`; itens inválidos são descartados individualmente (com motivo), sem invalidar os válidos, e campos alternativos da mesma parte são tentados até um válido. No Chat a decodificação é por item do array; `video_url` é lido no Responses.
8. **Entrega de saída e ciclo de vida**: anexos gerados são validados (MIME detectado/por bytes e política de conteúdo ativo, filename sanitizado) e persistidos em `attachments/<tenantID>/ai/...` somente quando o resultado não escala; resultado escalado (descartado pelo callback NATS) não grava objetos em nenhum fluxo. Incompatível (tipo/MIME/tamanho/corpo) é descartado individualmente, com log estruturado e nota visível; objeto já gravado que precise ser descartado é removido. Anexos válidos seguem pelo pipeline outbound multi-anexo existente (NATS) ou são devolvidos assinados ao chamador por `POST /ai/generate` (que os persiste e os registra na auditoria; a auditoria registra também os metadados/URLs duráveis dos anexos de saída persistidos, sem `Data`).
9. **Somente mensagem atual**: `GenerateAIResponseUseCase` carrega anexos apenas da mensagem que
   disparou a inferência; o histórico continua texto.
10. **Segurança**: erro HTTP do client custom leva apenas status tipado (sem corpo/credencial);
    URL externa devolvida pela IA é buscada com a política de egresso da IA (mesmo `AllowLocal`
    da feature custom) e teto 64 MiB; logs nunca incluem credenciais nem bytes binários. O `filename` vindo do provedor é metadado não confiável: controla CR/LF e demais controles, aspas, `;` e separadores de path substitutos por `_` (fallback `<tipo>-<n>.<ext>`) antes de persistir e encaminhar, e o nome sanitizado é o que chega aos cabeçalhos MIME dos senders. O parse de data URL não aloca proporcionalmente ao número de separadores e verifica o teto antes de decodificar. Só `bot.response` usa workers concorrentes. Cada worker livre busca uma mensagem; o excedente permanece no JetStream. Na mesma inscrição, respostas da mesma conversa e tenant são serializadas para todos os provedores. Análise e escalonamento mantêm o processamento serial. A espera pela conversa conta no prazo cancelável de 50 s desde a entrega (`AckWait` de 60 s).

## Escopo

### 1. Contrato canônico (`internal/application/service/ai_provider.go`)

```go
// MediaAttachment descreve um anexo de entrada ou saída da inferência.
// Data é usado apenas na saída (bytes inline do provedor); entrada usa URL.
type MediaAttachment struct {
    ID        string // ID persistido do anexo de entrada
    Type      string // image | video | audio | document
    MimeType  string
    Filename  string
    URL       string
    Data      []byte `json:"-"`
    SizeBytes int64
}

type Message struct {
    Role        string            `json:"role"`
    Content     string            `json:"content"`
    Attachments []MediaAttachment `json:"attachments,omitempty"`
}
```

- `CompletionResponse` ganha `Attachments []MediaAttachment \`json:"attachments,omitempty"\``.
- `CompletionRequest.MessageID` é interno (`json:"-"`) e correlaciona logs do adapter ao evento da mensagem. `CompletionResponse.AttachmentIssues` (não serializado) transporta índice/motivo de descartes estruturais para o use case.
- Sem anexos, `Message.Attachments` fica nil/vazio e o JSON não inclui o campo.
- O tipo canônico é derivado do MIME/`Type` do anexo: `image/*` → `image`, `audio/*` →
  `audio`, `video/*` → `video`, demais → `document`. Tipos já canônicos são preservados.
- O `Data` de saída não é serializado (`json:"-"`) e não entra no `promptData` da auditoria; o
  `promptData` de `saveAIResponse` registra apenas metadados/URLs dos anexos de entrada.

### 2. Adapter OpenAI — provedor custom

Aplicar somente quando o provider for custom (`customEndpoint == true`). Para o provedor
`openai` nativo, `Message.Attachments` não é mapeado (texto-only; o aviso de não encaminhamento
fica no use case).

#### 2.1 Tipos de request/response

- Não alterar `ChatMessage`, `ChatCompletionRequest`, `ChatCompletionResponse` nem `ResponsesRequest` legados. Request e decoder multimodais são privados de `internal/adapters/ai/openai/multimodal.go`, roteados exclusivamente para custom.
- Sem anexos, os tipos privados emitem os mesmos campos e bytes da #16 (`content` como string). Com mídia, o `content` da mensagem passa a array no estilo aplicável.
- Em **toda** completion custom, inclusive com entrada texto-only, o decoder Chat aceita `content` string/array, `message.audio` e `message.images`; Responses lê `output[]`, partes tipadas e `image_generation_call` concluído. Nativos não mudam.

#### 2.2 Montagem da mensagem atual (entrada)

Partes enviadas quando a mensagem atual tem `Attachments`; se não tiver, payload atual
inalterado.

**Chat Completions** — `messages[user].content` vira array:

| Anexo | Parte | Conteúdo |
|---|---|---|
| texto | `{type:"text", text:"<conteúdo + notas>"}` | presente se houver texto ou notas |
| image | `{type:"image_url", image_url:{url:"<URL>"}}` | URL http(s) do anexo |
| audio | `{type:"input_audio", input_audio:{data:"<base64>", format:"wav"\|"mp3"}}` | download (`FetchMedia`), MIME `audio/wav`, `audio/x-wav`, `audio/mpeg`, `audio/mp3` |
| document | `{type:"file", file:{file_data:"data:application/pdf;base64,<...>", filename:"<nome>"}}` | somente `application/pdf`; download |
| video | não enviado | degrada com nota |

- Somente `wav` e `mp3` são aceitos em `input_audio` no Chat; outros MIMEs de áudio degradam.
- Somente PDF é aceito em `file` no Chat Completions; outros documentos degradam.

**Responses** — `input[].content` vira array:

| Anexo | Parte | Conteúdo |
|---|---|---|
| texto | `{type:"input_text", text:"<conteúdo + notas>"}` | presente se houver texto ou notas |
| image | `{type:"input_image", image_url:"<URL>"}` | URL http(s) do anexo |
| audio | `{type:"input_audio", audio_url:"data:<mime>;base64,<...>", format:{type:"<mime>"}}` | download; MIME `audio/wav`, `audio/mpeg`, `audio/mp4`, `audio/webm`, `audio/ogg`; data URL ≤ 50 MiB |
| document | `{type:"input_file", file_url:"<URL>", filename:"<nome>"}` | URL http(s) do anexo |
| video | não enviado (exige Files API/`input_video_reference`) | degrada com nota |

**Regras comuns:**

- Ordem: parte de texto primeiro (quando existir texto ou nota), depois as partes de anexo na
  ordem persistida (`position` / ordem recebida em `Message.Attachments`).
- Composição das notas: texto da mensagem e cada nota de degradação são unidos por `\n`
  (ignorando texto vazio). Sem texto e com todas as notas, a parte de texto contém apenas as
  notas. Exemplo de nota:
  `[anexo não suportado pela API: video/foto.mp4 (video/mp4)]`.
  Motivos usados na nota: MIME/tipo não suportado, URL ausente/inválida, falha ao obter o
  arquivo, tamanho acima do limite.
- Download: helper compartilhado com teto 64 MiB por arquivo; para `audio_url` em Responses,
  rejeita se o data URL ultrapassar 50 MiB. O tamanho declarado pode ser checado antes do
  download; o teto efetivo é reaplicado sobre os bytes baixados. Corpo vazio não vira anexo nem conta para retry; valida-se a URL efetivamente enviada, sem credenciais embutidas.
- Partes por URL: imagem no Chat e no Responses e documento (`input_file`) por URL no Responses
  degradam com motivo de tamanho quando `SizeBytes` conhecido excede 64 MiB, sem baixar para
  medir. Tamanho desconhecido (0/ausente) é enviado por URL; o provedor decide e uma rejeição
  4xx dispara o retry texto-only único com nota por parte removida.
- Cada degradação emite log estruturado `ai_attachment_degraded` com `message_id` (quando
  informado no contrato), `conversation_id`, `attachment_id`, `type` e `reason`; nunca URL nem MIME declarado não higienizado.
- Se todos os anexos forem degradados e não houver texto, a chamada ainda envia a mensagem com
  as notas como conteúdo (o modelo não recebe mensagem vazia).

#### 2.3 Retry texto-only

- O client custom expõe o status HTTP em erro tipado (`errors.As`), sem corpo nem credencial
  (mantendo a sanitização atual). `postCustom`/`postCustomWithScan` retornam esse erro para
  status ≠ 200.
- No `openai.Provider.Complete` (custom): se haviam partes de anexo no request e a chamada
  falhou com erro de status HTTP 4xx, refaz **uma vez** o request com o mesmo modelo/texto e sem
  partes de anexo, preservando histórico e notas anteriores e gerando uma nota para cada parte retirada por rejeição do provedor. Entrada só de mídia válida não vira mensagem vazia.
- O retry emite log estruturado `ai_multimodal_retry_text_only` (status, quantidade de anexos,
  `message_id`/`conversation_id` quando disponíveis).
- Se o retry falhar, retorna erro para o fluxo atual de fallback/escalonamento do bot. Não há
  retry para erro de transporte, 5xx, nem 4xx quando não havia partes de anexo. Erro de validação
  de resposta em HTTP 200 (`ValidateResponses`) não dispara retry.

#### 2.4 Extração de resposta

Preserva a ordem de aparição; múltiplos anexos de tipos diferentes são suportados. Cada item
vira `MediaAttachment` com `Type`, `MimeType`, `Filename`, `URL` ou `Data`, `SizeBytes`.

**Chat Completions (`choices[0].message`):**

- `content` string: comportamento atual (texto).
- `content` array: cada item é decodificado isoladamente (um campo com tipo JSON incorreto
  descarta só aquele item, com motivo `invalid_part`; os demais continuam válidos). Partes
  `text` compõem `CompletionResponse.Content`; partes de mídia:
  - `image_url` → imagem (URL http(s) ou data URL; alternativas `image_url`/`url` e
    inline/URL são tentadas até uma válida);
  - `audio` / `input_audio` / `output_audio` → áudio (`data` base64 + formato/MIME);
  - `file` / `input_file` / `output_file` → documento (`file_data`, `file_url`/`url`,
    `filename`; alternativas tentadas em ordem);
  - `video` / `video_url` / `output_video` → vídeo (`url`/`data` quando presentes);
  - parte genérica com `mime_type`/`url` → classificada pelo MIME.
- `message.audio` (`data` base64) → áudio.
- `message.images` (`image_url`/URL) → imagem.
- Bytes inline só são válidos com MIME concreto detectável (`mimetype.Detect` diferente de
  genérico/desconhecido); a mesma decisão (`media.ResolveInlineMIME`) é usada pelo extrator
  Chat e pelo validador/extrator Responses. Item sem MIME detectável é descartado com motivo
  `undetectable_mime`; parte sem bytes/URL decodificáveis com `invalid_media`. Um primeiro
  campo/URL inválido nunca encobre uma alternativa válida na mesma parte.

**Responses (`output[]`):**

- `output_text` → texto conforme #16; partes de mídia conhecidas
  (`output_image`, `image_url`, `input_image`, `input_file`, `output_file`, áudio/vídeo) em `output[].content[]` →
  anexos pelo MIME. `video_url` lê o campo `video_url` (string ou objeto `{"url":...}`) além de `url`/`data` alternativos.
- Item `type == "image_generation_call"`: apenas `status == "completed"` com `result` base64
  não vazio → imagem; MIME por magic bytes; filename `image-<n>.<ext>`.
- Itens/partes de mídia são lidos somente de campos de mídia conhecidos. Citações/anotações
  (`annotations[].url`, `file_citation`, `url_citation`, etc.) **não** viram anexos.
- Itens de `output[].content[]` são decodificados isoladamente: parte de mídia com campo de tipo
  JSON incorreto é descartada apenas a si, sem derrubar texto e mídia válidos; `output_text`
  mantém a validação estrita da #16 (inclusive erro de tipo em `text`).
- Decodificar mídia separadamente por item de `output[]` e `content[]` em Responses e de `message.content`, `message.audio` e `message.images` em Chat. Tipo errado em `image_generation_call.status`, em áudio ou em imagem preserva o texto e as demais mídias válidas. `output_text.text` continua exigindo string.
- Mídia malformada (base64 inválido/vazio, sem MIME detectável) é descartada com log
  `ai_output_attachment_skipped`, inclusive quando não sobra texto nem mídia válida e a resposta
  inteira é rejeitada (o descarte é logado antes do retorno de erro). Se não sobrar texto nem
  mídia válida, a resposta é tratada como inválida (`ErrInvalidResponse`).

**Validação e extração:** `ValidateResponses` delega a `ValidateResponsesAndMedia`; o adapter usa o resultado da mesma chamada, sem segunda decodificação. Uma alternativa inválida não encobre outra válida na mesma parte. Mantêm-se `failed`/`error`, rejeição de `text` ausente/null, suporte a `incomplete` válido e scan de credencial. Texto explicitamente vazio em Responses mantém Semântica #16; Chat sem texto nem mídia utilizável retorna erro. Descartes por item acompanham `CompletionResponse` para nota e log na composição; annotations nunca produzem mídia.

**MIME:** MIME declarado/data URL é metadado; o MIME efetivo é verificado com `mimetype.Detect` antes de upload. `Data` contém bytes inline e `URL` referências; `SizeBytes = len(Data)` quando há bytes.

#### 2.5 Orçamentos

- Somente `Provider.Complete` custom (Chat e Responses) eleva o teto a **88 MiB** por corpo JSON inteiro, request e response, inclusive quando a entrada é texto-only: a saída pode conter mídia. Embeddings/probes e demais usos do helper custom mantêm 4 MiB; OpenRouter mantém 8 MiB e OpenAI nativo mantém `io.ReadAll`.
- Máximo de **64 MiB** binários por mídia e agregado inline por direção (e agregado preparado para saída); o áudio Responses respeita também **50 MiB** de data URL. Conferir o tamanho codificado/base64 (incluindo padding) antes de alocar para decode. O parser de data URL lê os metadados por busca direta (primeiro `,`, sufixo `;base64`, primeiro `;`), sem `strings.Split` nem alocação proporcional ao número de separadores. Um único `Provider.Complete` custom concorre por processo, com espera cancelável; o use case também serializa preparação/storage e o scanner limita a completion a 32.768 tokens JSON. 64 MiB codificam em 89.478.488 bytes, deixando ~2,66 MiB de envelope; provisionar pelo menos 512 MiB de heap transitório para cópias/scans e medir em staging. Não é garantia de RSS.
- Geração custom: até 45 s para slot, downloads, inferência e uploads. Sob o contexto da chamada (máximo 50 s), reservar `min(5 s, tempo restante/2)`. Todas as exclusões compartilham até 3 s e terminam antes dos 2/5 finais da reserva. A auditoria dos anexos sobreviventes tem prioridade na finalização; preservar o último quinto para envio. Derivar os prazos do pai, respeitando cancelamento mesmo após expirar a geração. Liberar os slots em toda saída. Falha de auditoria gera `ai_response_audit_failed` sanitizado; o callback propaga erro de envio.

### 3. Helper compartilhado de mídia

- Extrair `FetchMedia` de `internal/outbound/fetch.go` para um pacote comum (ex.:
  `internal/media`), preservando contrato atual (`FetchMedia(ctx, mediaURL, fallbackName)
  ([]byte, string, error)`, teto 64 MiB, derivação de filename) e atualizar os chamadores
  (`outbound`, senders mattermost/email/slack).
- Adicionar ao helper, no mesmo pacote, uma variante com política de egresso
  (`egress.Policy{AllowLocal: ...}`) para download de URL externa devolvida pela IA; usada pelo
  use case na saída. O `AllowLocal` é o mesmo da feature de IA custom
  (`LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS`).
- Teto de download/base64 continua 64 MiB; para `audio_url` do Responses o teto específico é
  50 MiB.
- Mesmo pacote concentra: `SafeFilename` (sanitiza filename não confiável), classificação MIME
  (`NormalizeMIME`, `ExtensionForMIME`, `DetectMIME`, `ResolveInlineMIME`, `TypeForMIME`,
  `CanonicalType`, `ValidateOutputMedia`) e decode/parse de data URL sem alocação proporcional
  (`FitsBase64`, `DecodeBase64`, `ParseBase64DataURL`).

### 4. Orquestração no `GenerateAIResponseUseCase`

- Construtor existente preservado. `SetMultimodalDeps` exige `repository.MessageRepository`; servidor falha ao configurar sem repositório e use case custom com `MessageID` falha se o setter não tiver sido aplicado. Storage e signer são opcionais com o comportamento explícito abaixo.
- `GenerateAIResponseInput` mantém os campos atuais.
- Execução:
   1. Resolve e verifica tenant, canal, conversa e bot como hoje.
   2. Com `MessageID`, `FindByID` traz anexos em ordem; exigir `message.ConversationID == conversation.ID`. `MESSAGE_NOT_FOUND`/nil e vínculo inválido são distintos de erro operacional (log estruturado e erro). Não carregar anexos históricos. Antes de assinar, validar origem (origem pública configurada ou path relativo local), chave e escopo `attachments/<tenantID>/...` ou `inbound/<tipo>/<canal da conversa>/...`, usando `MediaKeyFromURL`. Referência externa ou fora do escopo é degradada, sem assinatura/encaminhamento. Converter a URL local `/uploads/media/` para o proxy usando a mesma chave.
   3. Monta `messages` com `BuildMessagesForAI` como hoje. Se o bot é `custom` e há anexos,
     atribui `Attachments` à última mensagem do slice (a mensagem atual do usuário — última
     mensagem construída por `BuildMessagesForAI`); sem anexos, nada muda.
  4. Se o bot **não** é `custom` e há anexos: emite log estruturado
     `ai_attachment_not_forwarded_non_custom` (provider, message_id, conversation_id, quantidade)
     e segue sem anexos no prompt.
  5. Chama `provider.Complete`; o adapter custom faz o mapeamento/extração/retry descritos nas
     seções 2.2–2.4.
  6. Processa `completion.Attachments` (seção 4.1) e compõe o texto final
     (`output.Response = completion.Content + notas de anexos incompatíveis`).
  7. `GenerateAIResponseOutput` ganha `Attachments []*AttachmentInput \`json:"attachments,omitempty"\``;
     `usecase.AttachmentInput` ganha tags JSON (`type`, `url`, `filename`, `mime_type`,
     `size_bytes`, `thumbnail_url`). No `POST /ai/generate` a resposta JSON passa a expor esses
     anexos assinados (cópia de `HTTPOutput`).
  8. `saveAIResponse` continua salvando `messages` no `promptData`; os anexos de entrada ficam
     em `messages[].attachments` (metadados/URLs duráveis canônicas sem assinatura/query e sem
     `Data`) e os anexos de saída persistidos ficam registrados em
     `promptData["output_attachments"]` (type, url durável, filename, mime_type, size_bytes;
     sem bytes). `MediaSigner` só assina cópias (requisição à IA, projeção HTTP e worker
     outbound); a auditoria guarda a URL durável canônica.
  9. `publishResponseEvent` mantém o payload atual; a entrega dos anexos ao contato ocorre pela
     mensagem outbound persistida (item 5).
  10. Se `ShouldEscalate` for verdadeiro após a inferência, nenhum anexo de saída é baixado,
     validado, persistido ou referenciado (resultado é descartado pelo callback NATS). No
     fluxo HTTP o resultado não escalado persiste os anexos para que a URL devolvida assine um
     objeto existente; a auditoria registra a referência durável. Uma falha de upload/validação
     tardia remove objetos já gravados (limpeza com contexto limitado derivado do contexto pai da
     chamada, nunca do contexto de geração já expirado).

#### 4.1 Processamento dos anexos de saída

Para cada `MediaAttachment` retornado pelo provider, em ordem:

1. Resolver bytes: usar `Data` quando presente; se só houver `URL`, baixar com a variante de
   egresso da IA (teto 64 MiB). Falha de download/URL inválida → anexo descartado, log
   `ai_output_attachment_skipped` (motivo).
2. Antes de upload, verificar tamanho por item/agregado e `mimetype.Detect` contra MIME declarado (ausente/octeto genérico usa o detectado) via política única `media.ValidateOutputMedia`: PNG, JPEG, GIF, WebP; WAV, MP3, MP4/OGG/WebM de áudio; MP4/WebM/QuickTime de vídeo; texto puro. Rejeitar tipos ativos (incluindo HTML, SVG e PDF), formatos desconhecidos/incompatíveis e bytes sem MIME detectável, sem persistir. O `filename` do provedor é sanitizado (`media.SafeFilename`: controles CR/LF e C0/C1, aspas, `;` e separadores `/` `\` substituídos; fallback `<tipo>-<n>.<ext>` do MIME efetivo) antes de persistir, auditar e encaminhar ao outbound; o sender de email sanitiza novamente nomes derivados de fallback/URL antes de montar cabeçalhos MIME.
3. Validar primeiro contra `plugin.DeliveryCapabilitiesFor` / `plugin.ValidateAttachment`. Validar `BodyBytes: plugin.DeliveryBodyBytes(...)` do texto final (incluindo notas) no primeiro restante, repetindo se ele for removido. Sem upload para mídia rejeitada por essa pré-validação.
4. Enviar somente candidatos aprovados ao storage em `attachments/<tenantID>/ai/<uuid><ext>`, mantendo URL durável canônica de proxy mesmo para `LocalClient`. Storage nil ou falha de upload descartam com nota. Se uma falha tardia acrescentar nota e mudar o orçamento, revalidar o primeiro restante e limpar objetos já gravados que precisem ser descartados; log de falha de limpeza. `SendMessageUseCase` e o evento outbound recebem URL durável; o worker já aplica `MediaSigner` na entrega.
5. Nota ao contato por anexo rejeitado/descartado, acrescentada ao texto final da resposta:
   `[Anexo "<filename>" não enviado: <motivo> no canal <ChannelDisplayName>.]`.
   Se não houver texto do modelo, o texto final são as notas (a mensagem ainda é enviada como
   texto).
6. Anexos válidos compõem `GenerateAIResponseOutput.Attachments` e seguem no pipeline outbound
   multi-anexo existente (planejador adaptativo do core decide envio conjunto/agrupado/individual
   e aplica os limites do canal).

### 5. Wiring da entrega e HTTP

- `cmd/server/main.go`:
  - validar `SetMultimodalDeps(messageRepo, mediaStore, mediaSigner, aiEgressPolicy, mediaPublicBaseURL())` antes do consumo;
  - `buildCustomAIProvider` passa `CustomAPIStyle: bot.Config.EffectiveCustomAPIStyle()` ao
    provider OpenAI (conforme issue #16);
  - no callback de `SubscribeBotResponse`: permitir envio quando
    `result.Response != "" || len(result.Attachments) > 0` (hoje só testa `result.Response != ""`)
    e mapear `result.Attachments` para `sendMessageUC.Execute` (`SendMessageInput.Attachments`).
    `ContentType`: `entity.ContentTypeText` quando houver texto; se só houver anexos, o tipo do
    primeiro anexo válido. `Metadata` atual (`ai_model`, `ai_confidence`) preservado.
  - o callback (`botResponseCallback`, compartilhado com a integração) aplica
    `context.WithTimeout` total de 50 s (< `AckWait` 60 s) cobrindo geração, downloads, uploads,
    limpeza e `sendMessageUC.Execute`; resultado escalado/vazio não é enviado.
- `internal/api/handlers/ai.go`: `POST /ai/generate` usa o mesmo use case; o output passa a
  incluir cópias de `attachments` assinadas para leitura via `HTTPOutput` (formato da seção 4). Nenhuma mudança no request: `content` não vazio é obrigatório. Entrada só com anexos é suportada pelo callback NATS, que não usa esse binding HTTP. No fluxo HTTP os anexos não escalados são persistidos (a URL assinada precisa apontar para objeto existente) e a auditoria registra `output_attachments`; resultado escalado não persiste anexos.
- `BotServiceImpl.processAIMessage` (`internal/application/service/bot.go`, caminho legado):
  usar as mesmas regras de titularidade/origem e assinatura em `CompletionRequest` com `message.Attachments` para o
  provider custom, mantendo texto-only para os demais.
- `SendMessageUseCase`, `plugin` e o planejador outbound não mudam (reutilizados como estão).

### 6. Observabilidade

Logs estruturados (`pkg/logger`) sem credenciais nem conteúdo binário:

- `ai_attachment_degraded` — anexo de entrada não enviado (tipo/MIME/URL/download/tamanho).
- `ai_multimodal_retry_text_only` — retry texto-only após 4xx com mídia.
- `ai_output_attachment_skipped` — mídia de resposta descartada (malformada, fetch, storage). Se toda a resposta for rejeitada no adapter, registrar IDs, índice e motivo antes do erro, sem `channel_type`, indisponível nessa camada.
- `ai_output_attachment_rejected` — mídia de resposta incompatível com o canal.
- `ai_attachment_not_forwarded_non_custom` — anexos presentes em bot não-custom.

Campos comuns: `message_id`, `conversation_id`, `channel_type`, `attachment_id` (quando houver),
`type`, `mime_type`, `reason`.

### 7. Testes

- **Adapter `internal/adapters/ai/openai`** (`httptest` para endpoint custom, dois estilos):
  - Chat: sem anexos → payload atual idêntico; com anexos → partes na ordem (imagem URL; áudio
    base64 + `format` wav/mp3; PDF `file_data` + filename); áudio não wav/mp3, documento não-PDF
    e vídeo → nota + `ai_attachment_degraded` (log sanitizado); composição texto+notas.
  - Responses: `input_text`/`input_image`/`input_audio`/`input_file` conforme matriz; vídeo e
    data URL > 50 MiB → nota; ordem; payload texto-only inalterado.
  - Partes por URL: imagem (Chat e Responses) e documento Responses com `SizeBytes` > 64 MiB
    degradam sem aparecer no body; `SizeBytes` 0/ausente é enviado e o 4xx cai no retry
    texto-only.
  - Retry: 400 no request multimodal + 200 no texto-only → exatamente 1 retry, sem partes de
    mídia e com notas; 5xx/transporte não retry; 4xx sem anexo não retry.
  - Extração Chat: `content` string e array; decodificação por item (parte com tipo JSON
    incorreto não invalida as válidas); `image_url`, `file`, áudio, `video_url`,
    `message.audio`, `message.images`; alternativas inválida→válida tentadas; ordem; MIME por
    sniff; bytes sem MIME detectável descartados com motivo; item malformado descartado com log.
  - Extração/validação Responses: `output_text` + partes de mídia; `video_url` lê o campo
    `video_url`; alternativas; múltiplos `image_generation_call` (`completed` com `result`;
    `failed`/`in_progress` ignorados); citações não viram anexo; `ValidateResponses`: resposta
    só de mídia com mídia reconhecível aceita, bytes nulos/sem MIME detectável rejeitados;
    `failed`/`error`, `output_text` sem texto e vazamento de credencial continuam rejeitados.
  - Orçamento: limite exato de 88 MiB e acima, agregado inline (32 MiB + 32 MiB+1) e request
    acima de 88 MiB usam fixtures de bytes com assinatura PNG reconhecível.
  - Concorrência: um slot por processo serializa completions; cancelamento na espera/requisição
    e erro liberam o slot (sem vazamento).
  - Regressão: testes atuais de texto dos dois estilos verdes; `CustomEndpoint == false` não
    mapeia anexos; OpenRouter byte a byte inalterado.
- **Helper de mídia**: testes de `FetchMedia` migrados de `outbound` (teto 64 MiB, filename
  fallback, cancelamento de ctx) e da variante com política de egresso; `ScopedInputURL`;
  `SafeFilename`; classificação MIME/`ValidateOutputMedia`; parse de data URL com limite antes
  do decode e sem alocação proporcional a separadores.
- **Use case (`generate_ai_response`)**: carrega só anexos da mensagem atual (não do histórico);
  anexa à última mensagem com URL assinada e auditoria sem assinatura; provedor não-custom não
  recebe anexos e loga aviso; upload em storage fake; validação de canal com descarte individual
  + nota ao contato; mistura de válidos e inválidos; filename do provedor sanitizado;
  storage nil; falha de fetch; `BodyBytes` do primeiro restante; objeto já gravado removido ao
  ser descartado tardiamente; limpeza limitada pelo ctx; resultado escalado não grava objetos nem
  `output_attachments`; anexos aceitos referenciados na auditoria e no output; prazo total e
  cancelamento liberam o slot; `Attachments` no output e em `POST /ai/generate`; `promptData`
  sem `Data`.
- **Email/senders**: nome de anexo derivado de metadado do provedor/URL sanitizado antes dos
  cabeçalhos MIME (CR/LF/aspas/separadores não alteram headers); senders migrados para
  `internal/media`.
- **Wiring (`cmd/server`)**: para os dois estilos, publicar `BotResponseRequest` em JetStream descartável com texto vazio e comprovar saída só-anexos no callback real (`botResponseCallback`) até `PublishOutbound`, persistida sem assinatura e referenciada na auditoria; escalonamento não grava objetos nem publica outbound; `buildCustomAIProvider` recebe estilo efetivo; callback respeita prazo total < `AckWait`; `BotServiceImpl.processAIMessage` usa o mesmo mapeamento.
- **Geral**: `go test ./...` verde nos pacotes afetados e `golangci-lint run` limpo.

## Fora de escopo

- Multimodal em provedores não-custom (OpenAI nativo, Anthropic, Ollama, OpenRouter, OpenCode).
- Consolidação inbound de grupos de mídia (sub-spec 2 da #9).
- Transcodificação, compressão, conversão de formato ou redimensionamento (ex.: converter
  ogg→wav/mp3, vídeo para formato suportado).
- Files API (`/files`, `file_id`) e `input_video_reference`/execução client para vídeo; apenas
  URL/data inline e formatos já aceitos pelos dois endpoints.
- Anexos de mensagens do histórico (só a mensagem atual).
- Habilitar `tools` de geração de mídia (ex.: `image_generation`) no request; a extração cobre
  mídia que já venha na resposta, inclusive `image_generation_call`.
- Mudanças em admin/UI ou `BotConfig` (o estilo já é da issue #16).
- Alterações no planejador/entrega adaptativa do outbound (o core já faz o agrupamento,
  separação e entrega por canal).

## Critérios de aceite

1. Mensagem custom com N anexos gera request multimodal ordenado no estilo escolhido
   (`chat_completions` ou `responses`), com URL/base64 conforme a matriz; sem anexos o payload é
   idêntico ao atual.
2. Tipo/MIME não suportado, URL inválida, falha de download ou excesso de tamanho nunca são
   descartados em silêncio: geram nota no prompt e log estruturado.
3. Rejeição HTTP 4xx do endpoint com mídia faz um único retry texto-only com notas/log; falha no
   retry segue o fallback/escalonamento existente.
4. Respostas dos dois estilos com partes multimídia (inclusive `image_generation_call`,
   `message.audio`, `message.images`) são extraídas por MIME e em ordem; `ValidateResponses`
   aceita resposta válida só de mídia; citações não viram anexos.
5. Anexos gerados são persistidos no storage do Linktor e validados contra a capability do
   canal; incompatíveis são descartados individualmente com log e nota visível ao contato;
   válidos seguem pelo pipeline outbound multi-anexo existente.
6. Somente bots `custom` encaminham mídia; demais provedores logam aviso e seguem texto-only.
7. Nenhuma credencial em logs/erros; URL externa de saída passa pela política de egresso da IA;
   tetos de download/base64 respeitados.
8. Testes acima verdes; `go test ./...` e `golangci-lint run` limpos.

## Riscos e notas

- **Dependência da issue #16**: `custom_api_style`, `CreateResponse` e o roteamento de
  `Provider.Complete` vêm de `feat/bot-custom-api-style`. O plano deve posicionar esta
  implementação somente após merge da #16 em `origin/main`, fixação do SHA de merge, rebase sobre a base verificada e revalidação dos contratos consumidos no `HEAD`. Não rebasear sobre a feature não mergeada nem introduzir stubs.
- **Capacidade do modelo é desconhecida no endpoint custom**: um tipo pode ser válido no
  contrato da API mas o modelo rejeitar em runtime; o retry texto-only (4xx) cobre esse caso com
  aviso, respeitando o botão de fallback existente.
- **Custo/tamanho de payloads**: anexos inline (áudio/PDF no Chat) ampliam o JSON em ~33%;
  tetos de 64 MiB (e 50 MiB para `audio_url`) limitam o pior caso. Imagens e arquivos no
  Responses seguem por URL.
- **Retry em 4xx genérico**: um 4xx que não seja causado por mídia (ex.: modelo inválido,
  credencial) também sofrerá um retry texto-only antes de falhar; é custo de uma chamada extra
  para manter a degradação visível sem classificar mensagens do provedor.
- **Anexos de saída via URL**: a URL é externa e passível de SSRF; a política de egresso da IA
  bloqueia destinos locais/privados por padrão (`LINKTOR_AI_ALLOW_LOCAL_ENDPOINTS`).
- **Formato de resposta de gateways custom**: `message.images`/content parts de mídia são
  extensões comuns a endpoints OpenAI-compatible; a extração é best-effort e descarta com log o
  que não reconhecer, sem quebrar o texto.
