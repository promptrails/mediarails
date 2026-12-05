package mediarails

import (
	"context"
	"errors"
)

// StreamChunk is one piece of a streamed generation. For TTS it carries audio
// bytes in Data; for streaming STT it carries a transcript delta in Text. The
// final chunk may carry Usage. An error ends the stream and is reported on Err.
type StreamChunk struct {
	// Data is a chunk of the generated asset (e.g. audio bytes for TTS).
	Data []byte

	// Text is a transcript or caption delta (e.g. for streaming STT).
	Text string

	// Usage, when set (typically on the last chunk), carries metering.
	Usage *Usage

	// Done marks the final chunk of a successful stream. A stream that closes
	// without a Done chunk (and without an Err) was truncated; [CollectStream]
	// reports that as an error rather than a successful partial result.
	Done bool

	// Err, when non-nil, is a terminal error; no further chunks follow.
	Err error
}

// StreamProvider is implemented by providers that can stream a generation as it
// is produced, rather than returning the whole asset at once. Callers type-assert
// a [Provider] to StreamProvider to use it:
//
//	if sp, ok := provider.(mediarails.StreamProvider); ok {
//		ch, err := sp.GenerateStream(ctx, req)
//		for chunk := range ch { ... }
//	}
type StreamProvider interface {
	Provider

	// GenerateStream starts a streaming generation and returns a channel of
	// chunks. The channel is closed when the stream ends; a terminal error is
	// delivered as a chunk with Err set before the channel closes. The
	// implementation stops producing when ctx is cancelled.
	GenerateStream(ctx context.Context, req *GenerateRequest) (<-chan StreamChunk, error)
}

// CollectStream drains a chunk channel into a single [GenerateResponse],
// concatenating audio Data and transcript Text, so a streamed result can be
// consumed like a synchronous one. It returns the first terminal error seen.
func CollectStream(ch <-chan StreamChunk, contentType string) (*GenerateResponse, error) {
	resp := &GenerateResponse{Status: JobCompleted, ContentType: contentType}
	var data []byte
	var text []byte
	done := false
	for chunk := range ch {
		if chunk.Err != nil {
			return nil, chunk.Err
		}
		if len(chunk.Data) > 0 {
			data = append(data, chunk.Data...)
		}
		if chunk.Text != "" {
			text = append(text, chunk.Text...)
		}
		if chunk.Usage != nil {
			resp.Usage = chunk.Usage
		}
		if chunk.Done {
			done = true
		}
	}
	// A stream that ends without a Done marker (and without an Err) was cut short
	// — e.g. the context was cancelled mid-stream. Report it rather than returning
	// a truncated asset as a success.
	if !done {
		return nil, errors.New("mediarails: stream ended before completion (truncated)")
	}
	resp.AssetData = data
	resp.TextOutput = string(text)
	return resp, nil
}
