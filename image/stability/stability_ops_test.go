package stability

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/promptrails/mediarails"
)

func imageServer(t *testing.T, want string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "multipart/form-data") {
			t.Errorf("expected multipart, got %q", ct)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"image":         base64.StdEncoding.EncodeToString([]byte(want)),
			"finish_reason": "SUCCESS",
		})
	}))
}

func TestUpscale(t *testing.T) {
	srv := imageServer(t, "upscaled-png")
	defer srv.Close()
	p := New("k", WithUpscaleURL(srv.URL))
	resp, err := p.Generate(context.Background(), &mediarails.GenerateRequest{
		Type: mediarails.Upscale, InputData: []byte("small-png"),
	})
	if err != nil {
		t.Fatalf("upscale: %v", err)
	}
	if string(resp.AssetData) != "upscaled-png" || resp.Metadata["operation"] != "upscale" {
		t.Errorf("upscale response = %q / %+v", resp.AssetData, resp.Metadata)
	}
}

func TestImageToImage(t *testing.T) {
	srv := imageServer(t, "transformed-png")
	defer srv.Close()
	p := New("k", WithImageToImageURL(srv.URL))
	resp, err := p.Generate(context.Background(), &mediarails.GenerateRequest{
		Type: mediarails.ImageToImage, Prompt: "make it night", InputData: []byte("day-png"),
		Config: map[string]any{"strength": 0.7},
	})
	if err != nil {
		t.Fatalf("img2img: %v", err)
	}
	if string(resp.AssetData) != "transformed-png" || resp.Metadata["operation"] != "image_to_image" {
		t.Errorf("img2img response = %q / %+v", resp.AssetData, resp.Metadata)
	}
}

func TestImageOpsRequireInputData(t *testing.T) {
	p := New("k")
	for _, tp := range []mediarails.MediaType{mediarails.Upscale, mediarails.ImageToImage} {
		_, err := p.Generate(context.Background(), &mediarails.GenerateRequest{Type: tp, Prompt: "x"})
		var apiErr *mediarails.APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
			t.Errorf("%s without InputData should 400, got %v", tp, err)
		}
	}
}
