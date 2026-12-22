package email

import (
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/outbound"
	"github.com/msgfy/linktor/pkg/plugin"
)

// The production send path must carry threading, HTML and Reply-To/CC/BCC so an
// agent reply lands in the recipient's existing thread as HTML — the old
// SendText path dropped all of these.
func TestBuildOutboundEmail_PreservesThreadingHTMLAndAddressing(t *testing.T) {
	msg := &outbound.Message{
		To:      "customer@example.com",
		Content: outbound.Text{Body: "reply text"},
		Metadata: map[string]string{
			"subject":     "Re: your question",
			"html_body":   "<p>reply text</p>",
			"in_reply_to": "<msg-1@mail.example.com>",
			"references":  "<root@mail.example.com> <msg-1@mail.example.com>",
			"reply_to":    "support@us.example.com",
			"cc":          "cc1@example.com, cc2@example.com",
			"bcc":         "audit@us.example.com",
		},
	}

	email := buildOutboundEmail(context.Background(), msg)

	assert.Equal(t, []string{"customer@example.com"}, email.To)
	assert.Equal(t, "Re: your question", email.Subject)
	assert.Equal(t, "reply text", email.TextBody)
	assert.Equal(t, "<p>reply text</p>", email.HTMLBody)
	assert.Equal(t, "<msg-1@mail.example.com>", email.InReplyTo)
	assert.Equal(t, "<root@mail.example.com> <msg-1@mail.example.com>", email.References)
	assert.Equal(t, "support@us.example.com", email.ReplyTo)
	assert.Equal(t, []string{"cc1@example.com", "cc2@example.com"}, email.CC)
	assert.Equal(t, []string{"audit@us.example.com"}, email.BCC)
}

// Media is downloaded and attached as real bytes (email providers only send
// attachment Content, never a bare URL).
func TestBuildOutboundEmail_MediaIsFetchedIntoAttachmentBytes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1.4 fake bytes"))
	}))
	defer srv.Close()

	msg := &outbound.Message{
		To:       "customer@example.com",
		Content:  outbound.Media{URL: srv.URL + "/invoice.pdf", Filename: "invoice.pdf", Caption: "see attached"},
		Metadata: map[string]string{"mime_type": "application/pdf"},
	}

	email := buildOutboundEmail(context.Background(), msg)

	assert.Equal(t, "see attached", email.TextBody)
	require.Len(t, email.Attachments, 1)
	assert.Equal(t, "application/pdf", email.Attachments[0].ContentType)
	assert.Equal(t, []byte("%PDF-1.4 fake bytes"), email.Attachments[0].Content)
	assert.NotEmpty(t, email.Attachments[0].Filename)
}

// When the media can't be fetched, the link falls back into the body so the
// media is never silently lost, and no empty content-less attachment is created.
func TestBuildOutboundEmail_MediaFetchFailureFallsBackToBodyLink(t *testing.T) {
	msg := &outbound.Message{
		To:       "customer@example.com",
		Content:  outbound.Media{URL: "http://127.0.0.1:1/nope.pdf", Filename: "nope.pdf", Caption: "see attached"},
		Metadata: map[string]string{"mime_type": "application/pdf"},
	}

	email := buildOutboundEmail(context.Background(), msg)

	assert.Empty(t, email.Attachments)
	assert.Contains(t, email.TextBody, "see attached")
	assert.Contains(t, email.TextBody, "http://127.0.0.1:1/nope.pdf")
}

// provedorFixo devolve sempre o mesmo resultado: serve para testar como o
// sender traduz a resposta de um provedor HTTP.
type provedorFixo struct{ res *SendResult }

func (p provedorFixo) Send(context.Context, *OutboundEmail) (*SendResult, error) { return p.res, nil }
func (provedorFixo) ValidateConfig() error                                       { return nil }
func (provedorFixo) GetProviderName() string                                     { return "fixo" }
func (provedorFixo) TestConnection(context.Context) error                        { return nil }

// Recusa definitiva do provedor (token errado, destinatário não autorizado) vira
// erro permanente; antes era repetida até a fila desistir e a mensagem ficava
// "pendente" para sempre.
func TestSend_RecusaDefinitivaDoProvedorEPermanente(t *testing.T) {
	msg := &outbound.Message{To: "c@example.com", Content: outbound.Text{Body: "hi"}}

	cliente := func(res *SendResult) *Client { return &Client{provider: provedorFixo{res}, config: &Config{}} }

	definitiva := &emailSender{client: cliente(&SendResult{Error: "Mailgun API error (status 403)", Permanent: true})}
	_, err := definitiva.Send(context.Background(), msg)
	assert.True(t, outbound.IsPermanent(err), "%v", err)

	passageira := &emailSender{client: cliente(&SendResult{Error: "Mailgun API error (status 503)"})}
	_, err = passageira.Send(context.Background(), msg)
	assert.Error(t, err)
	assert.False(t, outbound.IsPermanent(err))
}

func TestRespostaDefinitiva(t *testing.T) {
	assert.True(t, respostaDefinitiva(401))
	assert.True(t, respostaDefinitiva(403))
	assert.False(t, respostaDefinitiva(429))
	assert.False(t, respostaDefinitiva(500))
	assert.False(t, respostaDefinitiva(202))
}

func TestTipoDoConteudo(t *testing.T) {
	assert.Equal(t, "image/png", tipoDoConteudo("image/png", "", "x.pdf"), "o da mídia vem primeiro")
	assert.Equal(t, "application/pdf", tipoDoConteudo("", "application/pdf", "x.png"))
	assert.Equal(t, "application/pdf", tipoDoConteudo("", "", "proposta.pdf"), "pela extensão")
	assert.Equal(t, "application/octet-stream", tipoDoConteudo("", "", "semextensao"))
}

// A plain text reply with no threading metadata still produces a valid text email
// (subject falls back to "Message").
func TestBuildOutboundEmail_PlainTextDefaults(t *testing.T) {
	msg := &outbound.Message{To: "c@example.com", Content: outbound.Text{Body: "hi"}}

	email := buildOutboundEmail(context.Background(), msg)

	assert.Equal(t, "Message", email.Subject)
	assert.Equal(t, "hi", email.TextBody)
	assert.Empty(t, email.HTMLBody)
	assert.Empty(t, email.InReplyTo)
	assert.Empty(t, email.Attachments)
}

// Um MediaGroup inteiro é anexado ao mesmo e-mail; um item cujo fetch falha cai
// para link no corpo (texto e HTML) sem perder os demais anexos.
func TestBuildOutboundEmail_MediaGroupFetchesAllAndFallsBackToLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/missing.pdf") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("PDF-" + r.URL.Path))
	}))
	defer srv.Close()

	msg := &outbound.Message{
		To:       "customer@example.com",
		Metadata: map[string]string{"html_body": "<p>documentos</p>"},
		Content: outbound.MediaGroup{
			Caption: "documentos",
			Items: []outbound.Media{
				{Type: outbound.MediaDocument, URL: srv.URL + "/1.pdf", Filename: "1.pdf"},
				{Type: outbound.MediaDocument, URL: srv.URL + "/missing.pdf", Filename: "missing.pdf"},
				{Type: outbound.MediaDocument, URL: srv.URL + "/2.pdf", Filename: "2.pdf"},
			},
		},
	}

	email := buildOutboundEmail(context.Background(), msg)

	require.Len(t, email.Attachments, 2)
	assert.Equal(t, "1.pdf", email.Attachments[0].Filename)
	assert.Equal(t, []byte("PDF-/1.pdf"), email.Attachments[0].Content)
	assert.Equal(t, "2.pdf", email.Attachments[1].Filename)
	assert.Equal(t, []byte("PDF-/2.pdf"), email.Attachments[1].Content)
	assert.Contains(t, email.TextBody, "documentos")
	assert.Contains(t, email.TextBody, srv.URL+"/missing.pdf")

	smtp := &SMTPProvider{config: &Config{FromEmail: "sender@example.com"}}
	wire := smtp.buildMessage(email, "<test@example.com>")
	message, err := mail.ReadMessage(strings.NewReader(string(wire)))
	require.NoError(t, err)
	mediaType, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	require.NoError(t, err)
	require.Equal(t, "multipart/mixed", mediaType)
	body, err := multipart.NewReader(message.Body, params["boundary"]).NextPart()
	require.NoError(t, err)
	require.Contains(t, body.Header.Get("Content-Type"), "text/html")
	decoded, err := io.ReadAll(body)
	require.NoError(t, err)
	require.Contains(t, string(decoded), `<a href="`+srv.URL+`/missing.pdf">`)
}

// O orçamento de e-mail (25 MiB) precisa cobrir a mensagem SMTP serializada, não
// só os bytes Base64 brutos: a mensagem real tem corpo, cabeçalhos e quebras de
// linha, então o estimate deve ser sempre >= o wire e o corte no limite deve
// coincidir nos dois.
func TestSMTPAttachmentBudgetCoversSerializedMessage(t *testing.T) {
	const mib = 1 << 20
	smtp := &SMTPProvider{config: &Config{FromEmail: "sender@example.com"}}
	for _, tc := range []struct {
		name          string
		first, second int
		fits          bool
	}{
		{"fits with MIME overhead", 17 * mib, mib, true},
		{"base64 alone is exactly 25 MiB but wire exceeds", 18 * mib, 768 << 10, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			email := &OutboundEmail{
				To: []string{"customer@example.com"}, Subject: "Proposta",
				TextBody: "curto", HTMLBody: "<p>" + strings.Repeat("=", 4<<10) + "</p>",
			}
			estimate := plugin.DeliveryBodyBytes("email", email.TextBody, email.HTMLBody)
			for _, size := range []int{tc.first, tc.second} {
				att := &Attachment{Filename: "proposta.pdf", ContentType: "application/pdf", Content: make([]byte, size)}
				email.Attachments = append(email.Attachments, att)
				estimate += plugin.AttachmentBudgetBytes("email", plugin.AttachmentInput{
					Filename: att.Filename, MimeType: att.ContentType, SizeBytes: int64(size),
				})
			}
			total := plugin.CapabilitiesFor("email").MaxTotalMediaSize
			wireBytes := int64(len(smtp.buildMessage(email, "<test@example.com>")))
			require.GreaterOrEqual(t, estimate, wireBytes)
			require.Equal(t, tc.fits, wireBytes <= total)
			require.Equal(t, tc.fits, estimate <= total)
		})
	}
}
