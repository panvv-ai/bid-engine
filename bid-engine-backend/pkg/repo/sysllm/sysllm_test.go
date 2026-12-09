package sysllm

import (
	"testing"

	"bid-engine/pkg/db/model"
)

func TestNormalizeModelTypeAndDefaults(t *testing.T) {
	if got := NormalizeModelType(""); got != ModelTypeChat {
		t.Fatalf("empty model_type should default to chat, got %s", got)
	}
	if got := NormalizeModelType("Embedding"); got != ModelTypeEmbedding {
		t.Fatalf("expected embedding, got %s", got)
	}
	if got := defaultEndpointForType(ModelTypeEmbedding); got != "/embeddings" {
		t.Fatalf("expected /embeddings, got %s", got)
	}
	if got := defaultEndpointForType(ModelTypeChat); got != "/chat/completions" {
		t.Fatalf("expected /chat/completions, got %s", got)
	}
}

func TestToEmbeddingConfig(t *testing.T) {
	item := &model.SystemLlmConfig{
		ModelType:    ModelTypeEmbedding,
		BaseURL:      " https://api.example.com/v1 ",
		APIKey:       " sk-test ",
		Model:        " text-embedding-v3 ",
		EndpointPath: "",
		EmbeddingDim: 1024,
	}
	cfg := (&svcImpl{}).ToEmbeddingConfig(item)
	if cfg.BaseURL != "https://api.example.com/v1" || cfg.APIKey != "sk-test" || cfg.Model != "text-embedding-v3" {
		t.Fatalf("unexpected trimmed config: %+v", cfg)
	}
	if cfg.EndpointPath != "/embeddings" || cfg.Dimensions != 1024 {
		t.Fatalf("unexpected endpoint or dim: %+v", cfg)
	}
}
