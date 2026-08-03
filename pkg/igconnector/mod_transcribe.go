// Personal mod: transcribe inbound Instagram voice notes.
//
// The voice note is bridged immediately; transcription happens in the background
// and arrives afterwards as a separate message replying to the note. Nothing here
// may delay or break message delivery — every failure path logs and returns,
// leaving the voice note exactly as it was.
//
// Delivery mode is MAUTRIX_TRANSCRIBE_MODE (message|caption|both), default
// "message". Caption mode was the original design and is kept for completeness,
// but it is NOT the default: attaching a caption makes clients re-render the
// voice note as a plain downloadable file instead of a player, and Beeper iOS
// doesn't display media captions at all. Both were observed on real messages.
//
// Kept in its own file to minimise conflicts when merging upstream.

package igconnector

import (
	"context"
	"fmt"
	"html"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rs/zerolog"
	"go.mau.fi/util/ffmpeg"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/event"

	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
	"go.mau.fi/mautrix-meta/pkg/metaid"
	"go.mau.fi/mautrix-meta/pkg/msgconv/mediadl"
)

var (
	transcribeEnvPath = envOr("MAUTRIX_GEMINI_ENV_FILE", "/home/pavel/claude/beeper-transcribe/.env")
	geminiModel       = envOr("GEMINI_MODEL", "gemini-2.5-flash")
	// transcriptMode selects how the transcript is delivered:
	//   "message" — a separate message replying to the voice note (default)
	//   "caption" — an edit adding the transcript as a caption on the note itself
	//   "both"    — both of the above
	// Caption-only renders on Beeper Desktop but NOT on iOS, whose voice-note
	// player has nowhere to show a caption. Hence the default.
	transcriptMode = envOr("MAUTRIX_TRANSCRIBE_MODE", "message")
	// transcribeSem bounds concurrent transcriptions: each holds the audio in
	// memory and an outbound API call, so a burst of voice notes must not fan out.
	transcribeSem = make(chan struct{}, 2)
)

const (
	transcribeTimeout = 3 * time.Minute
	// transcribeQueueWait bounds how long a voice note waits for a worker slot
	// before being abandoned, so a backlog can't pile up goroutines indefinitely.
	transcribeQueueWait = 10 * time.Minute
	// maxTranscribeDownload caps what we'll pull from the CDN.
	maxTranscribeDownload = 25 << 20
	// maxInlineAudio is the post-conversion budget. Gemini's total request
	// ceiling is 20MB and base64 inflates by ~4/3.
	maxInlineAudio = 14 << 20
	// maxCaptionRunes bounds the caption; an unbounded body is a bad event.
	maxCaptionRunes  = 8000
	transcriptPrefix = "🎙️ "
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// voiceNoteCDNURL returns the CDN URL of the first audio attachment, or "".
func voiceNoteCDNURL(msg *slidetypes.Message) string {
	if msg == nil {
		return ""
	}
	audio, ok := msg.Content.Content.(*slidetypes.MessageContentAudio)
	if !ok || len(audio.AudioAttachments) == 0 || audio.AudioAttachments[0] == nil {
		return ""
	}
	return audio.AudioAttachments[0].AttachmentCDNURL
}

// audioPart returns the first audio part of a converted message, or nil.
func audioPart(cm *bridgev2.ConvertedMessage) *bridgev2.ConvertedMessagePart {
	if cm == nil {
		return nil
	}
	for _, part := range cm.Parts {
		if part != nil && part.Content != nil && part.Content.MsgType == event.MsgAudio {
			return part
		}
	}
	return nil
}

// buildTranscriptContent re-emits the voice note with the transcript as its
// caption. An edit replaces content wholesale, so every media field must be
// carried over — dropping MSC3245Voice/MSC1767Audio stops clients rendering it as
// a voice note, and dropping File breaks playback in encrypted rooms.
//
// FileName is set before Body is overwritten: a media event's Body doubles as its
// filename, which is exactly what the old whisper mod got wrong.
func buildTranscriptContent(orig *event.MessageEventContent, transcript string) *event.MessageEventContent {
	fileName := orig.FileName
	if fileName == "" {
		fileName = orig.Body
	}
	if fileName == "" {
		// With both empty there is no filename to preserve, and leaving it blank
		// would make the transcript itself become the filename — the very bug
		// this split exists to avoid.
		fileName = "voice-message.ogg"
	}
	transcript = truncateRunes(transcript, maxCaptionRunes)
	escaped := strings.ReplaceAll(html.EscapeString(transcript), "\n", "<br>")
	return &event.MessageEventContent{
		MsgType:       orig.MsgType,
		URL:           orig.URL,
		File:          orig.File,
		Info:          orig.Info,
		MSC3245Voice:  orig.MSC3245Voice,
		MSC1767Audio:  orig.MSC1767Audio,
		FileName:      fileName,
		Body:          transcriptPrefix + transcript,
		Format:        event.FormatHTML,
		FormattedBody: "<em>🎙️</em> " + escaped,
	}
}

// truncateRunes caps a string on a rune boundary.
func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max]) + " …"
}

// maybeTranscribeVoiceNote is called inline during message conversion, so it must
// return immediately. It only decides whether to spawn the background worker.
func (ic *IGClient) maybeTranscribeVoiceNote(
	portalKey networkid.PortalKey,
	msgID networkid.MessageID,
	msg *slidetypes.Message,
	cm *bridgev2.ConvertedMessage,
	intent bridgev2.MatrixAPI,
) {
	// Say why exactly once, otherwise a missing key is an invisible permanent
	// disable and the feature just looks broken.
	if loadGeminiAPIKey() == "" {
		ic.transcribeDisabledOnce.Do(func() {
			ic.UserLogin.Log.Warn().
				Str("key_file", transcribeEnvPath).
				Msg("Voice note transcription disabled: no Gemini API key (set MAUTRIX_GEMINI_API_KEY or GEMINI_API_KEY in the key file)")
		})
		return
	}
	if !ffmpeg.Supported() {
		ic.transcribeDisabledOnce.Do(func() {
			ic.UserLogin.Log.Warn().Msg("Voice note transcription disabled: ffmpeg not available")
		})
		return
	}
	part := audioPart(cm)
	if part == nil || part.Content.MSC3245Voice == nil {
		// Voice notes only, not arbitrary audio files.
		return
	}
	cdnURL := voiceNoteCDNURL(msg)
	if cdnURL == "" {
		return
	}
	// Snapshot the content: handleMessageDelete pops messageMediaCache, so this
	// must not share that entry.
	orig := *part.Content
	go ic.runTranscription(portalKey, msgID, msg.ID, part.ID, cdnURL, &orig, intent, ic.makeEventSender(msg.SenderFBID))
}

// runTranscription is the background worker. It never returns an error; every
// failure is logged and abandoned, leaving the voice note untouched.
func (ic *IGClient) runTranscription(
	portalKey networkid.PortalKey,
	msgID networkid.MessageID,
	srcID string,
	partID networkid.PartID,
	cdnURL string,
	orig *event.MessageEventContent,
	intent bridgev2.MatrixAPI,
	sender bridgev2.EventSender,
) {
	log := ic.UserLogin.Log.With().
		Str("action", "transcribe voice note").
		Str("message_id", string(msgID)).
		Logger()
	// Go tears down the whole process on an unrecovered panic in any goroutine.
	// Transcription is strictly best-effort and must never take the bridge with it.
	defer func() {
		if r := recover(); r != nil {
			log.Error().
				Interface("panic", r).
				Bytes("stack", debug.Stack()).
				Msg("Panic while transcribing voice note")
		}
	}()
	// Bridge-lifetime context: the per-event ctx dies as soon as the message
	// event completes, which is long before transcription finishes.
	baseCtx := log.WithContext(ic.Main.Bridge.BackgroundCtx)

	// Queue for a slot first. The work timeout starts only once we hold one,
	// otherwise a voice note that waited behind others starts with no budget left.
	select {
	case transcribeSem <- struct{}{}:
	case <-baseCtx.Done():
		log.Debug().Msg("Gave up waiting for a transcription slot")
		return
	case <-time.After(transcribeQueueWait):
		log.Info().Msg("Transcription queue is backed up, skipping this voice note")
		return
	}
	releaseSlot := sync.OnceFunc(func() { <-transcribeSem })
	defer releaseSlot()

	ctx, cancel := context.WithTimeout(baseCtx, transcribeTimeout)
	defer cancel()

	raw, err := ic.fetchVoiceNoteAudio(ctx, cdnURL, orig, intent)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to fetch voice note audio for transcription")
		return
	}

	// Always convert: the attachment carries no mime type and the filenames lie
	// (an "audioclip-….mp4" is really ogg). Letting ffmpeg sniff the container
	// means the Gemini mime is a single known literal.
	flacData, err := ffmpeg.ConvertBytes(ctx, raw, ".flac",
		[]string{}, []string{"-ac", "1", "-ar", "16000", "-c:a", "flac"}, "audio/ogg")
	if err != nil {
		log.Warn().Err(err).Msg("Failed to convert voice note for transcription")
		return
	}
	if len(flacData) > maxInlineAudio {
		log.Info().Int("size", len(flacData)).Msg("Voice note too large to transcribe inline, skipping")
		return
	}

	client := &geminiClient{apiKey: loadGeminiAPIKey(), model: geminiModel}
	transcript, err := client.Transcribe(ctx, flacData, "audio/flac")
	if err != nil {
		log.Warn().Err(err).Msg("Transcription failed")
		return
	}
	if transcript == "" {
		log.Debug().Msg("No speech detected in voice note")
		return
	}

	// Release the slot before the edit: queueTranscriptEdit waits for the message
	// row to appear and shouldn't hold a worker slot while it sleeps.
	releaseSlot()
	if transcriptMode == "caption" || transcriptMode == "both" {
		ic.queueTranscriptEdit(ctx, portalKey, msgID, srcID, partID, orig, transcript)
	}
	if transcriptMode != "caption" {
		ic.queueTranscriptMessage(ctx, portalKey, msgID, srcID, sender, transcript)
	}
	log.Debug().Int("transcript_len", len(transcript)).Msg("Queued voice note transcript")
}

// fetchVoiceNoteAudio downloads the audio, preferring the Instagram CDN. CDN URLs
// expire, so on failure it falls back to the copy already uploaded to Matrix.
func (ic *IGClient) fetchVoiceNoteAudio(
	ctx context.Context,
	cdnURL string,
	orig *event.MessageEventContent,
	intent bridgev2.MatrixAPI,
) ([]byte, error) {
	_, reader, err := mediadl.DownloadMedia(ctx, "audio/*", cdnURL, maxTranscribeDownload)
	if err == nil {
		defer reader.Close()
		// mediadl only rejects oversized bodies when the server sends a
		// Content-Length; a chunked response reports -1 and slips through, so
		// bound the read ourselves rather than trusting the header.
		data, readErr := io.ReadAll(io.LimitReader(reader, maxTranscribeDownload+1))
		if readErr != nil {
			return nil, readErr
		}
		if int64(len(data)) > maxTranscribeDownload {
			return nil, fmt.Errorf("voice note exceeds %d bytes", int64(maxTranscribeDownload))
		}
		return data, nil
	}
	zerolog.Ctx(ctx).Debug().Err(err).Msg("CDN download failed, trying the Matrix copy")
	// In encrypted portals the mxc lives in File, not URL, so both must be checked
	// or this fallback is dead code exactly where it's needed.
	if intent == nil || (orig.URL == "" && orig.File == nil) {
		return nil, fmt.Errorf("cdn download failed and no Matrix copy available: %w", err)
	}
	return intent.DownloadMedia(ctx, orig.URL, orig.File)
}

// queueTranscriptMessage posts the transcript as its own message replying to the
// voice note. This is the default because editing a caption onto the note makes
// clients re-render it as a plain downloadable file instead of a player, and
// Beeper iOS doesn't show media captions at all.
func (ic *IGClient) queueTranscriptMessage(
	ctx context.Context,
	portalKey networkid.PortalKey,
	msgID networkid.MessageID,
	srcID string,
	sender bridgev2.EventSender,
	transcript string,
) {
	log := zerolog.Ctx(ctx)
	if ic.deletedMessages.Has(srcID) {
		log.Debug().Msg("Voice note was deleted while transcribing, dropping transcript")
		return
	}
	transcript = truncateRunes(transcript, maxCaptionRunes)
	// Derived from the source ID so a redelivery can't post the transcript twice.
	transcriptID := metaid.MakeFBMessageID(srcID + "-transcript")

	ic.UserLogin.QueueRemoteEvent(&simplevent.Message[string]{
		EventMeta: simplevent.EventMeta{
			Type:      bridgev2.RemoteEventMessage,
			PortalKey: portalKey,
			Sender:    sender,
		},
		Data: transcript,
		ID:   transcriptID,
		ConvertMessageFunc: func(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, transcript string) (*bridgev2.ConvertedMessage, error) {
			escaped := strings.ReplaceAll(html.EscapeString(transcript), "\n", "<br>")
			return &bridgev2.ConvertedMessage{
				ReplyTo: &networkid.MessageOptionalPartID{MessageID: msgID},
				Parts: []*bridgev2.ConvertedMessagePart{{
					Type: event.EventMessage,
					Content: &event.MessageEventContent{
						MsgType:       event.MsgNotice,
						Body:          transcriptPrefix + transcript,
						Format:        event.FormatHTML,
						FormattedBody: "<em>🎙️</em> " + escaped,
					},
				}},
			}, nil
		},
	})
}

// matchPart finds the stored part with the given ID, so the transcript lands on
// the audio part rather than blindly on the first part of the message.
func matchPart(existing []*database.Message, partID networkid.PartID) *database.Message {
	for _, m := range existing {
		if m != nil && m.PartID == partID {
			return m
		}
	}
	return nil
}

// queueTranscriptEdit dispatches the edit that adds the caption. The message row
// is written after conversion returns, so the target may not exist yet.
func (ic *IGClient) queueTranscriptEdit(
	ctx context.Context,
	portalKey networkid.PortalKey,
	msgID networkid.MessageID,
	srcID string,
	partID networkid.PartID,
	orig *event.MessageEventContent,
	transcript string,
) {
	log := zerolog.Ctx(ctx)
	if ic.deletedMessages.Has(srcID) {
		log.Debug().Msg("Voice note was deleted while transcribing, dropping transcript")
		return
	}
	var target *database.Message
	for _, wait := range []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second} {
		if wait > 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return
			}
		}
		var err error
		target, err = ic.Main.Bridge.DB.Message.GetFirstPartByID(ctx, ic.UserLogin.ID, msgID)
		if err != nil {
			log.Warn().Err(err).Msg("Failed to look up transcript target")
			return
		}
		if target != nil {
			break
		}
	}
	if target == nil {
		log.Warn().Msg("Transcript target message never appeared, dropping transcript")
		return
	}
	// Re-check: the delete may have landed while we waited for the row.
	if ic.deletedMessages.Has(srcID) {
		log.Debug().Msg("Voice note was deleted while transcribing, dropping transcript")
		return
	}

	ic.UserLogin.QueueRemoteEvent(&simplevent.Message[string]{
		EventMeta: simplevent.EventMeta{
			Type:      bridgev2.RemoteEventEdit,
			PortalKey: portalKey,
			Sender:    bridgev2.EventSender{ForceEditOrigSender: true},
		},
		Data:          transcript,
		TargetMessage: msgID,
		ConvertEditFunc: func(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, existing []*database.Message, transcript string) (*bridgev2.ConvertedEdit, error) {
			target := matchPart(existing, partID)
			if target == nil {
				return nil, fmt.Errorf("no existing part %q for transcript edit %s", partID, msgID)
			}
			return &bridgev2.ConvertedEdit{
				ModifiedParts: []*bridgev2.ConvertedEditPart{{
					Part:    target,
					Type:    event.EventMessage,
					Content: buildTranscriptContent(orig, transcript),
				}},
			}, nil
		},
	})
}
