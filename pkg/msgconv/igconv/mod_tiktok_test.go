package igconv

import "testing"

func TestIsTikTokURL(t *testing.T) {
	tests := []struct {
		url  string
		want bool
	}{
		// Real URLs seen in the chat history.
		{"https://vm.tiktok.com/ZNR9RhTmV/", true},
		{"https://vm.tiktok.com/ZNRWTXRgk/", true},
		{"https://www.tiktok.com/@user/video/1234567890", true},
		{"https://vt.tiktok.com/ZSabcdef/", true},
		{"https://tiktok.com/@user/video/1", true},
		{"http://www.tiktok.com/@user/video/1", true},
		// Must not match.
		{"https://www.instagram.com/p/DY-YRNFDPsS/", false},
		{"https://www.instagram.com/reel/ABC/", false},
		{"https://example.com/tiktok", false},
		{"", false},
		// Lookalike host must not match: the regex anchors on tiktok.com as the
		// registrable domain, not as a substring of another host.
		{"https://nottiktok.com/x", false},
		{"https://tiktok.com.evil.example/x", false},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			if got := isTikTokURL(tt.url); got != tt.want {
				t.Errorf("isTikTokURL(%q) = %v, want %v", tt.url, got, tt.want)
			}
		})
	}
}

func TestTikTokMimeType(t *testing.T) {
	tests := map[string]string{
		"/tmp/ytdlp-123/video.mp4":  "video/mp4",
		"/tmp/ytdlp-123/video.webm": "video/webm",
		"/tmp/ytdlp-123/video":      "video/mp4",
	}
	for filename, want := range tests {
		if got := tiktokMimeType(filename); got != want {
			t.Errorf("tiktokMimeType(%q) = %q, want %q", filename, got, want)
		}
	}
}

func TestEnvOr(t *testing.T) {
	if got := envOr("MAUTRIX_TEST_DEFINITELY_UNSET_VAR", "fallback"); got != "fallback" {
		t.Errorf("got %q, want %q", got, "fallback")
	}
	t.Setenv("MAUTRIX_TEST_SET_VAR", "actual")
	if got := envOr("MAUTRIX_TEST_SET_VAR", "fallback"); got != "actual" {
		t.Errorf("got %q, want %q", got, "actual")
	}
}
