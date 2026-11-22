package identity

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

const secret = "test-secret-with-enough-length"

func validEnvelope(at time.Time) Envelope {
	return Envelope{
		Version:   EnvelopeVersion,
		ActorWaID: "628111@s.whatsapp.net",
		ActorName: "Afdal",
		ChatID:    "1203634@g.us",
		ChatType:  "group",
		MessageID: "MSG-1",
		IssuedAt:  at.Unix(),
	}
}

func TestSignVerifyRoundTrip(t *testing.T) {
	now := time.Now()
	env := SignEnvelope(secret, validEnvelope(now))
	raw, _ := json.Marshal(env)

	got, err := Verify(secret, raw, now, 5*time.Minute)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if got.ActorWaID != env.ActorWaID || got.MessageID != "MSG-1" {
		t.Fatalf("envelope mismatch: %#v", got)
	}
}

func TestVerifyRejectsTamperedActor(t *testing.T) {
	now := time.Now()
	env := SignEnvelope(secret, validEnvelope(now))
	env.ActorWaID = "628999@s.whatsapp.net" // impersonation attempt
	raw, _ := json.Marshal(env)

	if _, err := Verify(secret, raw, now, 5*time.Minute); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("expected ErrBadSignature, got %v", err)
	}
}

func TestVerifyRejectsTamperedMessageID(t *testing.T) {
	now := time.Now()
	env := SignEnvelope(secret, validEnvelope(now))
	env.MessageID = "MSG-2" // replay under another message id
	raw, _ := json.Marshal(env)

	if _, err := Verify(secret, raw, now, 5*time.Minute); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("expected ErrBadSignature, got %v", err)
	}
}

func TestVerifyRejectsOtherSecret(t *testing.T) {
	now := time.Now()
	env := SignEnvelope("a-different-secret-value", validEnvelope(now))
	raw, _ := json.Marshal(env)

	if _, err := Verify(secret, raw, now, 5*time.Minute); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("expected ErrBadSignature, got %v", err)
	}
}

func TestVerifyRejectsStaleEnvelope(t *testing.T) {
	now := time.Now()
	env := SignEnvelope(secret, validEnvelope(now.Add(-10*time.Minute)))
	raw, _ := json.Marshal(env)

	if _, err := Verify(secret, raw, now, 5*time.Minute); !errors.Is(err, ErrExpired) {
		t.Fatalf("expected ErrExpired, got %v", err)
	}
}

func TestVerifyRejectsFutureEnvelope(t *testing.T) {
	now := time.Now()
	env := SignEnvelope(secret, validEnvelope(now.Add(10*time.Minute)))
	raw, _ := json.Marshal(env)

	if _, err := Verify(secret, raw, now, 5*time.Minute); !errors.Is(err, ErrExpired) {
		t.Fatalf("expected ErrExpired, got %v", err)
	}
}

func TestVerifyRejectsMissing(t *testing.T) {
	if _, err := Verify(secret, nil, time.Now(), time.Minute); !errors.Is(err, ErrMissing) {
		t.Fatalf("expected ErrMissing, got %v", err)
	}
}

func TestVerifyRequiresMessageID(t *testing.T) {
	now := time.Now()
	env := validEnvelope(now)
	env.MessageID = ""
	env = SignEnvelope(secret, env)
	raw, _ := json.Marshal(env)

	if _, err := Verify(secret, raw, now, time.Minute); !errors.Is(err, ErrMalformed) {
		t.Fatalf("expected ErrMalformed, got %v", err)
	}
}

func TestVerifyRequiresSecret(t *testing.T) {
	now := time.Now()
	env := SignEnvelope(secret, validEnvelope(now))
	raw, _ := json.Marshal(env)

	if _, err := Verify("", raw, now, time.Minute); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("expected ErrBadSignature with no secret, got %v", err)
	}
}

// The adapter plugin in integrations/hermes/newborn_identity signs the same
// canonical string; this golden value pins the format so a change there breaks
// loudly here.
func TestCanonicalFormat(t *testing.T) {
	env := Envelope{
		Version: 1, ActorWaID: "628111@s.whatsapp.net", ActorName: "Afdal",
		ChatID: "120@g.us", ChatType: "group", MessageID: "ABC", IssuedAt: 1732254000,
	}
	want := "v1\n628111@s.whatsapp.net\nAfdal\n120@g.us\ngroup\nABC\n1732254000"
	if got := env.Canonical(); got != want {
		t.Fatalf("canonical string changed:\n got %q\nwant %q", got, want)
	}
	if sig := Sign(secret, env); len(sig) != 64 || strings.ToLower(sig) != sig {
		t.Fatalf("unexpected signature format %q", sig)
	}
}
