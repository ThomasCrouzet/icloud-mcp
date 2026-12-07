package mail

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	replyModeSender    = "sender"
	replyModeReplyAll  = "reply_all"
	maxReplyReferences = 20
)

func validateReplyHeaders(inReplyTo string, references []string) error {
	seen := make(map[string]bool, len(references)+1)
	for _, reference := range references {
		if !validMessageID(reference) {
			return validationError("reply references contain an invalid Message-ID")
		}
		if seen[reference] {
			return validationError("reply references contain a duplicate Message-ID")
		}
		seen[reference] = true
	}
	if len(references) > maxReplyReferences {
		return validationError("reply references exceed the 20-entry limit")
	}
	if inReplyTo != "" && !validMessageID(inReplyTo) {
		return validationError("in-reply-to contains an invalid Message-ID")
	}
	return nil
}

func validMessageID(value string) bool {
	if len(value) < 5 || len(value) > MaxSubjectBytes || !strings.HasPrefix(value, "<") || !strings.HasSuffix(value, ">") {
		return false
	}
	inner := value[1 : len(value)-1]
	if !strings.Contains(inner, "@") || strings.ContainsAny(inner, "<> \t\r\n\x00") {
		return false
	}
	return utf8.ValidString(value)
}

func (s *Client) ReplyMessage(ctx context.Context, input ReplyInput) (SendResult, error) {
	mode := strings.TrimSpace(input.Mode)
	if mode == "" {
		mode = replyModeSender
	}
	if mode != replyModeSender && mode != replyModeReplyAll {
		return SendResult{}, validationError("mode must be sender or reply_all")
	}
	if len(input.Body) > MaxSendBodyBytes || !utf8.ValidString(input.Body) || strings.ContainsRune(input.Body, '\x00') {
		return SendResult{}, validationError(fmt.Sprintf("body must be valid UTF-8 of at most %d bytes without NUL", MaxSendBodyBytes))
	}
	if err := validateSendIdempotencyKey(input.IdempotencyKey); err != nil {
		return SendResult{}, err
	}
	if input.ArchiveSent && !s.config.EnableSentCopy {
		// Refuse before the source read, as send_message does.
		return SendResult{}, validationError("Sent-copy archival is not enabled")
	}
	source, err := s.getReplyMetadata(ctx, GetMessageInput{
		Mailbox: input.Mailbox, UIDValidity: input.UIDValidity, UID: input.UID,
	})
	if err != nil {
		return SendResult{}, err
	}
	if !validMessageID(source.MessageID) {
		return SendResult{}, validationError("source message has no valid Message-ID for a reply")
	}

	candidates := source.ReplyTo
	if len(candidates) == 0 {
		candidates = source.From
	}
	if mode == replyModeReplyAll {
		candidates = append(append([]Address(nil), candidates...), source.To...)
		candidates = append(candidates, source.Cc...)
	}
	recipients, err := s.replyRecipients(candidates)
	if err != nil {
		return SendResult{}, err
	}
	if len(recipients) == 0 && mode == replyModeSender {
		// The account sent the source message itself, so the original To
		// recipients are the answer, as a mail client does.
		if recipients, err = s.replyRecipients(source.To); err != nil {
			return SendResult{}, err
		}
	}
	if len(recipients) == 0 {
		return SendResult{}, validationError("source message has no valid reply recipient")
	}
	if len(recipients) > MaxRecipients {
		return SendResult{}, validationError("reply recipient count exceeds 50")
	}

	subject := source.Subject
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(subject)), "re:") {
		subject = "Re: " + subject
	}
	subject = truncateUTF8(subject, MaxSubjectBytes)

	references, err := replyReferences(source.References, source.InReplyTo, source.MessageID)
	if err != nil {
		return SendResult{}, err
	}
	return s.SendMessage(ctx, SendInput{
		To: recipients, Subject: subject, Body: input.Body, IdempotencyKey: input.IdempotencyKey,
		InReplyTo: source.MessageID, References: references, Attachments: input.Attachments,
		ArchiveSent: input.ArchiveSent,
	})
}

// replyRecipients drops empty and own addresses from one candidate list,
// normalizes the rest, and keeps the first occurrence of each.
func (s *Client) replyRecipients(candidates []Address) ([]string, error) {
	var recipients []string
	seen := make(map[string]bool)
	for _, candidate := range candidates {
		address := strings.TrimSpace(candidate.Address)
		if address == "" || canonicalAddrSpec(address) == canonicalAddrSpec(s.config.Address) || canonicalAddrSpec(address) == canonicalAddrSpec(s.config.From) {
			continue
		}
		normalized, err := validateAddrSpec(address)
		if err != nil {
			return nil, validationError("source reply recipient is not a plain addr-spec")
		}
		key := canonicalAddrSpec(normalized)
		if seen[key] {
			continue
		}
		seen[key] = true
		recipients = append(recipients, normalized)
	}
	return recipients, nil
}

// replyReferences builds the bounded References chain from RFC 5322 section
// 3.6.4. When the parent has no References header, its In-Reply-To IDs are the
// only ancestry. The parent Message-ID is appended exactly once. A chain above
// the 20-entry cap keeps the most recent ancestry and the immediate parent, so
// a long but valid thread stays replyable.
func replyReferences(existing, inReplyTo []string, messageID string) ([]string, error) {
	ancestry := existing
	if len(ancestry) == 0 {
		ancestry = inReplyTo
	}
	var references []string
	seen := make(map[string]bool)
	for _, reference := range append(append([]string(nil), ancestry...), messageID) {
		reference = strings.TrimSpace(reference)
		if reference == "" || seen[reference] {
			continue
		}
		if !validMessageID(reference) {
			return nil, validationError("source message has an invalid References or In-Reply-To header")
		}
		seen[reference] = true
		references = append(references, reference)
	}
	if len(references) > maxReplyReferences {
		references = append([]string(nil), references[len(references)-maxReplyReferences:]...)
		if references[len(references)-1] != messageID {
			references = append(references[:maxReplyReferences-1], messageID)
		}
	}
	return references, nil
}
