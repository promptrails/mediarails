package elevenlabs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/promptrails/mediarails"
)

// GenerateStream streams TTS audio as it is synthesized, implementing
// [mediarails.StreamProvider]. Chunks carry audio/mpeg bytes; the final chunk
// carries character usage. The caller ranges over the returned channel until it
// closes; a terminal error arrives as a chunk with Err set.
func (p *Provider) GenerateStream(ctx context.Context, req *mediarails.GenerateRequest) (<-chan mediarails.StreamChunk, error) {
	if req.Type != "" && req.Type != mediarails.TTS {
		return nil, &mediarails.APIError{Provider: "elevenlabs", StatusCode: http.StatusBadRequest, Message: fmt.Sprintf("streaming supports only TTS, not %s", req.Type)}
	}
	voiceID, _ := req.Config["voice_id"].(string)
	if voiceID == "" {
		return nil, &mediarails.APIError{Provider: "elevenlabs", StatusCode: http.StatusBadRequest, Message: "voice_id is required in config"}
	}

	stability := 0.5
	if v, ok := req.Config["stability"].(float64); ok {
		stability = v
	}
	similarityBoost := 0.75
	if v, ok := req.Config["similarity_boost"].(float64); ok {
		similarityBoost = v
	}

	payload := map[string]any{
		"text":     req.Prompt,
		"model_id": req.Model,
		"voice_settings": map[string]float64{
			"stability":        stability,
			"similarity_boost": similarityBoost,
		},
	}
	jsonBody, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("elevenlabs: marshal error: %w", err)
	}

	url := fmt.Sprintf("%s/%s/stream", p.baseURL, voiceID)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(jsonBody))
	if err != nil {
		return nil, fmt.Errorf("elevenlabs: request error: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("xi-api-key", p.apiKey)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("elevenlabs: request failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return nil, &mediarails.APIError{Provider: "elevenlabs", StatusCode: resp.StatusCode, Message: string(body)}
	}

	ch := make(chan mediarails.StreamChunk)
	go func() {
		defer close(ch)
		defer func() { _ = resp.Body.Close() }()
		// send delivers a chunk, preferring delivery to a consumer that is ready
		// (so a terminal error after a cancelled read is not lost, and a ready
		// collector never has a chunk dropped by a both-cases-ready select). It
		// returns false only when the consumer has abandoned the stream, so the
		// deferred cleanup always runs instead of blocking on a dead channel.
		send := func(c mediarails.StreamChunk) bool {
			select {
			case ch <- c:
				return true
			default:
			}
			select {
			case ch <- c:
				return true
			case <-ctx.Done():
				return false
			}
		}
		buf := make([]byte, 16*1024)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				if !send(mediarails.StreamChunk{Data: chunk}) {
					return
				}
			}
			if err == io.EOF {
				send(mediarails.StreamChunk{Done: true, Usage: &mediarails.Usage{Unit: "characters", Quantity: float64(len(req.Prompt))}})
				return
			}
			if err != nil {
				send(mediarails.StreamChunk{Err: err})
				return
			}
		}
	}()
	return ch, nil
}
