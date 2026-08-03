// Personal mod: preserve deleted messages.
//
// Instead of removing a message from the Matrix room when Instagram reports it as
// deleted/unsent, rewrite it as a strikethrough edit so the original text stays
// visible. Kept in its own file to minimise conflicts when merging upstream.

package igconnector

import (
	"context"
	"fmt"
	"html"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/event"

	"go.mau.fi/mautrix-meta/pkg/metaid"
)

// deletedMessagePlaceholder is used when the original text isn't known, e.g. for
// media-only messages or messages received before the bridge last restarted.
const deletedMessagePlaceholder = "[deleted message]"

// mediaMsgTypes are the message types whose media we keep on delete.
var mediaMsgTypes = map[event.MessageType]string{
	event.MsgImage: "image",
	event.MsgVideo: "video",
	event.MsgAudio: "voice note",
	event.MsgFile:  "file",
}

// cacheMediaForDelete stores the converted media content of an incoming message so
// that a later delete can keep the picture/video instead of dropping it. Only the
// first media part is kept; text-only messages are handled by messageTextCache.
func (ic *IGClient) cacheMediaForDelete(msgID string, cm *bridgev2.ConvertedMessage) {
	if cm == nil {
		return
	}
	for _, part := range cm.Parts {
		if part == nil || part.Content == nil {
			continue
		}
		if _, ok := mediaMsgTypes[part.Content.MsgType]; ok {
			ic.messageMediaCache.Set(msgID, part.Content)
			return
		}
	}
}

// buildDeletedMediaContent keeps the original media and marks it deleted with a
// caption. In Matrix, a media event's Body doubles as the filename unless FileName
// is set, so the filename is moved to FileName first and Body becomes the caption.
// (The old whisper mod got this wrong and welded its text onto the filename.)
func buildDeletedMediaContent(orig *event.MessageEventContent) *event.MessageEventContent {
	label := mediaMsgTypes[orig.MsgType]
	if label == "" {
		label = "attachment"
	}
	fileName := orig.FileName
	if fileName == "" {
		fileName = orig.Body
	}
	caption := fmt.Sprintf("[deleted %s]", label)
	return &event.MessageEventContent{
		MsgType:       orig.MsgType,
		URL:           orig.URL,
		File:          orig.File,
		Info:          orig.Info,
		FileName:      fileName,
		Body:          caption,
		Format:        event.FormatHTML,
		FormattedBody: fmt.Sprintf("<del>%s</del>", caption),
	}
}

// buildDeletedMessageContent renders a deleted message as a strikethrough edit,
// preserving the original text when it is known.
//
// Note: unlike the original v26.05 mod, originalText is HTML-escaped. The old
// version interpolated it raw, so a message containing "<" produced broken markup.
func buildDeletedMessageContent(originalText string) *event.MessageEventContent {
	if originalText == "" {
		return &event.MessageEventContent{
			MsgType:       event.MsgText,
			Body:          deletedMessagePlaceholder,
			Format:        event.FormatHTML,
			FormattedBody: fmt.Sprintf("<del>%s</del>", deletedMessagePlaceholder),
		}
	}
	return &event.MessageEventContent{
		MsgType:       event.MsgText,
		Body:          "[deleted] " + originalText,
		Format:        event.FormatHTML,
		FormattedBody: fmt.Sprintf("<del>%s</del>", html.EscapeString(originalText)),
	}
}

// handleMessageDelete turns an Instagram delete into a strikethrough edit when the
// target message is known, and falls back to a real removal otherwise.
func (ic *IGClient) handleMessageDelete(ctx context.Context, portalKey networkid.PortalKey, id string) bridgev2.EventHandlingResult {
	msgID := metaid.MakeFBMessageID(id)
	cachedText, _ := ic.messageTextCache.Pop(id)
	cachedMedia, _ := ic.messageMediaCache.Pop(id)
	// Tell any in-flight transcription to stand down: its edit would overwrite the
	// "[deleted voice note]" marker and bring the message back. See mod_transcribe.go.
	ic.deletedMessages.Add(id)

	originalMsg, err := ic.Main.Bridge.DB.Message.GetFirstPartByID(ctx, ic.UserLogin.ID, msgID)
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Str("message_id", id).
			Msg("Failed to look up delete target, falling back to real delete")
		return ic.removeMessage(portalKey, msgID)
	} else if originalMsg == nil {
		zerolog.Ctx(ctx).Warn().Str("message_id", id).
			Msg("Delete target not found, falling back to real delete")
		return ic.removeMessage(portalKey, msgID)
	}

	return ic.UserLogin.QueueRemoteEvent(&simplevent.Message[string]{
		EventMeta: simplevent.EventMeta{
			Type:      bridgev2.RemoteEventEdit,
			PortalKey: portalKey,
			Sender:    bridgev2.EventSender{ForceEditOrigSender: true},
		},
		Data:          cachedText,
		TargetMessage: msgID,
		ConvertEditFunc: func(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, existing []*database.Message, originalText string) (*bridgev2.ConvertedEdit, error) {
			if len(existing) == 0 {
				return nil, fmt.Errorf("no existing message found for delete event %s", msgID)
			} else if len(existing) > 1 {
				zerolog.Ctx(ctx).Warn().
					Int("existing_count", len(existing)).
					Msg("Multiple existing messages found for delete event, using the first one")
			}
			content := buildDeletedMessageContent(originalText)
			if cachedMedia != nil {
				content = buildDeletedMediaContent(cachedMedia)
			}
			return &bridgev2.ConvertedEdit{
				ModifiedParts: []*bridgev2.ConvertedEditPart{{
					Part:    existing[0],
					Type:    event.EventMessage,
					Content: content,
				}},
			}, nil
		},
	})
}

// removeMessage is the upstream behaviour: actually remove the message.
func (ic *IGClient) removeMessage(portalKey networkid.PortalKey, msgID networkid.MessageID) bridgev2.EventHandlingResult {
	return ic.UserLogin.QueueRemoteEvent(&simplevent.MessageRemove{
		EventMeta: simplevent.EventMeta{
			Type:      bridgev2.RemoteEventMessageRemove,
			PortalKey: portalKey,
		},
		TargetMessage: msgID,
	})
}
