package mediarails

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// forwardStream and forwardWebhook delegate an optional capability to the wrapped
// provider. The wrappers below expose these only through composite types chosen
// at construction, so a capability check through a wrapper stays accurate.
func forwardStream(inner Provider, ctx context.Context, req *GenerateRequest) (<-chan StreamChunk, error) {
	return inner.(StreamProvider).GenerateStream(ctx, req)
}

func forwardWebhook(inner Provider, r *http.Request) (*GenerateResponse, error) {
	return inner.(WebhookProvider).ParseWebhook(r)
}

// caps reports which optional capabilities a provider has.
func caps(p Provider) (stream, webhook bool) {
	_, stream = p.(StreamProvider)
	_, webhook = p.(WebhookProvider)
	return
}

// APIError is a structured error from a provider's HTTP API, so middleware and
// callers can react to the status code (for example, retry a 429 or 5xx).
type APIError struct {
	Provider   string
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s: API error (status %d): %s", e.Provider, e.StatusCode, e.Message)
}

// DefaultRetryable reports whether err is worth retrying: a 429 or 5xx
// [APIError], or an error that carries no HTTP status (assumed transient, e.g. a
// network failure). A context cancellation or a non-429 4xx is not retried.
func DefaultRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == 429 || apiErr.StatusCode >= 500
	}
	return true
}

// RetryOptions configure [WithRetry].
type RetryOptions struct {
	// MaxAttempts is the total number of tries, including the first (default 3).
	MaxAttempts int

	// BaseDelay is the first backoff delay (default 500ms); it doubles each retry.
	BaseDelay time.Duration

	// MaxDelay caps the backoff delay (default 30s).
	MaxDelay time.Duration

	// Retryable decides whether an error is retried (default [DefaultRetryable]).
	Retryable func(error) bool
}

func (o RetryOptions) withDefaults() RetryOptions {
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = 3
	}
	if o.BaseDelay <= 0 {
		o.BaseDelay = 500 * time.Millisecond
	}
	if o.MaxDelay <= 0 {
		o.MaxDelay = 30 * time.Second
	}
	if o.Retryable == nil {
		o.Retryable = DefaultRetryable
	}
	return o
}

// WithRetry wraps a provider so Generate and CheckStatus retry failed calls with
// exponential backoff and jitter. Streaming (GenerateStream) is forwarded but not
// retried, since a partially consumed stream cannot be safely replayed.
func WithRetry(p Provider, opts RetryOptions) Provider {
	rp := &retryProvider{Provider: p, opts: opts.withDefaults()}
	// Advertise an optional capability only when the wrapped provider has it, so
	// a capability check stays accurate through the wrapper.
	switch s, w := caps(p); {
	case s && w:
		return retryStreamWebhook{rp}
	case s:
		return retryStream{rp}
	case w:
		return retryWebhook{rp}
	}
	return rp
}

type retryProvider struct {
	Provider
	opts RetryOptions
}

func (r *retryProvider) Generate(ctx context.Context, req *GenerateRequest) (*GenerateResponse, error) {
	return retry(ctx, r.opts, func() (*GenerateResponse, error) {
		return r.Provider.Generate(ctx, req)
	})
}

func (r *retryProvider) CheckStatus(ctx context.Context, jobID string) (*GenerateResponse, error) {
	return retry(ctx, r.opts, func() (*GenerateResponse, error) {
		return r.Provider.CheckStatus(ctx, jobID)
	})
}

// The composites below add streaming and/or webhook capabilities to a
// retryProvider when the wrapped provider has them. The stream is not retried (a
// partial stream cannot be replayed) and ParseWebhook forwards unchanged.
type retryStream struct{ *retryProvider }

func (r retryStream) GenerateStream(ctx context.Context, req *GenerateRequest) (<-chan StreamChunk, error) {
	return forwardStream(r.Provider, ctx, req)
}

type retryWebhook struct{ *retryProvider }

func (r retryWebhook) ParseWebhook(req *http.Request) (*GenerateResponse, error) {
	return forwardWebhook(r.Provider, req)
}

type retryStreamWebhook struct{ *retryProvider }

func (r retryStreamWebhook) GenerateStream(ctx context.Context, req *GenerateRequest) (<-chan StreamChunk, error) {
	return forwardStream(r.Provider, ctx, req)
}

func (r retryStreamWebhook) ParseWebhook(req *http.Request) (*GenerateResponse, error) {
	return forwardWebhook(r.Provider, req)
}

func retry(ctx context.Context, opts RetryOptions, call func() (*GenerateResponse, error)) (*GenerateResponse, error) {
	var lastErr error
	for attempt := 0; attempt < opts.MaxAttempts; attempt++ {
		resp, err := call()
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !opts.Retryable(err) || attempt == opts.MaxAttempts-1 {
			break
		}
		if err := sleep(ctx, backoff(opts, attempt)); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

// backoff is BaseDelay*2^attempt capped at MaxDelay, with up to full jitter.
func backoff(opts RetryOptions, attempt int) time.Duration {
	d := opts.BaseDelay
	for i := 0; i < attempt && d < opts.MaxDelay; i++ {
		d *= 2
	}
	if d > opts.MaxDelay {
		d = opts.MaxDelay
	}
	// Full jitter in [d/2, d]: retry scheduling, not security-sensitive.
	half := d / 2
	return half + time.Duration(rand.Int64N(int64(half)+1)) // #nosec G404 -- backoff jitter, not cryptographic
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Fallback wraps several providers, trying each in order until one succeeds. The
// first provider's result is returned on success; if all fail, the last error is
// returned. It is the natural partner of [WithRetry]: retry a provider, then fall
// back to the next.
func Fallback(providers ...Provider) Provider {
	fp := &fallbackProvider{providers: providers}
	// Advertise streaming only when at least one wrapped provider can stream.
	// Webhooks are not forwarded through a fallback: a callback belongs to the
	// one provider that created the job (its request body is consumable once),
	// so parse it against that concrete provider.
	for _, p := range providers {
		if _, ok := p.(StreamProvider); ok {
			return fallbackStream{fp}
		}
	}
	return fp
}

type fallbackProvider struct {
	providers []Provider
}

// fallbackStream adds streaming to a fallbackProvider, trying each
// streaming-capable provider in order.
type fallbackStream struct{ *fallbackProvider }

func (f fallbackStream) GenerateStream(ctx context.Context, req *GenerateRequest) (<-chan StreamChunk, error) {
	return f.generateStream(ctx, req)
}

func (f *fallbackProvider) ID() string {
	if len(f.providers) == 0 {
		return "fallback"
	}
	return "fallback(" + f.providers[0].ID() + ")"
}

// SupportedTypes is the union of the wrapped providers' supported types.
func (f *fallbackProvider) SupportedTypes() []MediaType {
	seen := map[MediaType]bool{}
	var out []MediaType
	for _, p := range f.providers {
		for _, t := range p.SupportedTypes() {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out
}

func (f *fallbackProvider) Generate(ctx context.Context, req *GenerateRequest) (*GenerateResponse, error) {
	lastErr := errors.New("mediarails: fallback has no providers")
	for i, p := range f.providers {
		if req.Type != "" && !supports(p, req.Type) {
			continue
		}
		resp, err := p.Generate(ctx, req)
		// A provider may report a terminal failure as a JobFailed response with a
		// nil error (e.g. a synchronous prediction that failed); treat it as a
		// failure and fall over to the next provider.
		if err == nil && resp != nil && resp.Status == JobFailed {
			err = fmt.Errorf("%s: generation failed", p.ID())
		}
		if err != nil {
			lastErr = err
			continue
		}
		// Tag an async job with the index of the provider that created it, so
		// CheckStatus/WaitForCompletion route back to that owner rather than
		// guessing (a wrong provider may read a 404 as "still processing").
		if resp != nil && resp.JobID != "" {
			resp.JobID = fmt.Sprintf("%d:%s", i, resp.JobID)
		}
		return resp, nil
	}
	return nil, lastErr
}

func (f *fallbackProvider) CheckStatus(ctx context.Context, jobID string) (*GenerateResponse, error) {
	i, realID, ok := splitOwner(jobID)
	if !ok || i >= len(f.providers) {
		return nil, fmt.Errorf("mediarails: %q is not a fallback job id", jobID)
	}
	resp, err := f.providers[i].CheckStatus(ctx, realID)
	if err != nil {
		return nil, err
	}
	if resp != nil && resp.JobID != "" {
		resp.JobID = fmt.Sprintf("%d:%s", i, resp.JobID) // keep the tag stable across polls
	}
	return resp, nil
}

// splitOwner parses a "<index>:<realID>" fallback job id.
func splitOwner(jobID string) (index int, realID string, ok bool) {
	colon := strings.IndexByte(jobID, ':')
	if colon <= 0 {
		return 0, "", false
	}
	i, err := strconv.Atoi(jobID[:colon])
	if err != nil || i < 0 {
		return 0, "", false
	}
	return i, jobID[colon+1:], true
}

func (f *fallbackProvider) generateStream(ctx context.Context, req *GenerateRequest) (<-chan StreamChunk, error) {
	lastErr := errors.New("mediarails: fallback has no streaming providers")
	for _, p := range f.providers {
		sp, ok := p.(StreamProvider)
		if !ok {
			continue
		}
		ch, err := sp.GenerateStream(ctx, req)
		if err == nil {
			return ch, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func supports(p Provider, t MediaType) bool {
	for _, s := range p.SupportedTypes() {
		if s == t {
			return true
		}
	}
	return false
}

// WithTimeout wraps a provider so each Generate/CheckStatus call is bounded by d
// (a per-call context deadline), independent of the caller's own context. The
// timeout is not applied to GenerateStream (an open stream is bounded by the
// caller's own context), but the streaming capability is preserved.
func WithTimeout(p Provider, d time.Duration) Provider {
	tp := &timeoutProvider{Provider: p, d: d}
	switch s, w := caps(p); {
	case s && w:
		return timeoutStreamWebhook{tp}
	case s:
		return timeoutStream{tp}
	case w:
		return timeoutWebhook{tp}
	}
	return tp
}

type timeoutProvider struct {
	Provider
	d time.Duration
}

// The composites below preserve streaming and/or webhook capabilities through
// WithTimeout. The per-call timeout is not imposed on an open stream (bounded by
// the caller's context) and ParseWebhook forwards unchanged.
type timeoutStream struct{ *timeoutProvider }

func (t timeoutStream) GenerateStream(ctx context.Context, req *GenerateRequest) (<-chan StreamChunk, error) {
	return forwardStream(t.Provider, ctx, req)
}

type timeoutWebhook struct{ *timeoutProvider }

func (t timeoutWebhook) ParseWebhook(req *http.Request) (*GenerateResponse, error) {
	return forwardWebhook(t.Provider, req)
}

type timeoutStreamWebhook struct{ *timeoutProvider }

func (t timeoutStreamWebhook) GenerateStream(ctx context.Context, req *GenerateRequest) (<-chan StreamChunk, error) {
	return forwardStream(t.Provider, ctx, req)
}

func (t timeoutStreamWebhook) ParseWebhook(req *http.Request) (*GenerateResponse, error) {
	return forwardWebhook(t.Provider, req)
}

func (t *timeoutProvider) Generate(ctx context.Context, req *GenerateRequest) (*GenerateResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, t.d)
	defer cancel()
	return t.Provider.Generate(ctx, req)
}

func (t *timeoutProvider) CheckStatus(ctx context.Context, jobID string) (*GenerateResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, t.d)
	defer cancel()
	return t.Provider.CheckStatus(ctx, jobID)
}
