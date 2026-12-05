package stability

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"

	"github.com/promptrails/mediarails"
)

// generateImageToImage transforms an input image (req.InputData) guided by the
// prompt. Config: strength (0..1, how much to deviate from the input).
func (p *Provider) generateImageToImage(ctx context.Context, req *mediarails.GenerateRequest) (*mediarails.GenerateResponse, error) {
	if len(req.InputData) == 0 {
		return nil, &mediarails.APIError{Provider: "stability", StatusCode: http.StatusBadRequest, Message: "image_to_image requires InputData (the source image bytes)"}
	}
	fields := map[string]string{
		"prompt":        req.Prompt,
		"mode":          "image-to-image",
		"output_format": "png",
	}
	if req.Model != "" {
		fields["model"] = req.Model
	}
	if v, ok := req.Config["strength"]; ok {
		fields["strength"] = fmt.Sprintf("%v", v)
	} else {
		fields["strength"] = "0.5"
	}
	return p.postImageOp(ctx, p.img2imgURL, req.InputData, fields, "image_to_image")
}

// generateUpscale increases the resolution of an input image (req.InputData).
func (p *Provider) generateUpscale(ctx context.Context, req *mediarails.GenerateRequest) (*mediarails.GenerateResponse, error) {
	if len(req.InputData) == 0 {
		return nil, &mediarails.APIError{Provider: "stability", StatusCode: http.StatusBadRequest, Message: "upscale requires InputData (the source image bytes)"}
	}
	fields := map[string]string{"output_format": "png"}
	if req.Prompt != "" {
		fields["prompt"] = req.Prompt
	}
	return p.postImageOp(ctx, p.upscaleURL, req.InputData, fields, "upscale")
}

// postImageOp posts a multipart request with an image file plus fields and
// decodes the base64 image from the JSON response.
func (p *Provider) postImageOp(ctx context.Context, url string, image []byte, fields map[string]string, op string) (*mediarails.GenerateResponse, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("image", "input.png")
	if err != nil {
		return nil, fmt.Errorf("stability: form file error: %w", err)
	}
	if _, err := part.Write(image); err != nil {
		return nil, fmt.Errorf("stability: form write error: %w", err)
	}
	for k, v := range fields {
		_ = writer.WriteField(k, v)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("stability: form close error: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &buf)
	if err != nil {
		return nil, fmt.Errorf("stability: request error: %w", err)
	}
	httpReq.Header.Set("Content-Type", writer.FormDataContentType())
	httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	httpReq.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("stability: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, &mediarails.APIError{Provider: "stability", StatusCode: resp.StatusCode, Message: string(respBody)}
	}

	var result struct {
		Image        string `json:"image"`
		FinishReason string `json:"finish_reason"`
		Seed         int    `json:"seed"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("stability: parse error: %w", err)
	}
	imageData, err := base64.StdEncoding.DecodeString(result.Image)
	if err != nil {
		return nil, fmt.Errorf("stability: base64 decode error: %w", err)
	}

	return &mediarails.GenerateResponse{
		Status:      mediarails.JobCompleted,
		AssetData:   imageData,
		ContentType: "image/png",
		Usage:       &mediarails.Usage{Unit: "images", Quantity: 1},
		Metadata:    map[string]any{"operation": op, "finish_reason": result.FinishReason, "seed": result.Seed},
	}, nil
}
