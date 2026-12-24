package mediamap

import (
	"encoding/base64"
	"strings"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
)

// inlineOctetStreamMIME é o fallback quando o anexo não declara MIME e os
// bytes não são detectáveis.
const inlineOctetStreamMIME = "application/octet-stream"

// ResolveInlineMIME devolve o MIME declarado normalizado quando não vazio,
// inclusive application/octet-stream ou valor fora de whitelist. Declarado
// vazio tenta detectar dos bytes e cai para application/octet-stream. Nunca
// recusa o anexo.
func ResolveInlineMIME(att service.MediaAttachment, data []byte) string {
	if declared := media.NormalizeMIME(att.MimeType); declared != "" {
		return declared
	}
	if detected, ok := media.DetectMIME(data); ok {
		return detected
	}
	return inlineOctetStreamMIME
}

// InlineDataURL monta o data URL com base64 padrão canônico (sem quebras de
// linha); MIME normalizado vazio cai para application/octet-stream.
func InlineDataURL(mimeType string, data []byte) string {
	mimeType = media.NormalizeMIME(mimeType)
	if mimeType == "" {
		mimeType = inlineOctetStreamMIME
	}
	return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// InlineAudioFormat mapeia o MIME para o campo format do input_audio do Chat
// Completions: wav/mp3 canônicos colapsam, outros audio/<subtipo> preservam o
// subtipo e qualquer outro valor vira "bin".
func InlineAudioFormat(mimeType string) string {
	m := media.NormalizeMIME(mimeType)
	switch m {
	case "audio/wav":
		return "wav"
	case "audio/mpeg":
		return "mp3"
	}
	if sub, ok := strings.CutPrefix(m, "audio/"); ok && sub != "" {
		return sub
	}
	return "bin"
}

// InlineFilename devolve o filename sanitizado; sem nome utilizável usa
// "document" mais a extensão derivada do MIME.
func InlineFilename(att service.MediaAttachment, mimeType string) string {
	if name := media.SafeFilename(att.Filename); name != "" {
		return name
	}
	return "document" + media.ExtensionForMIME(mimeType)
}
