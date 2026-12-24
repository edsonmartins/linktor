package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/msgfy/linktor/internal/outbound"
)

func TestClassifyError(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		permanent bool
	}{
		{"400 bad request", &tgbotapi.Error{Code: 400, Message: "bad request"}, true},
		{"403 blocked", &tgbotapi.Error{Code: 403, Message: "bot blocked"}, true},
		{"429 rate limit", &tgbotapi.Error{Code: 429, Message: "too many"}, false},
		{"500 server", &tgbotapi.Error{Code: 500, Message: "internal"}, false},
		{"network", errors.New("dial tcp"), false},
		{"already permanent", outbound.Permanentf("bad chat"), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := outbound.IsPermanent(classifyError(c.err)); got != c.permanent {
				t.Fatalf("classifyError(%v) permanent=%v, want %v", c.err, got, c.permanent)
			}
		})
	}
}

func TestSenderFactoryRequiresBotToken(t *testing.T) {
	f := NewSenderFactory()
	if f.ChannelType() != "telegram" {
		t.Fatalf("unexpected channel type %q", f.ChannelType())
	}
	// Missing bot_token must fail without any network call.
	if _, err := f.New(map[string]string{}); err == nil {
		t.Fatal("expected error when bot_token is missing")
	}
}

func TestSenderMediaGroupSendsAlbumWithCaptionOnFirst(t *testing.T) {
	var media []map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"test","username":"testbot"}}`))
		case strings.HasSuffix(r.URL.Path, "/sendMediaGroup"):
			_ = r.ParseForm()
			if raw := r.FormValue("media"); raw != "" {
				if err := json.Unmarshal([]byte(raw), &media); err != nil {
					t.Errorf("unmarshal media: %v", err)
				}
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"message_id":101,"chat":{"id":42}},{"message_id":102,"chat":{"id":42}}]}`))
		default:
			t.Errorf("unexpected telegram path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	bot, err := tgbotapi.NewBotAPIWithAPIEndpoint("TOKEN", srv.URL+"/bot%s/%s")
	if err != nil {
		t.Fatalf("bot api: %v", err)
	}
	s := &telegramSender{client: &Client{api: bot, botToken: "TOKEN", httpClient: srv.Client(), apiBaseURL: srv.URL}}
	rec, err := s.Send(context.Background(), &outbound.Message{
		To: "42",
		Content: outbound.MediaGroup{Caption: "álbum", Items: []outbound.Media{
			{Type: outbound.MediaImage, URL: "https://cdn/1.jpg", Filename: "1.jpg"},
			{Type: outbound.MediaVideo, URL: "https://cdn/2.mp4", Filename: "2.mp4"},
		}},
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if rec.ProviderMessageID != "101" {
		t.Fatalf("receipt = %q, want 101", rec.ProviderMessageID)
	}
	if len(media) != 2 {
		t.Fatalf("media items = %d, want 2: %#v", len(media), media)
	}
	if media[0]["media"] != "https://cdn/1.jpg" || media[0]["caption"] != "álbum" {
		t.Fatalf("first item = %#v", media[0])
	}
	if media[1]["media"] != "https://cdn/2.mp4" {
		t.Fatalf("second item = %#v", media[1])
	}
	if _, has := media[1]["caption"]; has {
		t.Fatalf("caption must be only on the first item: %#v", media[1])
	}
}
