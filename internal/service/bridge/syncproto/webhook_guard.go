package syncproto

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"taskgrid/internal/platform/crypto"
)

const (
	// MaxInboundWebhookBytes caps inbound PhaseGrid webhook request bodies at 1 MiB (D05 §5.2 & SEC-03).
	MaxInboundWebhookBytes = 1 << 20
	// MaxWebhookTimestampSkewSec enforces ±300s replay window on X-PhaseGrid-Timestamp (D05 §5.2).
	MaxWebhookTimestampSkewSec = 300
	// DefaultReplayCacheTTLSec retains verified `connID:signatureHex` entries for 600s (>= 2x timestamp window).
	DefaultReplayCacheTTLSec = 600
	// DefaultReplayCacheCapacity bounds memory usage to 4,096 ring slots (< 360 KB, D05 §4.3 & §9.2).
	DefaultReplayCacheCapacity = 4096
)

var (
	ErrWebhookBodyTooLarge     = errors.New("syncproto: inbound webhook body exceeds 1 MiB limit")
	ErrWebhookTimestampExpired = errors.New("syncproto: X-PhaseGrid-Timestamp missing or outside ±300s window")
	ErrWebhookInvalidSignature = errors.New("syncproto: X-PhaseGrid-Signature HMAC-SHA256 verification failed")
)

// VerifiedWebhookAction describes the verified result of an inbound PhaseGrid webhook request.
type VerifiedWebhookAction struct {
	Deduplicated bool
	IsPing       bool
	Event        string
	ProjectID    string
	ReplayKey    string // Guaranteed `connID + ":" + signatureHex` (post-HMAC verified!)
}

type replaySlot struct {
	key        string
	expireSec  int64
}

// WebhookReplayGuard enforces HMAC-SHA256 signature verification BEFORE inserting `connID + ":" + signatureHex`
// into a fixed-capacity ring replay cache, completely eliminating unsigned `X-PhaseGrid-Delivery` cache poisoning (D05 §4.3 & X-03).
type WebhookReplayGuard struct {
	mu       sync.Mutex
	capacity int
	ttlSec   int64
	ring     []replaySlot
	cursor   int
	entries  map[string]int64 // key -> expireSec
}

func NewWebhookReplayGuard(capacity int, ttlSec int64) *WebhookReplayGuard {
	if capacity <= 0 {
		capacity = DefaultReplayCacheCapacity
	}
	if ttlSec <= 0 {
		ttlSec = DefaultReplayCacheTTLSec
	}
	return &WebhookReplayGuard{
		capacity: capacity,
		ttlSec:   ttlSec,
		ring:     make([]replaySlot, capacity),
		entries:  make(map[string]int64, capacity),
	}
}

// VerifyAndDeduplicate executes the 6-step inbound PhaseGrid webhook verification pipeline (D05 §5.2):
//  1. Bounded `<= 1 MiB` body read
//  2. `X-PhaseGrid-Timestamp` ±300s skew validation
//  3. Constant-time `HMAC-SHA256(secret, ts + "." + rawBody)` verification
//  4. Post-auth `connID + ":" + signatureHex` ring replay check (600s TTL)
//  5. `system.ping` fast ack
//  6. Extract `projectId` dirty signal for ETag `CompactSnapshot` reconciliation
func (g *WebhookReplayGuard) VerifyAndDeduplicate(
	connID string,
	webhookSecret []byte,
	headers http.Header,
	body io.Reader,
	nowUnixSec int64,
) (VerifiedWebhookAction, error) {
	rawBody, err := io.ReadAll(io.LimitReader(body, MaxInboundWebhookBytes+1))
	if err != nil {
		return VerifiedWebhookAction{}, err
	}
	if len(rawBody) > MaxInboundWebhookBytes {
		return VerifiedWebhookAction{}, ErrWebhookBodyTooLarge
	}

	tsHeader := strings.TrimSpace(headers.Get("X-PhaseGrid-Timestamp"))
	tsSec, err := strconv.ParseInt(tsHeader, 10, 64)
	if err != nil || tsSec <= 0 || tsSec < nowUnixSec-MaxWebhookTimestampSkewSec || tsSec > nowUnixSec+MaxWebhookTimestampSkewSec {
		return VerifiedWebhookAction{}, ErrWebhookTimestampExpired
	}

	sigHeader := headers.Get("X-PhaseGrid-Signature")
	signedPayload := make([]byte, 0, len(tsHeader)+1+len(rawBody))
	signedPayload = append(signedPayload, tsHeader...)
	signedPayload = append(signedPayload, '.')
	signedPayload = append(signedPayload, rawBody...)

	sigHex, ok := crypto.VerifyHMACSHA256(webhookSecret, signedPayload, sigHeader)
	if !ok {
		// CRITICAL (X-03): Never touch the replay cache when HMAC fails!
		return VerifiedWebhookAction{}, ErrWebhookInvalidSignature
	}

	replayKey := connID + ":" + sigHex
	if g.seenOrRecord(replayKey, nowUnixSec) {
		return VerifiedWebhookAction{
			Deduplicated: true,
			ReplayKey:    replayKey,
		}, nil
	}

	evType := strings.TrimSpace(headers.Get("X-PhaseGrid-Event"))
	if evType == "system.ping" {
		return VerifiedWebhookAction{
			IsPing:    true,
			Event:     evType,
			ReplayKey: replayKey,
		}, nil
	}

	var env struct {
		Event     string `json:"event"`
		ProjectID string `json:"projectId"`
		Data      struct {
			ProjectID string `json:"projectId"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rawBody, &env)
	prjID := env.ProjectID
	if prjID == "" {
		prjID = env.Data.ProjectID
	}
	if evType == "" {
		evType = env.Event
	}

	return VerifiedWebhookAction{
		Event:     evType,
		ProjectID: prjID,
		ReplayKey: replayKey,
	}, nil
}

func (g *WebhookReplayGuard) seenOrRecord(key string, nowSec int64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()

	if exp, exists := g.entries[key]; exists && exp >= nowSec {
		return true
	}

	// Evict overwritten ring slot if still pointing to its old expiration
	old := g.ring[g.cursor]
	if old.key != "" {
		if curExp, ok := g.entries[old.key]; ok && curExp == old.expireSec {
			delete(g.entries, old.key)
		}
	}

	exp := nowSec + g.ttlSec
	g.ring[g.cursor] = replaySlot{key: key, expireSec: exp}
	g.cursor = (g.cursor + 1) % g.capacity
	g.entries[key] = exp
	return false
}
