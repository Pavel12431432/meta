package igconv

import (
	"testing"

	"maunium.net/go/mautrix/event"
)

// Expected values are the real output of the v26.05 bridge, captured from the
// Instagram self-chat via the Beeper Desktop API. Note the captured HTML has
// been through Beeper's sanitiser, which adds rel/target to anchors and decodes
// harmless entities; the strings here are the raw pre-sanitiser form.
func TestAddPostCaptionWithLink(t *testing.T) {
	tests := []struct {
		name          string
		caption       string
		username      string
		externalURL   string
		linkLabel     string
		wantBody      string
		wantFormatted string
	}{
		{
			name:          "tiktok with caption",
			caption:       "Old but gold😂 #drdonor #music #bulgaria #funny #hiphop ",
			username:      "dr.donor",
			externalURL:   "https://vm.tiktok.com/ZNR9RhTmV/",
			linkLabel:     "tiktok",
			wantBody:      "Old but gold😂 #drdonor #music #bulgaria #funny #hiphop \n— @dr.donor (https://vm.tiktok.com/ZNR9RhTmV/)",
			wantFormatted: `<blockquote><em>Old but gold😂 #drdonor #music #bulgaria #funny #hiphop <br>— @dr.donor (<a href="https://vm.tiktok.com/ZNR9RhTmV/">tiktok</a>)</em></blockquote>`,
		},
		{
			name:          "reel with caption",
			caption:       "Класическа ситуация... #fyp #foryou #забавно #смешно #смях",
			username:      "nasi_svej",
			externalURL:   "https://www.instagram.com/p/DWE5dsujMc-/",
			linkLabel:     "reel",
			wantBody:      "Класическа ситуация... #fyp #foryou #забавно #смешно #смях\n— @nasi_svej (https://www.instagram.com/p/DWE5dsujMc-/)",
			wantFormatted: `<blockquote><em>Класическа ситуация... #fyp #foryou #забавно #смешно #смях<br>— @nasi_svej (<a href="https://www.instagram.com/p/DWE5dsujMc-/">reel</a>)</em></blockquote>`,
		},
		{
			name:          "post with caption",
			caption:       "Nqma da zabravq che bqh purviq da go vidi ot vseki car spotter 😝✌️",
			username:      "detkata.4294",
			externalURL:   "https://www.instagram.com/p/DY-YRNFDPsS/",
			linkLabel:     "post",
			wantBody:      "Nqma da zabravq che bqh purviq da go vidi ot vseki car spotter 😝✌️\n— @detkata.4294 (https://www.instagram.com/p/DY-YRNFDPsS/)",
			wantFormatted: `<blockquote><em>Nqma da zabravq che bqh purviq da go vidi ot vseki car spotter 😝✌️<br>— @detkata.4294 (<a href="https://www.instagram.com/p/DY-YRNFDPsS/">post</a>)</em></blockquote>`,
		},
		{
			name:          "no caption falls back to attribution only",
			caption:       "",
			username:      "someone",
			externalURL:   "https://www.instagram.com/p/ABC/",
			linkLabel:     "post",
			wantBody:      "@someone (https://www.instagram.com/p/ABC/)",
			wantFormatted: `<blockquote><em>@someone (<a href="https://www.instagram.com/p/ABC/">post</a>)</em></blockquote>`,
		},
		{
			name:          "empty label degrades to link",
			caption:       "",
			username:      "someone",
			externalURL:   "https://example.com/x",
			linkLabel:     "",
			wantBody:      "@someone (https://example.com/x)",
			wantFormatted: `<blockquote><em>@someone (<a href="https://example.com/x">link</a>)</em></blockquote>`,
		},
		{
			// The original mod interpolated the caption raw, so this produced
			// broken markup. It must be escaped.
			name:          "html in caption is escaped",
			caption:       `<script>alert("x")</script> & more`,
			username:      "a<b",
			externalURL:   "https://example.com/?a=1&b=2",
			linkLabel:     "post",
			wantBody:      "<script>alert(\"x\")</script> & more\n— @a<b (https://example.com/?a=1&b=2)",
			wantFormatted: `<blockquote><em>&lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; &amp; more<br>— @a&lt;b (<a href="https://example.com/?a=1&amp;b=2">post</a>)</em></blockquote>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := &event.MessageEventContent{MsgType: event.MsgVideo, Body: "video.mp4"}
			addPostCaptionWithLink(content, tt.caption, tt.username, tt.externalURL, tt.linkLabel)
			if content.Body != tt.wantBody {
				t.Errorf("Body\n got: %q\nwant: %q", content.Body, tt.wantBody)
			}
			if content.FormattedBody != tt.wantFormatted {
				t.Errorf("FormattedBody\n got: %q\nwant: %q", content.FormattedBody, tt.wantFormatted)
			}
			if content.Format != event.FormatHTML {
				t.Errorf("Format = %q, want %q", content.Format, event.FormatHTML)
			}
			// The original filename must be preserved so the media still has a name.
			if content.FileName != "video.mp4" {
				t.Errorf("FileName = %q, want %q", content.FileName, "video.mp4")
			}
		})
	}
}

func TestAddPostCaptionWithLinkKeepsExistingFileName(t *testing.T) {
	content := &event.MessageEventContent{MsgType: event.MsgVideo, Body: "body", FileName: "already.mp4"}
	addPostCaptionWithLink(content, "cap", "user", "https://example.com", "post")
	if content.FileName != "already.mp4" {
		t.Errorf("FileName = %q, want it left alone", content.FileName)
	}
}

func TestPostLinkLabel(t *testing.T) {
	tests := []struct {
		name        string
		externalURL string
		productType string
		isVideo     bool
		want        string
	}{
		{"explicit reel url", "https://www.instagram.com/reel/ABC/", "", false, "reel"},
		{"clips product type", "https://www.instagram.com/p/ABC/", "clips", false, "reel"},
		// Observed behaviour: shared /p/ links showed "reel" for videos.
		{"video p-link is a reel", "https://www.instagram.com/p/DWE5dsujMc-/", "feed", true, "reel"},
		{"image p-link is a post", "https://www.instagram.com/p/DY-YRNFDPsS/", "feed", false, "post"},
		{"plain post", "https://www.instagram.com/p/ABC/", "", false, "post"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := postLinkLabel(tt.externalURL, tt.productType, tt.isVideo); got != tt.want {
				t.Errorf("postLinkLabel(%q, %q, %v) = %q, want %q", tt.externalURL, tt.productType, tt.isVideo, got, tt.want)
			}
		})
	}
}

// Regression: shared stories must NOT get post-style attribution. Observed
// 2026-08-03, a shared story rendered as "@btvnovinite (reel)", losing
// upstream's "Shared X's story" wording and mislabelling it.
func TestIsStoryURL(t *testing.T) {
	tests := []struct {
		url  string
		want bool
	}{
		{"https://www.instagram.com/stories/btvnovinite/3954831982856801418?reel_id=24332099919", true},
		{"https://www.instagram.com/stories/krisidoncheva/3926096072225397625/", true},
		{"https://instagram.com/stories/someone/123", true},
		{"https://www.instagram.com/p/DayFMHYKj3z/", false},
		{"https://www.instagram.com/reel/ABC/", false},
		{"https://vm.tiktok.com/ZNR9RhTmV/", false},
		{"", false},
		// Must key off the path, not a substring anywhere in the URL.
		{"https://www.instagram.com/p/ABC/?next=/stories/x", false},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			if got := isStoryURL(tt.url); got != tt.want {
				t.Errorf("isStoryURL(%q) = %v, want %v", tt.url, got, tt.want)
			}
		})
	}
}

func TestFirstNonEmpty(t *testing.T) {
	if got := firstNonEmpty("", "", "third"); got != "third" {
		t.Errorf("got %q, want %q", got, "third")
	}
	if got := firstNonEmpty("first", "second"); got != "first" {
		t.Errorf("got %q, want %q", got, "first")
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Errorf("got %q, want empty", got)
	}
}
