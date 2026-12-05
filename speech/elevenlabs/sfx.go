package elevenlabs

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/promptrails/mediarails"
)

// generateSFX produces a sound effect from a text description via ElevenLabs'
// sound-generation endpoint. Returns audio/mpeg bytes. Config options:
// duration_seconds (float, optional), prompt_influence (float, optional).
func (p *Provider) generateSFX(ctx context.Context, req *mediarails.GenerateRequest) (*mediarails.GenerateResponse, error) {
	payload := map[string]any{"text": req.Prompt}
	if req.Model != "" {
		payload["model_id"] = req.Model
	}
	if v, ok := req.Config["duration_seconds"].(float64); ok {
		payload["duration_seconds"] = v
	}
	if v, ok := req.Config["prompt_influence"].(float64); ok {
		payload["prompt_influence"] = v
	}

	jsonBody, err := json.Marshal(payload)
	if err != nil {
		return nil, &mediarails.APIError{Provider: "elevenlabs", StatusCode: http.StatusBadRequest, Message: err.Error()}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.sfxURL, bytes.NewReader(jsonBody))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("xi-api-key", p.apiKey)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &mediarails.APIError{Provider: "elevenlabs", StatusCode: resp.StatusCode, Message: string(respBody)}
	}

	// SFX billing is reported by the provider in the character-cost header, not
	// derived from the prompt length; fall back to the prompt length only when
	// the header is absent.
	quantity := float64(len(req.Prompt))
	if v, err := strconv.ParseFloat(resp.Header.Get("character-cost"), 64); err == nil {
		quantity = v
	}

	return &mediarails.GenerateResponse{
		Status:      mediarails.JobCompleted,
		AssetData:   respBody,
		ContentType: "audio/mpeg",
		Usage:       &mediarails.Usage{Unit: "characters", Quantity: quantity},
		Metadata:    map[string]any{"operation": "sfx"},
	}, nil
}
