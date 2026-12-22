package usecase

import (
	"context"
	"time"

	"github.com/msgfy/linktor/internal/application/service"
	"github.com/msgfy/linktor/internal/domain/entity"
	"github.com/msgfy/linktor/pkg/plugin"
)

// cleanupDeadlineContext detaches cleanup from caller cancellation while
// keeping the parent's deadline bound (capped at limit), so removals still run
// during the bounded reserve.
func cleanupDeadlineContext(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	ctx := context.WithoutCancel(parent)
	deadline := time.Now().Add(limit)
	if parentDeadline, ok := parent.Deadline(); ok && parentDeadline.Before(deadline) {
		deadline = parentDeadline
	}
	return context.WithDeadline(ctx, deadline)
}

// deleteOutputDetached removes an output object in its own bounded context,
// detached from the caller cancellation and generation deadline, so a storage
// Delete that ignores ctx cannot block finalize or the response write.
func (uc *GenerateAIResponseUseCase) deleteOutputDetached(
	parent context.Context,
	input *GenerateAIResponseInput,
	channelType string,
	index int,
	typ, mimeType, key string,
) {
	go func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
		defer cancel()
		if err := uc.mediaStore.Delete(cleanupCtx, key); err != nil {
			uc.logOutputSkipped(input, channelType, index, typ, mimeType, "cleanup_failed")
		}
	}()
}

// processOutputAttachments validates and persists the model's output media.
// Any candidate discarded after upload is removed from storage; every discard
// yields a visible note and a structured log. It also returns the uploaded
// candidates so the caller can remove them if the audit never references them.
func (uc *GenerateAIResponseUseCase) processOutputAttachments(
	ctx context.Context,
	cleanupParent context.Context,
	input *GenerateAIResponseInput,
	channel *entity.Channel,
	baseText string,
	attachments []service.MediaAttachment,
	issues []service.OutputAttachmentIssue,
) ([]*AttachmentInput, []string, []outputCandidate) {
	channelType := string(channel.Type)
	channelName := plugin.ChannelDisplayName(channelType)
	caps := plugin.DeliveryCapabilitiesFor(channelType)
	candidates, notes := uc.collectOutputCandidates(ctx, input, channel, attachments, issues)

	type deletion struct {
		key      string
		index    int
		typ      string
		mimeType string
	}
	var discarded []deletion
	recheckFirst := func() {
		for len(candidates) > 0 {
			first := candidates[0]
			bodyBytes := plugin.DeliveryBodyBytes(channelType, appendResponseNotes(baseText, notes), "")
			err := plugin.ValidateAttachment(caps, channelType, plugin.AttachmentInput{
				URL: first.input.URL, Type: first.input.Type, MimeType: first.input.MimeType,
				Filename: first.input.Filename, SizeBytes: first.input.SizeBytes, BodyBytes: bodyBytes,
			})
			if err == nil {
				break
			}
			if first.uploaded {
				discarded = append(discarded, deletion{
					key: first.key, index: first.index,
					typ: first.input.Type, mimeType: first.input.MimeType,
				})
			}
			notes = append(notes, outputNote(first.input.Filename, err.Error(), channelName))
			uc.logOutputRejected(input, channelType, first.index, first.input.Type, first.input.MimeType, "channel_budget")
			candidates = candidates[1:]
		}
	}
	// deleteDetached removes a key whose upload finished or was abandoned after
	// the generation deadline. LocalClient uses os.WriteFile and ignores ctx, so
	// even a failed Upload may have left a partial object (achado 4): the
	// removal always runs in its own bounded context detached from the expired
	// parent, never blocking the finalize/send reserve.
	deleteDetached := func(key string, index int, typ, mimeType string) {
		uc.deleteOutputDetached(cleanupParent, input, channelType, index, typ, mimeType, key)
	}
	// uploadBounded never lets a storage call that ignores ctx consume the
	// audit/send reserve. The bool reports that the detached cleanup owns the
	// key (upload completed or was abandoned at/after the generation deadline).
	uploadBounded := func(c outputCandidate) (error, bool) {
		done := make(chan error, 1)
		go func() {
			_, err := uc.mediaStore.Upload(ctx, c.key, c.data, c.input.MimeType)
			done <- err
		}()
		select {
		case err := <-done:
			if ctx.Err() != nil {
				deleteDetached(c.key, c.index, c.input.Type, c.input.MimeType)
				return ctx.Err(), true
			}
			return err, false
		case <-ctx.Done():
			go func() {
				<-done
				deleteDetached(c.key, c.index, c.input.Type, c.input.MimeType)
			}()
			return ctx.Err(), true
		}
	}
	recheckFirst()
	for i := 0; i < len(candidates); {
		c := candidates[i]
		if c.uploaded {
			i++
			continue
		}
		// Do not start new uploads once the generation deadline passed; a
		// note added here changes BodyBytes and must revalidate the first
		// remaining (possibly already uploaded and needing removal).
		if ctx.Err() != nil {
			notes = append(notes, outputNote(c.input.Filename, "falha ao salvar no armazenamento", channelName))
			uc.logOutputSkipped(input, channelType, c.index, c.input.Type, c.input.MimeType, "upload_deadline")
			candidates = append(candidates[:i], candidates[i+1:]...)
			recheckFirst()
			i = 0
			continue
		}
		if err, cleanupScheduled := uploadBounded(c); err != nil {
			notes = append(notes, outputNote(c.input.Filename, "falha ao salvar no armazenamento", channelName))
			if cleanupScheduled || ctx.Err() != nil {
				uc.logOutputSkipped(input, channelType, c.index, c.input.Type, c.input.MimeType, "upload_deadline")
			} else {
				uc.logOutputSkipped(input, channelType, c.index, c.input.Type, c.input.MimeType, "upload_failed")
			}
			if !cleanupScheduled {
				discarded = append(discarded, deletion{
					key: c.key, index: c.index,
					typ: c.input.Type, mimeType: c.input.MimeType,
				})
			}
			candidates = append(candidates[:i], candidates[i+1:]...)
			recheckFirst()
			i = 0
			continue
		}
		candidates[i].uploaded = true
		i++
	}
	if len(discarded) > 0 {
		cleanupCtx, cancel := cleanupDeadlineContext(cleanupParent, 3*time.Second)
		defer cancel()
		type cleanupResult struct {
			d   deletion
			err error
		}
		results := make(chan cleanupResult, len(discarded))
		pending := make(map[int]deletion, len(discarded))
		// Start one bounded attempt per discarded key so a slow Delete never
		// prevents the remaining keys from being attempted.
		for _, d := range discarded {
			pending[d.index] = d
			go func(d deletion) {
				results <- cleanupResult{d: d, err: uc.mediaStore.Delete(cleanupCtx, d.key)}
			}(d)
		}
		for len(pending) > 0 {
			select {
			case res := <-results:
				delete(pending, res.d.index)
				if res.err != nil {
					uc.logOutputSkipped(input, channelType, res.d.index, res.d.typ, res.d.mimeType, "cleanup_failed")
				}
			case <-cleanupCtx.Done():
				// The shared window ended: every key was already attempted
				// under cleanupCtx; log the pending ones and do not block
				// finalize on a Delete that ignores ctx (LocalClient).
				for _, d := range pending {
					uc.logOutputSkipped(input, channelType, d.index, d.typ, d.mimeType, "cleanup_failed")
				}
				pending = nil
			}
		}
	}
	out := make([]*AttachmentInput, 0, len(candidates))
	for _, c := range candidates {
		out = append(out, c.input)
	}
	return out, notes, candidates
}
