# Resilience

Media APIs rate-limit, time out and have transient outages. MediaRails ships
composable wrappers — each returns a `Provider`, so they stack.

## Retries

`WithRetry` retries failed `Generate` / `CheckStatus` calls with exponential
backoff and jitter:

```go
p := mediarails.WithRetry(provider, mediarails.RetryOptions{
    MaxAttempts: 3,                       // default 3
    BaseDelay:   500 * time.Millisecond,  // default 500ms, doubles each retry
    MaxDelay:    30 * time.Second,        // default 30s
    // Retryable: custom predicate (default DefaultRetryable)
})
```

`DefaultRetryable` retries a `429` or `5xx` `*APIError` and any error with no
HTTP status (assumed transient, e.g. a network failure); it does not retry a
non-429 `4xx` or a context cancellation. Streaming is forwarded but not retried,
since a partially consumed stream cannot be replayed.

## Structured errors

Providers return `*APIError` so middleware (and you) can branch on status:

```go
var apiErr *mediarails.APIError
if errors.As(err, &apiErr) && apiErr.StatusCode == 429 {
    // rate limited
}
```

## Fallback

`Fallback` tries providers in order until one succeeds, skipping any that do not
support the request's media type:

```go
p := mediarails.Fallback(primary, secondary, tertiary)
```

It pairs naturally with retries — retry a provider, then fall over:

```go
p := mediarails.Fallback(
    mediarails.WithRetry(elevenlabs.New(k1), mediarails.RetryOptions{}),
    mediarails.WithRetry(openai.New(k2), mediarails.RetryOptions{}),
)
```

(`CheckStatus` on a fallback uses the first provider, since a job id is not
portable across backends.)

## Timeouts

`WithTimeout` bounds each call with its own context deadline, independent of the
caller's context:

```go
p := mediarails.WithTimeout(provider, 30*time.Second)
```
