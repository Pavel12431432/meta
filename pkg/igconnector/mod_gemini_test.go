package igconnector

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestParseDotenvValue(t *testing.T) {
	tests := []struct {
		name     string
		contents string
		key      string
		want     string
	}{
		{
			name:     "double-quoted value (the live format)",
			contents: `GEMINI_API_KEY="abc123"`,
			key:      "GEMINI_API_KEY",
			want:     "abc123",
		},
		{
			name:     "single-quoted value",
			contents: `GEMINI_API_KEY='abc123'`,
			key:      "GEMINI_API_KEY",
			want:     "abc123",
		},
		{
			name:     "unquoted value",
			contents: `GEMINI_API_KEY=abc123`,
			key:      "GEMINI_API_KEY",
			want:     "abc123",
		},
		{
			name:     "export prefix",
			contents: `export GEMINI_API_KEY=abc123`,
			key:      "GEMINI_API_KEY",
			want:     "abc123",
		},
		{
			name: "comment lines are skipped",
			contents: "# this is a comment\n" +
				"GEMINI_API_KEY=abc123\n",
			key:  "GEMINI_API_KEY",
			want: "abc123",
		},
		{
			name: "blank lines are skipped",
			contents: "\n\n" +
				"GEMINI_API_KEY=abc123\n\n",
			key:  "GEMINI_API_KEY",
			want: "abc123",
		},
		{
			name:     "missing key returns empty string",
			contents: `OTHER_KEY=abc123`,
			key:      "GEMINI_API_KEY",
			want:     "",
		},
		{
			name:     "key that is a substring of another key is not matched",
			contents: `MYKEY=x`,
			key:      "KEY",
			want:     "",
		},
		{
			// TrimSpace strips \r along with other whitespace, so CRLF files
			// resolve to the same clean value as LF files.
			name:     "CRLF line endings",
			contents: "GEMINI_API_KEY=abc123\r\nOTHER=1\r\n",
			key:      "GEMINI_API_KEY",
			want:     "abc123",
		},
		{
			name:     "value containing an equals sign",
			contents: `GEMINI_API_KEY=abc=123`,
			key:      "GEMINI_API_KEY",
			want:     "abc=123",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseDotenvValue(tt.contents, tt.key)
			if got != tt.want {
				t.Errorf("parseDotenvValue(%q, %q) = %q, want %q", tt.contents, tt.key, got, tt.want)
			}
		})
	}
}

func TestParseDotenvValueCRLFQuoted(t *testing.T) {
	// The live file quotes the value; confirm CRLF plus quoting still resolves
	// to the clean value (the trailing \r sits inside the closing quote so it's
	// stripped along with it).
	contents := "GEMINI_API_KEY=\"abc123\"\r\nOTHER=1\r\n"
	got := parseDotenvValue(contents, "GEMINI_API_KEY")
	want := "abc123"
	if got != want {
		t.Errorf("parseDotenvValue = %q, want %q", got, want)
	}
}

func TestGeminiEndpoint(t *testing.T) {
	got := geminiEndpoint("gemini-2.5-flash")
	if strings.Contains(got, "%3A") {
		t.Errorf("geminiEndpoint(...) = %q, colon must not be percent-encoded", got)
	}
	if !strings.Contains(got, ":generateContent") {
		t.Errorf("geminiEndpoint(...) = %q, want it to contain the literal \":generateContent\"", got)
	}
	if !strings.Contains(got, "gemini-2.5-flash") {
		t.Errorf("geminiEndpoint(...) = %q, want the model substituted in", got)
	}
	if !strings.HasSuffix(got, "gemini-2.5-flash:generateContent") {
		t.Errorf("geminiEndpoint(...) = %q, want it to end with model:generateContent", got)
	}
}

func TestBuildTranscribeRequest(t *testing.T) {
	audio := []byte("fake flac bytes")
	body, err := buildTranscribeRequest(audio, "audio/flac")
	if err != nil {
		t.Fatalf("buildTranscribeRequest returned error: %v", err)
	}
	if strings.Contains(string(body), "generationConfig") {
		t.Errorf("request JSON must not contain generationConfig: %s", body)
	}

	var req geminiRequest
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("failed to unmarshal produced JSON: %v", err)
	}
	if len(req.Contents) != 1 {
		t.Fatalf("Contents = %d, want 1", len(req.Contents))
	}
	parts := req.Contents[0].Parts
	if len(parts) != 2 {
		t.Fatalf("Parts = %d, want 2", len(parts))
	}
	if parts[0].InlineData == nil {
		t.Fatal("parts[0].InlineData is nil, want the audio inline data")
	}
	if parts[0].InlineData.MimeType != "audio/flac" {
		t.Errorf("parts[0].InlineData.MimeType = %q, want %q", parts[0].InlineData.MimeType, "audio/flac")
	}
	if strings.Contains(parts[0].InlineData.Data, "\n") {
		t.Errorf("parts[0].InlineData.Data must not contain newlines: %q", parts[0].InlineData.Data)
	}
	if strings.HasPrefix(parts[0].InlineData.Data, "data:") {
		t.Errorf("parts[0].InlineData.Data must not have a data: prefix: %q", parts[0].InlineData.Data)
	}
	decoded, err := base64.StdEncoding.DecodeString(parts[0].InlineData.Data)
	if err != nil {
		t.Fatalf("parts[0].InlineData.Data is not valid StdEncoding base64: %v", err)
	}
	if string(decoded) != string(audio) {
		t.Errorf("decoded audio = %q, want %q", decoded, audio)
	}
	if parts[1].Text != transcribePrompt {
		t.Errorf("parts[1].Text = %q, want transcribePrompt", parts[1].Text)
	}
}

func TestPromptConstants(t *testing.T) {
	if !strings.Contains(transcribePrompt, "“") || !strings.Contains(transcribePrompt, "”") {
		t.Errorf("transcribePrompt must contain curly quotes “ and ”: %q", transcribePrompt)
	}
	if !strings.Contains(transcribePrompt, "—") {
		t.Errorf("transcribePrompt must contain an em dash —: %q", transcribePrompt)
	}
	if strings.HasSuffix(transcribePrompt, "\n") {
		t.Errorf("transcribePrompt must not end with a newline: %q", transcribePrompt)
	}

	if !strings.Contains(summaryPrompt, "–") {
		t.Errorf("summaryPrompt must contain an en dash –: %q", summaryPrompt)
	}
	const wantSubstr = "The transcript is Bulgarian or English — NEVER Russian; if it is in Cyrillic, it is Bulgarian, so write the summary in Bulgarian."
	if !strings.Contains(summaryPrompt, wantSubstr) {
		t.Errorf("summaryPrompt missing the Bulgarian-not-Russian regression guard sentence.\ngot:  %q\nwant substring: %q", summaryPrompt, wantSubstr)
	}
	if !strings.HasSuffix(summaryPrompt, "\n\nTranscript:\n") {
		t.Errorf("summaryPrompt must end with \\n\\nTranscript:\\n: %q", summaryPrompt)
	}
}

func TestExtractText(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    string
		wantErr bool
		errSub  string
	}{
		{
			name: "happy path",
			body: `{"candidates":[{"content":{"parts":[{"text":"hello"}]}}]}`,
			want: "hello",
		},
		{
			name: "multi-part concatenation",
			body: `{"candidates":[{"content":{"parts":[{"text":"foo "},{"text":"bar"}]}}]}`,
			want: "foo bar",
		},
		{
			name: "zero candidates returns empty, no error",
			body: `{"candidates":[]}`,
			want: "",
		},
		{
			name: "candidate with null content returns empty, no error",
			body: `{"candidates":[{"content":null,"finishReason":"SAFETY"}]}`,
			want: "",
		},
		{
			name:    "error envelope returns an error mentioning the code",
			body:    `{"error":{"code":400,"message":"bad request","status":"INVALID_ARGUMENT"}}`,
			wantErr: true,
			errSub:  "400",
		},
		{
			name:    "malformed JSON returns an error",
			body:    `{not valid json`,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := extractText([]byte(tt.body))
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if tt.errSub != "" && !strings.Contains(err.Error(), tt.errSub) {
					t.Errorf("error = %q, want it to contain %q", err.Error(), tt.errSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("extractText() = %q, want %q", got, tt.want)
			}
		})
	}
}

// redirectTransport rewrites every outbound request's scheme+host to point at
// a local httptest.Server while leaving the path (built from geminiEndpoint)
// untouched. This lets generate()'s real URL-building code run unmodified
// against a fake server, without needing geminiAPIBase to be a variable.
type redirectTransport struct {
	target *url.URL
}

func (rt *redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req.URL.Scheme = rt.target.Scheme
	req.URL.Host = rt.target.Host
	return http.DefaultTransport.RoundTrip(req)
}

func withTestServer(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("failed to parse test server URL: %v", err)
	}

	origClient := geminiHTTPClient
	origBackoff := retryBackoff
	t.Cleanup(func() {
		geminiHTTPClient = origClient
		retryBackoff = origBackoff
	})

	geminiHTTPClient = &http.Client{Timeout: 5 * time.Second, Transport: &redirectTransport{target: target}}
	retryBackoff = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond}
}

func TestGeminiClientGenerate_RetriesOn429ThenSucceeds(t *testing.T) {
	var requests int
	withTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":{"code":429,"message":"rate limited","status":"RESOURCE_EXHAUSTED"}}`)
			return
		}
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]}}]}`)
	})

	g := &geminiClient{apiKey: "test-key", model: "gemini-test"}
	body, err := g.generate(context.Background(), []byte(`{}`))
	if err != nil {
		t.Fatalf("generate() returned error: %v", err)
	}
	if requests != 2 {
		t.Errorf("requests = %d, want 2", requests)
	}
	text, err := extractText(body)
	if err != nil || text != "ok" {
		t.Errorf("extractText(body) = (%q, %v), want (\"ok\", nil)", text, err)
	}
}

func TestGeminiClientGenerate_400DoesNotRetry(t *testing.T) {
	var requests int
	withTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":{"code":400,"message":"bad request","status":"INVALID_ARGUMENT"}}`)
	})

	g := &geminiClient{apiKey: "test-key", model: "gemini-test"}
	_, err := g.generate(context.Background(), []byte(`{}`))
	if err == nil {
		t.Fatal("expected an error for a 400 response")
	}
	if requests != 1 {
		t.Errorf("requests = %d, want exactly 1 (400 must not be retried)", requests)
	}
}

func TestGeminiClientGenerate_ExhaustsRetriesOn503(t *testing.T) {
	var requests int
	withTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"error":{"code":503,"message":"unavailable","status":"UNAVAILABLE"}}`)
	})

	g := &geminiClient{apiKey: "test-key", model: "gemini-test"}
	_, err := g.generate(context.Background(), []byte(`{}`))
	if err == nil {
		t.Fatal("expected an error once retries are exhausted")
	}
	wantRequests := len(retryBackoff) + 1
	if requests != wantRequests {
		t.Errorf("requests = %d, want %d (1 initial + %d retries)", requests, wantRequests, len(retryBackoff))
	}
}
