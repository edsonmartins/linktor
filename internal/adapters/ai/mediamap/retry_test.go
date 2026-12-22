package mediamap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/pkg/logger"
)

type testStatusError struct{ status int }

func (e testStatusError) Error() string   { return fmt.Sprintf("status %d", e.status) }
func (e testStatusError) HTTPStatus() int { return e.status }

type wrappedStatusError struct {
	status int
	cause  error
}

func (e wrappedStatusError) Error() string   { return "wrapped" }
func (e wrappedStatusError) HTTPStatus() int { return e.status }
func (e wrappedStatusError) Unwrap() error   { return e.cause }

func TestRetryEligible(t *testing.T) {
	cases := []struct {
		name string
		err  error
		sent int
		want bool
	}{
		{"4xx", testStatusError{400}, 1, true},
		{"429", testStatusError{429}, 1, true},
		{"499", testStatusError{499}, 1, true},
		{"4xx_wrapped", fmt.Errorf("OpenAI completion failed: %w", testStatusError{401}), 2, true},
		{"4xx_reconhecido_embutido", testStatusError{402}, 1, true},
		{"5xx", testStatusError{500}, 1, false},
		{"503", testStatusError{503}, 1, false},
		{"399_fora", testStatusError{399}, 1, false},
		{"200_fora", testStatusError{200}, 1, false},
		{"zero_anexos", testStatusError{400}, 0, false},
		{"anexos_negativos", testStatusError{400}, -1, false},
		{"erro_nil", nil, 1, false},
		{"sem_status", errors.New("API error (401): mensagem"), 1, false},
		{"cancelado", wrappedStatusError{status: 400, cause: context.Canceled}, 1, false},
		{"deadline", wrappedStatusError{status: 400, cause: context.DeadlineExceeded}, 1, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, RetryEligible(tc.err, tc.sent))
		})
	}
}

func TestLogRetryTextOnly(t *testing.T) {
	if os.Getenv("MEDIAMAP_RETRY_LOG_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLogRetryTextOnly$")
		cmd.Env = append(os.Environ(), "MEDIAMAP_RETRY_LOG_CHILD=1")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		text := string(out)
		for _, field := range []string{
			`"msg":"ai_multimodal_retry_text_only"`,
			`"status":400`,
			`"attachment_count":3`,
			`"message_id":"6ba7b810-9dad-11d1-80b4-00c04fd430c8"`,
		} {
			assert.Contains(t, text, field)
		}
		for _, forbidden := range []string{"conversation_id", "attachment_id", "hostile", "https://"} {
			assert.NotContains(t, text, forbidden)
		}
		return
	}

	require.NoError(t, logger.Init("warn", "json"))
	req := &service.CompletionRequest{
		MessageID:      "6ba7b810-9dad-11d1-80b4-00c04fd430c8",
		ConversationID: "6ba7b811-9dad-11d1-80b4-00c04fd430c8",
	}
	LogRetryTextOnly(req, 400, 3)
	req.MessageID = "https://cdn.example/?sig=hostile"
	LogRetryTextOnly(req, 400, 3)
}
