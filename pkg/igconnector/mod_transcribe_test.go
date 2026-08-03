package igconnector

import (
	"strings"
	"testing"
	"unicode/utf8"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/event"

	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
)

func TestBuildTranscriptContent(t *testing.T) {
	t.Run("FileName taken from orig.FileName when set", func(t *testing.T) {
		orig := &event.MessageEventContent{FileName: "real.ogg", Body: "audioclip-123.mp4"}
		got := buildTranscriptContent(orig, "hello")
		if got.FileName != "real.ogg" {
			t.Errorf("FileName = %q, want %q", got.FileName, "real.ogg")
		}
	})

	t.Run("FileName taken from orig.Body when FileName is empty", func(t *testing.T) {
		orig := &event.MessageEventContent{Body: "audioclip-123.mp4"}
		got := buildTranscriptContent(orig, "hello")
		if got.FileName != "audioclip-123.mp4" {
			t.Errorf("FileName = %q, want %q", got.FileName, "audioclip-123.mp4")
		}
	})

	t.Run("Body has the microphone prefix", func(t *testing.T) {
		orig := &event.MessageEventContent{Body: "orig.ogg"}
		got := buildTranscriptContent(orig, "hello world")
		want := "🎙️ hello world"
		if got.Body != want {
			t.Errorf("Body = %q, want %q", got.Body, want)
		}
	})

	t.Run("HTML in the transcript is escaped in FormattedBody", func(t *testing.T) {
		orig := &event.MessageEventContent{Body: "orig.ogg"}
		got := buildTranscriptContent(orig, `<b>bold</b> & stuff`)
		if !strings.Contains(got.FormattedBody, "&lt;b&gt;bold&lt;/b&gt;") {
			t.Errorf("FormattedBody = %q, want escaped <b> tags", got.FormattedBody)
		}
		if !strings.Contains(got.FormattedBody, "&amp;") {
			t.Errorf("FormattedBody = %q, want escaped &", got.FormattedBody)
		}
		// Body is not HTML, so it must carry the raw, unescaped transcript.
		if !strings.Contains(got.Body, "<b>bold</b> & stuff") {
			t.Errorf("Body = %q, want the raw unescaped transcript", got.Body)
		}
	})

	t.Run("newlines become br in FormattedBody but stay as newlines in Body", func(t *testing.T) {
		orig := &event.MessageEventContent{Body: "orig.ogg"}
		got := buildTranscriptContent(orig, "line one\nline two")
		if !strings.Contains(got.FormattedBody, "line one<br>line two") {
			t.Errorf("FormattedBody = %q, want newline converted to <br>", got.FormattedBody)
		}
		if strings.Contains(got.FormattedBody, "\n") {
			t.Errorf("FormattedBody = %q, want no raw newlines left", got.FormattedBody)
		}
		if !strings.Contains(got.Body, "line one\nline two") {
			t.Errorf("Body = %q, want the raw newline preserved", got.Body)
		}
	})

	t.Run("media fields are all preserved", func(t *testing.T) {
		orig := &event.MessageEventContent{
			MsgType:      event.MsgAudio,
			URL:          "mxc://x/aud",
			File:         &event.EncryptedFileInfo{URL: "mxc://x/enc"},
			Info:         &event.FileInfo{MimeType: "audio/ogg", Duration: 4200},
			MSC3245Voice: &event.MSC3245Voice{},
			MSC1767Audio: &event.MSC1767Audio{Duration: 4200, Waveform: []int{1, 2, 3}},
			Body:         "orig.ogg",
		}
		got := buildTranscriptContent(orig, "hello")
		if got.MsgType != orig.MsgType {
			t.Errorf("MsgType = %q, want %q", got.MsgType, orig.MsgType)
		}
		if got.URL != orig.URL {
			t.Errorf("URL = %q, want %q", got.URL, orig.URL)
		}
		if got.File != orig.File {
			t.Errorf("File = %v, want the same pointer %v", got.File, orig.File)
		}
		if got.Info != orig.Info {
			t.Errorf("Info = %v, want the same pointer %v", got.Info, orig.Info)
		}
		if got.MSC3245Voice != orig.MSC3245Voice {
			t.Errorf("MSC3245Voice = %v, want the same pointer %v", got.MSC3245Voice, orig.MSC3245Voice)
		}
		if got.MSC1767Audio != orig.MSC1767Audio {
			t.Errorf("MSC1767Audio = %v, want the same pointer %v", got.MSC1767Audio, orig.MSC1767Audio)
		}
	})

	t.Run("truncation at maxCaptionRunes happens on a rune boundary with Cyrillic input", func(t *testing.T) {
		transcript := strings.Repeat("д", 9000)
		orig := &event.MessageEventContent{Body: "orig.ogg"}
		got := buildTranscriptContent(orig, transcript)
		if !utf8.ValidString(got.Body) {
			t.Fatalf("Body is not valid UTF-8: %q", got.Body)
		}
		if !strings.HasSuffix(got.Body, " …") {
			t.Errorf("Body = %q, want it to end with \" …\"", got.Body)
		}
		if !utf8.ValidString(got.FormattedBody) {
			t.Fatalf("FormattedBody is not valid UTF-8: %q", got.FormattedBody)
		}
	})
}

func TestTruncateRunes(t *testing.T) {
	t.Run("under limit is unchanged", func(t *testing.T) {
		s := "short string"
		got := truncateRunes(s, 100)
		if got != s {
			t.Errorf("truncateRunes = %q, want unchanged %q", got, s)
		}
	})

	t.Run("over limit is truncated with the ellipsis suffix", func(t *testing.T) {
		s := strings.Repeat("a", 20)
		got := truncateRunes(s, 5)
		want := strings.Repeat("a", 5) + " …"
		if got != want {
			t.Errorf("truncateRunes = %q, want %q", got, want)
		}
		if !utf8.ValidString(got) {
			t.Errorf("truncateRunes result is not valid UTF-8: %q", got)
		}
	})

	t.Run("truncation on Cyrillic runes stays valid UTF-8", func(t *testing.T) {
		s := strings.Repeat("ю", 20)
		got := truncateRunes(s, 5)
		want := strings.Repeat("ю", 5) + " …"
		if got != want {
			t.Errorf("truncateRunes = %q, want %q", got, want)
		}
		if !utf8.ValidString(got) {
			t.Errorf("truncateRunes result is not valid UTF-8: %q", got)
		}
	})
}

func audioMessage(urls ...string) *slidetypes.Message {
	var atts []*slidetypes.AudioAttachment
	for _, u := range urls {
		atts = append(atts, &slidetypes.AudioAttachment{AttachmentCDNURL: u})
	}
	return &slidetypes.Message{
		Content: slidetypes.MessageContentWrapper{
			Content: &slidetypes.MessageContentAudio{AudioAttachments: atts},
		},
	}
}

func TestVoiceNoteCDNURL(t *testing.T) {
	t.Run("audio content with one attachment returns its URL", func(t *testing.T) {
		msg := audioMessage("http://cdn/one")
		if got := voiceNoteCDNURL(msg); got != "http://cdn/one" {
			t.Errorf("voiceNoteCDNURL = %q, want %q", got, "http://cdn/one")
		}
	})

	t.Run("audio content with two attachments returns the first", func(t *testing.T) {
		msg := audioMessage("http://cdn/one", "http://cdn/two")
		if got := voiceNoteCDNURL(msg); got != "http://cdn/one" {
			t.Errorf("voiceNoteCDNURL = %q, want %q", got, "http://cdn/one")
		}
	})

	t.Run("non-audio content returns empty string", func(t *testing.T) {
		msg := &slidetypes.Message{
			Content: slidetypes.MessageContentWrapper{
				Content: &slidetypes.MessageContentText{TextBody: "hi"},
			},
		}
		if got := voiceNoteCDNURL(msg); got != "" {
			t.Errorf("voiceNoteCDNURL = %q, want empty string", got)
		}
	})

	t.Run("nil message returns empty string", func(t *testing.T) {
		if got := voiceNoteCDNURL(nil); got != "" {
			t.Errorf("voiceNoteCDNURL(nil) = %q, want empty string", got)
		}
	})

	t.Run("empty AudioAttachments returns empty string", func(t *testing.T) {
		msg := audioMessage()
		if got := voiceNoteCDNURL(msg); got != "" {
			t.Errorf("voiceNoteCDNURL = %q, want empty string", got)
		}
	})

	t.Run("nil first element returns empty string", func(t *testing.T) {
		msg := &slidetypes.Message{
			Content: slidetypes.MessageContentWrapper{
				Content: &slidetypes.MessageContentAudio{AudioAttachments: []*slidetypes.AudioAttachment{nil}},
			},
		}
		if got := voiceNoteCDNURL(msg); got != "" {
			t.Errorf("voiceNoteCDNURL = %q, want empty string", got)
		}
	})
}

func TestAudioPart(t *testing.T) {
	t.Run("picks the MsgAudio part when parts are text, audio", func(t *testing.T) {
		textPart := &bridgev2.ConvertedMessagePart{Content: &event.MessageEventContent{MsgType: event.MsgText, Body: "hi"}}
		audioContent := &event.MessageEventContent{MsgType: event.MsgAudio, Body: "voice.ogg"}
		audioPartVal := &bridgev2.ConvertedMessagePart{Content: audioContent}
		cm := &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{textPart, audioPartVal}}

		got := audioPart(cm)
		if got == nil {
			t.Fatal("audioPart returned nil, want the audio part")
		}
		if got.Content != audioContent {
			t.Errorf("audioPart returned a different part than expected")
		}
	})

	t.Run("nil cm returns nil", func(t *testing.T) {
		if got := audioPart(nil); got != nil {
			t.Errorf("audioPart(nil) = %v, want nil", got)
		}
	})

	t.Run("a part with nil Content is skipped, returns nil when no audio part", func(t *testing.T) {
		cm := &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{
			{Content: nil},
		}}
		if got := audioPart(cm); got != nil {
			t.Errorf("audioPart = %v, want nil", got)
		}
	})

	t.Run("no audio part returns nil", func(t *testing.T) {
		cm := &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{
			{Content: &event.MessageEventContent{MsgType: event.MsgText, Body: "hi"}},
			{Content: &event.MessageEventContent{MsgType: event.MsgImage, Body: "pic.jpg"}},
		}}
		if got := audioPart(cm); got != nil {
			t.Errorf("audioPart = %v, want nil", got)
		}
	})
}
