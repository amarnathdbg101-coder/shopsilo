package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/amarnathdbg101-coder/gox/envx"
)

const (
	defaultGeminiTimeout          = 35 * time.Second
	defaultGeminiMaxResponseBytes = 4 << 20 // 4 MiB
	geminiBaseEndpoint            = "https://generativelanguage.googleapis.com/v1beta/models/"
)

// Sentinel errors for client operations.
var (
	ErrNilContext = errors.New("context cannot be nil")
)

// CallOptions configures a single Gemini generateContent request with key rotation and model fallback.
type CallOptions struct {
	ExplicitKey            string
	Timeout                time.Duration
	MaxResponseBytes       int64
	AllowExhaustedFallback bool
}

// GeminiClient centralizes Gemini HTTP transport, API key rotation, rate-limit cooldowns,
// and multi-model fallback across services.
type GeminiClient struct {
	httpClient *http.Client
	rotator    *KeyRotator
}

// NewGeminiClient creates a GeminiClient using the provided HTTP client and key rotator.
// If httpClient is nil, a pooled default client with tuned connection reuse is created.
func NewGeminiClient(httpClient *http.Client, rotator *KeyRotator) *GeminiClient {
	if httpClient == nil {
		dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
		httpClient = &http.Client{
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
					network := strings.ToLower(strings.TrimSpace(envx.Get("HTTP_NETWORK", "tcp4")))
					switch network {
					case "tcp", "tcp4", "tcp6":
					default:
						network = "tcp4"
					}
					return dialer.DialContext(ctx, network, addr)
				},
				MaxIdleConns:        200,
				MaxIdleConnsPerHost: 50,
				IdleConnTimeout:     120 * time.Second,
				DisableKeepAlives:   false,
				ForceAttemptHTTP2:   true,
			},
			Timeout: 45 * time.Second,
		}
	}
	return &GeminiClient{
		httpClient: httpClient,
		rotator:    rotator,
	}
}

// Rotator returns the underlying KeyRotator for key availability checks.
func (c *GeminiClient) Rotator() *KeyRotator {
	return c.rotator
}

// DefaultModels returns the ordered Gemini model fallback list, prepending GEMINI_MODEL if configured.
// Prioritizes latest stable high-speed Multimodal models (gemini-2.5-flash) for lowest latency and highest JSON accuracy.
func DefaultModels() []string {
	custom := strings.TrimSpace(os.Getenv("GEMINI_MODEL"))
	models := []string{
		"gemini-2.5-flash",
		"gemini-2.0-flash",
		"gemini-1.5-flash",
		"gemini-flash-lite-latest",
		"gemini-flash-latest",
	}
	if custom != "" && custom != "gemini-3.1-pro-preview" {
		return append([]string{custom}, models...)
	}
	return models
}

// GenerateContent marshals payload and invokes Gemini's generateContent endpoint across rotated keys
// and fallback models until parseResponse succeeds.
func (c *GeminiClient) GenerateContent(
	ctx context.Context,
	models []string,
	payload any,
	opts CallOptions,
	parseResponse func(body []byte) error,
) error {
	if ctx == nil {
		return ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if c.rotator == nil || (!c.rotator.HasKeys() && strings.TrimSpace(opts.ExplicitKey) == "") {
		return ErrNoKeysConfigured
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to marshal gemini payload: %w", err)
	}

	if len(models) == 0 {
		models = DefaultModels()
	}

	keyAttempts := c.rotator.KeyCount()
	if keyAttempts <= 0 {
		keyAttempts = 1
	}

	var lastErr error
	for attempt := 0; attempt < keyAttempts; attempt++ {
		// Stop early if parent context was cancelled
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}

		apiKey := strings.TrimSpace(opts.ExplicitKey)
		if apiKey == "" || attempt > 0 {
			k, keyErr := c.rotator.GetNextKey()
			if keyErr != nil && (!opts.AllowExhaustedFallback || !errors.Is(keyErr, ErrAllKeysExhausted)) {
				return keyErr
			}
			apiKey = k
		}
		if apiKey == "" {
			return ErrNoKeysConfigured
		}

		for _, model := range models {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}

			respBody, statusCode, callErr := c.callSingleModel(ctx, apiKey, model, bodyBytes, opts)
			if callErr == nil {
				if parseErr := parseResponse(respBody); parseErr == nil {
					c.rotator.MarkSuccess(apiKey)
					return nil
				} else {
					lastErr = parseErr
					// Bad payload/formatting for this model or response parsing error; try next model
					continue
				}
			}

			lastErr = callErr

			// Key-level error handling
			if statusCode == http.StatusTooManyRequests {
				c.rotator.MarkRateLimited(apiKey, 1*time.Minute)
				break // Switch to next key
			}
			if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
				c.rotator.MarkRateLimited(apiKey, 10*time.Minute)
				break // Switch to next key
			}

			// Transient 5xx server error on Gemini side: mark general error on key and fallback to next model
			if statusCode >= 500 {
				c.rotator.MarkError(apiKey)
			}
		}
	}

	return lastErr
}

func (c *GeminiClient) callSingleModel(
	ctx context.Context,
	apiKey, model string,
	bodyBytes []byte,
	opts CallOptions,
) ([]byte, int, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultGeminiTimeout
	}
	maxBytes := opts.MaxResponseBytes
	if maxBytes <= 0 {
		maxBytes = defaultGeminiMaxResponseBytes
	}

	modelCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	endpoint := geminiBaseEndpoint + model + ":generateContent"
	req, err := http.NewRequestWithContext(modelCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, 0, fmt.Errorf("failed to create http request: %w", err)
	}

	// Send key via standard x-goog-api-key header instead of putting it in URL query
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("gemini api request failed for model %s: %w", model, err)
	}
	defer func() {
		// Ensure response body is completely drained and closed so underlying HTTP/2 socket connection is returned to the pool immediately for 0ms reuse.
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	// Pre-allocate buffer capacity using Content-Length if available to avoid slice re-allocations
	var buf bytes.Buffer
	if resp.ContentLength > 0 && resp.ContentLength < maxBytes {
		buf.Grow(int(resp.ContentLength))
	} else if maxBytes > 0 {
		buf.Grow(4096)
	}

	_, err = io.Copy(&buf, io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("failed to read gemini response body: %w", err)
	}

	respBody := buf.Bytes()

	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("gemini api error (model %s, status %d): %s", model, resp.StatusCode, string(respBody))
	}

	return respBody, resp.StatusCode, nil
}

// BuildStructuredGeminiPayload creates a 100% deterministic JSON Gemini request payload with low temperature (0.1) for maximum accuracy.
func BuildStructuredGeminiPayload(systemInstruction, userPrompt string, imageBase64, mimeType string) map[string]interface{} {
	parts := []map[string]interface{}{}

	if strings.TrimSpace(userPrompt) != "" {
		parts = append(parts, map[string]interface{}{
			"text": userPrompt,
		})
	}

	if strings.TrimSpace(imageBase64) != "" {
		cleanMime := strings.TrimSpace(mimeType)
		if cleanMime == "" {
			cleanMime = "image/jpeg"
		}
		parts = append(parts, map[string]interface{}{
			"inlineData": map[string]interface{}{
				"mimeType": cleanMime,
				"data":     imageBase64,
			},
		})
	}

	payload := map[string]interface{}{
		"contents": []map[string]interface{}{
			{
				"role":  "user",
				"parts": parts,
			},
		},
		"generationConfig": map[string]interface{}{
			"temperature":      0.1,
			"topP":             0.95,
			"responseMimeType": "application/json",
		},
	}

	if strings.TrimSpace(systemInstruction) != "" {
		payload["systemInstruction"] = map[string]interface{}{
			"parts": []map[string]interface{}{
				{"text": systemInstruction},
			},
		}
	}

	return payload
}
