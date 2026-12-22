package nats

import (
	"errors"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

type fakeProgressMsg struct {
	jetstream.Msg
	beat chan struct{}
}

func (f *fakeProgressMsg) InProgress() error {
	select {
	case f.beat <- struct{}{}:
	default:
	}
	return nil
}

func TestRunWithInProgressSignalsDuringSlowHandler(t *testing.T) {
	msg := &fakeProgressMsg{beat: make(chan struct{}, 1)}
	err := runWithInProgress(msg, 5*time.Millisecond, func() error {
		select {
		case <-msg.beat:
			return nil
		case <-time.After(5 * time.Second):
			return errors.New("handler não recebeu InProgress")
		}
	})
	if err != nil {
		t.Fatalf("runWithInProgress: %v", err)
	}
}

func TestOutboundFetchSize(t *testing.T) {
	if got := outboundFetchSize(ConsumerConfig{outbound: true}); got != 1 {
		t.Fatalf("outbound fetch = %d, want 1", got)
	}
	if got := outboundFetchSize(ConsumerConfig{}); got != 10 {
		t.Fatalf("other fetch = %d, want 10", got)
	}
}

func TestRunWithInProgressPropagatesHandlerError(t *testing.T) {
	msg := &fakeProgressMsg{}
	want := errors.New("handler falhou")
	err := runWithInProgress(msg, time.Hour, func() error { return want })
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}

func TestKeepAliveInterval(t *testing.T) {
	if got := keepAliveInterval(60 * time.Second); got != 20*time.Second {
		t.Fatalf("interval = %v, want 20s", got)
	}
	if got := keepAliveInterval(0); got != 0 {
		t.Fatalf("interval(0) = %v, want 0", got)
	}
	if got := keepAliveInterval(2 * time.Second); got <= 0 {
		t.Fatalf("interval = %v, want > 0", got)
	}
}
