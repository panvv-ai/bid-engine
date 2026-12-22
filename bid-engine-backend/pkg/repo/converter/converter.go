// Package converter 提供“Office 文档 → PDF”独立转换服务的 HTTP 客户端封装。
//
// 转换能力由单独的 doc-converter 依赖服务提供（见 docker-compose.yml），
// 后端镜像因此不需要安装 LibreOffice；handler / logic 层统一通过本包调用。
package converter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"bid-engine/lib/common/logtool"
	skbcfg "bid-engine/pkg/config"
	"bid-engine/pkg/repo/oss"
)

const convertedPDFCachePrefix = "cache/converted-pdf/v1/"

type pdfCacheStore interface {
	Get(ctx context.Context, key, localPath string) error
	Put(ctx context.Context, key, localPath string) error
}

type convertFlight struct {
	done chan struct{}
	key  string
	err  error
}

// Service 文档转换服务接口
type Service interface {
	// ConvertToPDF 把本地 Office 文档（.doc/.docx/.ppt/.pptx 等）转成 PDF，
	// 返回本地 PDF 临时文件路径；调用方负责删除该文件。
	ConvertToPDF(ctx context.Context, srcPath string) (string, error)

	// HealthCheck 检查转换服务是否可达
	HealthCheck(ctx context.Context) error
}

var (
	instance *svcImpl
	once     sync.Once
)

// GetInstance 获取文档转换服务单例
func GetInstance() Service {
	once.Do(func() {
		baseURL := strings.TrimSpace(skbcfg.Get("properties.converter_base_url"))
		if baseURL == "" {
			baseURL = "http://127.0.0.1:5010"
		}
		timeout := time.Duration(configSec("properties.converter_timeout_sec", 300)) * time.Second
		logtool.GetLogger().Sugar().Infow("文档转换服务初始化",
			"baseURL", baseURL,
			"timeout", timeout,
		)
		var cache pdfCacheStore
		if strings.TrimSpace(skbcfg.Get("properties.oss_type")) != "" {
			cache = oss.GetInstance()
		}
		instance = &svcImpl{
			logger:   logtool.GetLogger().Sugar(),
			baseURL:  strings.TrimSuffix(baseURL, "/"),
			client:   http.Client{Timeout: timeout},
			cache:    cache,
			inFlight: make(map[string]*convertFlight),
		}
	})
	return instance
}

func configSec(key string, fallback int) int {
	if raw := strings.TrimSpace(skbcfg.Get(key)); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 10 && n <= 3600 {
			return n
		}
	}
	return fallback
}

type svcImpl struct {
	logger   *zap.SugaredLogger
	baseURL  string
	client   http.Client
	cache    pdfCacheStore
	flightMu sync.Mutex
	inFlight map[string]*convertFlight
}

func sha256File(path string) (string, error) {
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

func isValidPDFFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.Size() < 16 {
		return false
	}
	header := make([]byte, 5)
	n, err := f.Read(header)
	return err == nil && n == 5 && string(header) == "%PDF-"
}

func (s *svcImpl) tryGetCachedPDF(ctx context.Context, cacheKey string) (string, bool) {
	if s.cache == nil || cacheKey == "" {
		return "", false
	}
	tmp, err := os.CreateTemp("", "converted-cache-*.pdf")
	if err != nil {
		return "", false
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	if err := s.cache.Get(ctx, cacheKey, tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", false
	}
	if !isValidPDFFile(tmpPath) {
		_ = os.Remove(tmpPath)
		return "", false
	}
	return tmpPath, true
}

// ConvertToPDF 以流式 multipart 上传源文件，并把转换结果落盘为本地临时文件。
// 启用对象存储内容寻址缓存：同一份源文件（按 sha256）在招标解析与标书审核之间直接复用同一份 PDF，
// 既省去重复 LibreOffice 转换耗时，又保证下游切出的页块完全一致以命中 Docling 缓存。
func (s *svcImpl) ConvertToPDF(ctx context.Context, srcPath string) (string, error) {
	if strings.TrimSpace(srcPath) == "" {
		return "", fmt.Errorf("源文件路径为空")
	}
	var cacheKey string
	if s.cache != nil {
		if sha, err := sha256File(srcPath); err == nil && sha != "" {
			cacheKey = convertedPDFCachePrefix + sha + ".pdf"
			if cachedPath, ok := s.tryGetCachedPDF(ctx, cacheKey); ok {
				s.logger.Infow("文档转换命中内容缓存", "src", filepath.Base(srcPath), "cacheKey", cacheKey)
				return cachedPath, nil
			}
			// 并发去重：同一源文件正在转换时，等待首个任务写入缓存后直接复用
			s.flightMu.Lock()
			if existing, ok := s.inFlight[cacheKey]; ok {
				s.flightMu.Unlock()
				select {
				case <-existing.done:
					if existing.err == nil {
						if cachedPath, ok := s.tryGetCachedPDF(ctx, cacheKey); ok {
							s.logger.Infow("文档转换复用并发结果", "src", filepath.Base(srcPath), "cacheKey", cacheKey)
							return cachedPath, nil
						}
					}
				case <-ctx.Done():
					return "", ctx.Err()
				}
			} else {
				flight := &convertFlight{done: make(chan struct{}), key: cacheKey}
				s.inFlight[cacheKey] = flight
				s.flightMu.Unlock()
				defer func() {
					s.flightMu.Lock()
					delete(s.inFlight, cacheKey)
					s.flightMu.Unlock()
					close(flight.done)
				}()
				outPath, err := s.convertToPDFRemote(ctx, srcPath)
				flight.err = err
				if err != nil {
					return "", err
				}
				if putErr := s.cache.Put(context.WithoutCancel(ctx), cacheKey, outPath); putErr != nil {
					s.logger.Warnw("写入文档转换缓存失败（不影响主流程）", "cacheKey", cacheKey, "err", putErr)
				}
				return outPath, nil
			}
		}
	}
	return s.convertToPDFRemote(ctx, srcPath)
}

func (s *svcImpl) convertToPDFRemote(ctx context.Context, srcPath string) (string, error) {
	src, err := os.Open(srcPath)
	if err != nil {
		return "", fmt.Errorf("打开源文件失败: %w", err)
	}
	defer func() { _ = src.Close() }()

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		var writeErr error
		defer func() {
			_ = mw.Close()
			_ = pw.CloseWithError(writeErr)
		}()
		part, err := mw.CreateFormFile("file", filepath.Base(srcPath))
		if err != nil {
			writeErr = err
			return
		}
		if _, err := io.Copy(part, src); err != nil {
			writeErr = err
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/convert", pr)
	if err != nil {
		_ = pr.CloseWithError(err)
		return "", fmt.Errorf("构造转换请求失败: %w", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	started := time.Now()
	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("调用文档转换服务失败: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("文档转换失败（HTTP %d）: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	out, err := os.CreateTemp("", "converted-*.pdf")
	if err != nil {
		return "", fmt.Errorf("创建临时文件失败: %w", err)
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		_ = out.Close()
		_ = os.Remove(out.Name())
		return "", fmt.Errorf("写入转换结果失败: %w", err)
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(out.Name())
		return "", fmt.Errorf("写入转换结果失败: %w", err)
	}
	fi, err := os.Stat(out.Name())
	if err != nil || fi.Size() == 0 {
		_ = os.Remove(out.Name())
		return "", fmt.Errorf("转换服务返回了空 PDF")
	}
	s.logger.Infow("文档转换成功",
		"src", filepath.Base(srcPath),
		"size", fi.Size(),
		"cost", time.Since(started).String(),
	)
	return out.Name(), nil
}

func (s *svcImpl) HealthCheck(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("转换服务健康检查返回 HTTP %d", resp.StatusCode)
	}
	return nil
}
