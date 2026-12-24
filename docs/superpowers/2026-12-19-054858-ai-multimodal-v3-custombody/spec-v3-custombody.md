# Spec V3 — `custombody`: validação/extração de mídia Responses + scan de completion

Issue: https://github.com/LeonardoDiasRR/linktor/issues/17 · Fatia **V3** da decomposição
(`plano-orquestrador.md`). Branch: `feat/ai-multimodal-v3-custombody`. **Onda 1** — paralela às
demais verticais. Base do PR: branch da F0.

## Goal

Estender o pacote `internal/adapters/ai/custombody` para validar e extrair mídia das respostas
Responses (`output[]`), fazer `ValidateResponses` delegar à validação/extração unificada e
limitar o scanner de completion por tokens. É a base que o adapter (V6) consome para o estilo
Responses.

## Escopo

**Dentro (tasks do monólito T45–T52):**
- **T45/T46:** tipos de mídia em `custombody` — `Status`/`Result` em `ResponsesOutputItem`,
  `URLValue`, campos de mídia (incluindo `VideoURL`) e `FormatMIME` em `ResponsesContentItem`;
  `UnmarshalJSON` isola cada parte de `content[]` (parte de mídia malformada não derruba a
  resposta; `output_text` segue estrito).
- **T47/T48:** `ValidateResponsesAndMedia` — mesma decisão de validade do extrator Chat;
  alternativas URL/data em ordem; `video_url` lido; motivos `invalid_media`/`undetectable_mime`;
  data URL de áudio acima de `ResponsesAudioMaxBytes` rejeitada pelo tamanho codificado antes do
  decode, sem descartar o item se outra alternativa for válida.
- **T49/T50:** `ValidateResponses` delega para `ValidateResponsesAndMedia` (uma única
  decodificação/validação).
- **T51/T52:** `ScanCompletionJSON` com teto de 32.768 tokens; duplicidade exigida só quando
  `strict || apiKey != ""`; `ScanJSON`/`ScanLegacyJSON` preservados (cap 0).

**Fora:** o adapter OpenAI (V6) consome esta fatia; o extrator Chat é do adapter. Esta fatia toca
`internal/adapters/ai/custombody/*`.

## Dependências

- **F0** (`media.ParseBase64DataURL`, `media.DecodeBase64`, `media.ResolveInlineMIME`,
  `media.MaxMediaBytes`, `media.ResponsesAudioMaxBytes`).

## Requisitos

1. **Validade unificada:** bytes inline só são válidos com MIME concreto detectável
   (`media.ResolveInlineMIME`); a mesma decisão vale para aceitação e extração. Itens inválidos
   são descartados individualmente (com motivo), sem invalidar os válidos.
2. **Isolamento por parte:** `output[].content[]` é decodificado item a item via `json.RawMessage`;
   campo de tipo JSON incorreto numa parte de mídia descarta só aquela parte. `output_text.text`
   continua exigindo string (erro de tipo derruba a resposta, conforme #16).
3. **Estados não concluídos:** `image_generation_call` com `status == "completed"` e `result`
   base64 não vazio vira imagem; **`failed` e `in_progress` são ignorados** (não geram anexo nem
   descarte com nota).
4. **Teto de áudio Responses:** data URL de áudio acima de `ResponsesAudioMaxBytes` (50 MiB) é
   rejeitada pelo tamanho da URL codificada antes do decode; uma alternativa válida no mesmo item
   preserva o anexo.
5. **Scan limitado:** `ScanCompletionJSON` limita a 32.768 tokens; `ScanJSON`/`ScanLegacyJSON`
   mantêm comportamento e compatibilidade de duplicidade.

### Correção obrigatória (achado 6 da 5ª rejeição)

**Estados válidos não concluídos não viram avisos indevidos:** hoje `failed` e `in_progress`
geram `invalid_media`, e a downstream transforma em nota ao contato. A spec-mãe manda **ignorar**
esses estados. A V3 deve separar "estado não concluído" (ignorado, sem issue) de "item malformado"
(`invalid_media`), e corrigir a expectativa do teste correspondente.

## Contratos-chave

```go
// internal/adapters/ai/custombody/media.go
type OutputMedia struct{ Kind, URL, MIME, Format, Filename string; Data []byte }
type MediaDiscard struct{ Index int; Reason string }
func ValidateResponsesAndMedia(resp *ResponsesResponse, apiKey string) ([]OutputMedia, []MediaDiscard, error)
// custombody.go
func ValidateResponses(resp *ResponsesResponse, apiKey string) error // delega a ValidateResponsesAndMedia
func ScanCompletionJSON(respBody []byte, apiKey string, strict bool) error
type URLValue string // string ou {"url":...}; forma desconhecida vira ""
type ResponsesContentItem struct{ /* Type, Text, ImageURL, AudioURL, FileURL, VideoURL, URL,
    FileData, Data, Format, MimeType, Filename */ }
func (c ResponsesContentItem) FormatMIME() string
```

Consome de F0: helpers `media` de parse/MIME/tetos.

## Critérios de aceite

- Resposta só de mídia reconhecível (PNG real) aceita; bytes nulos/sem MIME detectável rejeitados
  com `undetectable_mime`; `failed`/`error`, `output_text` null, credencial e `incomplete`
  preservados.
- `failed`/`in_progress` em `image_generation_call` **não** geram `MediaDiscard` nem nota (achado 6).
- Data URL de áudio em `audio_url` com exatamente 50 MiB aceita; com 4 bytes a mais rejeitada
  antes do decode (`invalid_media`), preservando alternativa válida no mesmo item.
- `ValidateResponses` delega (sem segunda decodificação); `ScanCompletionJSON` respeita o teto de
  tokens e a duplicidade condicional.
- `go test ./internal/adapters/ai/custombody/...` verde.

## Testes

T45–T51: tipos/`URLValue`/`FormatMIME`, `ValidateResponsesAndMedia` (matriz de partes,
alternativas, teto de áudio, estados não concluídos), delegate `ValidateResponses`, limite de
scan. Usa fixtures de bytes com assinatura reconhecível. Sem adapter nem JetStream.