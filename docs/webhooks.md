# Webhooks

Long-running async generations (video, large images) can report completion by
calling back a URL you control, instead of being polled. This scales with the
number of jobs rather than with polling frequency.

## Requesting a callback

Set `WebhookURL` on the request. An async provider that supports it registers the
callback and returns immediately with a `JobID` and a `processing` status:

```go
resp, err := provider.Generate(ctx, &mediarails.GenerateRequest{
    Type:       mediarails.VideoGen,
    Model:      "...",
    Prompt:     "a city at dusk",
    WebhookURL: "https://example.com/media/callback",
})
// resp.JobID is the job; resp.Status is processing
```

## Handling the callback

When the provider POSTs to your URL, hand the request to `ParseWebhook` to turn
the payload into the same `GenerateResponse` you would get from `CheckStatus`:

```go
func handler(w http.ResponseWriter, r *http.Request) {
    wp := provider.(mediarails.WebhookProvider)
    resp, err := wp.ParseWebhook(r)
    if err != nil {
        http.Error(w, err.Error(), http.StatusBadRequest)
        return
    }
    if resp.Status == mediarails.JobCompleted {
        store(resp.JobID, resp.AssetURL)
    }
    w.WriteHeader(http.StatusOK)
}
```

## Verifying the signature

Always verify webhook authenticity in production. The Replicate provider
implements standard-webhooks (svix) HMAC verification when a signing secret is
configured; it also rejects a payload whose timestamp is outside a 5-minute
tolerance, limiting replay:

```go
provider := replicate.New(apiKey, replicate.WithWebhookSecret("whsec_..."))
// ParseWebhook now verifies webhook-id / webhook-timestamp / webhook-signature
```

Without a secret, `ParseWebhook` parses the payload without verification — only
do that behind your own trusted boundary.

## Support

| Provider | Webhook |
|----------|---------|
| Replicate | signed (svix) |
