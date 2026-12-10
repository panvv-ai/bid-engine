package agentclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRetryBestEffortSucceedsAfterRetries(t *testing.T) {
	calls := 0
	err := RetryBestEffort(context.Background(), 3, 5*time.Millisecond, func(ctx context.Context) error {
		calls++
		if calls < 3 {
			return errors.New("temporary failure")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("expected success on 3rd attempt, got err: %v", err)
	}
	if calls != 3 {
		t.Fatalf("expected 3 attempts, got %d", calls)
	}
}

func TestRetryBestEffortReturnsLastError(t *testing.T) {
	calls := 0
	want := errors.New("persistent failure")
	err := RetryBestEffort(context.Background(), 2, 5*time.Millisecond, func(ctx context.Context) error {
		calls++
		return want
	})
	if !errors.Is(err, want) {
		t.Fatalf("expected %v, got %v", want, err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 attempts, got %d", calls)
	}
}

func TestDeleteReviewCheckpointsAndBatchDeleteAskSessions(t *testing.T) {
	var paths []string
	var queries []string
	var batchPayload struct {
		Sessions []AskSessionRef `json:"sessions"`
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		queries = append(queries, r.URL.RawQuery)
		if r.URL.Path == "/v1/ask/sessions/batch-delete" {
			_ = json.NewDecoder(r.Body).Decode(&batchPayload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"deleted":3}`))
	}))
	defer srv.Close()

	cli := NewClient(srv.URL, "tok-clean", 5*time.Second)

	if err := cli.DeleteReviewCheckpoints(context.Background(), 0, 10, 77, 0); err != nil {
		t.Fatalf("DeleteReviewCheckpoints project error: %v", err)
	}
	if err := cli.DeleteReviewCheckpoints(context.Background(), 0, 10, 77, 501); err != nil {
		t.Fatalf("DeleteReviewCheckpoints item error: %v", err)
	}
	if err := cli.BatchDeleteAskSessions(context.Background(), 0, 10, []AskSessionRef{
		{UserID: 10, SessionID: "s-1"},
		{UserID: 20, SessionID: "s-2"},
	}); err != nil {
		t.Fatalf("BatchDeleteAskSessions error: %v", err)
	}

	if len(paths) != 3 {
		t.Fatalf("expected 3 calls, got %d: %v", len(paths), paths)
	}
	if paths[0] != "DELETE /v1/review/projects/77/checkpoints" || queries[0] != "" {
		t.Fatalf("unexpected first call: %s?%s", paths[0], queries[0])
	}
	if paths[1] != "DELETE /v1/review/projects/77/checkpoints" || queries[1] != "item_id=501" {
		t.Fatalf("unexpected second call: %s?%s", paths[1], queries[1])
	}
	if paths[2] != "POST /v1/ask/sessions/batch-delete" || len(batchPayload.Sessions) != 2 {
		t.Fatalf("unexpected third call: %s payload=%+v", paths[2], batchPayload.Sessions)
	}
}
