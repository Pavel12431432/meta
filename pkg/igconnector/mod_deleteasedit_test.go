package igconnector

import (
	"testing"

	"maunium.net/go/mautrix/event"
)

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
