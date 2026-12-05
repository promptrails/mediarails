package elevenlabs

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/promptrails/mediarails"
)

func TestGenerateSFXModelAndUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"model_id":"sfx_v2"`) {
			t.Errorf("model_id not forwarded: %s", body)
		}
		w.Header().Set("character-cost", "200")
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("sfx"))
	}))
	defer srv.Close()

	p := New("key", WithSFXURL(srv.URL))
	resp, err := p.Generate(context.Background(), &mediarails.GenerateRequest{
		Type: mediarails.SFX, Model: "sfx_v2", Prompt: "dog barking",
	})
	if err != nil {
		t.Fatalf("SFX: %v", err)
	}
	if resp.Usage == nil || resp.Usage.Quantity != 200 {
		t.Errorf("usage should come from character-cost header (200), got %+v", resp.Usage)
	}
}

func TestGenerateStreamRejectsNonTTS(t *testing.T) {
	p := New("key")
	_, err := p.GenerateStream(context.Background(), &mediarails.GenerateRequest{
		Type: mediarails.SFX, Config: map[string]any{"voice_id": "v1"},
	})
	var apiErr *mediarails.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		t.Errorf("SFX via stream should be a 400 APIError, got %v", err)
	}
}

func TestGenerateStreamClosesOnCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		flusher, _ := w.(http.Flusher)
		for i := 0; i < 1000; i++ {
			_, _ = w.Write([]byte("x"))
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(2 * time.Millisecond)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	p := New("key", WithBaseURL(srv.URL))
	ch, err := p.GenerateStream(ctx, &mediarails.GenerateRequest{
		Type: mediarails.TTS, Prompt: "x", Config: map[string]any{"voice_id": "v1"},
	})
	if err != nil {
		t.Fatalf("GenerateStream: %v", err)
	}
	<-ch     // consume one chunk
	cancel() // abandon the stream

	// The producer goroutine must stop and close the channel, not block on a send.
	done := make(chan struct{})
	go func() {
		for range ch {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not close after cancel — goroutine/body leak")
	}
}

func TestGenerateStreamCancelSurfacesError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		flusher, _ := w.(http.Flusher)
		for i := 0; i < 1000; i++ {
			_, _ = w.Write([]byte("x"))
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(3 * time.Millisecond)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	p := New("key", WithBaseURL(srv.URL))
	ch, err := p.GenerateStream(ctx, &mediarails.GenerateRequest{
		Type: mediarails.TTS, Prompt: "x", Config: map[string]any{"voice_id": "v1"},
	})
	if err != nil {
		t.Fatalf("GenerateStream: %v", err)
	}

	// An active collector must see a terminal error on cancel, not a clean
	// JobCompleted with truncated audio.
	errc := make(chan error, 1)
	go func() {
		_, e := mediarails.CollectStream(ch, "audio/mpeg")
		errc <- e
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case e := <-errc:
		if e == nil {
			t.Error("a cancelled stream must not be collected as success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("CollectStream did not return after cancel")
	}
}

func TestGenerateErrorIsAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("unauthorized"))
	}))
	defer srv.Close()

	p := New("key", WithBaseURL(srv.URL))
	_, err := p.Generate(context.Background(), &mediarails.GenerateRequest{
		Type: mediarails.TTS, Prompt: "x", Config: map[string]any{"voice_id": "v1"},
	})
	var apiErr *mediarails.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401 APIError, got %v", err)
	}
	if mediarails.DefaultRetryable(err) {
		t.Error("a 401 must not be retryable")
	}
}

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
