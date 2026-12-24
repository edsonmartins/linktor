package usecase

// HTTPOutput returns a copy of the generation result with signed media URLs
// for the HTTP caller, leaving the stored/outbound result with durable URLs.
func (uc *GenerateAIResponseUseCase) HTTPOutput(result *GenerateAIResponseOutput) *GenerateAIResponseOutput {
	if result == nil || len(result.Attachments) == 0 {
		return result
	}
	out := *result
	out.Attachments = make([]*AttachmentInput, 0, len(result.Attachments))
	for _, attachment := range result.Attachments {
		copied := *attachment
		copied.URL = uc.mediaSigner.SignURL(copied.URL)
		out.Attachments = append(out.Attachments, &copied)
	}
	return &out
}
