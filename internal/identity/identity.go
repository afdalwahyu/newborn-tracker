// Package identity verifies the authenticated caller envelope that the Hermes
// identity adapter injects into every tracker tool call.
//
// Why this exists: MCP tools receive only their arguments, so a sender id passed
// as a normal parameter would be model-controlled and forgeable — a group member
// could claim to be a parent. Hermes exposes the trusted WhatsApp sender
// (HERMES_SESSION_ACTOR_ID) to plugins; our plugin signs that identity with a
// shared secret and the tracker verifies the signature here. The model can copy
// an old envelope, but cannot mint one, and a short validity window bounds
// replays.
package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// EnvelopeVersion is bumped if the canonical signing string changes.
const EnvelopeVersion = 1

// Errors are distinguishable so the MCP layer can return precise codes.
var (
	ErrMissing      = errors.New("no caller identity provided")
	ErrMalformed    = errors.New("caller identity is malformed")
	ErrBadSignature = errors.New("caller identity signature is invalid")
	ErrExpired      = errors.New("caller identity is stale")
)

// Envelope is the signed caller context.
type Envelope struct {
	Version   int    `json:"v"`
	ActorWaID string `json:"actor_wa_id"`
	ActorName string `json:"actor_name"`
	ChatID    string `json:"chat_id"`
	ChatType  string `json:"chat_type"`
	MessageID string `json:"message_id"`
	IssuedAt  int64  `json:"issued_at"`
	Signature string `json:"sig"`
}

// Canonical returns the exact byte string that is signed. The adapter plugin must
// produce byte-identical output; see integrations/hermes/newborn_identity.
func (e Envelope) Canonical() string {
	return strings.Join([]string{
		"v" + strconv.Itoa(e.Version),
		e.ActorWaID,
		e.ActorName,
		e.ChatID,
		e.ChatType,
		e.MessageID,
		strconv.FormatInt(e.IssuedAt, 10),
	}, "\n")
}

// Sign computes the hex HMAC-SHA256 signature over the canonical form.
func Sign(secret string, e Envelope) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(e.Canonical()))
	return hex.EncodeToString(mac.Sum(nil))
}

// SignEnvelope fills Signature and returns the envelope.
func SignEnvelope(secret string, e Envelope) Envelope {
	if e.Version == 0 {
		e.Version = EnvelopeVersion
	}
	e.Signature = Sign(secret, e)
	return e
}

// Verify checks structure, version, freshness and signature. It returns a typed
// envelope only when every check passes.
func Verify(secret string, raw json.RawMessage, now time.Time, maxSkew time.Duration) (Envelope, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return Envelope{}, ErrMissing
	}
	var e Envelope
	if err := json.Unmarshal(raw, &e); err != nil {
		return Envelope{}, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	if e.Version != EnvelopeVersion {
		return Envelope{}, fmt.Errorf("%w: unsupported identity version %d", ErrMalformed, e.Version)
	}
	if strings.TrimSpace(e.ActorWaID) == "" || e.Signature == "" || e.IssuedAt == 0 {
		return Envelope{}, fmt.Errorf("%w: actor_wa_id, issued_at and sig are required", ErrMalformed)
	}
	switch strings.ToLower(e.ChatType) {
	case "dm", "group":
		e.ChatType = strings.ToLower(e.ChatType)
	case "":
		return Envelope{}, fmt.Errorf("%w: chat_type is required", ErrMalformed)
	default:
		return Envelope{}, fmt.Errorf("%w: chat_type must be dm or group", ErrMalformed)
	}
	if strings.TrimSpace(e.MessageID) == "" {
		return Envelope{}, fmt.Errorf("%w: message_id is required for duplicate protection", ErrMalformed)
	}
	if secret == "" {
		return Envelope{}, fmt.Errorf("%w: tracker has no identity secret configured", ErrBadSignature)
	}

	expected := Sign(secret, e)
	if !hmac.Equal([]byte(expected), []byte(strings.ToLower(e.Signature))) {
		return Envelope{}, ErrBadSignature
	}

	issued := time.Unix(e.IssuedAt, 0)
	if maxSkew > 0 {
		if now.Sub(issued) > maxSkew {
			return Envelope{}, fmt.Errorf("%w: issued %s ago (limit %s)", ErrExpired, now.Sub(issued).Round(time.Second), maxSkew)
		}
		if issued.Sub(now) > maxSkew {
			return Envelope{}, fmt.Errorf("%w: issued %s in the future", ErrExpired, issued.Sub(now).Round(time.Second))
		}
	}
	return e, nil
}
