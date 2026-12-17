package outbound

import (
	"context"
	"fmt"
	"testing"

	"github.com/msgfy/linktor/pkg/plugin"
)

type fakeAdapter struct {
	*plugin.BaseAdapter
	lastMsg *plugin.OutboundMessage
	result  *plugin.SendResult
	err     error
}

func newFakeAdapter(result *plugin.SendResult) *fakeAdapter {
	return &fakeAdapter{
		BaseAdapter: plugin.NewBaseAdapter(plugin.ChannelTypeWebChat, nil),
		result:      result,
	}
}

func (f *fakeAdapter) Connect(ctx context.Context) error    { return nil }
func (f *fakeAdapter) Disconnect(ctx context.Context) error { return nil }
func (f *fakeAdapter) SendMessage(ctx context.Context, msg *plugin.OutboundMessage) (*plugin.SendResult, error) {
	f.lastMsg = msg
	return f.result, f.err
}

type fakeRegistry struct {
	byID   map[string]plugin.ChannelAdapter
	byType map[plugin.ChannelType]plugin.ChannelAdapter
}

func (r *fakeRegistry) GetAdapterByChannelID(id string) (plugin.ChannelAdapter, error) {
	if a, ok := r.byID[id]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("not found")
}
func (r *fakeRegistry) GetAdapter(t plugin.ChannelType) (plugin.ChannelAdapter, error) {
	if a, ok := r.byType[t]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("not found")
}

func newPluginSender(reg AdapterRegistry) Sender {
	f := NewPluginSenderFactory("webchat", reg)
	s, _ := f.New(nil)
	return s
}

func TestPluginSenderDeliversViaPerChannelAdapter(t *testing.T) {
	fa := newFakeAdapter(&plugin.SendResult{Success: true, ExternalID: "ext-1"})
	reg := &fakeRegistry{byID: map[string]plugin.ChannelAdapter{"c1": fa}}
	s := newPluginSender(reg)

	rec, err := s.Send(context.Background(), &Message{
		ChannelID: "c1", To: "sess-1", Content: Text{Body: "hi"},
	})
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if rec.ProviderMessageID != "ext-1" {
		t.Fatalf("receipt id: %q", rec.ProviderMessageID)
	}
	if fa.lastMsg.RecipientID != "sess-1" || fa.lastMsg.Content != "hi" || fa.lastMsg.ContentType != plugin.ContentTypeText {
		t.Fatalf("translated msg wrong: %+v", fa.lastMsg)
	}
}

func TestPluginSenderFallsBackToTypeAdapter(t *testing.T) {
	fa := newFakeAdapter(&plugin.SendResult{Success: true, ExternalID: "ext-2"})
	reg := &fakeRegistry{byType: map[plugin.ChannelType]plugin.ChannelAdapter{plugin.ChannelTypeWebChat: fa}}
	s := newPluginSender(reg)

	rec, err := s.Send(context.Background(), &Message{ChannelID: "cX", To: "sess", Content: Text{Body: "yo"}})
	if err != nil || rec.ProviderMessageID != "ext-2" {
		t.Fatalf("fallback failed: rec=%v err=%v", rec, err)
	}
}

func TestPluginSenderNoAdapterIsTransient(t *testing.T) {
	s := newPluginSender(&fakeRegistry{})
	_, err := s.Send(context.Background(), &Message{ChannelID: "c1", To: "s", Content: Text{Body: "x"}})
	if err == nil {
		t.Fatal("expected error when no live adapter")
	}
	if IsPermanent(err) {
		t.Fatal("missing live adapter should be transient (retryable), not permanent")
	}
}

func TestPluginSenderFailedResultIsError(t *testing.T) {
	fa := newFakeAdapter(&plugin.SendResult{Success: false, Error: "client not connected"})
	reg := &fakeRegistry{byID: map[string]plugin.ChannelAdapter{"c1": fa}}
	s := newPluginSender(reg)
	if _, err := s.Send(context.Background(), &Message{ChannelID: "c1", To: "s", Content: Text{Body: "x"}}); err == nil {
		t.Fatal("expected error on unsuccessful send")
	}
}

func TestToPluginMessageMedia(t *testing.T) {
	out := toPluginMessage(&Message{
		To:      "s",
		Content: Media{Type: MediaImage, URL: "https://x/y.png", Caption: "cap"},
	})
	if out.ContentType != plugin.ContentTypeImage || out.Content != "cap" || out.Metadata["media_url"] != "https://x/y.png" {
		t.Fatalf("media mapping wrong: %+v", out)
	}
}

// Plugin adapters deliver msg.Attachments; media that only rode in the metadata reached the
// webchat client as a bare caption.
func TestToPluginMessageMediaCarriesAttachment(t *testing.T) {
	out := toPluginMessage(&Message{
		To:      "s",
		Content: Media{Type: MediaDocument, URL: "https://x/y.pdf", Filename: "y.pdf"},
	})
	if len(out.Attachments) != 1 {
		t.Fatalf("expected one attachment, got %+v", out.Attachments)
	}
	if a := out.Attachments[0]; a.Type != "document" || a.URL != "https://x/y.pdf" || a.Filename != "y.pdf" {
		t.Fatalf("attachment mapping wrong: %+v", a)
	}
}

func TestToPluginMessageInteractiveFallsBackToBody(t *testing.T) {
	out := toPluginMessage(&Message{
		To:      "s",
		Content: Interactive{Body: "Escolha", Buttons: []InteractiveButton{{ID: "1", Title: "Sim"}}},
	})
	if out.ContentType != plugin.ContentTypeText || out.Content != "Escolha" {
		t.Fatalf("interactive mapping wrong: %+v", out)
	}
}

// reactingAdapter also implements the optional plugin.ReactionSender capability.
type reactingAdapter struct {
	*fakeAdapter
	lastReaction *plugin.OutboundReaction
	reactionErr  error
}

func (r *reactingAdapter) SendReaction(_ context.Context, reaction *plugin.OutboundReaction) error {
	r.lastReaction = reaction
	return r.reactionErr
}

func reactionMessage() *Message {
	return &Message{
		ID:        "m-1",
		ChannelID: "ch-1",
		To:        "5511999999999",
		Content:   Reaction{TargetExternalID: "WA-EXTERNAL-1", Emoji: "👍"},
	}
}

// A reaction must reach the provider through SendReaction — never as a text message, which would
// drop a stray emoji into the customer's chat.
func TestPluginSenderDeliversReaction(t *testing.T) {
	adapter := &reactingAdapter{fakeAdapter: newFakeAdapter(&plugin.SendResult{Success: true})}
	s := &pluginSender{
		channelType: "whatsapp",
		registry:    &fakeRegistry{byID: map[string]plugin.ChannelAdapter{"ch-1": adapter}},
	}

	if _, err := s.Send(context.Background(), reactionMessage()); err != nil {
		t.Fatalf("send: %v", err)
	}

	if adapter.lastReaction == nil {
		t.Fatal("SendReaction not called — reaction never reaches the provider")
	}
	if adapter.lastReaction.TargetMessageID != "WA-EXTERNAL-1" {
		t.Errorf("target = %q, want WA-EXTERNAL-1", adapter.lastReaction.TargetMessageID)
	}
	if adapter.lastReaction.Emoji != "👍" {
		t.Errorf("emoji = %q", adapter.lastReaction.Emoji)
	}
	if adapter.lastMsg != nil {
		t.Error("reaction must not be sent as a message")
	}
}

// An adapter whose provider has no reactions skips it instead of failing the delivery forever.
func TestPluginSenderSkipsReactionWhenUnsupported(t *testing.T) {
	adapter := newFakeAdapter(&plugin.SendResult{Success: true})
	s := &pluginSender{
		channelType: "sms",
		registry:    &fakeRegistry{byID: map[string]plugin.ChannelAdapter{"ch-1": adapter}},
	}

	if _, err := s.Send(context.Background(), reactionMessage()); err != nil {
		t.Fatalf("send should ack, got %v", err)
	}
	if adapter.lastMsg != nil {
		t.Error("must not fall back to sending the emoji as text")
	}
}

// A provider failure is returned so the worker retries it.
func TestPluginSenderPropagatesReactionError(t *testing.T) {
	adapter := &reactingAdapter{
		fakeAdapter: newFakeAdapter(&plugin.SendResult{Success: true}),
		reactionErr: fmt.Errorf("socket closed"),
	}
	s := &pluginSender{
		channelType: "whatsapp",
		registry:    &fakeRegistry{byID: map[string]plugin.ChannelAdapter{"ch-1": adapter}},
	}

	if _, err := s.Send(context.Background(), reactionMessage()); err == nil {
		t.Fatal("expected the provider error to propagate for retry")
	}
}

// A imagem enviada pela API chegava ao WhatsApp com Mimetype vazio, porque o tipo
// se perdia aqui: a mídia saía da tradução sem ele. O documento passava; a imagem não.
func TestToPluginMessageMediaCarriesMimeType(t *testing.T) {
	out := toPluginMessage(&Message{
		To:      "s",
		Content: Media{Type: MediaImage, URL: "https://x/foto", Filename: "foto.jpg", MimeType: "image/jpeg"},
	})
	if len(out.Attachments) != 1 || out.Attachments[0].MimeType != "image/jpeg" {
		t.Fatalf("o tipo do arquivo tem de chegar ao anexo: %+v", out.Attachments)
	}
	if out.Metadata["mime_type"] != "image/jpeg" {
		t.Fatalf("e à metadata, para quem lê por ela: %+v", out.Metadata)
	}
}

// interactiveAdapter also implements the optional plugin.InteractiveSender capability.
type interactiveAdapter struct {
	*fakeAdapter
	lastInteractive *plugin.OutboundInteractive
}

func (i *interactiveAdapter) SendInteractive(_ context.Context, msg *plugin.OutboundInteractive) (*plugin.SendResult, error) {
	i.lastInteractive = msg
	return &plugin.SendResult{Success: true, ExternalID: "WA-INT-1"}, nil
}

func interactiveMessage() *Message {
	return &Message{
		ID:        "m-1",
		ChannelID: "ch-1",
		To:        "5511999999999",
		Content: Interactive{Body: "Como podemos ajudar?", Buttons: []InteractiveButton{
			{ID: "vendas", Title: "Vendas"}, {ID: "suporte", Title: "Suporte"},
		}},
	}
}

// The options must reach an adapter that can offer them. Flattened to the body, the customer got the
// question with none of its answers.
func TestPluginSenderDeliversInteractiveOptions(t *testing.T) {
	adapter := &interactiveAdapter{fakeAdapter: newFakeAdapter(&plugin.SendResult{Success: true})}
	s := &pluginSender{
		channelType: "whatsapp",
		registry:    &fakeRegistry{byID: map[string]plugin.ChannelAdapter{"ch-1": adapter}},
	}

	receipt, err := s.Send(context.Background(), interactiveMessage())
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if receipt.ProviderMessageID != "WA-INT-1" {
		t.Errorf("provider id = %q, want WA-INT-1", receipt.ProviderMessageID)
	}
	got := adapter.lastInteractive
	if got == nil {
		t.Fatal("SendInteractive not called — options never reach the adapter")
	}
	if got.RecipientID != "5511999999999" || got.Body != "Como podemos ajudar?" {
		t.Errorf("recipient/body wrong: %+v", got)
	}
	if len(got.Options) != 2 || got.Options[0].ID != "vendas" || got.Options[1].Title != "Suporte" {
		t.Errorf("options wrong: %+v", got.Options)
	}
	if adapter.lastMsg != nil {
		t.Error("interactive must not also go out as a plain message")
	}
}

// An adapter without the capability still gets the body as text, so nothing is dropped.
func TestPluginSenderInteractiveFallsBackToBodyWhenUnsupported(t *testing.T) {
	adapter := newFakeAdapter(&plugin.SendResult{Success: true})
	s := &pluginSender{
		channelType: "webchat",
		registry:    &fakeRegistry{byID: map[string]plugin.ChannelAdapter{"ch-1": adapter}},
	}

	if _, err := s.Send(context.Background(), interactiveMessage()); err != nil {
		t.Fatalf("send: %v", err)
	}
	if adapter.lastMsg == nil || adapter.lastMsg.ContentType != plugin.ContentTypeText || adapter.lastMsg.Content != "Como podemos ajudar?" {
		t.Fatalf("fallback wrong: %+v", adapter.lastMsg)
	}
}

func TestToPluginMessageMediaGroupKeepsAllAttachmentsInOrder(t *testing.T) {
	out := toPluginMessage(&Message{
		To: "s",
		Content: MediaGroup{Caption: "álbum", Items: []Media{
			{Type: MediaImage, URL: "https://x/1.png", MimeType: "image/png"},
			{Type: MediaImage, URL: "https://x/2.png", MimeType: "image/png"},
			{Type: MediaDocument, URL: "https://x/3.pdf", Filename: "3.pdf"},
		}},
	})
	if out.ContentType != plugin.ContentTypeImage || out.Content != "álbum" {
		t.Fatalf("header mapping wrong: %+v", out)
	}
	if len(out.Attachments) != 3 {
		t.Fatalf("expected 3 attachments, got %+v", out.Attachments)
	}
	wantURLs := []string{"https://x/1.png", "https://x/2.png", "https://x/3.pdf"}
	for i, a := range out.Attachments {
		if a.URL != wantURLs[i] {
			t.Fatalf("attachment %d = %q, want %q", i, a.URL, wantURLs[i])
		}
	}
}
