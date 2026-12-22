package docling

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

const (
	doclingCachePrefix         = "cache/docling/"
	defaultDoclingCacheVersion = "v1"
)

type doclingCacheStore interface {
	Put(ctx context.Context, key, localPath string) error
	Open(ctx context.Context, key string) (io.ReadCloser, error)
}

type doclingFlight struct {
	done   chan struct{}
	result *ParseResult
	err    error
}

type cachedParseEnvelope struct {
	Version string       `json:"version"`
	Result  *ParseResult `json:"result"`
}

func (s *svcImpl) resolveCacheVersion() string {
	if strings.TrimSpace(s.cacheVersion) != "" {
		return strings.TrimSpace(s.cacheVersion)
	}
	return defaultDoclingCacheVersion
}

// buildDoclingCacheKey 构造内容寻址缓存键：版本 + 内容标识（显式逻辑键或文件 sha256）+ 规范化解析选项。
// 忽略 DocumentTimeout 等非确定性/非输出影响参数，确保不同超时配置仍可复用同一份解析结果。
func buildDoclingCacheKey(version, filePath string, opts *ParseOptions) (string, error) {
	if strings.TrimSpace(version) == "" {
		version = defaultDoclingCacheVersion
	}
	var identity string
	if opts != nil && strings.TrimSpace(opts.CacheKey) != "" {
		identity = "logical:" + strings.TrimSpace(opts.CacheKey)
	} else {
		sha, err := doclingFileSHA256(filePath)
		if err != nil {
			return "", err
		}
		identity = "file:" + sha
	}
	fingerprint := canonicalOptionsFingerprint(opts)
	sum := sha256.Sum256([]byte(version + "|" + identity + "|" + fingerprint))
	return fmt.Sprintf("%s%s/%s.json", doclingCachePrefix, version, hex.EncodeToString(sum[:])), nil
}

func doclingFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func canonicalOptionsFingerprint(opts *ParseOptions) string {
	if opts == nil {
		opts = &ParseOptions{}
	}
	toFormats := append([]string(nil), opts.ToFormats...)
	if len(toFormats) == 0 {
		toFormats = []string{"json", "md", "html", "text"}
	}
	sort.Strings(toFormats)

	tableMode := strings.TrimSpace(opts.TableMode)
	if tableMode == "" {
		tableMode = "accurate"
	}

	ocrLang := append([]string(nil), opts.OCRLang...)
	sort.Strings(ocrLang)

	fromFormats := append([]string(nil), opts.FromFormats...)
	sort.Strings(fromFormats)

	optBool := func(b *bool) string {
		if b == nil {
			return "nil"
		}
		if *b {
			return "true"
		}
		return "false"
	}
	pageRange := "nil"
	if opts.PageRange != nil {
		pageRange = fmt.Sprintf("[%d,%d]", opts.PageRange[0], opts.PageRange[1])
	}

	parts := []string{
		"to=" + strings.Join(toFormats, ","),
		"table=" + tableMode,
		"do_ocr=" + optBool(opts.DoOCR),
		"force_ocr=" + optBool(opts.ForceOCR),
		"ocr_lang=" + strings.Join(ocrLang, ","),
		"ocr_engine=" + strings.TrimSpace(opts.OCREngine),
		"page_range=" + pageRange,
		"images=" + optBool(opts.IncludeImages),
		"abort=" + optBool(opts.AbortOnError),
		"pipeline=" + strings.TrimSpace(opts.Pipeline),
		"from=" + strings.Join(fromFormats, ","),
	}
	return strings.Join(parts, ";")
}

func cloneParseResult(src *ParseResult) *ParseResult {
	if src == nil {
		return nil
	}
	cp := *src
	if src.JSON != nil {
		cp.JSON = append(json.RawMessage(nil), src.JSON...)
	}
	if src.Errors != nil {
		cp.Errors = append([]ErrorItem(nil), src.Errors...)
	}
	return &cp
}

func (s *svcImpl) loadCachedResult(ctx context.Context, cacheKey string) (*ParseResult, bool) {
	if s.cache == nil || cacheKey == "" {
		return nil, false
	}
	rc, err := s.cache.Open(ctx, cacheKey)
	if err != nil {
		return nil, false
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(rc)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	var env cachedParseEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, false
	}
	if env.Result == nil || env.Result.Status != "success" {
		return nil, false
	}
	return env.Result, true
}

func (s *svcImpl) saveCachedResult(ctx context.Context, cacheKey string, result *ParseResult) {
	if s.cache == nil || cacheKey == "" || result == nil || result.Status != "success" {
		return
	}
	data, err := json.Marshal(cachedParseEnvelope{
		Version: s.resolveCacheVersion(),
		Result:  result,
	})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp("", "docling-cache-*.json")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	if err := s.cache.Put(context.WithoutCancel(ctx), cacheKey, tmpPath); err != nil {
		if s.logger != nil {
			s.logger.Warnw("写入Docling内容缓存失败（不影响主流程）", "cacheKey", cacheKey, "err", err)
		}
	}
}
