// Personal mod: TikTok video embeds.
//
// Instagram DMs containing a TikTok link only arrive as a link preview. This
// downloads the video with yt-dlp and attaches it as a real video part so it
// plays inline. Kept in its own file to minimise conflicts when merging upstream.

package igconv

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"

	"go.mau.fi/mautrix-meta/pkg/msgconv/mediadl"
)

// Paths to the local tooling. Overridable so this isn't pinned to one machine.
var (
	ytdlpPath        = envOr("MAUTRIX_YTDLP_PATH", "/home/pavel/claude/yt-dlp")
	ytdlpCookiesPath = envOr("MAUTRIX_TIKTOK_COOKIES", "/home/pavel/claude/tiktok-cookies.txt")
)

// ytdlpTimeout bounds the download so a slow or hanging yt-dlp can't stall
// message conversion indefinitely. The original mod had no timeout.
const ytdlpTimeout = 2 * time.Minute

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

var tiktokURLRegex = regexp.MustCompile(`https?://(?:(?:www|vm|vt)\.)?tiktok\.com/\S+`)

func isTikTokURL(u string) bool {
	return tiktokURLRegex.MatchString(u)
}

type ytDLPResult struct {
	Data        []byte
	MimeType    string
	Description string
	Uploader    string
}

// downloadWithYTDLP fetches a video and its metadata into memory.
func downloadWithYTDLP(ctx context.Context, videoURL string) (*ytDLPResult, error) {
	log := zerolog.Ctx(ctx)
	tmpDir, err := os.MkdirTemp("", "ytdlp-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	ctx, cancel := context.WithTimeout(ctx, ytdlpTimeout)
	defer cancel()

	outTemplate := filepath.Join(tmpDir, "video.%(ext)s")
	infoPath := filepath.Join(tmpDir, "video.info.json")
	args := []string{
		"--no-playlist",
		"--max-filesize", "50m",
		"-f", "mp4/best[ext=mp4]/best",
		"--write-info-json",
		"--no-clean-info-json",
		"-o", outTemplate,
	}
	if _, statErr := os.Stat(ytdlpCookiesPath); statErr == nil {
		args = append(args, "--cookies", ytdlpCookiesPath)
	} else {
		log.Debug().Str("cookies_path", ytdlpCookiesPath).Msg("TikTok cookie file missing, continuing without it")
	}
	args = append(args, videoURL)

	output, err := exec.CommandContext(ctx, ytdlpPath, args...).CombinedOutput()
	if err != nil {
		log.Warn().Err(err).Str("output", string(output)).Msg("yt-dlp failed")
		return nil, fmt.Errorf("yt-dlp failed: %w", err)
	}

	// Find the video file (everything except the sidecar .json)
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read temp dir: %w", err)
	}
	var videoFile string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			videoFile = filepath.Join(tmpDir, entry.Name())
			break
		}
	}
	if videoFile == "" {
		return nil, fmt.Errorf("no video file from yt-dlp")
	}

	data, err := os.ReadFile(videoFile)
	if err != nil {
		return nil, fmt.Errorf("failed to read yt-dlp output: %w", err)
	}

	result := &ytDLPResult{Data: data, MimeType: tiktokMimeType(videoFile)}

	if infoData, err := os.ReadFile(infoPath); err == nil {
		var info struct {
			Description string `json:"description"`
			Uploader    string `json:"uploader"`
		}
		if json.Unmarshal(infoData, &info) == nil {
			result.Description = info.Description
			result.Uploader = info.Uploader
		}
	}
	return result, nil
}

// tiktokMimeType picks the mime type from the downloaded file's extension.
func tiktokMimeType(filename string) string {
	if strings.HasSuffix(filename, ".webm") {
		return "video/webm"
	}
	return "video/mp4"
}

// tiktokVideoPart downloads the TikTok at previewURL and returns it as a video
// part, or nil if anything goes wrong (the link preview is left alone).
func (mc *MessageConverter) tiktokVideoPart(ctx context.Context, previewURL string) *bridgev2.ConvertedMessagePart {
	log := zerolog.Ctx(ctx)
	log.Debug().Str("tiktok_url", previewURL).Msg("Downloading TikTok video from URL preview")
	result, err := downloadWithYTDLP(ctx, previewURL)
	if err != nil {
		log.Err(err).Str("tiktok_url", previewURL).Msg("Failed to download TikTok video")
		return nil
	}
	portal, _ := ctx.Value(mediadl.ContextKeyPortal).(*bridgev2.Portal)
	intent, _ := ctx.Value(mediadl.ContextKeyIntent).(bridgev2.MatrixAPI)
	if portal == nil || intent == nil {
		log.Warn().Msg("Missing portal/intent in context, cannot upload TikTok video")
		return nil
	}
	mxc, file, err := intent.UploadMedia(ctx, portal.MXID, result.Data, "tiktok.mp4", result.MimeType)
	if err != nil {
		log.Err(err).Msg("Failed to upload TikTok video")
		return nil
	}
	content := &event.MessageEventContent{
		MsgType: event.MsgVideo,
		Body:    "tiktok.mp4",
		URL:     mxc,
		File:    file,
		Info: &event.FileInfo{
			MimeType: result.MimeType,
			Size:     len(result.Data),
		},
	}
	uploader := result.Uploader
	if uploader == "" {
		uploader = "TikTok"
	}
	addPostCaptionWithLink(content, result.Description, uploader, previewURL, "tiktok")
	return &bridgev2.ConvertedMessagePart{
		ID:      networkid.PartID("tiktok_video"),
		Type:    event.EventMessage,
		Content: content,
		Extra:   map[string]any{"external_url": previewURL},
	}
}
