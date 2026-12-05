package mediarails

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

type fakeProvider struct {
	id        string
	types     []MediaType
	calls     int
	failFirst int // fail this many calls, then succeed
	failErr   error
	block     time.Duration
	notAsync  bool   // CheckStatus returns ErrNotAsync (a synchronous provider)
	jobID     string // when set, Generate returns it as an async JobID
	genFailed bool   // Generate returns a JobFailed response with a nil error
}

func (f *fakeProvider) ID() string                  { return f.id }
func (f *fakeProvider) SupportedTypes() []MediaType { return f.types }
func (f *fakeProvider) Generate(ctx context.Context, _ *GenerateRequest) (*GenerateResponse, error) {
	f.calls++
	if f.block > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(f.block):
		}
	}
	if f.calls <= f.failFirst {
		return nil, f.failErr
	}
	if f.genFailed {
		return &GenerateResponse{Status: JobFailed, Metadata: map[string]any{"by": f.id}}, nil
	}
	return &GenerateResponse{Status: JobCompleted, JobID: f.jobID, Metadata: map[string]any{"by": f.id}}, nil
}
func (f *fakeProvider) CheckStatus(context.Context, string) (*GenerateResponse, error) {
	if f.notAsync {
		return nil, ErrNotAsync
	}
	f.calls++
	if f.calls <= f.failFirst {
		return nil, f.failErr
	}
	return &GenerateResponse{Status: JobCompleted, Metadata: map[string]any{"by": f.id}}, nil
}

type fakeWebhookProvider struct{ fakeProvider }

func (f *fakeWebhookProvider) ParseWebhook(*http.Request) (*GenerateResponse, error) {
	return &GenerateResponse{JobID: "wh", Status: JobCompleted}, nil
}

type fakeStreamWebhook struct{ fakeProvider }

func (f *fakeStreamWebhook) GenerateStream(context.Context, *GenerateRequest) (<-chan StreamChunk, error) {
	ch := make(chan StreamChunk)
	close(ch)
	return ch, nil
}
func (f *fakeStreamWebhook) ParseWebhook(*http.Request) (*GenerateResponse, error) {
	return &GenerateResponse{JobID: "wh"}, nil
}

var fastRetry = RetryOptions{MaxAttempts: 3, BaseDelay: time.Millisecond, MaxDelay: 2 * time.Millisecond}

type fakeStreamProvider struct{ fakeProvider }

func (f *fakeStreamProvider) GenerateStream(context.Context, *GenerateRequest) (<-chan StreamChunk, error) {
	ch := make(chan StreamChunk)
	close(ch)
	return ch, nil
}

func TestWrapperStreamCapability(t *testing.T) {
	plain := &fakeProvider{id: "p", types: []MediaType{TTS}}
	for name, got := range map[string]Provider{
		"retry":    WithRetry(plain, fastRetry),
		"fallback": Fallback(plain),
		"timeout":  WithTimeout(plain, time.Second),
	} {
		if _, ok := got.(StreamProvider); ok {
			t.Errorf("%s wrapping a non-streaming provider must not claim StreamProvider", name)
		}
	}

	s := &fakeStreamProvider{fakeProvider{id: "s", types: []MediaType{TTS}}}
	for name, got := range map[string]Provider{
		"retry":    WithRetry(s, fastRetry),
		"fallback": Fallback(s),
		"timeout":  WithTimeout(s, time.Second),
	} {
		if _, ok := got.(StreamProvider); !ok {
			t.Errorf("%s wrapping a streaming provider must preserve StreamProvider", name)
		}
	}
}

func TestDefaultRetryable(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{&APIError{StatusCode: 429}, true},
		{&APIError{StatusCode: 503}, true},
		{&APIError{StatusCode: 400}, false},
		{context.Canceled, false},
		{context.DeadlineExceeded, false},
		{errors.New("connection reset"), true},
	}
	for _, c := range cases {
		if got := DefaultRetryable(c.err); got != c.want {
			t.Errorf("DefaultRetryable(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

func TestRetrySucceedsAfterTransient(t *testing.T) {
	f := &fakeProvider{id: "f", failFirst: 2, failErr: &APIError{StatusCode: 503}}
	p := WithRetry(f, fastRetry)
	resp, err := p.Generate(context.Background(), &GenerateRequest{})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Status != JobCompleted || f.calls != 3 {
		t.Errorf("calls=%d, want 3 (2 fail + 1 ok)", f.calls)
	}
}

func TestRetryStopsOnNonRetryable(t *testing.T) {
	f := &fakeProvider{id: "f", failFirst: 5, failErr: &APIError{StatusCode: 400}}
	p := WithRetry(f, fastRetry)
	if _, err := p.Generate(context.Background(), &GenerateRequest{}); err == nil {
		t.Fatal("expected error")
	}
	if f.calls != 1 {
		t.Errorf("calls=%d, want 1 (400 is not retried)", f.calls)
	}
}

func TestRetryExhausts(t *testing.T) {
	f := &fakeProvider{id: "f", failFirst: 99, failErr: &APIError{StatusCode: 500}}
	p := WithRetry(f, fastRetry)
	if _, err := p.Generate(context.Background(), &GenerateRequest{}); err == nil {
		t.Fatal("expected error")
	}
	if f.calls != 3 {
		t.Errorf("calls=%d, want 3 (MaxAttempts)", f.calls)
	}
}

func TestFallbackUsesNextOnFailure(t *testing.T) {
	a := &fakeProvider{id: "a", types: []MediaType{TTS}, failFirst: 99, failErr: errors.New("down")}
	b := &fakeProvider{id: "b", types: []MediaType{TTS}}
	p := Fallback(a, b)
	resp, err := p.Generate(context.Background(), &GenerateRequest{Type: TTS})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Metadata["by"] != "b" {
		t.Errorf("served by %v, want b", resp.Metadata["by"])
	}
}

func TestFallbackSkipsUnsupported(t *testing.T) {
	a := &fakeProvider{id: "a", types: []MediaType{TTS}}
	b := &fakeProvider{id: "b", types: []MediaType{ImageGen}}
	p := Fallback(a, b)
	resp, err := p.Generate(context.Background(), &GenerateRequest{Type: ImageGen})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if a.calls != 0 {
		t.Errorf("provider a (TTS-only) should be skipped for ImageGen, calls=%d", a.calls)
	}
	if resp.Metadata["by"] != "b" {
		t.Errorf("served by %v, want b", resp.Metadata["by"])
	}
}

func TestFallbackAllFail(t *testing.T) {
	a := &fakeProvider{id: "a", types: []MediaType{TTS}, failFirst: 99, failErr: errors.New("a-down")}
	b := &fakeProvider{id: "b", types: []MediaType{TTS}, failFirst: 99, failErr: errors.New("b-down")}
	p := Fallback(a, b)
	_, err := p.Generate(context.Background(), &GenerateRequest{Type: TTS})
	if err == nil || err.Error() != "b-down" {
		t.Errorf("err = %v, want last error b-down", err)
	}
}

func TestFallbackContinuesOnFailedJob(t *testing.T) {
	// The first provider returns a JobFailed response with a nil error; fallback
	// must try the next provider, not return the failure as success.
	bad := &fakeProvider{id: "bad", types: []MediaType{VideoGen}, genFailed: true}
	good := &fakeProvider{id: "good", types: []MediaType{VideoGen}}
	p := Fallback(bad, good)
	resp, err := p.Generate(context.Background(), &GenerateRequest{Type: VideoGen})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if resp.Metadata["by"] != "good" {
		t.Errorf("should fall over to the next provider, got %+v", resp)
	}
}

func TestFallbackCheckStatusRoutesToOwner(t *testing.T) {
	// sync (index 0) does not support VideoGen and is skipped at Generate; async
	// (index 1) creates the job. CheckStatus must route back to async, not poll
	// the first provider.
	sync := &fakeProvider{id: "sync", types: []MediaType{TTS}, notAsync: true}
	async := &fakeProvider{id: "async", types: []MediaType{VideoGen}, jobID: "j1"}
	p := Fallback(sync, async)

	gen, err := p.Generate(context.Background(), &GenerateRequest{Type: VideoGen})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if gen.JobID != "1:j1" {
		t.Errorf("job id = %q, want it tagged with the owner (1:j1)", gen.JobID)
	}

	resp, err := p.CheckStatus(context.Background(), gen.JobID)
	if err != nil {
		t.Fatalf("CheckStatus: %v", err)
	}
	if resp.Status != JobCompleted || resp.Metadata["by"] != "async" {
		t.Errorf("status should come from the async provider, got %+v", resp)
	}
}

func TestWrapperWebhookCapability(t *testing.T) {
	w := &fakeWebhookProvider{fakeProvider{id: "w", types: []MediaType{VideoGen}}}
	for name, got := range map[string]Provider{
		"retry":   WithRetry(w, fastRetry),
		"timeout": WithTimeout(w, time.Second),
	} {
		wp, ok := got.(WebhookProvider)
		if !ok {
			t.Errorf("%s should preserve WebhookProvider", name)
			continue
		}
		if resp, err := wp.ParseWebhook(nil); err != nil || resp.JobID != "wh" {
			t.Errorf("%s ParseWebhook forward failed: %+v %v", name, resp, err)
		}
	}

	// A provider with both capabilities keeps both through a wrapper.
	sw := &fakeStreamWebhook{fakeProvider{id: "sw", types: []MediaType{TTS}}}
	g := WithRetry(sw, fastRetry)
	if _, ok := g.(StreamProvider); !ok {
		t.Error("stream capability lost on a stream+webhook provider")
	}
	if _, ok := g.(WebhookProvider); !ok {
		t.Error("webhook capability lost on a stream+webhook provider")
	}
}

func TestWithTimeout(t *testing.T) {
	f := &fakeProvider{id: "slow", block: 200 * time.Millisecond}
	p := WithTimeout(f, 20*time.Millisecond)
	_, err := p.Generate(context.Background(), &GenerateRequest{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want DeadlineExceeded", err)
	}
}

func TestCollectStream(t *testing.T) {
	ch := make(chan StreamChunk, 4)
	ch <- StreamChunk{Data: []byte("abc")}
	ch <- StreamChunk{Data: []byte("def")}
	ch <- StreamChunk{Text: "hello", Done: true, Usage: &Usage{Unit: "characters", Quantity: 5}}
	close(ch)
	resp, err := CollectStream(ch, "audio/mpeg")
	if err != nil {
		t.Fatalf("CollectStream: %v", err)
	}
	if string(resp.AssetData) != "abcdef" || resp.TextOutput != "hello" {
		t.Errorf("collected = %q / %q", resp.AssetData, resp.TextOutput)
	}
	if resp.Usage == nil || resp.Usage.Quantity != 5 {
		t.Errorf("usage = %+v", resp.Usage)
	}
}

func TestCollectStreamError(t *testing.T) {
	ch := make(chan StreamChunk, 2)
	ch <- StreamChunk{Data: []byte("partial")}
	ch <- StreamChunk{Err: errors.New("stream broke")}
	close(ch)
	if _, err := CollectStream(ch, "audio/mpeg"); err == nil {
		t.Error("expected the stream error")
	}
}

func TestCollectStreamTruncated(t *testing.T) {
	// Channel closes with neither a Done marker nor an Err (e.g. cancelled while
	// the consumer was busy): must be reported as an error, not a success.
	ch := make(chan StreamChunk, 1)
	ch <- StreamChunk{Data: []byte("partial")}
	close(ch)
	if _, err := CollectStream(ch, "audio/mpeg"); err == nil {
		t.Error("a stream that ends without a Done marker must not be a success")
	}
}
