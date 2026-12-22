# Spec E2 — Responses: envio inline de todas as mídias (issue #35)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/35
Onda: 1 (paralela à E1). Depende de: E0.

## Goal

No caminho `CustomEndpoint == true` com estilo Responses, baixar todo anexo e enviá-lo inline
(data URL), sem nenhuma recusa local por tipo ou MIME.

## Escopo

**Dentro:**
- `internal/adapters/ai/openai/input_responses.go`
- `internal/adapters/ai/openai/input_responses_test.go`
- `internal/adapters/ai/openai/complete_responses_test.go`
- `internal/adapters/ai/openai/custom_types.go` (somente `customResponsesPart`)

**Fora:**
- `input_chat.go`, `input_media.go`, `request_body.go`.
- Testes compartilhados `request_body_test.go`, `custom_wire_test.go`, `custom_retry_test.go`
  (pertencem à E3).
- Extração/validação de resposta (`extract_*`, `custombody`); provedores nativos/OpenRouter.

## Requisitos

1. `customResponsesPart` troca `FileURL string \`json:"file_url,omitempty"\`` por
   `FileData string \`json:"file_data,omitempty"\``. Nenhum campo `file_url` é emitido no wire de
   entrada. Campos de saída (`extract_chat.go`, testes de resposta) não mudam.
2. `mapResponsesAttachment` classifica a parte por `inputKind(att)`:
   - `"image"` → `input_image`;
   - `"audio"` → `input_audio`;
   - qualquer outro valor (`document`, `video`, `""`, desconhecido) → `input_file`.
3. Toda parte chama `p.fetchAttachmentMedia(ctx, att, remaining)` antes de montar o payload.
   Mantêm-se: URL válida, `SizeBytes` declarado contra o teto/saldo antes do GET, egresso,
   download vazio, saldo agregado de 64 MiB e débito dos bytes reais. Falha de fetch continua
   degradando com o motivo fechado existente e débito zero.
4. Depois do download, resolver MIME com `resolveInlineMIME(att, data)` (E0) e montar:
   - imagem: `{"type":"input_image","image_url":inlineDataURL(mime,data)}`;
   - áudio: `{"type":"input_audio","audio_url":inlineDataURL(mime,data),"format":{"type":"<mime>"}}`,
     com `format.type` igual ao MIME resolvido (sem whitelist);
   - arquivo: `{"type":"input_file","file_data":inlineDataURL(mime,data),"filename":inlineFilename(att,mime)}`.
5. `cost` de toda parte aceita é `len(data)`. Nenhuma URL do Linktor vai no corpo.
6. Teto de áudio Responses mantido: `len(prefixo)+base64.StdEncoding.EncodedLen(tamanho) <=
   media.ResponsesAudioMaxBytes` (50 MiB, prefixo incluso), onde o prefixo é
   `data:<mime>;base64,`.
   - Antes do GET, com `SizeBytes > 0`: se o MIME declarado normalizado não for vazio, checar
     tamanho bruto e codificado com o prefixo desse MIME (sem converter `int64` grande antes da
     guarda contra `ResponsesAudioMaxBytes`); se declarado vazio, recusar apenas quando o próprio
     `SizeBytes` exceder `media.ResponsesAudioMaxBytes` (o veredito exato usa o MIME resolvido
     após o GET).
   - Depois do GET, recalcular com o MIME resolvido e o tamanho real; excesso → `too_large`, sem
     débito.
7. Remover `responsesAudioMIME` e as recusas `unsupported_mime`/`unsupported_type`. Nenhuma
   referência nova a esses motivos.
8. Comentários de `input_responses.go` descrevem o contrato inline (sem "image/document by URL",
   "audio MIME list").
9. `complete_responses_test.go`: o fixture de imagem do retry é servido pelo servidor de teste e
   baixado uma vez; o primeiro POST contém data URL decodificando para o payload, sem a URL; o
   retry texto-only continua sem mídia, sem URL e sem `data:`.

## Contratos-chave

```go
func (p *Provider) mapResponsesAttachment(ctx context.Context, req *service.CompletionRequest, att service.MediaAttachment, remaining int) (any, int, string)
```

Consome helpers da E0 e `fetchAttachmentMedia` existente; `media.ResponsesAudioMaxBytes`,
`media.NormalizeMIME`, `media.MaxMediaBytes`.

## Testes obrigatórios (`input_responses_test.go`)

- Imagem: GET único, débito real, `input_image.image_url` data URL com MIME declarado normalizado
  e ausência da URL; MIME vazio detectado (PNG) é usado.
- Documento/arquivo: PDF, não PDF (`application/zip`), `Type: "video"` (`video/mp4`) e tipo
  desconhecido (`sticker`) viram `input_file` com `file_data` data URL, `filename` sanitizado e
  fallback `document.pdf`/`document.bin`; sem `file_url`; um GET e débito real.
- Áudio: matriz atual (wav/x-wav/mpeg/mp3/mp4/webm/ogg e parâmetros) mantida com `format.type`
  canônico; MIMEs antes recusados (`audio/opus`, `audio/aac`) são enviados inline com
  `format.type` normalizado; MIME vazio detectado (WAV) usa `audio/wav`; `audio_url` decodifica
  para os bytes do GET.
- Teto de 50 MiB: tamanho desconhecido dentro/excedendo por +1 byte; `SizeBytes` declarado que
  excede o codificado é recusado antes do GET; com MIME declarado vazio, a checagem pré-GET é
  conservadora e o veredito final pós-GET usa o prefixo do MIME detectado; excesso devolve
  `too_large` e débito zero.
- Negativos mantidos: URL inválida sem GET, download vazio, saldo insuficiente, vídeo/MIME antes
  recusados não degradam mais localmente.

## Critérios de aceite

- `mapResponsesAttachment` não contém recusa por tipo/MIME; todo anexo com URL válida e dentro dos
  limites vira parte inline, e o wire nunca contém `file_url` de entrada.
- `go test ./internal/adapters/ai/openai -run '^(TestV6ResponsesInput|TestV6CompleteResponses)$' -count=1`
  verde.
- `golangci-lint run ./internal/adapters/ai/openai/...` sem novos avisos nos arquivos da spec.
- A suíte compartilhada pode permanecer vermelha nesta branch até a E3; os testes focados acima
  são o gate da E2. A suíte completa fecha na E3 após o merge de E1+E2 na integração.
