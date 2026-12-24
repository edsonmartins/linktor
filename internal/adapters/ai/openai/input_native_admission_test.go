package openai

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/adapters/ai/mediamap"
	"github.com/msgfy/linktor/internal/application/service"
)

func TestNativeAdmissionBeyondLimitBlocks(t *testing.T) {
	ntvHoldDefaultPermits(t, mediamap.AdmissionLimit)
	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
	p := ntvProvider(t, api.srv.URL, true)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	resp, err := p.Complete(ctx, ntvImageRequest(mediaSrv.url("/foto.png")))
	assert.Nil(t, resp)
	require.ErrorIs(t, err, context.DeadlineExceeded, "além do limite a admissão bloqueia até o ctx")
	assert.Zero(t, mediaSrv.getsTotal(), "nenhum GET sem permissão de admissão")
	assert.Zero(t, api.postsCount(), "nenhum POST sem permissão de admissão")
}

func TestNativeAdmissionTextOnlyNeverAcquires(t *testing.T) {
	ntvHoldDefaultPermits(t, mediamap.AdmissionLimit)
	api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
	p := ntvProvider(t, api.srv.URL, true)

	t.Run("texto_only", func(t *testing.T) {
		resp, err := ntvComplete(t, p, &service.CompletionRequest{
			Model:    ntvModel,
			Messages: []service.Message{{Role: "user", Content: "ola"}},
		})
		require.NoError(t, err, "texto-only não adquire a admissão")
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, 1, api.postsCount())
		assert.Zero(t, api.getsTotal())
	})

	t.Run("anexo_somente_no_historico", func(t *testing.T) {
		resp, err := ntvComplete(t, p, &service.CompletionRequest{
			Model: ntvModel,
			Messages: []service.Message{
				{Role: "user", Content: "antiga", Attachments: []service.MediaAttachment{ntvImageAtt(api.url("/foto.png"))}},
				{Role: "assistant", Content: "ok"},
				{Role: "user", Content: "atual"},
			},
		})
		require.NoError(t, err, "anexo do histórico não é enviado nem adquire admissão")
		assert.Equal(t, "ok", resp.Content)
		assert.Equal(t, 2, api.postsCount())
		assert.Zero(t, api.getsTotal())
	})
}

func TestNativeAdmissionCancelWhileWaiting(t *testing.T) {
	ntvHoldDefaultPermits(t, mediamap.AdmissionLimit)
	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
	p := ntvProvider(t, api.srv.URL, true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := p.Complete(ctx, ntvImageRequest(mediaSrv.url("/foto.png")))
		done <- err
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled, "ctx cancela a espera na admissão")
	case <-time.After(5 * time.Second):
		t.Fatal("Complete não retornou após cancelar o ctx")
	}
	assert.Zero(t, mediaSrv.getsTotal())
	assert.Zero(t, api.postsCount())
}

func TestNativeAdmissionTwoConversationsCompete(t *testing.T) {
	releaseHeld := ntvHoldDefaultPermits(t, 1) // deixa 1 das 2 vagas livres
	gate := make(chan struct{})
	arrived := make(chan struct{}, 1)
	releaseGate := sync.OnceFunc(func() { close(gate) })

	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	mediaSrv.setGetGate(gate, arrived)
	api := newNtvServer(t, nil, ntvReply{status: http.StatusOK, body: ntvChatOK})
	p := ntvProvider(t, api.srv.URL, true)
	// Cleanup registrado depois dos servidores: em LIFO a liberação do gate roda
	// antes de qualquer srv.Close(), então uma falha de asserção não deixa o
	// Close pendurado no handler bloqueado no GET.
	t.Cleanup(releaseGate)

	// Três conversas distintas (MessageID/ConversationID diferentes) competindo
	// pela mesma admissão processo-wide.
	reqA := ntvImageRequest(mediaSrv.url("/foto.png"))
	reqA.MessageID, reqA.ConversationID = "6ba7b810-9dad-11d1-80b4-00c04fd430a1", "6ba7b811-9dad-11d1-80b4-00c04fd430b1"
	reqB := ntvImageRequest(mediaSrv.url("/foto.png"))
	reqB.MessageID, reqB.ConversationID = "6ba7b810-9dad-11d1-80b4-00c04fd430a2", "6ba7b811-9dad-11d1-80b4-00c04fd430b2"
	reqC := ntvImageRequest(mediaSrv.url("/foto.png"))
	reqC.MessageID, reqC.ConversationID = "6ba7b810-9dad-11d1-80b4-00c04fd430a3", "6ba7b811-9dad-11d1-80b4-00c04fd430b3"

	type outcome struct {
		resp *service.CompletionResponse
		err  error
	}
	doneA := make(chan outcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := p.Complete(ctx, reqA)
		doneA <- outcome{resp: resp, err: err}
	}()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("a primeira conversa não chegou ao GET")
	}

	ctxB, cancelB := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancelB()
	_, errB := p.Complete(ctxB, reqB)
	require.ErrorIs(t, errB, context.DeadlineExceeded, "segunda conversa espera a vaga")
	assert.Equal(t, 1, mediaSrv.getsTotal(), "segunda conversa não fez GET")
	assert.Zero(t, api.postsCount(), "primeira ainda está no GET")

	releaseGate()
	select {
	case out := <-doneA:
		require.NoError(t, out.err)
		require.NotNil(t, out.resp)
		assert.Equal(t, "ok", out.resp.Content)
	case <-time.After(5 * time.Second):
		t.Fatal("a primeira conversa não concluiu")
	}

	// A vaga voltou: uma terceira conversa completa sem deadlock.
	respC, errC := ntvComplete(t, p, reqC)
	require.NoError(t, errC, "vaga liberada pelo defer permite a próxima conversa")
	assert.Equal(t, "ok", respC.Content)
	assert.Equal(t, 2, mediaSrv.getsTotal())
	assert.Equal(t, 2, api.postsCount())

	releaseHeld()
	ntvAcquireAllNow(t, mediamap.AdmissionLimit)
}

func TestNativeAdmissionHeldThroughRetry(t *testing.T) {
	releaseHeld := ntvHoldDefaultPermits(t, 1) // 1 vaga livre
	gate := make(chan struct{})
	arrived := make(chan struct{}, 1)
	releaseGate := sync.OnceFunc(func() { close(gate) })

	mediaSrv := newNtvServer(t, map[string][]byte{"/foto.png": ntvPNG})
	api := newNtvServer(t, nil,
		ntvReply{status: http.StatusBadRequest, body: ntvFailBody},
		ntvReply{status: http.StatusOK, body: ntvChatOK, gate: gate, arrived: arrived},
	)
	p := ntvProvider(t, api.srv.URL, true)
	// Cleanup registrado depois dos servidores: em LIFO a liberação do gate roda
	// antes de qualquer srv.Close(), mesmo em falha de asserção.
	t.Cleanup(releaseGate)

	// Duas conversas distintas competindo pela admissão durante o retry.
	reqA := ntvImageRequest(mediaSrv.url("/foto.png"))
	reqA.MessageID, reqA.ConversationID = "6ba7b810-9dad-11d1-80b4-00c04fd430a4", "6ba7b811-9dad-11d1-80b4-00c04fd430b4"
	reqB := ntvImageRequest(mediaSrv.url("/foto.png"))
	reqB.MessageID, reqB.ConversationID = "6ba7b810-9dad-11d1-80b4-00c04fd430a5", "6ba7b811-9dad-11d1-80b4-00c04fd430b5"

	type outcome struct {
		resp *service.CompletionResponse
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := p.Complete(ctx, reqA)
		done <- outcome{resp: resp, err: err}
	}()
	select {
	case <-arrived:
	case out := <-done:
		t.Fatalf("a completion terminou antes do retry: %v", out.err)
	case <-time.After(5 * time.Second):
		t.Fatal("o POST de retry não chegou ao servidor")
	}
	assert.Equal(t, 2, api.postsCount(), "primeiro POST 400 + retry em voo")

	ctxB, cancelB := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancelB()
	_, errB := p.Complete(ctxB, reqB)
	require.ErrorIs(t, errB, context.DeadlineExceeded, "a admissão segue presa durante o retry")
	assert.Equal(t, 1, mediaSrv.getsTotal(), "concorrente não busca mídia")
	assert.Equal(t, 2, api.postsCount(), "concorrente não POSTa")

	releaseGate()
	select {
	case out := <-done:
		require.NoError(t, out.err)
		require.NotNil(t, out.resp)
		assert.Equal(t, "ok", out.resp.Content)
	case <-time.After(5 * time.Second):
		t.Fatal("a completion com retry não concluiu")
	}
	releaseHeld()
	ntvAcquireAllNow(t, mediamap.AdmissionLimit)
}
