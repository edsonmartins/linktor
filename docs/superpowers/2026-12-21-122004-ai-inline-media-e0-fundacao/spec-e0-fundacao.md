# Spec E0 — Fundação dos helpers de mídia inline (issue #35)

Issue: https://github.com/LeonardoDiasRR/linktor/issues/35
Onda: 0 (base das specs E1 e E2). Depende de: nada.

## Goal

Adicionar, sem alterar comportamento existente, os helpers privados que montam o payload inline
(MIME resolvido, data URL, formato de áudio do Chat e filename seguro) para que Chat Completions e
Responses os consumam nas ondas seguintes.

## Escopo

**Dentro:**
- Novo arquivo `internal/adapters/ai/openai/inline_media.go` com helpers privados.
- Novo arquivo `internal/adapters/ai/openai/inline_media_test.go` com testes unitários.

**Fora:**
- Alterar `input_chat.go`, `input_responses.go`, `input_media.go`, `custom_types.go` ou qualquer
  teste existente.
- Alterar `internal/media`, egresso, limites ou contrato de rede.

## Requisitos

1. `resolveInlineMIME(att service.MediaAttachment, data []byte) string`:
   - normaliza `att.MimeType` com `media.NormalizeMIME`;
   - MIME declarado não vazio vence e é devolvido como está normalizado (inclusive
     `application/octet-stream` ou valor fora de whitelist);
   - declarado vazio tenta `media.DetectMIME(data)`; se detectar, devolve o MIME normalizado;
   - se não detectar, devolve `application/octet-stream`;
   - nunca devolve erro nem recusa o anexo.
2. `inlineDataURL(mimeType string, data []byte) string`:
   - devolve `data:<mime>;base64,<base64 padrão>` com base64 canônico, sem quebras de linha;
   - normaliza `mimeType`; se ficar vazio, usa `application/octet-stream`.
3. `inlineAudioFormat(mimeType string) string`:
   - normaliza o MIME;
   - `audio/wav` (aliases `audio/x-wav`) → `wav`;
   - `audio/mpeg` (alias `audio/mp3`) → `mp3`;
   - demais `audio/<subtipo>` → `<subtipo>` normalizado (ex.: `audio/ogg` → `ogg`,
     `audio/opus` → `opus`, `audio/mp4` → `mp4`, `audio/webm` → `webm`);
   - qualquer outro valor (vazio, `application/octet-stream`, fora de `audio/`) → `bin`.
4. `inlineFilename(att service.MediaAttachment, mimeType string) string`:
   - usa `media.SafeFilename(att.Filename)` quando houver nome utilizável;
   - sem nome utilizável, usa `"document" + media.ExtensionForMIME(mimeType)` (ex.:
     `.pdf`, `.bin`).
5. Helpers são funções puras: não fazem rede, não consultam egresso e não alteram o
   `MediaAttachment`.

## Contratos-chave

```go
// internal/adapters/ai/openai/inline_media.go (privados)
func resolveInlineMIME(att service.MediaAttachment, data []byte) string
func inlineDataURL(mimeType string, data []byte) string
func inlineAudioFormat(mimeType string) string
func inlineFilename(att service.MediaAttachment, mimeType string) string
```

Consome de `internal/media`: `NormalizeMIME`, `DetectMIME`, `SafeFilename`,
`ExtensionForMIME`; de `internal/application/service`: `MediaAttachment`.

## Critérios de aceite

- Helpers existem com as assinaturas acima e nenhum arquivo pré-existente foi alterado.
- Testes unitários com nomes fixos cobrem:
  - `TestInlineMediaMIME`: MIME declarado com caixa/parâmetros/aliases, declarado fora de
    whitelist, declarado vence a detecção, declarado vazio com detecção (PNG/WAV/PDF/zip) e bytes
    indetectáveis → `application/octet-stream`;
  - `TestInlineMediaDataURL`: data URL exata, incluindo padding base64 (payload de 62 bytes) e MIME
    vazio;
  - `TestInlineMediaAudioFormat`: matriz (`wav`, `x-wav`, `mpeg`, `mp3`, `ogg`, `opus`, `mp4`,
    `webm`, `Audio/Wav; codecs=PCM`, vazio, `application/octet-stream`);
  - `TestInlineMediaFilename`: filename sanitizado, fallback por extensão (`document.pdf`,
    `document.bin`) e nenhum vazamento de path/aspas.
- `go test ./internal/adapters/ai/openai -run '^TestInlineMedia(MIME|DataURL|AudioFormat|Filename)$' -count=1` verde.
- `golangci-lint run ./internal/adapters/ai/openai/...` sem novos avisos (incluindo `unused`).
