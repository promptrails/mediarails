// Package mediarails provides a unified interface for AI media generation in Go.
//
// It supports speech (TTS/STT), image generation, and video generation across
// 8 providers through a single Provider interface. Both synchronous and
// asynchronous generation patterns are supported.
//
// # Quick Start
//
//	provider := elevenlabs.New("api-key")
//	resp, _ := provider.Generate(ctx, &mediarails.GenerateRequest{
//		Type:   mediarails.TTS,
//		Model:  "eleven_multilingual_v2",
//		Prompt: "Hello world!",
//		Config: map[string]any{"voice_id": "21m00Tcm4TlvDq8ikWAM"},
//	})
//	// resp.AssetData contains audio/mpeg bytes
//
// # Streaming
//
// A provider that implements [StreamProvider] can stream a generation as it is
// produced (e.g. TTS audio). [CollectStream] drains a stream into a single
// [GenerateResponse].
//
// # Resilience
//
// [WithRetry] wraps a provider with exponential-backoff retries (driven by
// [DefaultRetryable] over [APIError] status codes), [Fallback] tries several
// providers in order, and [WithTimeout] bounds each call.
//
// # More operations
//
// Beyond text-to-X, providers can support image-to-image, editing, upscaling,
// music and sound effects via the additional [MediaType] values.
//
// # Webhooks
//
// An async provider that implements [WebhookProvider] can POST its result to
// [GenerateRequest.WebhookURL] instead of being polled; ParseWebhook turns the
// callback into a [GenerateResponse].
package mediarails
