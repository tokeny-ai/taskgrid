package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"taskgrid/internal/platform/safenet"
	"taskgrid/internal/reactagent"
)

const (
	ErrCodeInsufficientCredits = "INSUFFICIENT_CREDITS"
	ErrCodeModelNotConfigured  = "TKG_AI_MODEL_NOT_CONFIGURED"
	ErrCodeInvalidRequest      = "TKG_AI_INVALID_INPUT"
	ErrCodeModelNoVision       = "TKG_AI_MODEL_NO_VISION"
	ErrCodeAborted             = "TKG_AI_ABORTED"
	ErrCodeProviderError       = "TKG_AI_PROVIDER_ERROR"
	ErrCodeAgentFailed         = "TKG_AI_AGENT_FAILED"
)

// ModelInfoDTO describes a chat model returned by the Tokeny gateway or BYOK configuration.
type ModelInfoDTO struct {
	ID            string `json:"id"`
	OwnedBy       string `json:"ownedBy,omitempty"`
	Vision        *bool  `json:"vision,omitempty"`
	Thinking      *bool  `json:"thinking,omitempty"`
	ContextWindow int    `json:"contextWindow,omitempty"`
}

// ProviderConfig is an OpenAI-compatible model endpoint (managed Tokeny gateway or BYOK).
type ProviderConfig struct {
	BaseURL string `json:"baseUrl"`
	APIKey  string `json:"apiKey"`
	Model   string `json:"model"`
}

func (p ProviderConfig) configured() bool {
	return strings.TrimSpace(p.BaseURL) != "" && strings.TrimSpace(p.APIKey) != ""
}

// InsufficientCreditsError indicates the gateway refused a call due to exhausted Tokeny points (HTTP 402).
type InsufficientCreditsError struct {
	Detail string
}

func (e *InsufficientCreditsError) Error() string {
	return "当前 Tokeny 积分余额不足，请充值或领取每日免费积分后继续使用 AI 助手"
}

func IsInsufficientCreditsError(err error) bool {
	var target *InsufficientCreditsError
	return errors.As(err, &target)
}

// UpstreamError is a non-2xx provider response carrying a sanitized short error message.
type UpstreamError struct {
	Status  int
	Message string
}

func (e *UpstreamError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("模型服务返回 HTTP %d", e.Status)
	}
	return fmt.Sprintf("模型服务返回 HTTP %d：%s", e.Status, e.Message)
}

func parseUpstreamHTTPError(statusCode int, raw []byte) error {
	var envelope struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &envelope)
	errCode := strings.ToUpper(strings.TrimSpace(envelope.Error.Code))
	if errCode == "" {
		errCode = strings.ToUpper(strings.TrimSpace(envelope.Code))
	}
	errMsg := strings.TrimSpace(envelope.Error.Message)
	if errMsg == "" {
		errMsg = strings.TrimSpace(envelope.Message)
	}
	body := string(raw)
	upperBody := strings.ToUpper(body)
	if statusCode == http.StatusPaymentRequired ||
		errCode == "INSUFFICIENT_BALANCE" || errCode == "INSUFFICIENT_CREDITS" || errCode == "INSUFFICIENT_QUOTA" ||
		strings.Contains(upperBody, "INSUFFICIENT_BALANCE") || strings.Contains(upperBody, "INSUFFICIENT_CREDITS") ||
		strings.Contains(body, "余额不足") || strings.Contains(body, "积分不足") {
		return &InsufficientCreditsError{Detail: truncateRunes(errMsg, 120)}
	}
	return &UpstreamError{Status: statusCode, Message: truncateRunes(errMsg, 200)}
}

func isRetryableUpstreamErr(err error) bool {
	if err == nil || IsInsufficientCreditsError(err) || errors.Is(err, context.Canceled) {
		return false
	}
	var ue *UpstreamError
	if errors.As(err, &ue) {
		return ue.Status == http.StatusTooManyRequests || ue.Status == http.StatusRequestTimeout || ue.Status >= 500
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, reactagent.ErrStreamIdle) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

const (
	streamRetries        = 2
	modelCallMaxDuration = 12 * time.Minute
	modelIdleTimeout     = 90 * time.Second
)

var streamRetryBaseDelay = 800 * time.Millisecond

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func newStreamClient(cfg safenet.Config) *http.Client {
	cfg.Timeout = modelIdleTimeout
	c := safenet.NewSafeHTTPClient(cfg)
	// Streaming calls have no overall timeout: bounded by call context + idle timeout.
	c.Timeout = 0
	c.CheckRedirect = noRedirect
	return c
}

type retryingStreamer struct {
	inner reactagent.ModelStreamer
}

func newModelStreamer(p ProviderConfig, client *http.Client) reactagent.ModelStreamer {
	base := normalizeOpenAIBaseURL(p.BaseURL)
	return &retryingStreamer{inner: reactagent.NewProviderStreamer(reactagent.ProviderConfig{
		Protocol:     "openai_compat",
		BaseURL:      base,
		APIKey:       p.APIKey,
		HTTPClient:   client,
		IdleTimeout:  modelIdleTimeout,
		MapHTTPError: parseUpstreamHTTPError,
	})}
}

func (s *retryingStreamer) StreamTurn(ctx context.Context, req reactagent.StreamRequest, onChunk func(reactagent.StreamChunk)) (*reactagent.StreamResponse, error) {
	for attempt := 0; ; attempt++ {
		streamed := false
		callCtx, cancel := context.WithTimeout(ctx, modelCallMaxDuration)
		resp, err := s.inner.StreamTurn(callCtx, req, func(ch reactagent.StreamChunk) {
			streamed = true
			if onChunk != nil {
				onChunk(ch)
			}
		})
		cancel()
		if err == nil {
			return resp, nil
		}
		if streamed || attempt >= streamRetries || ctx.Err() != nil || !isRetryableUpstreamErr(err) {
			return nil, err
		}
		timer := time.NewTimer(streamRetryBaseDelay << attempt)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func modelContextWindow(fromClient int, model string) int {
	if fromClient >= 8_000 && fromClient <= 4_000_000 {
		return fromClient
	}
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "gemini-2"), strings.Contains(m, "gemini-1.5"):
		return 1_000_000
	case strings.Contains(m, "claude"):
		return 200_000
	case strings.Contains(m, "gpt-4o"), strings.Contains(m, "gpt-5"), strings.Contains(m, "o3"), strings.Contains(m, "o4"):
		return 128_000
	case strings.Contains(m, "qwen3"), strings.Contains(m, "qwen-max"), strings.Contains(m, "qwen-plus"), strings.Contains(m, "qwen-vl"):
		return 128_000
	case strings.Contains(m, "deepseek"):
		return 64_000
	default:
		return 64_000
	}
}

func modelAcceptsImages(fromClient *bool, model string) bool {
	if fromClient != nil {
		return *fromClient
	}
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" {
		return false
	}
	for _, hint := range []string{"vision", "-vl", "_vl", "gpt-4o", "gpt-4.1", "gpt-5", "claude-3", "claude-4", "claude-sonnet", "claude-opus", "gemini", "glm-4v", "kimi-vl", "minicpm-v", "pixtral", "doubao-1.5-vision", "qwen2.5-vl", "qwen3-vl"} {
		if strings.Contains(m, hint) {
			return true
		}
	}
	return false
}

func modelSupportsThinking(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	for _, hint := range []string{"reasoner", "deepseek-r1", "o1", "o3", "o4", "qwq", "qwen3", "thinking", "claude-3.7", "claude-4", "claude-opus", "claude-sonnet-4", "gemini-2.5", "gemini-3"} {
		if strings.Contains(m, hint) {
			return true
		}
	}
	return false
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes]) + "…"
}
