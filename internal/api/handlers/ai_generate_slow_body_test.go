package handlers_test

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateResponse_HTTPDeadlineBoundsSlowBodyRead(t *testing.T) {
	service.SetCustomProviderBuilder(func(*entity.Bot) service.AIProvider {
		return dlProvider{complete: func(context.Context, *service.CompletionRequest) (*service.CompletionResponse, error) {
			return &service.CompletionResponse{Content: "ok", Model: "m"}, nil
		}}
	})
	t.Cleanup(func() { service.SetCustomProviderBuilder(nil) })
	srv := dlServer(t, service.NewAIProviderFactory(), entity.AIProviderCustom, false)

	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	// Send headers and only the start of the declared body, then keep the
	// connection open: the wrapper must abort the body read at the pre-margin
	// deadline (budget 800ms for WriteTimeout 1s) and leave the reserve to
	// answer the request.
	_, err = fmt.Fprintf(conn, "POST /api/v1/ai/generate-response HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: 200\r\n\r\n{\"message_id\":\"msg-1\",")
	require.NoError(t, err)
	start := time.Now()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err, "the handler must answer before the server WriteTimeout")
	defer resp.Body.Close()
	_ = dlError(t, resp, http.StatusBadGateway, "BAD_GATEWAY", "AI generation timed out or was canceled")
	require.True(t, resp.Close)
	assert.Less(t, time.Since(start), time.Second)
}
