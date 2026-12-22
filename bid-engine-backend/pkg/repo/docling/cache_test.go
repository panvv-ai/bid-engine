package docling

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
)

type memDoclingCache struct {
	mu   sync.RWMutex
	data map[string][]byte
}

func newMemDoclingCache() *memDoclingCache {
	return &memDoclingCache{data: make(map[string][]byte)}
}

func (m *memDoclingCache) Put(_ context.Context, key, localPath string) error {
	b, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.data[key] = b
	m.mu.Unlock()
	return nil
}

func (m *memDoclingCache) Open(_ context.Context, key string) (io.ReadCloser, error) {
	m.mu.RLock()
	b, ok := m.data[key]
	m.mu.RUnlock()
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func TestBuildDoclingCacheKeyStabilityAndSeparation(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.pdf")
	f2 := filepath.Join(dir, "b.pdf")
	_ = os.WriteFile(f1, []byte("%PDF-1.4 chunk-a"), 0o600)
	_ = os.WriteFile(f2, []byte("%PDF-1.4 chunk-b-different-trailer"), 0o600)

	// 相同逻辑键 + 等价选项（仅超时不同），命中同一个缓存键（跨模块复用关键）
	k1, err := buildDoclingCacheKey("v1", f1, &ParseOptions{ToFormats: []string{"json"}, TableMode: "accurate", DocumentTimeout: 600, CacheKey: "pdf:abc:pages:1-5"})
	if err != nil {
		t.Fatal(err)
	}
	k2, err := buildDoclingCacheKey("v1", f2, &ParseOptions{ToFormats: []string{"json"}, TableMode: "accurate", DocumentTimeout: 300, CacheKey: "pdf:abc:pages:1-5"})
	if err != nil {
		t.Fatal(err)
	}
	if k1 != k2 {
		t.Fatalf("expected identical cache keys for same logical key & options, got %s vs %s", k1, k2)
	}

	// 开启 OCR 必须隔离为不同的缓存键
	ocr := true
	kOCR, err := buildDoclingCacheKey("v1", f1, &ParseOptions{ToFormats: []string{"json"}, TableMode: "accurate", DoOCR: &ocr, OCRLang: []string{"zh", "en"}, CacheKey: "pdf:abc:pages:1-5"})
	if err != nil {
		t.Fatal(err)
	}
	if kOCR == k1 {
		t.Fatalf("expected OCR option to produce distinct cache key")
	}

	// 缓存版本号变化必须隔离
	kV2, err := buildDoclingCacheKey("v2", f1, &ParseOptions{ToFormats: []string{"json"}, TableMode: "accurate", CacheKey: "pdf:abc:pages:1-5"})
	if err != nil {
		t.Fatal(err)
	}
	if kV2 == k1 {
		t.Fatalf("expected version bump to produce distinct cache key")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestDoclingParseContentCacheAndSingleflight(t *testing.T) {
	var hits atomic.Int32
	client := http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hits.Add(1)
			time.Sleep(40 * time.Millisecond)
			resp := convertResponse{
				Status:         "success",
				ProcessingTime: 0.04,
				Document: convertDocument{
					Filename:    "chunk.pdf",
					JSONContent: json.RawMessage(`{"name":"chunk","pages":{"1":{"size":{"width":595,"height":842}}},"texts":[{"text":"测试正文","prov":[{"page_no":1}]}]}`),
				},
			}
			body, _ := json.Marshal(resp)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewReader(body)),
			}, nil
		}),
	}

	oldBase := _doclingBaseURL
	_doclingBaseURL = "http://docling.local"
	defer func() { _doclingBaseURL = oldBase }()

	dir := t.TempDir()
	chunkPath := filepath.Join(dir, "chunk.pdf")
	if err := os.WriteFile(chunkPath, []byte("%PDF-1.4 content"), 0o600); err != nil {
		t.Fatal(err)
	}

	svc := &svcImpl{
		logger:       zap.NewNop().Sugar(),
		client:       client,
		cache:        newMemDoclingCache(),
		cacheVersion: "v1",
		inFlight:     make(map[string]*doclingFlight),
	}
	opts := &ParseOptions{ToFormats: []string{"json"}, TableMode: "accurate", CacheKey: "pdf:sha123:pages:1-5"}

	// 并发两次相同请求应合并为 1 次远端调用
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := svc.Parse(context.Background(), chunkPath, opts)
			if err != nil {
				errs <- err
				return
			}
			if res.Status != "success" || len(res.JSON) == 0 {
				errs <- fmt.Errorf("unexpected result: %+v", res)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 remote Docling call via singleflight, got %d", hits.Load())
	}

	// 第三次调用应直接命中持久缓存（不增加远端计数）
	res, err := svc.Parse(context.Background(), chunkPath, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "success" || hits.Load() != 1 {
		t.Fatalf("expected cache hit with remote hits=1, got status=%s hits=%d", res.Status, hits.Load())
	}

	// BypassCache=true 应强制穿透并刷新缓存
	bypassOpts := *opts
	bypassOpts.BypassCache = true
	if _, err := svc.Parse(context.Background(), chunkPath, &bypassOpts); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected BypassCache to trigger remote call, got hits=%d", hits.Load())
	}
}
