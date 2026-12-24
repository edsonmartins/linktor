# Spec E1 — Chat Completions: envio inline de todas as mídias (issue #35)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/35
Onda: 1 (paralela à E2). Depende de: E0.

## Goal

No caminho `CustomEndpoint == true` com estilo Chat Completions, baixar todo anexo e enviá-lo
inline (data URL ou base64 conforme a parte), sem nenhuma recusa local por tipo ou MIME.

## Escopo

**Dentro:**
- `internal/adapters/ai/openai/input_chat.go`
- `internal/adapters/ai/openai/input_chat_test.go`
- `internal/adapters/ai/openai/complete_chat_test.go`

**Fora:**
- `input_responses.go`, `custom_types.go`, `input_media.go`, `request_body.go`.
- Testes compartilhados `request_body_test.go`, `custom_wire_test.go`, `custom_retry_test.go`
  (pertencem à E3).
- Provedores nativos e OpenRouter; histórico de mensagens; limites de `internal/media`.

## Requisitos

1. `mapChatAttachment` classifica a parte por `inputKind(att)`:
   - `"image"` → parte de imagem;
   - `"audio"` → parte de áudio;
   - qualquer outro valor (`"document"`, `"video"`, `""`, desconhecido) → parte de arquivo.
2. Toda parte chama `p.fetchAttachmentMedia(ctx, att, remaining)` antes de montar o payload.
   Mantêm-se: URL válida, `SizeBytes` declarado contra o teto/saldo antes do GET, política de
   egresso, download vazio, saldo agregado de 64 MiB e débito dos bytes reais baixados. Falha de
   fetch continua degradando com o motivo fechado existente e débito zero; nenhum GET ocorre para
   URL inválida ou tamanho declarado acima do teto.
3. Depois do download, cada parte resolve o MIME com `resolveInlineMIME(att, data)` (helper da E0)
   e monta o wire:
   - imagem: `{"type":"image_url","image_url":{"url":inlineDataURL(mime,data)}}`;
   - áudio: `{"type":"input_audio","input_audio":{"data":"<base64 padrão puro>","format":inlineAudioFormat(mime)}}`;
   - arquivo: `{"type":"file","file":{"file_data":inlineDataURL(mime,data),"filename":inlineFilename(att,mime)}}`.
4. `cost` devolvido é `len(data)` para toda parte aceita (imagem, áudio e arquivo).
5. Remover a função `chatAudioFormat` e a recusa por MIME não wav/mp3; remover a recusa por PDF;
   remover o ramo padrão que devolve `unsupported_type`. Nenhuma referência nova a
   `degradeUnsupportedType`/`degradeUnsupportedMIME`.
6. Nenhuma URL do Linktor vai no corpo: imagem, áudio e arquivo nunca carregam `att.URL`.
7. Comentários de `input_chat.go` descrevem o contrato inline (sem "imagem por URL", "somente
   PDF", "wav/mp3 only").
8. `complete_chat_test.go`: o fixture de imagem do retry passa a ser servido pelo servidor de teste
   e baixado uma vez; a asserção do primeiro POST confere data URL decodificando para o payload e
   ausência da URL; o retry texto-only continua sem mídia, sem URL e sem `data:`.

## Contratos-chave

```go
func (p *Provider) mapChatAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string)
```

Consome helpers da E0 (`resolveInlineMIME`, `inlineDataURL`, `inlineAudioFormat`,
`inlineFilename`) e `fetchAttachmentMedia` existente.

## Testes obrigatórios (`input_chat_test.go`)

- Imagem: GET único, débito do tamanho real, `image_url.url` data URL com MIME declarado
  normalizado (ex.: `image/jpg` → `image/jpeg`), ausência de `att.URL`; MIME vazio detectado dos
  bytes (PNG) preenche o data URL.
- Áudio: matriz wav/x-wav/mpeg/mp3 existente mantida; MIMEs antes recusados
  (`audio/ogg`, `audio/opus`) viram `input_audio` com `format` `ogg`/`opus`; MIME vazio detectado
  (WAV) usa `wav`; `data` é base64 padrão puro decodificando para os bytes do GET.
- Arquivo: PDF e não PDF (`application/zip`), `Type: "video"` (`video/mp4`) e tipo desconhecido
  (`sticker`) viram `file` inline com data URL, MIME resolvido e `filename` sanitizado/fallback;
  todos debitam os bytes reais e fazem um GET.
- Negativos mantidos: URL inválida sem GET, download vazio, saldo insuficiente, `SizeBytes` acima
  do teto sem GET — todos retornam parte nil, débito zero e motivo fechado.
- Nenhum teste espera `unsupported_type` ou `unsupported_mime` no caminho de envio.

## Critérios de aceite

- `mapChatAttachment` não contém recusa por tipo/MIME; todo anexo com URL válida e dentro dos
  limites vira parte inline.
- `go test ./internal/adapters/ai/openai -run '^(TestV6ChatInput|TestV6CompleteChat)$' -count=1`
  verde.
- `golangci-lint run ./internal/adapters/ai/openai/...` sem novos avisos nos arquivos da spec.
- A suíte compartilhada pode permanecer vermelha nesta branch até a E3; os testes focados acima
  são o gate da E1. A suíte completa fecha na E3 após o merge de E1+E2 na integração.
