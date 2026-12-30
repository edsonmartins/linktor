package whatsapp_official

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/msgfy/linktor/internal/outbound"
	"github.com/msgfy/linktor/pkg/graphapi"
)

// grafoIndisponivel responde 503 nas primeiras `recusas` chamadas e trava nas
// seguintes até o cliente desistir. Devolve o contador de chamadas.
func grafoIndisponivel(t *testing.T, recusas int32) *atomic.Int32 {
	t.Helper()
	chamadas := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if chamadas.Add(1) > recusas {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"Service temporarily unavailable","code":2}}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv(graphapi.EnvVar, srv.URL)
	return chamadas
}

func verificarComPrazo(t *testing.T, prazo time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), prazo)
	defer cancel()
	_, err := Verificar(ctx, &Config{AccessToken: "tok", PhoneNumberID: "PHONE", APIVersion: "v23.0"})
	require.Error(t, err)
	return err
}

func assertErroDaMetaComPrazo(t *testing.T, err error) {
	t.Helper()
	var apiErr *APIRequestError
	require.ErrorAs(t, err, &apiErr, "a recusa da Meta não pode virar um timeout genérico")
	assert.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode)
	assert.ErrorContains(t, err, "Service temporarily unavailable")
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.False(t, outbound.IsPermanent(classifyError(err)), "segue transitório para o envio")
}

func TestVerificar_PrazoNaEsperaDevolveErroDaMeta(t *testing.T) {
	chamadas := grafoIndisponivel(t, 1)

	err := verificarComPrazo(t, 200*time.Millisecond)

	assertErroDaMetaComPrazo(t, err)
	assert.EqualValues(t, 1, chamadas.Load())
}

func TestVerificar_PrazoNaNovaTentativaDevolveErroDaMeta(t *testing.T) {
	chamadas := grafoIndisponivel(t, 1)

	err := verificarComPrazo(t, 1500*time.Millisecond)

	assertErroDaMetaComPrazo(t, err)
	assert.EqualValues(t, 2, chamadas.Load())
}

func TestVerificar_PrazoSemRespostaMantemErroDeRede(t *testing.T) {
	grafoIndisponivel(t, 0)

	err := verificarComPrazo(t, 100*time.Millisecond)

	var apiErr *APIRequestError
	assert.NotErrorAs(t, err, &apiErr)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorContains(t, err, "request failed")
}
