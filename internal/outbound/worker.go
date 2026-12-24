package outbound

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/internal/domain/repository"
	"github.com/msgfy/linktor/internal/infrastructure/metrics"
	"github.com/msgfy/linktor/internal/infrastructure/nats"
	"github.com/msgfy/linktor/pkg/logger"
	"github.com/msgfy/linktor/pkg/plugin"
	"go.uber.org/zap"
)

// Subscriber is the subset of the NATS consumer the worker needs.
type Subscriber interface {
	SubscribeOutbound(ctx context.Context, channelType string, handler nats.OutboundHandler) error
}

// StatusPublisher is the subset of the NATS producer the worker needs.
type StatusPublisher interface {
	PublishStatusUpdate(ctx context.Context, status *nats.StatusUpdate) error
}

// ChannelLogger records channel-level delivery activity for the admin
// observability log viewer. It is intentionally decoupled from the application
// layer: implementations (wired at composition time) persist the entries. A nil
// logger disables channel logging. Calls must be non-blocking/cheap; the worker
// does not depend on their outcome.
type ChannelLogger interface {
	Info(ctx context.Context, tenantID, channelID, message string, metadata map[string]string)
	Warn(ctx context.Context, tenantID, channelID, message string, metadata map[string]string)
	Error(ctx context.Context, tenantID, channelID, message string, metadata map[string]string)
}

// TenantActiveChecker reports whether a tenant may still send outbound
// messages. Optional dependency of Worker: a nil checker keeps legacy behavior
// (every tenant may send).
type TenantActiveChecker interface {
	IsTenantActive(ctx context.Context, tenantID string) (bool, error)
}

// DeliveryTracker persists per-attachment delivery progress and returns the
// full ordered progress so a redelivery can skip resolved items while keeping
// the original caption owner and accumulated message outcome.
type DeliveryTracker interface {
	MarkAttachmentsDelivered(ctx context.Context, messageID string, attachmentIDs []string, externalID string) error
	MarkAttachmentsFailed(ctx context.Context, messageID string, attachmentIDs []string, errMsg, blockedReason string) error
	AttachmentDeliveryProgress(ctx context.Context, messageID string) ([]entity.AttachmentDeliveryProgress, error)
}

// Worker consumes outbound messages from NATS and delivers them via the Sender
// resolved for each message's channel. It is channel-agnostic: every supported
// channel type flows through the same delivery, retry, and status path.
//
// Retry is handled by NATS: returning a (transient) error NAKs the message for
// redelivery; returning nil acks it. PermanentError results are recorded and
// acked so they are not retried.
type Worker struct {
	subscriber    Subscriber
	publisher     StatusPublisher
	resolver      *Resolver
	campaignRepo  repository.CampaignRepository // optional; nil disables campaign tracking
	limiter       *channelLimiter
	logs          ChannelLogger       // optional; nil disables channel activity logging
	signMediaURL  func(string) string // optional; nil sends media URLs as stored
	tracker       DeliveryTracker     // optional; nil disables durable per-unit progress
	tenantChecker TenantActiveChecker // optional; nil allows every tenant (legacy)
}

// SetChannelLogger attaches a ChannelLogger that records delivery activity to
// the observability log store. Optional; if never set, channel logging is off.
func (w *Worker) SetChannelLogger(l ChannelLogger) { w.logs = l }

// SetTenantChecker attaches the tenant activity checker consulted before each
// delivery. Optional; nil keeps legacy behavior (no tenant check).
func (w *Worker) SetTenantChecker(c TenantActiveChecker) { w.tenantChecker = c }

// SetMediaURLSigner signs our own media-proxy URLs before they are handed to a
// provider, which fetches them without any session. Optional; the stored
// message keeps the unsigned reference either way.
func (w *Worker) SetMediaURLSigner(sign func(string) string) { w.signMediaURL = sign }

// SetDeliveryTracker attaches the durable per-attachment progress tracker.
// Optional; nil keeps legacy behavior (campaigns/tests).
func (w *Worker) SetDeliveryTracker(t DeliveryTracker) { w.tracker = t }

// logActivity forwards a channel log entry when a logger is configured. Nil-safe
// so callers need no guard.
func (w *Worker) logActivity(ctx context.Context, level entity.LogLevel, raw *nats.OutboundMessage, msg *Message, message string) {
	if w.logs == nil {
		return
	}
	// Routing facts only — never the message body. "to" is the destination
	// contact, masked (INV-002): the prefix+suffix is enough for an operator
	// to correlate with the conversation without exposing the full number.
	meta := map[string]string{
		"message_id":   raw.ID,
		"channel_type": raw.ChannelType,
		"direction":    "outbound",
	}
	if msg != nil && msg.To != "" {
		meta["to"] = entity.MaskRecipient(msg.To)
	}
	switch level {
	case entity.LogLevelError:
		w.logs.Error(ctx, raw.TenantID, raw.ChannelID, message, meta)
	case entity.LogLevelWarn:
		w.logs.Warn(ctx, raw.TenantID, raw.ChannelID, message, meta)
	default:
		w.logs.Info(ctx, raw.TenantID, raw.ChannelID, message, meta)
	}
}

// logBlocked records a guard/policy block in the channel log with the
// machine-readable reason in metadata (blocked_by) and, per INV-002, the
// destination already masked by the guard's error message.
func (w *Worker) logBlocked(ctx context.Context, raw *nats.OutboundMessage, msg *Message, reason, detail string) {
	if w.logs == nil {
		return
	}
	meta := map[string]string{
		"message_id":   raw.ID,
		"channel_type": raw.ChannelType,
		"direction":    "outbound",
		"blocked_by":   reason,
	}
	w.logs.Error(ctx, raw.TenantID, raw.ChannelID, "Envio bloqueado por guarda ("+reason+"): "+detail, meta)
}

// NewWorker creates a delivery worker. campaignRepo may be nil.
func NewWorker(subscriber Subscriber, publisher StatusPublisher, resolver *Resolver, campaignRepo repository.CampaignRepository, perChannelRatePerSec int) *Worker {
	return &Worker{
		subscriber:   subscriber,
		publisher:    publisher,
		resolver:     resolver,
		campaignRepo: campaignRepo,
		limiter:      newChannelLimiter(perChannelRatePerSec),
	}
}

// Start subscribes the worker to every channel type the resolver supports.
func (w *Worker) Start(ctx context.Context) error {
	for _, channelType := range w.resolver.SupportedTypes() {
		if err := w.subscriber.SubscribeOutbound(ctx, channelType, w.handle); err != nil {
			return err
		}
		logger.Info("outbound delivery worker subscribed for " + channelType)
	}
	return nil
}

type unitFailure struct {
	index int
	unit  DeliveryUnit
	err   error
}

// handle delivers one outbound message. Its return value drives NATS ack/nak:
//   - nil            -> ack (delivered, or permanently failed and recorded)
//   - non-nil error  -> nak  -> redelivered (transient failure or progress/status not persisted)
//
// Residual window: the provider may have accepted a unit before its receipt is
// persisted; a retry after that failure can resend that unit. Delivery is
// at-least-once, never exactly-once.
func (w *Worker) handle(ctx context.Context, raw *nats.OutboundMessage) error {
	start := time.Now()

	// Honor a campaign cancellation that landed after enqueue.
	if raw.Metadata != nil && raw.Metadata["campaign_id"] != "" && w.campaignRepo != nil {
		if c, err := w.campaignRepo.FindByID(ctx, raw.Metadata["campaign_id"]); err == nil && c.Status == entity.CampaignStatusCancelled {
			return nil // ack and drop; campaign was cancelled
		}
	}

	msg := translate(raw)

	caps := plugin.DeliveryCapabilitiesFor(raw.ChannelType)

	trackable := w.tracker != nil && msg.CampaignRecipientID == "" &&
		len(raw.Attachments) > 0 && caps != nil && allAttachmentIDsPresent(raw.Attachments)
	var progress []entity.AttachmentDeliveryProgress
	if trackable {
		loaded, err := w.tracker.AttachmentDeliveryProgress(ctx, raw.ID)
		if err != nil {
			logger.Warn("outbound: falha ao ler progresso dos anexos de " + raw.ID + ": " + err.Error())
			return err
		}
		progress = orderedProgress(raw, caps, loaded)
	}

	units, err := planDelivery(raw, caps, progress)
	if err != nil {
		return err
	}

	if len(units) == 0 {
		if trackable {
			// Nothing pending: close the message from the accumulated persisted
			// progress (e.g. previous attempt persisted units but failed to publish).
			// Runs before the tenant guard so an already-delivered message keeps its
			// sent outcome if the tenant is suspended before the retry.
			return w.finalizeFromProgress(ctx, raw, msg, progress, "", start)
		}
		return nil
	}

	// R3: a message queued while the tenant was active must not be delivered
	// after suspension. Runs after persisted progress is planned so completed
	// units are never resent and only pending units are blocked. A checker error
	// NAKs for retry; an inactive tenant is a permanent block (ack) — campaigns
	// update the recipient and still publish the failure.
	if w.tenantChecker != nil {
		ok, err := w.tenantChecker.IsTenantActive(ctx, raw.TenantID)
		if err != nil {
			return err
		}
		if !ok {
			return w.blockPending(ctx, raw, msg, trackable, units, progress, "tenant_inactive", "Tenant is inactive", start)
		}
	}

	if len(raw.Attachments) > 0 && caps == nil {
		omitted := len(raw.Attachments) - 1
		if omitted < 0 {
			omitted = 0
		}
		logger.Warn("outbound: capability desconhecida; fallback legado envia somente o primeiro anexo",
			zap.String("channel_type", raw.ChannelType),
			zap.String("message_id", msg.ID),
			zap.Int("attachments", len(raw.Attachments)),
			zap.Int("omitted_attachments", omitted))
		w.logActivity(ctx, entity.LogLevelWarn, raw, msg,
			fmt.Sprintf("Capability desconhecida para %s: fallback legado envia somente o primeiro anexo (%d omitido(s))", raw.ChannelType, omitted))
	}
	if len(raw.Attachments) > 0 && w.tracker != nil && msg.CampaignRecipientID == "" && !trackable && caps != nil {
		logger.Warn("outbound: payload sem id de anexo; progresso por unidade desabilitado")
	}

	if len(raw.Attachments) > 0 && caps != nil {
		mode := deliveryMode(units, caps)
		metrics.RecordAdaptiveDelivery(raw.ChannelType, mode)
		logger.Info("outbound: plano adaptativo",
			zap.String("channel_type", raw.ChannelType),
			zap.String("message_id", msg.ID),
			zap.String("mode", mode),
			zap.Int("units", len(units)),
			zap.Int("attachments", len(raw.Attachments)))
		if mode != metrics.AdaptiveModeSingle {
			w.logActivity(ctx, entity.LogLevelInfo, raw, msg,
				fmt.Sprintf("Envio adaptativo: mode=%s units=%d attachments=%d", mode, len(units), len(raw.Attachments)))
		}
	}

	sender, err := w.resolver.For(ctx, msg.ChannelID)
	if err != nil {
		w.logActivity(ctx, entity.LogLevelError, raw, msg, "Envio falhou: canal sem remetente configurado — "+err.Error())
		logger.Error("outbound: cannot resolve sender for channel " + msg.ChannelID + ": " + err.Error())
		if trackable {
			for _, u := range units {
				ids := u.progressIDs()
				if merr := w.tracker.MarkAttachmentsFailed(ctx, raw.ID, ids, err.Error(), ""); merr != nil {
					return merr
				}
				progress = markProgress(progress, ids, "failed", "", err.Error(), "")
			}
			return w.finalizeFromProgress(ctx, raw, msg, progress, "", start)
		}
		metrics.RecordOutbound(raw.ChannelType, metrics.ResultFailed, start)
		if rerr := w.recordFailure(ctx, raw, msg, err.Error(), "", ""); rerr != nil {
			logger.Warn("outbound: falha ao publicar status failed de " + msg.ID + ": " + rerr.Error())
		}
		return nil
	}

	// The sender is resolved by channel ID alone, so enforce that the channel
	// belongs to the message's tenant before any unit is delivered. TenantOf
	// reads the channel repository, not the sender cache, so a cached sender
	// cannot bypass the ownership check.
	if w.tenantChecker != nil {
		owner, err := w.resolver.TenantOf(ctx, raw.ChannelID)
		if err != nil {
			return err
		}
		if owner != raw.TenantID {
			return w.blockPending(ctx, raw, msg, trackable, units, progress, "channel_tenant_mismatch", "Channel does not belong to tenant", start)
		}
	}

	var failures []unitFailure
	var firstExternalID string
	blockedReason := ""

	for i, unit := range units {
		ids := unit.progressIDs()
		if unit.Err != nil {
			if trackable {
				if merr := w.tracker.MarkAttachmentsFailed(ctx, raw.ID, ids, unit.Err.Error(), ""); merr != nil {
					logger.Warn("outbound: falha ao marcar anexos falhos de " + msg.ID + ": " + merr.Error())
					return merr
				}
				progress = markProgress(progress, ids, "failed", "", unit.Err.Error(), "")
			}
			failures = append(failures, unitFailure{index: i, unit: unit, err: unit.Err})
			w.logActivity(ctx, entity.LogLevelError, raw, msg, "Envio falhou (permanente): "+unit.Err.Error())
			logger.Error("outbound: permanent validation failure for " + msg.ID + ": " + unit.Err.Error())
			continue
		}

		unitMsg := *msg
		unitMsg.Content = w.signContent(unit.Content)
		unitMsg.Metadata = unitMetadata(msg.Metadata, unit.First)

		if err := w.limiter.wait(ctx, msg.ChannelID); err != nil {
			return err
		}

		receipt, err := sender.Send(ctx, &unitMsg)
		if err != nil {
			if IsPermanent(err) {
				blockReason, blocked := BlockedReason(err)
				if trackable {
					if merr := w.tracker.MarkAttachmentsFailed(ctx, raw.ID, ids, err.Error(), blockReason); merr != nil {
						logger.Warn("outbound: falha ao marcar anexos falhos de " + msg.ID + ": " + merr.Error())
						return merr
					}
					progress = markProgress(progress, ids, "failed", "", err.Error(), blockReason)
				}
				failures = append(failures, unitFailure{index: i, unit: unit, err: err})
				if blocked {
					if blockedReason == "" {
						blockedReason = blockReason
					}
					w.logBlocked(ctx, raw, msg, blockReason, err.Error())
				} else {
					w.logActivity(ctx, entity.LogLevelError, raw, msg, "Envio falhou (permanente): "+err.Error())
				}
				logger.Error("outbound: permanent send failure for " + msg.ID + ": " + err.Error())
				continue
			}
			w.logActivity(ctx, entity.LogLevelWarn, raw, msg, "Envio falhou (temporário, será reenviado): "+err.Error())
			logger.Warn("outbound: transient send failure for " + msg.ID + ", will retry: " + err.Error())
			return err
		}

		if unit.First {
			firstExternalID = receipt.ProviderMessageID
		}
		if trackable {
			if merr := w.tracker.MarkAttachmentsDelivered(ctx, raw.ID, ids, receipt.ProviderMessageID); merr != nil {
				logger.Warn("outbound: falha ao marcar anexos entregues de " + msg.ID + ": " + merr.Error())
				return merr
			}
			progress = markProgress(progress, ids, "sent", receipt.ProviderMessageID, "", "")
		}
	}

	if trackable {
		return w.finalizeFromProgress(ctx, raw, msg, progress, blockedReason, start)
	}

	if len(failures) > 0 {
		reason := aggregateFailures(failures, len(units))
		metrics.RecordOutbound(raw.ChannelType, metrics.ResultFailed, start)
		if rerr := w.recordFailure(ctx, raw, msg, reason, firstExternalID, blockedReason); rerr != nil {
			logger.Warn("outbound: falha ao publicar status failed de " + msg.ID + ": " + rerr.Error())
		}
		logger.Error("outbound: message " + msg.ID + " failed: " + reason)
		return nil
	}

	metrics.RecordOutbound(raw.ChannelType, metrics.ResultSent, start)
	if rerr := w.recordSuccess(ctx, raw, msg, &Receipt{ProviderMessageID: firstExternalID}); rerr != nil {
		logger.Warn("outbound: falha ao registrar sucesso de " + msg.ID + ": " + rerr.Error())
	}
	if msg.CampaignRecipientID == "" {
		w.logActivity(ctx, entity.LogLevelInfo, raw, msg, "Mensagem entregue ao canal")
	}
	return nil
}

// HandleDeadLetter closes the message whose delivery exhausted its retries.
// Without it the row stayed "pending" forever: transient failures are never
// recorded, and nothing else looks at the message once NATS gives up.
//
// Dead letters of other consumers are ignored. A returned error makes the DLQ
// observer try again later.
func (w *Worker) HandleDeadLetter(ctx context.Context, dead *nats.DLQMessage) error {
	if dead == nil || !strings.HasPrefix(dead.Consumer, nats.ConsumerOutboundPrefix) {
		return nil
	}
	var raw nats.OutboundMessage
	if err := json.Unmarshal(dead.Data, &raw); err != nil || raw.ID == "" {
		logger.Warn("outbound: dead letter without a readable message; nothing to mark as failed")
		return nil
	}
	const reason = "delivery failed after exhausting retries"
	msg := translate(&raw)
	if msg.CampaignRecipientID != "" {
		return w.recordFailure(ctx, &raw, msg, reason, "", "")
	}
	if w.tracker != nil && len(raw.Attachments) > 0 {
		progress, err := w.tracker.AttachmentDeliveryProgress(ctx, raw.ID)
		if err != nil {
			logger.Warn("outbound: falha ao ler progresso dos anexos do DLQ " + raw.ID + ": " + err.Error())
			return err
		}
		var pending []string
		for _, p := range progress {
			if p.Status == "" || p.Status == "pending" {
				pending = append(pending, p.ID)
			}
		}
		if len(pending) > 0 {
			if err := w.tracker.MarkAttachmentsFailed(ctx, raw.ID, pending, reason, ""); err != nil {
				logger.Warn("outbound: falha ao marcar anexos pendentes do DLQ " + raw.ID + ": " + err.Error())
				return err
			}
		}
	}
	if w.publisher == nil {
		return nil
	}
	return w.publisher.PublishStatusUpdate(ctx, &nats.StatusUpdate{
		MessageID:    raw.ID,
		ChannelType:  raw.ChannelType,
		Status:       "failed",
		ErrorMessage: reason,
		Timestamp:    time.Now(),
	})
}

// blockPending permanently blocks the pending units of a message on a tenant
// policy (inactive tenant or channel owned by another tenant). Units already
// resolved in persisted progress keep their outcome; only pending ones are
// marked failed. Returns nil (ack) unless persisting the block fails.
func (w *Worker) blockPending(ctx context.Context, raw *nats.OutboundMessage, msg *Message, trackable bool, units []DeliveryUnit, progress []entity.AttachmentDeliveryProgress, reason, detail string, start time.Time) error {
	w.logBlocked(ctx, raw, msg, reason, detail)
	if trackable {
		for _, u := range units {
			ids := u.progressIDs()
			if err := w.tracker.MarkAttachmentsFailed(ctx, raw.ID, ids, detail, reason); err != nil {
				logger.Warn("outbound: falha ao marcar anexos falhos de " + msg.ID + ": " + err.Error())
				return err
			}
			progress = markProgress(progress, ids, "failed", "", detail, reason)
		}
		return w.finalizeFromProgress(ctx, raw, msg, progress, reason, start)
	}
	if msg.CampaignRecipientID != "" && w.campaignRepo != nil {
		if err := w.campaignRepo.UpdateRecipientStatus(ctx, msg.CampaignRecipientID, entity.RecipientFailed, "", reason); err != nil {
			return err
		}
	}
	return w.publishStatus(ctx, raw, "failed", detail, "", reason)
}

func (w *Worker) finalizeFromProgress(ctx context.Context, raw *nats.OutboundMessage, msg *Message, progress []entity.AttachmentDeliveryProgress, blockedReason string, start time.Time) error {
	if blockedReason == "" {
		blockedReason = progressBlockedReason(progress)
	}
	if reason, failed := progressFailures(raw, progress); failed {
		metrics.RecordOutbound(raw.ChannelType, metrics.ResultFailed, start)
		if rerr := w.recordFailure(ctx, raw, msg, reason, firstUnitExternalID(progress), blockedReason); rerr != nil {
			return rerr
		}
		logger.Error("outbound: message " + msg.ID + " failed: " + reason)
		return nil
	}
	metrics.RecordOutbound(raw.ChannelType, metrics.ResultSent, start)
	if rerr := w.recordSuccess(ctx, raw, msg, &Receipt{ProviderMessageID: firstUnitExternalID(progress)}); rerr != nil {
		return rerr
	}
	if msg.CampaignRecipientID == "" {
		w.logActivity(ctx, entity.LogLevelInfo, raw, msg, "Mensagem entregue ao canal")
	}
	return nil
}

func progressBlockedReason(progress []entity.AttachmentDeliveryProgress) string {
	for _, p := range progress {
		if p.BlockedReason != "" {
			return p.BlockedReason
		}
	}
	return ""
}

func orderedProgress(raw *nats.OutboundMessage, caps *plugin.ChannelCapabilities, loaded []entity.AttachmentDeliveryProgress) []entity.AttachmentDeliveryProgress {
	byID := make(map[string]entity.AttachmentDeliveryProgress, len(loaded))
	for _, p := range loaded {
		byID[p.ID] = p
	}
	out := make([]entity.AttachmentDeliveryProgress, 0, len(raw.Attachments)+1)
	if deliveryPrelude(raw, caps) != nil {
		p, ok := byID[entity.OutboundPreludeID]
		if !ok {
			p = entity.AttachmentDeliveryProgress{ID: entity.OutboundPreludeID, Status: "pending"}
		}
		out = append(out, p)
	}
	for _, att := range raw.Attachments {
		if att.ID == "" {
			continue
		}
		p, ok := byID[att.ID]
		if !ok {
			p = entity.AttachmentDeliveryProgress{ID: att.ID, Status: "pending"}
		}
		out = append(out, p)
	}
	return out
}

func markProgress(progress []entity.AttachmentDeliveryProgress, ids []string, status, externalID, errMsg, blockedReason string) []entity.AttachmentDeliveryProgress {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	for i := range progress {
		if set[progress[i].ID] {
			progress[i].Status = status
			progress[i].ExternalID = externalID
			progress[i].Error = errMsg
			progress[i].BlockedReason = blockedReason
		}
	}
	return progress
}

func progressFailures(raw *nats.OutboundMessage, progress []entity.AttachmentDeliveryProgress) (string, bool) {
	names := make(map[string]string, len(raw.Attachments))
	for _, a := range raw.Attachments {
		if a.ID != "" {
			names[a.ID] = a.Filename
		}
	}
	var parts []string
	for _, p := range progress {
		if p.Status != "failed" {
			continue
		}
		label := p.ID
		if p.ID == entity.OutboundPreludeID {
			label = "corpo"
		}
		if n := names[p.ID]; n != "" {
			label = n
		}
		parts = append(parts, fmt.Sprintf("unit (%s): %s", label, p.Error))
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, "; "), true
}

// firstUnitExternalID returns the provider id of the original first unit only.
// It never substitutes a later unit's id when the first unit has no receipt.
func firstUnitExternalID(progress []entity.AttachmentDeliveryProgress) string {
	if len(progress) == 0 {
		return ""
	}
	first := progress[0]
	if first.Status == "sent" && first.ExternalID != "" {
		return first.ExternalID
	}
	return ""
}

func unitMetadata(base map[string]string, first bool) map[string]string {
	out := make(map[string]string, len(base))
	for k, v := range base {
		out[k] = v
	}
	if !first {
		// Body HTML belongs to the first unit only; routing/threading keys
		// (subject, in_reply_to, references, reply_to, cc, bcc, messaging_type,
		// message_tag, service_url, campaign ids) stay on every unit.
		delete(out, "html_body")
	}
	return out
}

func allAttachmentIDsPresent(atts []nats.AttachmentData) bool {
	if len(atts) == 0 {
		return false
	}
	for _, a := range atts {
		if a.ID == "" {
			return false
		}
	}
	return true
}

func aggregateFailures(failures []unitFailure, totalUnits int) string {
	if len(failures) == 1 && totalUnits == 1 {
		return failures[0].err.Error()
	}
	parts := make([]string, 0, len(failures))
	for _, f := range failures {
		parts = append(parts, fmt.Sprintf("unit %d (%s): %v", f.index+1, unitLabel(f.unit), f.err))
	}
	return strings.Join(parts, "; ")
}

func unitLabel(u DeliveryUnit) string {
	var names []string
	switch c := u.Content.(type) {
	case Media:
		if c.Filename != "" {
			names = append(names, c.Filename)
		}
	case MediaGroup:
		for _, item := range c.Items {
			if item.Filename != "" {
				names = append(names, item.Filename)
			}
		}
	}
	if len(names) > 0 {
		return strings.Join(names, ", ")
	}
	return strings.Join(u.AttachmentIDs, ", ")
}

func deliveryMode(units []DeliveryUnit, caps *plugin.ChannelCapabilities) string {
	if caps != nil && len(caps.MediaGroupRules) > 0 {
		for _, u := range units {
			if _, ok := u.Content.(MediaGroup); ok {
				return metrics.AdaptiveModeGrouped
			}
		}
	}
	if len(units) > 1 {
		return metrics.AdaptiveModeSplit
	}
	if len(units) == 1 {
		if _, ok := units[0].Content.(MediaGroup); ok {
			return metrics.AdaptiveModeCombined
		}
	}
	return metrics.AdaptiveModeSingle
}

func (w *Worker) signContent(c Content) Content {
	if w.signMediaURL == nil {
		return c
	}
	switch v := c.(type) {
	case Media:
		if v.URL != "" {
			v.URL = w.signMediaURL(v.URL)
		}
		return v
	case MediaGroup:
		items := make([]Media, len(v.Items))
		for i, item := range v.Items {
			if item.URL != "" {
				item.URL = w.signMediaURL(item.URL)
			}
			items[i] = item
		}
		v.Items = items
		return v
	default:
		return c
	}
}

func (w *Worker) recordSuccess(ctx context.Context, raw *nats.OutboundMessage, msg *Message, receipt *Receipt) error {
	if msg.CampaignRecipientID != "" {
		// Campaign sends have no Message row; update the recipient directly.
		if w.campaignRepo != nil {
			return w.campaignRepo.UpdateRecipientStatus(ctx, msg.CampaignRecipientID, entity.RecipientSent, receipt.ProviderMessageID, "")
		}
		return nil
	}
	return w.publishStatus(ctx, raw, "sent", "", receipt.ProviderMessageID, "")
}

func (w *Worker) recordFailure(ctx context.Context, raw *nats.OutboundMessage, msg *Message, reason, providerID, blockedReason string) error {
	if msg.CampaignRecipientID != "" {
		if w.campaignRepo != nil {
			return w.campaignRepo.UpdateRecipientStatus(ctx, msg.CampaignRecipientID, entity.RecipientFailed, "", reason)
		}
		return nil
	}
	return w.publishStatus(ctx, raw, "failed", reason, providerID, blockedReason)
}

func (w *Worker) publishStatus(ctx context.Context, raw *nats.OutboundMessage, status, errMsg, providerID, blockedReason string) error {
	if w.publisher == nil {
		return nil
	}
	return w.publisher.PublishStatusUpdate(ctx, &nats.StatusUpdate{
		MessageID:     raw.ID,
		ExternalID:    providerID,
		ChannelType:   raw.ChannelType,
		Status:        status,
		ErrorMessage:  errMsg,
		BlockedReason: blockedReason,
		Timestamp:     time.Now(),
	})
}

// translate converts a transport-level nats.OutboundMessage into the typed
// domain Message the senders understand.
func translate(raw *nats.OutboundMessage) *Message {
	meta := raw.Metadata
	if meta == nil {
		meta = map[string]string{}
	}

	msg := &Message{
		ID:                  raw.ID,
		TenantID:            raw.TenantID,
		ChannelID:           raw.ChannelID,
		ConversationID:      raw.ConversationID,
		To:                  raw.RecipientID,
		CampaignID:          meta["campaign_id"],
		CampaignRecipientID: meta["campaign_recipient_id"],
		Metadata:            meta,
	}

	switch raw.ContentType {
	case "template":
		msg.Content = Template{
			Name:           meta["template_name"],
			Language:       meta["template_language"],
			ComponentsJSON: meta["template_components"],
		}
	case "interactive":
		msg.Content = translateInteractive(raw, meta)
	case "reaction":
		// O alvo é o id da mensagem NO PROVEDOR: a reação é endereçada do lado dele.
		msg.Content = Reaction{
			TargetExternalID: meta["reaction_target_external_id"],
			Emoji:            raw.Content, // vazio = remover a reação
		}
	case "image", "video", "audio", "document":
		msg.Content = mediaContent(MediaType(raw.ContentType), raw, meta)
	default: // "text", "", anything else falls back to text
		// An agent may attach a file on an otherwise-text message; deliver the
		// first attachment as media rather than silently dropping it.
		if len(raw.Attachments) > 0 && meta["media_url"] == "" && meta["media_id"] == "" {
			att := raw.Attachments[0]
			msg.Content = mediaContent(mediaTypeFromAttachment(att), raw, meta)
			break
		}
		msg.Content = Text{
			Body:       raw.Content,
			PreviewURL: strings.EqualFold(meta["preview_url"], "true"),
		}
	}

	return msg
}

// mediaContent builds a Media payload, sourcing the URL/filename from the first
// attachment when the metadata does not already carry a media_url/media_id.
// Previously translate only read meta["media_url"], so agent/bot attachments
// (which arrive in raw.Attachments) were never delivered.
func mediaContent(mt MediaType, raw *nats.OutboundMessage, meta map[string]string) Media {
	url := meta["media_url"]
	mediaID := meta["media_id"]
	filename := meta["filename"]
	mimeType := meta["mime_type"]
	if len(raw.Attachments) > 0 {
		att := raw.Attachments[0]
		if url == "" && mediaID == "" {
			url = att.URL
			if filename == "" {
				filename = att.Filename
			}
		}
		if mimeType == "" {
			mimeType = att.MimeType
		}
	}
	return Media{
		Type:     mt,
		URL:      url,
		MediaID:  mediaID,
		Caption:  raw.Content,
		Filename: filename,
		MimeType: mimeType,
	}
}

// mediaTypeFromAttachment maps an attachment's declared type/MIME to a MediaType,
// defaulting to document for anything unrecognized. It shares the same
// normalization used by planDelivery validation (plugin.NormalizeAttachmentType).
func mediaTypeFromAttachment(att nats.AttachmentData) MediaType {
	return mediaTypeForAttachment(att)
}

// translateInteractive reconstructs the channel-agnostic Interactive payload the
// send path produced (metadata["quick_replies"] + interactive_body). When no
// buttons survive it falls back to plain text so nothing is dropped.
func translateInteractive(raw *nats.OutboundMessage, meta map[string]string) Content {
	body := meta["interactive_body"]
	if body == "" {
		body = raw.Content
	}
	var buttons []InteractiveButton
	if qr := meta["quick_replies"]; qr != "" {
		var generic []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}
		if err := json.Unmarshal([]byte(qr), &generic); err == nil {
			for _, g := range generic {
				buttons = append(buttons, InteractiveButton{ID: g.ID, Title: g.Title})
			}
		}
	}
	if len(buttons) == 0 {
		return Text{Body: body}
	}
	return Interactive{Body: body, Buttons: buttons}
}

// channelLimiter enforces a minimum spacing between sends per channel so a
// burst (e.g. a large campaign) does not exceed provider throughput tiers.
type channelLimiter struct {
	minInterval time.Duration
	mu          chan struct{} // 1-slot mutex via channel to allow per-key locking cheaply
	last        map[string]time.Time
}

func newChannelLimiter(ratePerSec int) *channelLimiter {
	var interval time.Duration
	if ratePerSec > 0 {
		interval = time.Second / time.Duration(ratePerSec)
	}
	cl := &channelLimiter{
		minInterval: interval,
		mu:          make(chan struct{}, 1),
		last:        make(map[string]time.Time),
	}
	cl.mu <- struct{}{}
	return cl
}

// wait blocks until this channel's rate-limit slot is free, or until ctx is
// done. Returning ctx.Err() lets the caller abort the send instead of sleeping
// past the NATS AckWait deadline (which would trigger a redelivery and a
// duplicate send). The sleep is interruptible for the same reason.
func (cl *channelLimiter) wait(ctx context.Context, channelID string) error {
	if cl.minInterval <= 0 {
		return ctx.Err()
	}
	select {
	case <-cl.mu:
	case <-ctx.Done():
		return ctx.Err()
	}
	now := time.Now()
	next := cl.last[channelID].Add(cl.minInterval)
	var sleep time.Duration
	if now.Before(next) {
		sleep = next.Sub(now)
		cl.last[channelID] = next
	} else {
		cl.last[channelID] = now
	}
	cl.mu <- struct{}{}
	if sleep <= 0 {
		return nil
	}
	t := time.NewTimer(sleep)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
