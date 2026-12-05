# MediaRails

Unified AI media generation for Go. Speech, image, and video — one interface, 10 providers.

[![Go Reference](https://pkg.go.dev/badge/github.com/promptrails/mediarails.svg)](https://pkg.go.dev/github.com/promptrails/mediarails)
[![CI](https://github.com/promptrails/mediarails/actions/workflows/ci.yml/badge.svg)](https://github.com/promptrails/mediarails/actions/workflows/ci.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/promptrails/mediarails)](https://goreportcard.com/report/github.com/promptrails/mediarails)

```go
provider := elevenlabs.New("api-key")
resp, _ := provider.Generate(ctx, &mediarails.GenerateRequest{
    Type:   mediarails.TTS,
    Model:  "eleven_multilingual_v2",
    Prompt: "Hello world!",
    Config: map[string]any{"voice_id": "21m00Tcm4TlvDq8ikWAM"},
})
// resp.AssetData = audio/mpeg bytes
```

## Install

```bash
go get github.com/promptrails/mediarails
```

## Providers

### Speech

| Provider | Package | Operations | Sync/Async |
|----------|---------|-----------|------------|
| OpenAI | `speech/openai` | TTS, STT (Whisper) | Sync |
| ElevenLabs | `speech/elevenlabs` | TTS | Sync |
| Deepgram | `speech/deepgram` | TTS, STT | Sync |

### Image

| Provider | Package | Operations | Sync/Async |
|----------|---------|-----------|------------|
| OpenAI DALL-E | `image/openai` | Image gen | Sync |
| Stability AI | `image/stability` | Image gen | Sync |
| Fal AI | `image/fal` | Image gen, Video gen | Hybrid |
| Replicate | `image/replicate` | Image gen, Video gen | Async |

### Video

| Provider | Package | Operations | Sync/Async |
|----------|---------|-----------|------------|
| Runway | `video/runway` | Video gen, Img-to-video | Async |
| Pika | `video/pika` | Video gen | Async |
| Luma | `video/luma` | Video gen, Img-to-video | Async |

## Media Types

| Type | Description |
|------|-------------|
| `TTS` | Text-to-speech |
| `STT` | Speech-to-text |
| `ImageGen` | Text-to-image |
| `VideoGen` | Text-to-video |
| `VideoFromImage` | Image-to-video |
| `ImageToImage` | Transform an input image by prompt |
| `ImageEdit` | Edit / inpaint an input image |
| `ImageVariation` | Variations of an input image |
| `Upscale` | Increase image resolution |
| `MusicGen` | Text-to-music |
| `SFX` | Text-to-sound-effect |

## Streaming

A provider that implements `StreamProvider` streams a generation as it is
produced (e.g. TTS audio chunks). `CollectStream` drains it into one response:

```go
if sp, ok := provider.(mediarails.StreamProvider); ok {
    ch, _ := sp.GenerateStream(ctx, req)
    for chunk := range ch {
        if chunk.Err != nil { break }
        play(chunk.Data) // audio bytes as they arrive
    }
}
```

## Resilience

Wrap any provider for production: retries with exponential backoff + jitter,
per-call timeouts, and fallback across providers.

```go
primary := elevenlabs.New(key)
p := mediarails.Fallback(
    mediarails.WithRetry(primary, mediarails.RetryOptions{MaxAttempts: 3}),
    openai.New(key2), // fallback when ElevenLabs is down
)
p = mediarails.WithTimeout(p, 30*time.Second)
```

Retries are driven by `DefaultRetryable` over `APIError` status codes (429/5xx
retry; 4xx does not). Every `Result` surfaces a structured `*APIError`.

## Async webhooks

Instead of polling, an async provider implementing `WebhookProvider` can POST its
result to a callback URL:

```go
resp, _ := provider.Generate(ctx, &mediarails.GenerateRequest{
    Type: mediarails.VideoGen, Prompt: "...", WebhookURL: "https://me/cb",
})
// ...later, in your callback handler:
done, _ := provider.(mediarails.WebhookProvider).ParseWebhook(r)
```

The Replicate provider verifies the standard-webhooks (svix) signature when a
secret is set via `replicate.WithWebhookSecret`.

## Documentation

| | |
|---|---|
| [Getting Started](docs/getting-started.md) | Installation and quick start |
| [Providers](docs/providers.md) | All providers with config |
| [Async Jobs](docs/async.md) | Polling and WaitForCompletion |
| [Streaming](docs/streaming.md) | Streaming generation (TTS) |
| [Resilience](docs/resilience.md) | Retries, fallback, timeouts |
| [Webhooks](docs/webhooks.md) | Async results via callback |

Full docs: [promptrails.github.io/mediarails](https://promptrails.github.io/mediarails)

## Part of the PromptRails AI Toolkit

- [LangRails](https://github.com/promptrails/langrails) — Unified LLM provider
- [GuardRails](https://github.com/promptrails/guardrails) — Content safety scanning
- [MemoryRails](https://github.com/promptrails/memoryrails) — Agent memory
- **MediaRails** — AI media generation

## License

MIT — [PromptRails](https://promptrails.ai)
