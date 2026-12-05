package replicate

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/promptrails/mediarails"
)

const succeededPayload = `{"id":"pred_1","status":"succeeded","output":"https://x/out.png","metrics":{"predict_time":3.5}}`

func TestParseWebhookNoSecret(t *testing.T) {
	p := New("k")
	req := httptest.NewRequest(http.MethodPost, "/cb", strings.NewReader(succeededPayload))
	resp, err := p.ParseWebhook(req)
	if err != nil {
		t.Fatalf("ParseWebhook: %v", err)
	}
	if resp.Status != mediarails.JobCompleted || resp.AssetURL != "https://x/out.png" || resp.JobID != "pred_1" {
		t.Errorf("parsed webhook = %+v", resp)
	}
}

func signedRequest(secret, id, ts, body string) *http.Request {
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "." + body))
	sig := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	req := httptest.NewRequest(http.MethodPost, "/cb", strings.NewReader(body))
	req.Header.Set("webhook-id", id)
	req.Header.Set("webhook-timestamp", ts)
	req.Header.Set("webhook-signature", sig)
	return req
}

func TestParseWebhookSignatureValid(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	p := New("k", WithWebhookSecret(secret))
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	req := signedRequest(secret, "msg_1", ts, succeededPayload)
	if _, err := p.ParseWebhook(req); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
}

func TestParseWebhookSignatureTampered(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	p := New("k", WithWebhookSecret(secret))
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	// Sign the original body but deliver a different one.
	req := signedRequest(secret, "msg_1", ts, succeededPayload)
	req.Body = io.NopCloser(strings.NewReader(`{"id":"pred_1","status":"failed"}`))
	if _, err := p.ParseWebhook(req); err == nil {
		t.Error("tampered body should fail verification")
	}
}

func TestParseWebhookStaleTimestamp(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	p := New("k", WithWebhookSecret(secret))
	old := strconv.FormatInt(time.Now().Add(-1*time.Hour).Unix(), 10)
	req := signedRequest(secret, "msg_1", old, succeededPayload)
	if _, err := p.ParseWebhook(req); err == nil {
		t.Error("stale timestamp should be rejected")
	}
}

func TestParseWebhookMissingHeaders(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	p := New("k", WithWebhookSecret(secret))
	req := httptest.NewRequest(http.MethodPost, "/cb", strings.NewReader(succeededPayload))
	if _, err := p.ParseWebhook(req); err == nil {
		t.Error("missing signature headers should be rejected")
	}
}

func TestGenerateWithWebhookSkipsPreferWait(t *testing.T) {
	var sawPrefer, sawWebhook bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawPrefer = r.Header.Get("Prefer") != ""
		buf, _ := io.ReadAll(r.Body)
		sawWebhook = strings.Contains(string(buf), `"webhook":"https://cb"`)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"pred_1","status":"processing"}`))
	}))
	defer srv.Close()

	p := New("k", WithBaseURL(srv.URL))
	resp, err := p.Generate(context.Background(), &mediarails.GenerateRequest{
		Type: mediarails.ImageGen, Prompt: "x", WebhookURL: "https://cb",
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if sawPrefer {
		t.Error("Prefer: wait should not be set when a webhook is used")
	}
	if !sawWebhook {
		t.Error("webhook URL should be in the request body")
	}
	if resp.Status != mediarails.JobProcessing {
		t.Errorf("status = %v, want processing", resp.Status)
	}
}
