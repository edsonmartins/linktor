package sms

import (
	"errors"
	"testing"

	"github.com/msgfy/linktor/internal/outbound"
	twilioclient "github.com/twilio/twilio-go/client"
)

func TestIsPermanentTwilioError(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		permanent bool
	}{
		{"400 bad request", &twilioclient.TwilioRestError{Status: 400, Code: 21211}, true},
		{"403 forbidden", &twilioclient.TwilioRestError{Status: 403}, true},
		{"429 rate limit", &twilioclient.TwilioRestError{Status: 429}, false},
		{"500 server", &twilioclient.TwilioRestError{Status: 500}, false},
		{"network", errors.New("dial tcp"), false},
	}
	for _, tc := range cases {
		if got := isPermanentTwilioError(tc.err); got != tc.permanent {
			t.Errorf("%s: permanent=%v want %v", tc.name, got, tc.permanent)
		}
	}
}

func TestSMSBodyMediaGroup(t *testing.T) {
	body, urls := smsBody(outbound.MediaGroup{
		Caption: "fotos",
		Items: []outbound.Media{
			{Type: outbound.MediaImage, URL: "https://cdn/1.jpg"},
			{Type: outbound.MediaImage, URL: "https://cdn/2.jpg"},
		},
	})
	if body != "fotos" {
		t.Fatalf("body = %q, want fotos", body)
	}
	if len(urls) != 2 || urls[0] != "https://cdn/1.jpg" || urls[1] != "https://cdn/2.jpg" {
		t.Fatalf("urls = %v", urls)
	}
}
