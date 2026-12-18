package settings

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	extractionpkg "document-command-center/backend/internal/extraction"
)

const (
	MaxPDFBytes = 50 << 20
	maxPDFPages = 100
)

// pageCounter นับหน้า PDF ตอนใช้งานจริงคือ detectPDFPageCount (pdfinfo) เทสต์ส่งฟังก์ชันปลอมแทน
type PageCounter func(ctx context.Context, path string) int

type OCRAPIConfig struct {
	DefaultURL  string
	APIKey      string
	Timeout     time.Duration
	Concurrency int
}

func LoadOCRAPIConfig(getenv func(string) string, readFile func(string) ([]byte, error)) OCRAPIConfig {
	cfg := OCRAPIConfig{
		DefaultURL:  strings.TrimSpace(getenv("OCR_API_URL")),
		APIKey:      strings.TrimSpace(getenv("OCR_API_KEY")),
		Timeout:     10 * time.Minute,
		Concurrency: 1,
	}
	if cfg.APIKey == "" {
		if path := strings.TrimSpace(getenv("OCR_API_KEY_FILE")); path != "" {
			if raw, err := readFile(path); err == nil {
				cfg.APIKey = strings.TrimSpace(string(raw))
			}
		}
	}
	if d, err := time.ParseDuration(getenv("OCR_API_TIMEOUT")); err == nil && d > 0 {
		cfg.Timeout = d
	}
	if n, err := strconv.Atoi(getenv("OCR_API_CONCURRENCY")); err == nil {
		cfg.Concurrency = min(max(n, 1), 8)
	}
	return cfg
}

// loadOCRAPIConfigFromEnv ใช้ตอน start ระบบจริง
func LoadOCRAPIConfigFromEnv() OCRAPIConfig {
	return LoadOCRAPIConfig(os.Getenv, os.ReadFile)
}

// ocrBaseURL ใช้ URL ที่บันทึกไว้ก่อน ถ้าว่างใช้ค่าจาก env (OCR_API_URL)
func OCRBaseURL(settingsURL, defaultURL string) string {
	base := strings.TrimRight(strings.TrimSpace(settingsURL), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(defaultURL), "/")
	}
	return base
}

func NewExtractor(settings OCRSettings, cfg OCRAPIConfig) (extractionpkg.Extractor, error) {
	base := OCRBaseURL(settings.APIURL, cfg.DefaultURL)
	if base == "" {
		return nil, &extractionpkg.ExtractError{Message: "ยังไม่ได้ตั้งค่า URL ของ OCR API"}
	}
	client := &http.Client{Timeout: cfg.Timeout}
	switch settings.Engine {
	case "thaidoc":
		return &extractionpkg.HTTPExtractor{
			Engine:   "thaidoc",
			Endpoint: base + "/api/v1/extract-json",
			APIKey:   cfg.APIKey,
			Client:   client,
			Decode:   extractionpkg.ParseThaidocResponse,
		}, nil
	case "docflow-contract":
		return &extractionpkg.HTTPExtractor{
			Engine:   "docflow-contract",
			Endpoint: base,
			APIKey:   cfg.APIKey,
			Client:   client,
			Decode:   extractionpkg.ParseContractResponse,
		}, nil
	default:
		return nil, fmt.Errorf("unknown OCR engine %q", settings.Engine)
	}
}

// checkPDFLimits ตรวจก่อนส่ง: ไม่มีไฟล์, เกิน 50 MB หรือเกิน 100 หน้าเป็นถาวร (ไม่ลองใหม่)
func CheckPDFLimits(ctx context.Context, path string, countPages PageCounter) error {
	info, err := os.Stat(path)
	if err != nil {
		return &extractionpkg.ExtractError{Message: "ไม่พบไฟล์ PDF"}
	}
	if info.Size() > MaxPDFBytes {
		return &extractionpkg.ExtractError{Status: 413, Message: "ไฟล์ PDF ใหญ่เกิน 50 MB"}
	}
	if pages := countPages(ctx, path); pages > maxPDFPages {
		return &extractionpkg.ExtractError{Status: 413, Message: fmt.Sprintf("PDF มี %d หน้า เกินขอบเขตสูงสุด %d หน้า", pages, maxPDFPages)}
	}
	return nil
}
