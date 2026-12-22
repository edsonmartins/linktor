package openai

import (
	"encoding/base64"
	"testing"

	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/media"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// v6exPNG builds a PNG-shaped fixture with exactly n bytes: the PNG signature
// followed by an IHDR marker and zero padding. TestV6Media confirms
// media.DetectMIME on it before any assertion.
func v6exPNG(n int) []byte {
	data := make([]byte, n)
	copy(data, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A})
	copy(data[8:], []byte("IHDR"))
	return data
}

// v6exGeneric is binary junk that media.DetectMIME cannot identify; the
// fixture check in TestV6Media proves it before the undetectable assertions.
var v6exGeneric = []byte{
	0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07,
	0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F,
	0x10, 0x11, 0x12, 0x13, 0x80, 0x81, 0x82, 0x83,
}

func TestV6Media(t *testing.T) {
	png := v6exPNG(64)
	detected, detectable := media.DetectMIME(png)
	require.True(t, detectable, "fixture PNG precisa ser reconhecível")
	require.Equal(t, "image/png", detected)
	_, genericDetectable := media.DetectMIME(v6exGeneric)
	require.False(t, genericDetectable, "fixture genérico não pode ser detectável")

	const validURL = "https://cdn.v6ex.example/ok.png"
	pngDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	inlinePNG := base64.StdEncoding.EncodeToString(png)

	t.Run("alternativas_nao_mascaradas", func(t *testing.T) {
		meta := custombody.OutputMedia{Kind: "image"}

		// userinfo na primeira alternativa não mascara a URL HTTP(S) válida.
		got, reason := resolveChatMedia(meta, []string{
			"http://v6ex_user:v6ex_pass@cdn.v6ex.example/a.png", validURL,
		}, nil, media.MaxMediaBytes)
		assert.Empty(t, reason)
		assert.Equal(t, validURL, got.URL)
		assert.Empty(t, got.Data, "URL resolvida não pode baixar bytes")

		// fragmento na primeira alternativa não mascara a URL válida.
		got, reason = resolveChatMedia(meta, []string{
			"http://cdn.v6ex.example/a.png#v6ex_fragment", validURL,
		}, nil, media.MaxMediaBytes)
		assert.Empty(t, reason)
		assert.Equal(t, validURL, got.URL)

		// base64 inválido em data URL não mascara o PNG data URL válido.
		got, reason = resolveChatMedia(meta, []string{
			"data:image/png;base64,!!!v6ex!!!", pngDataURL,
		}, nil, media.MaxMediaBytes)
		assert.Empty(t, reason)
		assert.Equal(t, png, got.Data)
		assert.Empty(t, got.URL)
		assert.Equal(t, "image/png", got.MIME)

		// alternativa em dados inline depois de URL inválida.
		got, reason = resolveChatMedia(meta,
			[]string{"ftp://cdn.v6ex.example/a.png"}, []string{inlinePNG}, media.MaxMediaBytes)
		assert.Empty(t, reason)
		assert.Equal(t, png, got.Data)
		assert.Empty(t, got.URL)

		// URL válida antes de dados inline: a URL vence (ordem URLs → dados).
		got, reason = resolveChatMedia(meta, []string{validURL}, []string{inlinePNG}, media.MaxMediaBytes)
		assert.Empty(t, reason)
		assert.Equal(t, validURL, got.URL)
		assert.Empty(t, got.Data)
	})

	t.Run("sem_candidato_invalid_media", func(t *testing.T) {
		got, reason := resolveChatMedia(custombody.OutputMedia{Kind: "image"}, nil, nil, media.MaxMediaBytes)
		assert.Equal(t, "invalid_media", reason)
		assert.Empty(t, got.URL)
		assert.Empty(t, got.Data)

		// todas as alternativas inválidas, inclusive base64 malformado.
		got, reason = resolveChatMedia(custombody.OutputMedia{Kind: "image"},
			[]string{"ftp://cdn.v6ex.example/a.png", "data:image/png;base64,###"},
			[]string{"zzz"}, media.MaxMediaBytes)
		assert.Equal(t, "invalid_media", reason)
		assert.Empty(t, got.URL)
		assert.Empty(t, got.Data)
	})

	t.Run("bytes_genericos_undetectable", func(t *testing.T) {
		// MIME declarado no candidato não salva bytes indetectáveis.
		got, reason := resolveChatMedia(custombody.OutputMedia{Kind: "image", MIME: "image/png"},
			nil, []string{base64.StdEncoding.EncodeToString(v6exGeneric)}, media.MaxMediaBytes)
		assert.Equal(t, "undetectable_mime", reason)
		assert.Empty(t, got.URL)
		assert.Empty(t, got.Data)

		// MIME declarado no cabeçalho do data URL também não salva.
		got, reason = resolveChatMedia(custombody.OutputMedia{Kind: "image"},
			[]string{"data:image/png;base64," + base64.StdEncoding.EncodeToString(v6exGeneric)},
			nil, media.MaxMediaBytes)
		assert.Equal(t, "undetectable_mime", reason)
		assert.Empty(t, got.URL)
		assert.Empty(t, got.Data)
	})

	t.Run("saldo_exato_passa_menor_falha", func(t *testing.T) {
		meta := custombody.OutputMedia{Kind: "image"}

		// data URL: saldo exato passa, saldo menor falha antes de alocar.
		got, reason := resolveChatMedia(meta, []string{pngDataURL}, nil, len(png))
		require.Empty(t, reason)
		assert.Equal(t, png, got.Data)
		assert.Equal(t, "image/png", got.MIME)

		got, reason = resolveChatMedia(meta, []string{pngDataURL}, nil, len(png)-1)
		assert.Equal(t, "invalid_media", reason)
		assert.Empty(t, got.Data)
		assert.Empty(t, got.URL)

		// dados inline: mesma regra de saldo via DecodeBase64.
		got, reason = resolveChatMedia(meta, nil, []string{inlinePNG}, len(png))
		require.Empty(t, reason)
		assert.Equal(t, png, got.Data)

		got, reason = resolveChatMedia(meta, nil, []string{inlinePNG}, len(png)-1)
		assert.Equal(t, "invalid_media", reason)
		assert.Empty(t, got.Data)
	})

	t.Run("tipo_pelo_mime_contra_hint", func(t *testing.T) {
		// O MIME resolvido vence o hint mesmo em contradição.
		att := outputAttachment(custombody.OutputMedia{
			Kind: "image",
			MIME: "audio/wav",
			Data: []byte("v6ex-audio"),
		}, 1)
		assert.Equal(t, "audio", att.Type)
	})

	t.Run("tipo_hint_sem_mime_em_url", func(t *testing.T) {
		// Cadeia completa: a URL sem MIME resolvido mantém o hint como Type.
		resolved, reason := resolveChatMedia(custombody.OutputMedia{Kind: "image"},
			[]string{validURL}, nil, media.MaxMediaBytes)
		require.Empty(t, reason)
		att := outputAttachment(resolved, 1)
		assert.Equal(t, "image", att.Type)
		assert.Equal(t, validURL, att.URL)
		assert.Empty(t, att.Data)
		assert.Empty(t, att.MimeType, "URL sem MIME declarado não pode inventar MIME")
		assert.Zero(t, att.SizeBytes)
	})

	t.Run("nome_sanitize_ou_fallback", func(t *testing.T) {
		// filename hostil é sanitizado por media.SafeFilename.
		att := outputAttachment(custombody.OutputMedia{
			Kind:     "image",
			MIME:     "image/png",
			Filename: "a/b.png",
			Data:     png,
		}, 1)
		assert.Equal(t, "a_b.png", att.Filename)

		// sem filename: <tipo>-<índice><extensão do MIME>.
		att = outputAttachment(custombody.OutputMedia{
			Kind: "image",
			MIME: "image/png",
			Data: png,
		}, 2)
		assert.Equal(t, "image-2.png", att.Filename)
	})

	t.Run("tamanho_e_exclusividade", func(t *testing.T) {
		// inline: bytes carregados sem redecodificar, tamanho e sem URL.
		att := outputAttachment(custombody.OutputMedia{
			Kind: "image",
			MIME: "image/png",
			Data: png,
		}, 1)
		assert.Equal(t, png, att.Data)
		assert.Equal(t, int64(len(png)), att.SizeBytes)
		assert.Empty(t, att.URL)

		// URL: sem Data e sem tamanho.
		att = outputAttachment(custombody.OutputMedia{
			Kind: "image",
			URL:  validURL,
		}, 1)
		assert.Empty(t, att.Data)
		assert.Zero(t, att.SizeBytes)
	})

	t.Run("cadeia_data_url_png", func(t *testing.T) {
		// Resolução → conversão sem redecodificar: Type/MIME/nome/tamanho.
		resolved, reason := resolveChatMedia(custombody.OutputMedia{Kind: "image"},
			[]string{pngDataURL}, nil, media.MaxMediaBytes)
		require.Empty(t, reason)
		att := outputAttachment(resolved, 2)
		assert.Equal(t, "image", att.Type)
		assert.Equal(t, "image/png", att.MimeType)
		assert.Equal(t, "image-2.png", att.Filename)
		assert.Equal(t, png, att.Data)
		assert.Equal(t, int64(len(png)), att.SizeBytes)
		assert.Empty(t, att.URL)
	})
}
