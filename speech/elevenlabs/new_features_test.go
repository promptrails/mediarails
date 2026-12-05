package elevenlabs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/promptrails/mediarails"
)

func TestGenerateStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/stream") {
			t.Errorf("expected /stream path, got %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		flusher, _ := w.(http.Flusher)
		for _, part := range []string{"aud", "io1", "io2"} {
			_, _ = w.Write([]byte(part))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	p := New("key", WithBaseURL(srv.URL))
	ch, err := p.GenerateStream(context.Background(), &mediarails.GenerateRequest{
		Type: mediarails.TTS, Prompt: "hello", Config: map[string]any{"voice_id": "v1"},
	})
	if err != nil {
		t.Fatalf("GenerateStream: %v", err)
	}
	resp, err := mediarails.CollectStream(ch, "audio/mpeg")
	if err != nil {
		t.Fatalf("CollectStream: %v", err)
	}
	if string(resp.AssetData) != "audio1io2" {
		t.Errorf("streamed audio = %q", resp.AssetData)
	}
	if resp.Usage == nil || resp.Usage.Quantity != 5 { // len("hello")
		t.Errorf("usage = %+v", resp.Usage)
	}
}

func TestGenerateStreamRequiresVoiceID(t *testing.T) {
	p := New("key")
	_, err := p.GenerateStream(context.Background(), &mediarails.GenerateRequest{Type: mediarails.TTS, Prompt: "x"})
	var apiErr *mediarails.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		t.Errorf("expected 400 APIError for missing voice_id, got %v", err)
	}
}

func TestGenerateSFX(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("sfx-bytes"))
	}))
	defer srv.Close()

	p := New("key", WithSFXURL(srv.URL))
	resp, err := p.Generate(context.Background(), &mediarails.GenerateRequest{Type: mediarails.SFX, Prompt: "dog barking"})
	if err != nil {
		t.Fatalf("SFX Generate: %v", err)
	}
	if string(resp.AssetData) != "sfx-bytes" || resp.ContentType != "audio/mpeg" {
		t.Errorf("sfx response = %q / %s", resp.AssetData, resp.ContentType)
	}
	if resp.Metadata["operation"] != "sfx" {
		t.Errorf("metadata = %+v", resp.Metadata)
	}
}
