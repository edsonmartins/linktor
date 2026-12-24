package nats

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// BotAnalysisRequest represents a request for bot analysis
type BotAnalysisRequest struct {
	MessageID      string            `json:"message_id"`
	ConversationID string            `json:"conversation_id"`
	TenantID       string            `json:"tenant_id"`
	ChannelID      string            `json:"channel_id"`
	Content        string            `json:"content"`
	ContentType    string            `json:"content_type"`
	Metadata       map[string]string `json:"metadata,omitempty"`
	Timestamp      time.Time         `json:"timestamp"`
}

// BotResponseRequest represents a request for bot response generation
type BotResponseRequest struct {
	MessageID      string            `json:"message_id"`
	ConversationID string            `json:"conversation_id"`
	TenantID       string            `json:"tenant_id"`
	ChannelID      string            `json:"channel_id"`
	ContactID      string            `json:"contact_id"`
	BotID          string            `json:"bot_id"`
	Content        string            `json:"content"`
	Metadata       map[string]string `json:"metadata,omitempty"`
	Timestamp      time.Time         `json:"timestamp"`
}

// BotEscalationRequest represents a request to escalate to human agent
type BotEscalationRequest struct {
	ConversationID string    `json:"conversation_id"`
	TenantID       string    `json:"tenant_id"`
	ChannelID      string    `json:"channel_id"`
	ContactID      string    `json:"contact_id"`
	BotID          string    `json:"bot_id"`
	Reason         string    `json:"reason"`
	Priority       string    `json:"priority"`
	Timestamp      time.Time `json:"timestamp"`
}

// BotAnalysisHandler handles bot analysis requests
type BotAnalysisHandler func(ctx context.Context, req *BotAnalysisRequest) error

// BotResponseHandler handles bot response requests
type BotResponseHandler func(ctx context.Context, req *BotResponseRequest) error

// botResponseDeliveryHandler handles one bot response delivery with a context
// derived from the delivery deadline (botResponseBudget from AckWait).
type botResponseDeliveryHandler func(ctx context.Context, msg jetstream.Msg, req *BotResponseRequest) error

// BotEscalationHandler handles bot escalation requests
type BotEscalationHandler func(ctx context.Context, req *BotEscalationRequest) error

// AIConsumer consumes AI-related messages from NATS JetStream
type AIConsumer struct {
	client    *Client
	consumers []jetstream.Consumer

	stopMu    sync.Mutex
	responses []*responseSubscription
}

// responseSubscription tracks one responder subscription so Stop can cancel
// its workers and wait for their in-flight deliveries (and success ACKs).
type responseSubscription struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Stop shares one budget across all workers. Allow a reconnect (2s plus
// jitter) and a server round trip, leaving a second for handler teardown.
const responseStopWait = 5 * time.Second
const responseAckWait = responseStopWait - time.Second

// NewAIConsumer creates a new AI consumer
func NewAIConsumer(client *Client) *AIConsumer {
	return &AIConsumer{
		client:    client,
		consumers: make([]jetstream.Consumer, 0),
	}
}

// EnsureStream ensures the AI stream exists
func (c *AIConsumer) EnsureStream(ctx context.Context) error {
	streamCfg := jetstream.StreamConfig{
		Name:        StreamAI,
		Description: "Linktor AI/Bot processing stream",
		Subjects: []string{
			"linktor.bot.>",
		},
		Retention:    jetstream.WorkQueuePolicy,
		MaxConsumers: -1,
		MaxMsgs:      -1,
		MaxBytes:     -1,
		MaxAge:       24 * time.Hour,
		Storage:      jetstream.FileStorage,
		Replicas:     c.client.streamReplicas,
		Duplicates:   5 * time.Minute,
	}

	_, err := c.client.js.CreateOrUpdateStream(ctx, streamCfg)
	if err != nil {
		return fmt.Errorf("failed to create AI stream: %w", err)
	}

	return nil
}

// SubscribeBotAnalysis subscribes to bot analysis requests
func (c *AIConsumer) SubscribeBotAnalysis(ctx context.Context, handler BotAnalysisHandler) error {
	cfg := ConsumerConfig{
		Stream:        StreamAI,
		Name:          ConsumerAIAnalyzer,
		FilterSubject: SubjectBotAnalyzeAll,
		MaxDeliver:    3,
		AckWait:       30 * time.Second,
		MaxAckPending: 100,
	}

	return c.subscribe(ctx, cfg, func(msg jetstream.Msg) error {
		var req BotAnalysisRequest
		if err := json.Unmarshal(msg.Data(), &req); err != nil {
			return fmt.Errorf("failed to unmarshal bot analysis request: %w", err)
		}
		return handler(ctx, &req)
	})
}

// SubscribeBotResponse subscribes to bot response requests
func (c *AIConsumer) SubscribeBotResponse(ctx context.Context, handler BotResponseHandler) error {
	cfg := ConsumerConfig{
		Stream:        StreamAI,
		Name:          ConsumerAIResponder,
		FilterSubject: SubjectBotResponseAll,
		MaxDeliver:    3,
		AckWait:       60 * time.Second, // Longer timeout for AI calls
		MaxAckPending: 50,
	}

	return c.subscribeResponses(ctx, cfg, func(deliveryCtx context.Context, _ jetstream.Msg, req *BotResponseRequest) error {
		return handler(deliveryCtx, req)
	})
}

// SubscribeBotEscalation subscribes to bot escalation requests
func (c *AIConsumer) SubscribeBotEscalation(ctx context.Context, handler BotEscalationHandler) error {
	cfg := ConsumerConfig{
		Stream:        StreamAI,
		Name:          ConsumerAIEscalation,
		FilterSubject: SubjectBotEscalateAll,
		MaxDeliver:    5,
		AckWait:       30 * time.Second,
		MaxAckPending: 100,
	}

	return c.subscribe(ctx, cfg, func(msg jetstream.Msg) error {
		var req BotEscalationRequest
		if err := json.Unmarshal(msg.Data(), &req); err != nil {
			return fmt.Errorf("failed to unmarshal bot escalation request: %w", err)
		}
		return handler(ctx, &req)
	})
}

// subscribe creates a consumer and starts consuming messages
func (c *AIConsumer) subscribe(ctx context.Context, cfg ConsumerConfig, handler func(jetstream.Msg) error) error {
	consumer, err := c.createConsumer(ctx, cfg)
	if err != nil {
		return err
	}

	// Start consuming in a goroutine
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			default:
				msgs, err := consumer.Fetch(10, jetstream.FetchMaxWait(5*time.Second))
				if err != nil {
					if err == context.Canceled || err == context.DeadlineExceeded {
						continue
					}
					time.Sleep(1 * time.Second)
					continue
				}

				for msg := range msgs.Messages() {
					if err := handler(msg); err != nil {
						if deliveryExhausted(msg, cfg.MaxDeliver) {
							// Final attempt failed: dead-letter instead of
							// silently dropping on the work-queue stream.
							deadLetter(ctx, c.client, cfg.Name, msg, err)
						} else {
							msg.NakWithDelay(5 * time.Second)
						}
					} else {
						msg.Ack()
					}
				}
			}
		}
	}()

	return nil
}

// createConsumer fetches the stream and creates/updates the consumer,
// registering it in the consumer's lifecycle list.
func (c *AIConsumer) createConsumer(ctx context.Context, cfg ConsumerConfig) (jetstream.Consumer, error) {
	stream, err := c.client.js.Stream(ctx, cfg.Stream)
	if err != nil {
		return nil, fmt.Errorf("failed to get stream %s: %w", cfg.Stream, err)
	}

	consumerCfg := jetstream.ConsumerConfig{
		Name:          cfg.Name,
		Durable:       cfg.Name,
		FilterSubject: cfg.FilterSubject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		MaxDeliver:    cfg.MaxDeliver,
		AckWait:       cfg.AckWait,
		MaxAckPending: cfg.MaxAckPending,
		DeliverPolicy: jetstream.DeliverAllPolicy,
	}

	consumer, err := stream.CreateOrUpdateConsumer(ctx, consumerCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create consumer %s: %w", cfg.Name, err)
	}

	c.consumers = append(c.consumers, consumer)

	return consumer, nil
}

// =============================================================================
// Concurrent bot.response consumer with per-conversation FIFO admission
// =============================================================================

// botResponseSlot serializes the responses of one tenant+conversation. Waiters
// are served FIFO. Local to the subscription; no distributed lock between replicas.
type botResponseSlot struct {
	mu    sync.Mutex
	held  bool
	queue []chan struct{}
	refs  int
}

// botResponseSlots holds the conversation slots of one response subscription.
// It does not order between replicas nor producers external to the response consumer.
type botResponseSlots struct {
	mu             sync.Mutex
	byConversation map[[2]string]*botResponseSlot
}

// botResponseTicket is the reserved position of one delivery in the FIFO queue
// of the conversation.
type botResponseTicket struct {
	slots *botResponseSlots
	key   [2]string
	slot  *botResponseSlot
	ready chan struct{} // nil when reserve granted the slot immediately
}

// reserve registers a FIFO position without blocking; it must be called in
// delivery order. Never holds slots.mu and slot.mu simultaneously.
func (s *botResponseSlots) reserve(key [2]string) *botResponseTicket {
	s.mu.Lock()
	if s.byConversation == nil {
		s.byConversation = make(map[[2]string]*botResponseSlot)
	}
	slot := s.byConversation[key]
	if slot == nil {
		slot = &botResponseSlot{}
		s.byConversation[key] = slot
	}
	slot.refs++
	s.mu.Unlock()

	slot.mu.Lock()
	if !slot.held && len(slot.queue) == 0 {
		slot.held = true
		slot.mu.Unlock()
		return &botResponseTicket{slots: s, key: key, slot: slot}
	}
	ready := make(chan struct{})
	slot.queue = append(slot.queue, ready)
	slot.mu.Unlock()
	return &botResponseTicket{slots: s, key: key, slot: slot, ready: ready}
}

// wait blocks until the slot is delivered to this ticket or ctx ends. Success
// requires a release. On error the ticket is already cleaned (removed from the
// queue or passed on) and must not be released again. Both select branches
// converge to ctx.Err() plus pass-through (release), so a grant racing with the
// cancellation is always passed to the next waiter in the queue.
func (t *botResponseTicket) wait(ctx context.Context) error {
	if t.ready == nil {
		if err := ctx.Err(); err != nil {
			t.release()
			return err
		}
		return nil
	}

	select {
	case <-t.ready:
		if err := ctx.Err(); err != nil {
			t.release()
			return err
		}
		return nil
	case <-ctx.Done():
		err := ctx.Err()
		t.slot.mu.Lock()
		queued := false
		for i, ch := range t.slot.queue {
			if ch == t.ready {
				t.slot.queue = append(t.slot.queue[:i], t.slot.queue[i+1:]...)
				queued = true
				break
			}
		}
		t.slot.mu.Unlock()
		if !queued {
			// Slot already delivered to this ticket: pass it on.
			t.release()
			return err
		}
		// Canceled waiter leaves the queue without consuming the slot.
		t.slots.mu.Lock()
		t.slot.refs--
		if t.slot.refs == 0 {
			delete(t.slots.byConversation, t.key)
		}
		t.slots.mu.Unlock()
		return err
	}
}

// release delivers the slot to the next FIFO waiter or frees it, and drops the
// reference. Never holds slots.mu and slot.mu simultaneously.
func (t *botResponseTicket) release() {
	t.slot.mu.Lock()
	if len(t.slot.queue) > 0 {
		next := t.slot.queue[0]
		t.slot.queue = t.slot.queue[1:]
		close(next)
	} else {
		t.slot.held = false
	}
	t.slot.mu.Unlock()

	t.slots.mu.Lock()
	t.slot.refs--
	if t.slot.refs == 0 {
		delete(t.slots.byConversation, t.key)
	}
	t.slots.mu.Unlock()
}

// acquire = reserve(key) + wait(ctx); on success it returns the closure that
// calls release.
func (s *botResponseSlots) acquire(ctx context.Context, key [2]string) (func(), error) {
	ticket := s.reserve(key)
	if err := ticket.wait(ctx); err != nil {
		return nil, err
	}
	return ticket.release, nil
}

// botResponseBudget is the budget from delivery to completion: AckWait minus a
// 10s reserve limited to AckWait/6 (60s -> 50s; 6s -> 5s; <=0 -> 0).
func botResponseBudget(ackWait time.Duration) time.Duration {
	if ackWait <= 0 {
		return 0
	}
	reserve := 10 * time.Second
	if ackWait/6 < reserve {
		reserve = ackWait / 6
	}
	return ackWait - reserve
}

// responseMsg delegates everything except NakWithDelay: at the final Nak
// decision, if the subscription is already canceled it returns that error
// without emitting a Nak. This covers the 30s Nak after a DLQ publish failure
// (consumer.go deadLetter) without changing the helper nor other consumers.
// Cancellation after the send decision does not undo an already started Nak.
type responseMsg struct {
	jetstream.Msg
	ctx context.Context
}

func (m responseMsg) NakWithDelay(delay time.Duration) error {
	if m.ctx.Err() != nil {
		return m.ctx.Err()
	}
	return m.Msg.NakWithDelay(delay)
}

// completeResponse acks on success, always even in shutdown; on error with a
// live subscription it follows deliveryExhausted -> deadLetter or NakWithDelay
// (5s); on error interrupted by shutdown it leaves the delivery without ACK/Nak
// for redelivery.
func (c *AIConsumer) completeResponse(ctx context.Context, cfg ConsumerConfig, msg jetstream.Msg, err error) {
	if err == nil {
		// Stop can race any success. A buffered publish isn't a broker ACK.
		ackCtx, cancel := context.WithTimeout(context.Background(), responseAckWait)
		defer cancel()
		if ackErr := msg.DoubleAck(ackCtx); ackErr != nil {
			log.Printf("NATS %s: success ACK not confirmed: %v", cfg.Name, ackErr)
		}
		return
	}
	if ctx.Err() != nil {
		return
	}
	wrapped := responseMsg{Msg: msg, ctx: ctx}
	if deliveryExhausted(msg, cfg.MaxDeliver) {
		deadLetter(ctx, c.client, cfg.Name, wrapped, err)
	} else {
		wrapped.NakWithDelay(5 * time.Second)
	}
}

// responseWorker is one worker of subscribeResponses; the subscription shares
// gate and slots among all of them. It allows decorating Fetch in tests.
func (c *AIConsumer) responseWorker(ctx context.Context, cfg ConsumerConfig, consumer jetstream.Consumer, gate chan struct{}, slots *botResponseSlots, handler botResponseDeliveryHandler) {
	for ctx.Err() == nil {
		select {
		case gate <- struct{}{}:
		case <-ctx.Done():
			return
		}
		if ctx.Err() != nil {
			<-gate
			return
		}

		batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(250*time.Millisecond))
		if err != nil {
			<-gate
			if ctx.Err() != nil {
				return
			}
			select {
			case <-time.After(time.Second):
			case <-ctx.Done():
				return
			}
			continue
		}

		msg, ok := <-batch.Messages()
		if !ok {
			<-gate
			continue
		}

		// Deadline from the delivery: decoding, waiting and callback consume the
		// same budget; never created before the read nor recreated after the wait.
		deliveryCtx, cancel := context.WithTimeout(ctx, botResponseBudget(cfg.AckWait))

		var req BotResponseRequest
		decodeErr := json.Unmarshal(msg.Data(), &req)

		var ticket *botResponseTicket
		if decodeErr == nil {
			ticket = slots.reserve([2]string{req.TenantID, req.ConversationID})
		}

		// Invariant: serialized Fetch(1) + reserve before releasing the gate ⇒
		// reserve order = broker delivery order, even with two deliveries already
		// pending before the first slot acquisition; wait/handler outside the gate
		// keep concurrency between different keys.
		<-gate

		if decodeErr != nil {
			cancel()
			c.completeResponse(ctx, cfg, msg, fmt.Errorf("failed to unmarshal bot response request: %w", decodeErr))
			continue
		}

		if err := ticket.wait(deliveryCtx); err != nil {
			cancel()
			c.completeResponse(ctx, cfg, msg, err)
			continue
		}

		err = handler(deliveryCtx, msg, &req)
		ticket.release()
		cancel()
		c.completeResponse(ctx, cfg, msg, err)
	}
}

// subscribeResponses creates the consumer (via createConsumer) and starts
// workers = max(1, MaxAckPending) goroutines sharing the pull gate and the FIFO
// slots of this subscription. The subscription's context is canceled by Stop,
// which also waits (bounded) for the workers to finish.
func (c *AIConsumer) subscribeResponses(ctx context.Context, cfg ConsumerConfig, handler botResponseDeliveryHandler) error {
	consumer, err := c.createConsumer(ctx, cfg)
	if err != nil {
		return err
	}

	subCtx, cancel := context.WithCancel(ctx)
	sub := &responseSubscription{cancel: cancel, done: make(chan struct{})}

	slots := &botResponseSlots{}
	workers := max(1, cfg.MaxAckPending)
	gate := make(chan struct{}, 1)

	var remaining atomic.Int64
	remaining.Store(int64(workers))
	for i := 0; i < workers; i++ {
		go func() {
			c.responseWorker(subCtx, cfg, consumer, gate, slots, handler)
			if remaining.Add(-1) == 0 {
				close(sub.done)
			}
		}()
	}

	c.stopMu.Lock()
	c.responses = append(c.responses, sub)
	c.stopMu.Unlock()

	return nil
}

// Stop cancels the responder subscriptions and waits, bounded by
// responseStopWait, for workers to finish confirming their success ACKs.
// Analysis and escalation subscriptions are not awaited here; their handlers
// remain governed by the context passed to subscribe.
func (c *AIConsumer) Stop() {
	c.stopMu.Lock()
	subs := append([]*responseSubscription(nil), c.responses...)
	c.stopMu.Unlock()

	timer := time.NewTimer(responseStopWait)
	defer timer.Stop()
	for _, sub := range subs {
		sub.cancel()
	}

	for _, sub := range subs {
		select {
		case <-sub.done:
		case <-timer.C:
			log.Printf("NATS: response workers or ACK confirmations still pending after %s", responseStopWait)
			return
		}
	}
}

// AIProducer extension methods for Producer

// PublishBotAnalysis publishes a bot analysis request
func (p *Producer) PublishBotAnalysis(ctx context.Context, req *BotAnalysisRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("failed to marshal bot analysis request: %w", err)
	}

	subject := SubjectBotAnalyze(req.TenantID)
	_, err = p.client.js.Publish(ctx, subject, data)
	if err != nil {
		return fmt.Errorf("failed to publish bot analysis request: %w", err)
	}

	return nil
}

// PublishBotResponse publishes a bot response request
func (p *Producer) PublishBotResponse(ctx context.Context, req *BotResponseRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("failed to marshal bot response request: %w", err)
	}

	subject := SubjectBotResponse(req.TenantID)
	_, err = p.client.js.Publish(ctx, subject, data)
	if err != nil {
		return fmt.Errorf("failed to publish bot response request: %w", err)
	}

	return nil
}

// PublishBotEscalation publishes a bot escalation request
func (p *Producer) PublishBotEscalation(ctx context.Context, req *BotEscalationRequest) error {
	data, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("failed to marshal bot escalation request: %w", err)
	}

	subject := SubjectBotEscalate(req.TenantID)
	_, err = p.client.js.Publish(ctx, subject, data)
	if err != nil {
		return fmt.Errorf("failed to publish bot escalation request: %w", err)
	}

	return nil
}
