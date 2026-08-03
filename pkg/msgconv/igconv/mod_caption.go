// Personal mod: post/reel caption attribution.
//
// Upstream copies the pre-fetch XMA caption onto the fetched media part verbatim.
// This mod re-derives the caption from the actual fetched item so shared posts and
// reels render as the caption text plus an "— @user (link)" attribution line.
// Kept in its own file to minimise conflicts when merging upstream.

package igconv

import (
	"fmt"
	"html"
	"net/url"
	"strings"

	"maunium.net/go/mautrix/event"
)

// addPostCaptionWithLink rewrites content to show the post caption with an
// attribution line linking back to the original.
//
// Output shape (matches the v26.05 mod):
//
//	<blockquote><em>CAPTION<br>— @user (<a href="URL">label</a>)</em></blockquote>
//
// With no caption it degrades to just the attribution.
func addPostCaptionWithLink(content *event.MessageEventContent, caption, username, externalURL, linkLabel string) {
	if linkLabel == "" {
		linkLabel = "link"
	}
	if content.FileName == "" {
		content.FileName = content.Body
	}
	escapedURL := html.EscapeString(externalURL)
	if caption == "" {
		content.Body = fmt.Sprintf("@%s (%s)", username, externalURL)
		content.Format = event.FormatHTML
		content.FormattedBody = fmt.Sprintf(
			`<blockquote><em>@%s (<a href="%s">%s</a>)</em></blockquote>`,
			html.EscapeString(username), escapedURL, html.EscapeString(linkLabel),
		)
		return
	}
	content.Body = fmt.Sprintf("%s\n— @%s (%s)", caption, username, externalURL)
	content.Format = event.FormatHTML
	content.FormattedBody = fmt.Sprintf(
		`<blockquote><em>%s<br>— @%s (<a href="%s">%s</a>)</em></blockquote>`,
		html.EscapeString(caption), html.EscapeString(username), escapedURL, html.EscapeString(linkLabel),
	)
}

// postLinkLabel picks the word used for the link in the attribution line.
//
// The original mod keyed off "/reel/" in the URL or an "instagram://reels_share/"
// native URL. The new protocol exposes no native URL, so we additionally use the
// item's product type ("clips" is Instagram's marker for reels) and fall back to
// whether the resolved media is a video — which reproduces the observed output,
// where shared /p/ links rendered as "reel" for videos and "post" for images.
func postLinkLabel(externalURL, productType string, isVideo bool) string {
	if strings.Contains(externalURL, "/reel/") || productType == "clips" || isVideo {
		return "reel"
	}
	return "post"
}

// isStoryURL reports whether an external URL points at a shared story. Mirrors
// the /stories/ dispatch in fetchXMA.
func isStoryURL(externalURL string) bool {
	u, err := url.Parse(externalURL)
	if err != nil || u == nil {
		return false
	}
	return strings.HasPrefix(u.Path, "/stories/")
}

// firstNonEmpty returns the first non-empty string, or "" if there are none.
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
