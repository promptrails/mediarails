# Streaming

Some providers can stream a generation as it is produced, rather than returning
the whole asset at once — most useful for TTS, where audio can start playing
before synthesis finishes.

A provider that supports it implements `StreamProvider`:

```go
type StreamProvider interface {
    Provider
    GenerateStream(ctx context.Context, req *GenerateRequest) (<-chan StreamChunk, error)
}
```

Type-assert and range over the channel:

```go
sp, ok := provider.(mediarails.StreamProvider)
if !ok {
    // provider does not stream; fall back to Generate
}
ch, err := sp.GenerateStream(ctx, req)
if err != nil {
    return err
}
for chunk := range ch {
    if chunk.Err != nil {
        return chunk.Err // terminal error; channel then closes
    }
    if len(chunk.Data) > 0 {
        play(chunk.Data) // audio bytes (TTS)
    }
    if chunk.Text != "" {
        print(chunk.Text) // transcript delta (streaming STT)
    }
}
```

A `StreamChunk` carries audio bytes in `Data`, a transcript delta in `Text`, and
optionally `Usage` on the last chunk. A **successful** stream ends with a chunk
whose `Done` is true; a channel that closes without a `Done` chunk (and without
an `Err`) was truncated — e.g. the context was cancelled mid-stream. The
implementation stops when `ctx` is cancelled.

## Collecting a stream

To consume a stream like a synchronous call, drain it with `CollectStream`:

```go
ch, _ := sp.GenerateStream(ctx, req)
resp, err := mediarails.CollectStream(ch, "audio/mpeg")
// resp.AssetData is the concatenated audio; resp.TextOutput the full transcript
```

## Support

| Provider | Streams |
|----------|---------|
| ElevenLabs | TTS |

Streaming is additive: a provider without `GenerateStream` is used through
`Generate` as before.
