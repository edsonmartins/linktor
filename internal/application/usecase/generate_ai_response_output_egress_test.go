package usecase_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateAIResponse_OutputDownloadEgressPolicy(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\npngdata")
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer srv.Close()
	pp := &mmProvider{out: &service.CompletionResponse{Content: "veja", Model: "m", Attachments: []service.MediaAttachment{
		{Type: "image", MimeType: "image/png", Filename: "remote.png", URL: srv.URL + "/out.png", SizeBytes: int64(len(png))},
	}}}
	// Allowed: the AI egress policy permits the loopback test server.
	st := newMMStore()
	u, _ := mmSetup(t, "webchat", &mmMessageRepo{}, pp, st, nil)
	i := mmInput()
	i.Bot = mmBot(entity.AIProviderCustom)
	o, err := u.Execute(context.Background(), i)
	require.NoError(t, err)
	require.Len(t, o.Attachments, 1)
	assert.Equal(t, "remote.png", o.Attachments[0].Filename)
	assert.Equal(t, int32(1), atomic.LoadInt32(&hits))
	require.Len(t, st.snap().objects, 1)

	// Blocked: the same loopback URL is refused when AllowLocal is off.
	st2 := newMMStore()
	u2, _ := mmSetupPolicy(t, "webchat", &mmMessageRepo{}, pp, st2, nil, egress.Policy{})
	i2 := mmInput()
	i2.Bot = mmBot(entity.AIProviderCustom)
	o2, err := u2.Execute(context.Background(), i2)
	require.NoError(t, err)
	assert.Empty(t, o2.Attachments)
	assert.Contains(t, o2.Response, "falha ao obter o arquivo")
	assert.Equal(t, int32(1), atomic.LoadInt32(&hits), "blocked fetch must not reach the server")
	assert.Empty(t, st2.snap().objects)
}
