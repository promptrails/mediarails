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
		buf := make([]byte, 16*1024)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				select {
				case ch <- mediarails.StreamChunk{Data: chunk}:
				case <-ctx.Done():
					ch <- mediarails.StreamChunk{Err: ctx.Err()}
					return
				}
			}
			if err == io.EOF {
				ch <- mediarails.StreamChunk{Usage: &mediarails.Usage{Unit: "characters", Quantity: float64(len(req.Prompt))}}
				return
			}
			if err != nil {
				ch <- mediarails.StreamChunk{Err: err}
				return
			}
		}
	}()
	return ch, nil
}
