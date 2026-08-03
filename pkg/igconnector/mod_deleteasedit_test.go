package igconnector

import (
	"testing"

	"maunium.net/go/mautrix/event"
)

func TestBuildDeletedMediaContent(t *testing.T) {
	tests := []struct {
		name         string
		orig         *event.MessageEventContent
		wantBody     string
		wantFileName string
	}{
		{
			name:         "image keeps media, gains caption",
			orig:         &event.MessageEventContent{MsgType: event.MsgImage, Body: "FullSizeRender.jpeg", URL: "mxc://x/img"},
			wantBody:     "[deleted image]",
			wantFileName: "FullSizeRender.jpeg",
		},
		{
			name:         "video",
			orig:         &event.MessageEventContent{MsgType: event.MsgVideo, Body: "clip.mp4", URL: "mxc://x/vid"},
			wantBody:     "[deleted video]",
			wantFileName: "clip.mp4",
		},
		{
			name:         "audio is called a voice note",
			orig:         &event.MessageEventContent{MsgType: event.MsgAudio, Body: "original.ogg", URL: "mxc://x/aud"},
			wantBody:     "[deleted voice note]",
			wantFileName: "original.ogg",
		},
		{
			name:         "existing FileName wins over Body",
			orig:         &event.MessageEventContent{MsgType: event.MsgImage, Body: "some caption", FileName: "real.jpg", URL: "mxc://x/i"},
			wantBody:     "[deleted image]",
			wantFileName: "real.jpg",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildDeletedMediaContent(tt.orig)
			if got.Body != tt.wantBody {
				t.Errorf("Body = %q, want %q", got.Body, tt.wantBody)
			}
			if got.FileName != tt.wantFileName {
				t.Errorf("FileName = %q, want %q", got.FileName, tt.wantFileName)
			}
			if got.FormattedBody != "<del>"+tt.wantBody+"</del>" {
				t.Errorf("FormattedBody = %q", got.FormattedBody)
			}
			// The whole point: the media must survive.
			if got.URL != tt.orig.URL {
				t.Errorf("URL = %q, want %q (media was dropped)", got.URL, tt.orig.URL)
			}
			if got.MsgType != tt.orig.MsgType {
				t.Errorf("MsgType = %q, want %q", got.MsgType, tt.orig.MsgType)
			}
		})
	}
}

func TestBuildDeletedMessageContent(t *testing.T) {
	tests := []struct {
		name          string
		originalText  string
		wantBody      string
		wantFormatted string
	}{
		{
			name:          "known text is struck through",
			originalText:  "hello world",
			wantBody:      "[deleted] hello world",
			wantFormatted: "<del>hello world</del>",
		},
		{
			name:          "unknown text falls back to placeholder",
			originalText:  "",
			wantBody:      "[deleted message]",
			wantFormatted: "<del>[deleted message]</del>",
		},
		{
			// The original mod interpolated the text raw, so this broke the markup.
			name:          "html in original text is escaped",
			originalText:  `<b>bold</b> & "quoted"`,
			wantBody:      `[deleted] <b>bold</b> & "quoted"`,
			wantFormatted: `<del>&lt;b&gt;bold&lt;/b&gt; &amp; &#34;quoted&#34;</del>`,
		},
		{
			name:          "unicode is preserved",
			originalText:  "Класическа ситуация 😂",
			wantBody:      "[deleted] Класическа ситуация 😂",
			wantFormatted: "<del>Класическа ситуация 😂</del>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := buildDeletedMessageContent(tt.originalText)
			if content.Body != tt.wantBody {
				t.Errorf("Body\n got: %q\nwant: %q", content.Body, tt.wantBody)
			}
			if content.FormattedBody != tt.wantFormatted {
				t.Errorf("FormattedBody\n got: %q\nwant: %q", content.FormattedBody, tt.wantFormatted)
			}
			if content.Format != event.FormatHTML {
				t.Errorf("Format = %q, want %q", content.Format, event.FormatHTML)
			}
			if content.MsgType != event.MsgText {
				t.Errorf("MsgType = %q, want %q", content.MsgType, event.MsgText)
			}
		})
	}
}
