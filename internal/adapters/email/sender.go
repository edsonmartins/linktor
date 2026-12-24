package email

import (
	"context"
	"errors"
	"fmt"
	"html"
	"mime"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strings"

	mediafetch "github.com/msgfy/linktor/internal/media"
	"github.com/msgfy/linktor/internal/outbound"
)

// SenderFactory builds stateless per-channel Senders for email (SMTP/SendGrid/
// Mailgun/SES/Postmark).
type SenderFactory struct{}

// NewSenderFactory creates an email sender factory.
func NewSenderFactory() *SenderFactory { return &SenderFactory{} }

// ChannelType implements outbound.Factory.
func (SenderFactory) ChannelType() string { return "email" }

// New builds a Sender from a channel's email credentials.
func (SenderFactory) New(creds map[string]string) (outbound.Sender, error) {
	cfg := ConfigFromMap(creds)
	if cfg.FromEmail == "" {
		return nil, fmt.Errorf("from_email is required")
	}
	client, err := NewClient(cfg)
	if err != nil {
		return nil, err
	}
	return &emailSender{client: client}, nil
}

type emailSender struct {
	client *Client
}

func (s *emailSender) Send(ctx context.Context, msg *outbound.Message) (*outbound.Receipt, error) {
	if msg.To == "" {
		return nil, outbound.Permanentf("recipient email is required")
	}

	email := buildOutboundEmail(ctx, msg)
	if email.TextBody == "" && email.HTMLBody == "" && !hasContentAttachment(email.Attachments) {
		return nil, outbound.Permanentf("empty email body")
	}

	res, err := s.client.Send(ctx, email)
	if err != nil {
		return nil, classificarErro(err)
	}
	if res == nil || !res.Success {
		reason := "email send failed"
		if res != nil && res.Error != "" {
			reason = res.Error
		}
		if res != nil && res.Permanent {
			return nil, outbound.Permanentf("%s", reason)
		}
		return nil, fmt.Errorf("%s", reason)
	}
	id := res.MessageID
	if id == "" {
		id = res.ExternalID
	}
	return &outbound.Receipt{ProviderMessageID: id}, nil
}

// buildOutboundEmail maps the unified outbound message onto a full OutboundEmail
// so the production send path preserves threading (In-Reply-To/References), the
// HTML alternative, Reply-To, CC/BCC and media attachments — all previously
// dropped by the text-only SendText path, which broke reply threading and made
// every agent reply start a new thread in the recipient's inbox.
func buildOutboundEmail(ctx context.Context, msg *outbound.Message) *OutboundEmail {
	subject, body := emailSubjectBody(msg)

	email := &OutboundEmail{
		To:         []string{msg.To},
		Subject:    subject,
		TextBody:   body,
		HTMLBody:   msg.Meta("html_body"),
		ReplyTo:    msg.Meta("reply_to"),
		InReplyTo:  msg.Meta("in_reply_to"),
		References: msg.Meta("references"),
	}
	if cc := msg.Meta("cc"); cc != "" {
		email.CC = splitAddresses(cc)
	}
	if bcc := msg.Meta("bcc"); bcc != "" {
		email.BCC = splitAddresses(bcc)
	}

	// A media reply becomes a real attachment. Email providers only send the
	// attachment BYTES (Content) — none of them fetch a bare URL — so download the
	// media and attach it. If the fetch fails, fall back to putting the link in
	// the body so the media is never silently lost.
	attach := func(m outbound.Media) {
		if m.URL == "" {
			return
		}
		data, name, err := mediafetch.FetchMedia(ctx, m.URL, m.Filename)
		if err == nil && len(data) > 0 {
			name = sanitizarNomeAnexo(name)
			email.Attachments = append(email.Attachments, &Attachment{
				Filename:    name,
				ContentType: tipoDoConteudo(m.MimeType, msg.Meta("mime_type"), name),
				Content:     data,
			})
			return
		}
		if email.TextBody != "" {
			email.TextBody += "\n"
		}
		email.TextBody += m.URL
		if email.HTMLBody != "" {
			escaped := html.EscapeString(m.URL)
			if u, err := url.Parse(m.URL); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
				escaped = `<a href="` + escaped + `">` + escaped + `</a>`
			}
			email.HTMLBody += `<p>` + escaped + `</p>`
		}
	}
	switch c := msg.Content.(type) {
	case outbound.Media:
		attach(c)
	case outbound.MediaGroup:
		for _, item := range c.Items {
			attach(item)
		}
	}
	return email
}

// hasContentAttachment reports whether any attachment carries actual bytes, so
// the empty-body guard is not satisfied by a content-less placeholder.
func hasContentAttachment(atts []*Attachment) bool {
	for _, a := range atts {
		if len(a.Content) > 0 {
			return true
		}
	}
	return false
}

// splitAddresses splits a comma-separated address list, trimming whitespace and
// dropping empties.
func splitAddresses(list string) []string {
	parts := strings.Split(list, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// classificarErro separa o que vale repetir (rede, 4xx do servidor) do que não
// vale (5xx: credencial, destinatário, tamanho; e PLAIN sem TLS, que é erro de
// configuração). Sem isto a credencial errada era reenviada até a fila
// desistir, e a mensagem ficava "pendente" para sempre em vez de "falhou".
func classificarErro(err error) error {
	var smtpErr *textproto.Error
	if errors.As(err, &smtpErr) && smtpErr.Code >= 500 {
		return outbound.Permanent(err)
	}
	if strings.Contains(err.Error(), "unencrypted connection") {
		return outbound.Permanent(err)
	}
	return err
}

// tipoDoConteudo escolhe o Content-Type do anexo: o que veio com a mídia, o do
// metadata, a extensão do nome, e por fim o genérico. Vazio saía como
// "Content-Type: ; name=…" e o cliente de email tinha de adivinhar.
func tipoDoConteudo(doMedia, doMetadata, nome string) string {
	for _, c := range []string{doMedia, doMetadata, mime.TypeByExtension(filepath.Ext(nome))} {
		if c != "" {
			return c
		}
	}
	return "application/octet-stream"
}

// sanitizarNomeAnexo aplica media.SafeFilename (limite de 120 runas), mas se o
// truncamento cortar a extensão do nome bruto, recorta a base
// sanitizada para re-anexá-la dentro do limite. Nomes curtos saem inalterados;
// sem nome utilizável cai em "file" (sem extensão).
func sanitizarNomeAnexo(bruto string) string {
	nome := mediafetch.SafeFilename(bruto)
	if nome == "" {
		return "file"
	}
	bruto = strings.Trim(strings.TrimSpace(bruto), " .")
	i := strings.LastIndexByte(bruto, '.')
	if i <= 0 {
		return nome
	}
	limite := 120 - len([]rune(bruto[i:]))
	if limite <= 0 {
		return nome
	}

	// As bordas artificiais mantêm os caracteres internos da extensão ao sanitizá-la.
	sufixo := mediafetch.SafeFilename("x" + bruto[i+1:] + "x")
	ext := "." + sufixo[1:len(sufixo)-1]
	if strings.HasSuffix(nome, ext) {
		return nome
	}

	base := []rune(nome)
	if len(base) > limite {
		base = base[:limite]
	}
	base = []rune(strings.TrimRight(string(base), " ."))
	if len(base) == 0 {
		return nome
	}
	return string(base) + ext
}

// emailSubjectBody derives the subject (from the "subject"/"email_subject"
// metadata, defaulting to "Message") and a text body from the content.
func emailSubjectBody(msg *outbound.Message) (subject, body string) {
	subject = msg.Meta("subject")
	if subject == "" {
		subject = msg.Meta("email_subject")
	}
	if subject == "" {
		subject = "Message"
	}

	switch c := msg.Content.(type) {
	case outbound.Text:
		body = c.Body
	case outbound.Template:
		body = strings.TrimSpace(strings.Join(c.BodyParams, " "))
	case outbound.Media:
		body = strings.TrimSpace(c.Caption)
	case outbound.MediaGroup:
		body = strings.TrimSpace(c.Caption)
	}
	return subject, body
}
