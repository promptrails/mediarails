package replicate

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/promptrails/mediarails"
)

// webhookTolerance bounds how old a webhook timestamp may be, to limit replay.
const webhookTolerance = 5 * time.Minute

// ParseWebhook reads a Replicate prediction webhook and maps it to a
// GenerateResponse, implementing [mediarails.WebhookProvider]. When a signing
// secret is configured ([WithWebhookSecret]), it verifies the standard-webhooks
// (svix) signature and rejects a stale or unsigned payload.
func (p *Provider) ParseWebhook(r *http.Request) (*mediarails.GenerateResponse, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("replicate: read webhook body: %w", err)
	}
	if p.webhookSecret != "" {
		if err := verifySignature(p.webhookSecret, r.Header, body); err != nil {
			return nil, fmt.Errorf("replicate: webhook verification failed: %w", err)
		}
	}
	return p.parseResponse(body)
}

// verifySignature checks a standard-webhooks (svix) signature over the body.
func verifySignature(secret string, h http.Header, body []byte) error {
	id := h.Get("webhook-id")
	ts := h.Get("webhook-timestamp")
	sigHeader := h.Get("webhook-signature")
	if id == "" || ts == "" || sigHeader == "" {
		return errors.New("missing webhook-id/timestamp/signature headers")
	}

	// Reject stale timestamps to limit replay.
	tsInt, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid timestamp: %w", err)
	}
	if delta := time.Since(time.Unix(tsInt, 0)); delta > webhookTolerance || delta < -webhookTolerance {
		return errors.New("timestamp outside tolerance")
	}

	key := strings.TrimPrefix(secret, "whsec_")
	secretBytes, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return fmt.Errorf("invalid signing secret: %w", err)
	}

	mac := hmac.New(sha256.New, secretBytes)
	mac.Write([]byte(id + "." + ts + "." + string(body)))
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	// The header is a space-separated list of "<version>,<base64-signature>".
	for _, part := range strings.Fields(sigHeader) {
		if i := strings.IndexByte(part, ','); i >= 0 {
			if hmac.Equal([]byte(part[i+1:]), []byte(expected)) {
				return nil
			}
		}
	}
	return errors.New("no matching signature")
}
