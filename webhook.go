package mediarails

import "net/http"

// WebhookProvider is implemented by async providers that can POST a job result
// to a callback URL instead of being polled. Set [GenerateRequest.WebhookURL] on
// the request to register the callback, then hand the incoming HTTP request to
// ParseWebhook to turn the provider's payload into a [GenerateResponse].
//
//	// in your HTTP handler for the callback URL:
//	resp, err := provider.(mediarails.WebhookProvider).ParseWebhook(r)
//	// resp.Status / resp.AssetURL / resp.JobID as from CheckStatus
//
// An implementation verifies the payload's authenticity (signature or secret)
// where the provider supports it before returning a result.
type WebhookProvider interface {
	Provider

	// ParseWebhook reads and validates a provider webhook request body and maps
	// it to a GenerateResponse. It does not consume more of the request than the
	// body. A payload that fails validation returns an error.
	ParseWebhook(r *http.Request) (*GenerateResponse, error)
}
