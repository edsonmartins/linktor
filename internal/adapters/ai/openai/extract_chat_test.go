package openai

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/msgfy/linktor/internal/adapters/ai/custombody"
	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestV6ExtractChat pins the Chat decoder (extractChat, R6 → A3) per item:
// string/parts text, every media alias with direct and nested alternatives,
// message.audio/message.images, individual discards with 1-based issues that
// preserve siblings, the normalized key split across texts, and the sanitized
// discard log when the whole response is invalid. extractChat is a pure
// function over the envelope (no HTTP, no download), so no server fixture is
// needed. GREEN: Task 23.
const (
	// v6ecKey is the normalized key the client hands to the decoder; a text
	// part split so the concatenation forms the key must be rejected.
	v6ecKey = "sk-v6ec-normalized-key"

	// v6ecLogChild marks the subprocess that initializes the JSON logger.
	v6ecLogChild = "V6_EXTRACT_CHAT_LOG_CHILD"

	// v6ecSkipLog is the sanitized discard event of a total rejection.
	v6ecSkipLog = "ai_output_attachment_skipped"
)

// Fixtures: inline payloads whose MIME is detected (the self-check below
// confirms media.DetectMIME before any assertion, per the fixture rule) and one
// undetectable payload for the undetectable_mime issue.
var (
	// v6ecPNG: PNG signature (89504e470d0a1a0a) + IHDR + padding.
	v6ecPNG = append(append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, []byte("IHDR")...), make([]byte, 56)...)
	// v6ecWAV: RIFF/WAVE header chunks.
	v6ecWAV = []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data")
	// v6ecMP3: ID3v2 header.
	v6ecMP3 = []byte("ID3\x03\x00\x00\x00\x00\x00\x00v6ec-mp3")
	// v6ecPDF: minimal PDF header.
	v6ecPDF = []byte("%PDF-1.4\nv6ec-pdf\n")
	// v6ecZeros: signature-free bytes, not detectable by media.DetectMIME.
	v6ecZeros = make([]byte, 24)
)

func v6ecB64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

// v6ecEnvelope wraps one choices[0] message body into the completion envelope
// with fixed model/finish_reason/usage, so the decoder's propagation of them
// is asserted everywhere.
func v6ecEnvelope(message string) json.RawMessage {
	return json.RawMessage(`{"model":"v6ec-model","choices":[{"finish_reason":"stop","message":` + message + `}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
}

func TestV6ExtractChat(t *testing.T) {
	// Fixture self-check: inline bytes must carry a concrete detected MIME
	// (R6) and the undetectable fixture must actually be undetectable, or a
	// GREEN run would fail for incidental reasons.
	for _, f := range []struct {
		name string
		data []byte
		mime string
	}{
		{"png", v6ecPNG, "image/png"},
		{"wav", v6ecWAV, "audio/wav"},
		{"mp3", v6ecMP3, "audio/mpeg"},
		{"pdf", v6ecPDF, "application/pdf"},
	} {
		detected, ok := media.DetectMIME(f.data)
		require.True(t, ok, "fixture %s deve ser detectável", f.name)
		require.Equal(t, f.mime, detected)
	}
	_, ok := media.DetectMIME(v6ecZeros)
	require.False(t, ok, "fixture de zeros deve ser indetectável")

	t.Run("texto_string", func(t *testing.T) {
		resp, err := extractChat(v6ecEnvelope(`{"role":"assistant","content":"AB"}`), v6ecKey)
		require.NoError(t, err)
		assert.Equal(t, "AB", resp.Content)
		assert.Empty(t, resp.Attachments)
		assert.Empty(t, resp.AttachmentIssues)
	})

	t.Run("matriz_aliases", func(t *testing.T) {
		const (
			imgURL   = "https://cdn.v6ec.example/img.png"
			altURL   = "https://cdn.v6ec.example/alt.png"
			audURL   = "https://cdn.v6ec.example/voz.wav"
			doc2URL  = "https://cdn.v6ec.example/doc2.pdf"
			doc3URL  = "https://cdn.v6ec.example/doc3.pdf"
			v1URL    = "https://cdn.v6ec.example/v1.mp4"
			v2URL    = "https://cdn.v6ec.example/v2.mp4"
			v3URL    = "https://cdn.v6ec.example/v3.mp4"
			genURL   = "https://cdn.v6ec.example/gen.png"
			msgURL   = "https://cdn.v6ec.example/msg.png"
			segURL   = "https://cdn.v6ec.example/segunda.png"
			citeURL  = "https://cdn.v6ec.example/cite.png"
			cite2URL = "https://cdn.v6ec.example/cite2.png"
		)
		content := `[
			{"type":"text","text":"A"},
			{"type":"text","text":"B"},
			{"type":"image_url","image_url":{"url":"` + imgURL + `"},"filename":"img.png"},
			{"type":"image_url","image_url":{"url":"ftp://v6ec-bad.example/x.png"},"url":"` + altURL + `","filename":"alt.png"},
			{"type":"audio","audio":{"data":"` + v6ecB64(v6ecWAV) + `","format":"wav","filename":"voz.wav"}},
			{"type":"input_audio","data":"` + v6ecB64(v6ecWAV) + `","format":"wav","filename":"entrada.wav"},
			{"type":"output_audio","audio_url":{"url":"` + audURL + `"},"filename":"saida.wav"},
			{"type":"file","file":{"file_data":"data:application/pdf;base64,` + v6ecB64(v6ecPDF) + `","filename":"rel/a'b.pdf"}},
			{"type":"input_file","url":"` + doc2URL + `","mime_type":"application/pdf","filename":"doc2.pdf"},
			{"type":"output_file","file_url":"` + doc3URL + `","filename":"doc3.pdf"},
			{"type":"video","video_url":{"url":"` + v1URL + `"},"filename":"v1.mp4"},
			{"type":"video_url","url":"` + v2URL + `","mime_type":"video/mp4","filename":"clip;v2.mp4"},
			{"type":"output_video","video_url":{"url":"` + v3URL + `"},"filename":"v3.mp4"},
			{"type":"custom_media","mime_type":"image/png","url":"` + genURL + `","filename":"generic.png"},
			{"type":"annotations","annotations":[{"url":"` + citeURL + `"}]},
			{"type":"url_citation","url":"` + citeURL + `","mime_type":"image/png"},
			{"type":"file_citation","file_id":"file_v6ec","mime_type":"image/png","url":"` + cite2URL + `"}
		]`
		message := `{"role":"assistant","content":` + content +
			`,"audio":{"data":"` + v6ecB64(v6ecMP3) + `","format":"mp3","filename":"fala.mp3"}` +
			`,"images":[{"image_url":"` + msgURL + `","filename":"msg.png"},{"url":"data:image/png;base64,` + v6ecB64(v6ecPNG) + `","filename":"inline.png"}]}`
		// A second choice with its own text and images: only choices[0] decodes.
		envelope := json.RawMessage(`{"model":"v6ec-model","choices":[{"finish_reason":"stop","message":` + message + `},` +
			`{"finish_reason":"length","message":{"role":"assistant","content":"SEGUNDA","images":[{"url":"` + segURL + `"}]}}],` +
			`"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)

		resp, err := extractChat(envelope, v6ecKey)
		require.NoError(t, err)
		assert.Equal(t, "AB", resp.Content, "partes text concatenam sem separador; a segunda choice não entra")
		assert.Equal(t, "v6ec-model", resp.Model)
		assert.Equal(t, "stop", resp.FinishReason, "finish_reason da primeira choice")
		assert.Equal(t, 3, resp.PromptTokens)
		assert.Equal(t, 2, resp.CompTokens)
		assert.Equal(t, 5, resp.TokensUsed)
		assert.Equal(t, []service.MediaAttachment{
			{Type: "image", Filename: "img.png", URL: imgURL},
			{Type: "image", Filename: "alt.png", URL: altURL}, // alternativa aninhada inválida não mascara a url direta
			{Type: "audio", MimeType: "audio/wav", Filename: "voz.wav", Data: v6ecWAV, SizeBytes: int64(len(v6ecWAV))},
			{Type: "audio", MimeType: "audio/wav", Filename: "entrada.wav", Data: v6ecWAV, SizeBytes: int64(len(v6ecWAV))},
			{Type: "audio", Filename: "saida.wav", URL: audURL},
			{Type: "document", MimeType: "application/pdf", Filename: "rel_a_b.pdf", Data: v6ecPDF, SizeBytes: int64(len(v6ecPDF))},
			{Type: "document", MimeType: "application/pdf", Filename: "doc2.pdf", URL: doc2URL},
			{Type: "document", Filename: "doc3.pdf", URL: doc3URL},
			{Type: "video", Filename: "v1.mp4", URL: v1URL},
			{Type: "video", MimeType: "video/mp4", Filename: "clip_v2.mp4", URL: v2URL},
			{Type: "video", Filename: "v3.mp4", URL: v3URL},
			{Type: "image", MimeType: "image/png", Filename: "generic.png", URL: genURL},
			{Type: "audio", MimeType: "audio/mpeg", Filename: "fala.mp3", Data: v6ecMP3, SizeBytes: int64(len(v6ecMP3))},
			{Type: "image", Filename: "msg.png", URL: msgURL},
			{Type: "image", MimeType: "image/png", Filename: "inline.png", Data: v6ecPNG, SizeBytes: int64(len(v6ecPNG))},
		}, resp.Attachments, "ordem de resposta: aliases do content, depois message.audio e message.images")
		assert.Empty(t, resp.AttachmentIssues, "annotations/url_citation/file_citation nunca contam como candidatos, mesmo com MIME")
	})

	t.Run("intercalados_preservam_irmaos", func(t *testing.T) {
		const (
			b1URL = "https://cdn.v6ec.example/b1.png"
			b2URL = "https://cdn.v6ec.example/b2.mp4"
			b3URL = "https://cdn.v6ec.example/b3.png"
		)
		// Wrong-typed fields (file:123, audio.data:123, images url:123), invalid
		// candidates (invalid base64, ftp URL) and undetectable bytes interleave
		// with valid items: only the valid media passes and every discard keeps
		// its 1-based index, counting media candidates only.
		message := `{"role":"assistant","content":[
			{"type":"text","text":"ok"},
			{"type":"image_url","image_url":{"url":"` + b1URL + `"},"filename":"b1.png"},
			{"type":"file","file":123},
			{"type":"audio","data":"!!not-base64!!"},
			{"type":"input_audio","input_audio":{"data":"` + v6ecB64(v6ecWAV) + `","format":"wav","filename":"entrada2.wav"}},
			{"type":"image_url","image_url":{"url":"data:image/png;base64,` + v6ecB64(v6ecZeros) + `"},"filename":"ruim.png"},
			{"type":"output_file","url":"ftp://v6ec-bad.example/x.pdf"},
			{"type":"video","video_url":{"url":"` + b2URL + `"},"filename":"b2.mp4"}
		],"audio":{"data":123},"images":[{"url":123},{"image_url":{"url":"` + b3URL + `"},"filename":"b3.png"}]}`

		resp, err := extractChat(v6ecEnvelope(message), v6ecKey)
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, []service.MediaAttachment{
			{Type: "image", Filename: "b1.png", URL: b1URL},
			{Type: "audio", MimeType: "audio/wav", Filename: "entrada2.wav", Data: v6ecWAV, SizeBytes: int64(len(v6ecWAV))},
			{Type: "video", Filename: "b2.mp4", URL: b2URL},
			{Type: "image", Filename: "b3.png", URL: b3URL},
		}, resp.Attachments, "irmãs sobrevivem a audio malformado e a imagem malformada")
		assert.Equal(t, []service.OutputAttachmentIssue{
			{Index: 2, Reason: "invalid_part"},      // file:123
			{Index: 3, Reason: "invalid_media"},     // base64 inválido
			{Index: 5, Reason: "undetectable_mime"}, // bytes zeros com MIME declarado
			{Index: 6, Reason: "invalid_media"},     // ftp
			{Index: 8, Reason: "invalid_part"},      // message.audio malformado
			{Index: 9, Reason: "invalid_part"},      // item de images malformado
		}, resp.AttachmentIssues)
	})

	t.Run("midia_sem_texto_passa", func(t *testing.T) {
		const url = "https://cdn.v6ec.example/solitaria.png"
		message := `{"role":"assistant","content":[{"type":"image_url","image_url":{"url":"` + url + `"},"filename":"solitaria.png"}]}`
		resp, err := extractChat(v6ecEnvelope(message), v6ecKey)
		require.NoError(t, err)
		assert.Empty(t, resp.Content)
		assert.Equal(t, []service.MediaAttachment{{Type: "image", Filename: "solitaria.png", URL: url}}, resp.Attachments)
		assert.Empty(t, resp.AttachmentIssues)
	})

	t.Run("sem_choices", func(t *testing.T) {
		for _, envelope := range []string{
			`{"model":"v6ec-model","usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`,
			`{"model":"v6ec-model","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`,
		} {
			resp, err := extractChat(json.RawMessage(envelope), v6ecKey)
			require.Error(t, err, envelope)
			assert.ErrorIs(t, err, custombody.ErrInvalidResponse)
			assert.Nil(t, resp)
		}
	})

	t.Run("vazio_sem_midia", func(t *testing.T) {
		for _, message := range []string{
			`{"role":"assistant","content":""}`,
			`{"role":"assistant"}`,
			`{"role":"assistant","content":null}`,
		} {
			resp, err := extractChat(v6ecEnvelope(message), v6ecKey)
			require.Error(t, err, message)
			assert.ErrorIs(t, err, custombody.ErrInvalidResponse)
			assert.Nil(t, resp)
		}
	})

	t.Run("chave_dividida_entre_textos", func(t *testing.T) {
		// The parts only form the normalized key after concatenation, so the
		// decoder must re-check the concatenated text (R9: the error never
		// echoes the key).
		message := `{"role":"assistant","content":[{"type":"text","text":"sk-v6ec-"},{"type":"text","text":"normalized-key"}]}`
		resp, err := extractChat(v6ecEnvelope(message), v6ecKey)
		require.Error(t, err)
		assert.ErrorIs(t, err, custombody.ErrCredentialLeak)
		assert.Nil(t, resp)
		assert.NotContains(t, err.Error(), v6ecKey)
	})

	t.Run("chave_vazia_nao_rejeita_texto", func(t *testing.T) {
		// Tokenless custom endpoint: the empty key must never match any text.
		resp, err := extractChat(v6ecEnvelope(`{"role":"assistant","content":"ok"}`), "")
		require.NoError(t, err)
		assert.Equal(t, "ok", resp.Content)
	})

	t.Run("log_descarte_sanitizado", func(t *testing.T) {
		if os.Getenv(v6ecLogChild) != "1" {
			cmd := exec.Command(os.Args[0], "-test.run=^TestV6ExtractChat$/^log_descarte_sanitizado$")
			cmd.Env = append(os.Environ(), v6ecLogChild+"=1")
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", out)
			text := string(out)

			var events []map[string]any
			for _, line := range strings.Split(text, "\n") {
				line = strings.TrimSpace(line)
				if !strings.HasPrefix(line, "{") {
					continue
				}
				var entry map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &entry), line)
				if entry["msg"] == v6ecSkipLog {
					events = append(events, entry)
				}
			}
			require.Len(t, events, 3, "um evento por descarte na rejeição total")
			assert.EqualValues(t, 1, events[0]["attachment_index"])
			assert.Equal(t, "undetectable_mime", events[0]["reason"])
			assert.EqualValues(t, 2, events[1]["attachment_index"])
			assert.Equal(t, "invalid_media", events[1]["reason"])
			assert.EqualValues(t, 3, events[2]["attachment_index"])
			assert.Equal(t, "invalid_media", events[2]["reason"])
			for _, forbidden := range []string{
				"v6ec-bad.example", "v6ec-secret", "x?sig=", "segredo.pdf",
				"image/png", "application/pdf", "!!not-base64!!", v6ecKey,
				v6ecB64(v6ecZeros),
			} {
				assert.NotContains(t, text, forbidden, "log sanitizado: só índice/motivo fechado")
			}
			return
		}

		require.NoError(t, logger.Init("warn", "json"))
		// Total rejection: no text, no valid media, three discards.
		message := `{"role":"assistant","content":[
			{"type":"image_url","image_url":{"url":"data:image/png;base64,` + v6ecB64(v6ecZeros) + `"},"filename":"x?sig=v6ec-secret"},
			{"type":"output_file","url":"ftp://v6ec-bad.example/x.pdf","mime_type":"application/pdf","filename":"segredo.pdf"},
			{"type":"audio","data":"!!not-base64!!"}
		]}`
		resp, err := extractChat(v6ecEnvelope(message), v6ecKey)
		require.Error(t, err)
		assert.ErrorIs(t, err, custombody.ErrInvalidResponse)
		assert.Nil(t, resp)
	})
}
