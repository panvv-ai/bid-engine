package agentclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientMaterialsAndHeaders(t *testing.T) {
	var gotToken, gotCompany, gotUser, gotPath, gotMethod string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Internal-Token")
		gotCompany = r.Header.Get("X-Company-ID")
		gotUser = r.Header.Get("X-User-ID")
		gotPath = r.URL.Path
		gotMethod = r.Method

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/index/materials/rebuild":
			_, _ = w.Write([]byte(`{"ok":true,"deleted":3,"upserted":2,"embedding_dim":1024}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"upserted":1,"embedding_dim":1024}`))
		}
	}))
	defer srv.Close()

	cli := NewClient(srv.URL, "tok-123", 5*time.Second)
	emb := EmbeddingConfig{BaseURL: "https://api.test/v1", APIKey: "sk-x", Model: "bge-m3"}
	items := []MaterialIndexItem{{MaterialID: 9, MaterialType: "qualification", Name: "ISO27001"}}

	upRes, err := cli.UpsertMaterials(context.Background(), 100, 7, emb, items)
	if err != nil {
		t.Fatalf("UpsertMaterials error: %v", err)
	}
	if upRes.Upserted != 1 || upRes.EmbeddingDim != 1024 {
		t.Fatalf("unexpected upsert result: %+v", upRes)
	}
	if gotToken != "tok-123" || gotCompany != "100" || gotUser != "7" || gotPath != "/v1/index/materials" || gotMethod != http.MethodPost {
		t.Fatalf("unexpected request: token=%s cid=%s uid=%s %s %s", gotToken, gotCompany, gotUser, gotMethod, gotPath)
	}

	res, err := cli.RebuildMaterials(context.Background(), 100, 7, emb, "qualification", items)
	if err != nil {
		t.Fatalf("RebuildMaterials error: %v", err)
	}
	if res.Deleted != 3 || res.Upserted != 2 || res.EmbeddingDim != 1024 {
		t.Fatalf("unexpected rebuild result: %+v", res)
	}
}

func TestClientPostSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprint(w, ": ping\n\n")
		_, _ = fmt.Fprint(w, "event: progress\ndata: {\"done\":1}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = fmt.Fprint(w, "event: done\ndata: {\"ok\":true}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	cli := NewClient(srv.URL, "tok-123", 5*time.Second)
	var events []SSEEvent
	err := cli.PostSSE(context.Background(), "/v1/test/stream", 10, 2, map[string]any{"hello": "world"}, func(evt SSEEvent) error {
		events = append(events, evt)
		return nil
	})
	if err != nil {
		t.Fatalf("PostSSE error: %v", err)
	}
	if len(events) != 2 || events[0].Event != "progress" || events[1].Event != "done" {
		t.Fatalf("unexpected events: %+v", events)
	}
	var payload map[string]int
	if err := json.Unmarshal(events[0].Data, &payload); err != nil || payload["done"] != 1 {
		t.Fatalf("unexpected event data: %s", string(events[0].Data))
	}
}
