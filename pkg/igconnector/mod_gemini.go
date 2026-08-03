// Personal mod: minimal Gemini client for voice-note transcription.
//
// Transport only — no bridge types here. net/http rather than the Google SDK so
// this adds no dependency. Prompts are carried over verbatim from Pavel's
// beeper-transcribe project, which had already been tuned against real Bulgarian
// voice notes; do not "improve" their wording without re-testing.
//
// Kept in its own file to minimise conflicts when merging upstream.

package igconnector

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// transcribePrompt is verbatim from beeper-transcribe/transcribe.py.
const transcribePrompt = "Transcribe this voice message accurately in its ORIGINAL language (it is often Bulgarian, sometimes English). Lightly clean it: drop filler words, stutters and false starts (“um”, “mmm”, repeated words), but keep ALL substantive content and meaning verbatim — do not paraphrase or summarize. Add natural punctuation and paragraph breaks. Output ONLY the transcript text, no preamble, no quotes, no language label."

// summaryPrompt is verbatim from beeper-transcribe/transcribe.py. The
// "Cyrillic ⇒ Bulgarian, never Russian" sentence fixes an observed bug where
// short Bulgarian clips were summarised as Russian. Do not reword it.
const summaryPrompt = "Summarize the following voice-message transcript in 1–3 short bullet points, in the SAME language as the transcript. The transcript is Bulgarian or English — NEVER Russian; if it is in Cyrillic, it is Bulgarian, so write the summary in Bulgarian. Capture only the key points / asks / decisions. Output ONLY the bullets.\n\nTranscript:\n"

const geminiAPIBase = "https://generativelanguage.googleapis.com/v1beta/models/"

// geminiHTTPClient is shared; the per-request deadline comes from the context.
var geminiHTTPClient = &http.Client{Timeout: 2 * time.Minute}

// retryBackoff is a var so tests can shorten it.
var retryBackoff = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}

// retryableStatus lists the statuses worth retrying. Notably 400 is absent: an
// oversized inline request fails deterministically and retrying just burns quota.
var retryableStatus = map[int]bool{429: true, 500: true, 502: true, 503: true, 504: true}

type geminiClient struct {
	apiKey string
	model  string
}

// geminiEndpoint builds the generateContent URL. The colon before the method is
// Google's custom-method syntax and must NOT be percent-encoded, so this is plain
// concatenation rather than url.JoinPath/PathEscape.
func geminiEndpoint(model string) string {
	return geminiAPIBase + model + ":generateContent"
}

// parseDotenvValue pulls a single value out of .env-style contents. Deliberately
// minimal: no interpolation, no escape sequences.
func parseDotenvValue(contents, key string) string {
	for _, line := range strings.Split(contents, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, found := strings.Cut(line, "=")
		if !found || strings.TrimSpace(k) != key {
			continue
		}
		v = strings.TrimSpace(v)
		// The live file quotes the value; leaving the quotes on yields a 401.
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		return v
	}
	return ""
}

var (
	geminiKeyOnce sync.Once
	geminiKey     string
)

// loadGeminiAPIKey resolves the key once per process: env var first, then the
// key file. An empty result disables transcription entirely.
func loadGeminiAPIKey() string {
	geminiKeyOnce.Do(func() {
		if k := os.Getenv("MAUTRIX_GEMINI_API_KEY"); k != "" {
			geminiKey = k
			return
		}
		b, err := os.ReadFile(transcribeEnvPath)
		if err != nil {
			return
		}
		geminiKey = parseDotenvValue(string(b), "GEMINI_API_KEY")
	})
	return geminiKey
}

type geminiInlineData struct {
	MimeType string `json:"mime_type"`
	Data     string `json:"data"`
}

type geminiPart struct {
	Text       string            `json:"text,omitempty"`
	InlineData *geminiInlineData `json:"inline_data,omitempty"`
}

type geminiContent struct {
	Parts []geminiPart `json:"parts"`
}

type geminiRequest struct {
	Contents []geminiContent `json:"contents"`
}

// geminiResponse mirrors the response, which is always lowerCamelCase.
type geminiResponse struct {
	Candidates []struct {
		Content *struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

// buildTranscribeRequest marshals an audio-plus-prompt request. Audio part first,
// prompt second — the order validated against the API.
func buildTranscribeRequest(audio []byte, mimeType string) ([]byte, error) {
	return json.Marshal(geminiRequest{Contents: []geminiContent{{Parts: []geminiPart{
		{InlineData: &geminiInlineData{MimeType: mimeType, Data: base64.StdEncoding.EncodeToString(audio)}},
		{Text: transcribePrompt},
	}}}})
}

// buildSummaryRequest marshals a text-only summary request.
func buildSummaryRequest(transcript string) ([]byte, error) {
	return json.Marshal(geminiRequest{Contents: []geminiContent{{Parts: []geminiPart{
		{Text: summaryPrompt + transcript},
	}}}})
}

// extractText pulls the generated text out of a response body. A blocked or
// empty candidate is not an error — it just means there was nothing to say.
func extractText(respBody []byte) (string, error) {
	var resp geminiResponse
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return "", fmt.Errorf("failed to decode response: %w", err)
	}
	if resp.Error != nil {
		return "", fmt.Errorf("gemini error %d (%s): %s", resp.Error.Code, resp.Error.Status, resp.Error.Message)
	}
	if len(resp.Candidates) == 0 || resp.Candidates[0].Content == nil {
		return "", nil
	}
	var sb strings.Builder
	for _, p := range resp.Candidates[0].Content.Parts {
		sb.WriteString(p.Text)
	}
	return strings.TrimSpace(sb.String()), nil
}

// generate POSTs a prepared body, retrying only transient statuses.
func (g *geminiClient) generate(ctx context.Context, body []byte) ([]byte, error) {
	endpoint := geminiEndpoint(g.model)
	var lastErr error
	for attempt := 0; attempt <= len(retryBackoff); attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(retryBackoff[attempt-1]):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("x-goog-api-key", g.apiKey)
		req.Header.Set("Content-Type", "application/json")

		resp, err := geminiHTTPClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("request failed: %w", err)
		}
		respBody, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("failed to read response: %w", readErr)
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return respBody, nil
		}
		lastErr = fmt.Errorf("gemini returned HTTP %d: %s", resp.StatusCode, truncateForLog(string(respBody), 200))
		if !retryableStatus[resp.StatusCode] {
			return nil, lastErr
		}
	}
	return nil, lastErr
}

// Transcribe returns the transcript of the given audio, or "" if there's no speech.
func (g *geminiClient) Transcribe(ctx context.Context, audio []byte, mimeType string) (string, error) {
	body, err := buildTranscribeRequest(audio, mimeType)
	if err != nil {
		return "", err
	}
	respBody, err := g.generate(ctx, body)
	if err != nil {
		return "", err
	}
	return extractText(respBody)
}

// Summarize is wired but off by default; it exists so the tuned prompt lives in
// the codebase rather than only in the old Python project.
func (g *geminiClient) Summarize(ctx context.Context, transcript string) (string, error) {
	body, err := buildSummaryRequest(transcript)
	if err != nil {
		return "", err
	}
	respBody, err := g.generate(ctx, body)
	if err != nil {
		return "", err
	}
	return extractText(respBody)
}

// truncateForLog keeps error logs bounded. Cuts on a rune boundary so structured
// logs never carry invalid UTF-8. Never used on the API key.
func truncateForLog(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}
