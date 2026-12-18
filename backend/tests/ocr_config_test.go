package tests

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	extractionpkg "document-command-center/backend/internal/extraction"
	settingspkg "document-command-center/backend/internal/settings"
)

func fakeEnv(values map[string]string) func(string) string {
	return func(k string) string { return values[k] }
}

func fixedPageCount(n int) settingspkg.PageCounter {
	return func(context.Context, string) int { return n }
}

func TestLoadOCRAPIConfigDefaults(t *testing.T) {
	cfg := settingspkg.LoadOCRAPIConfig(fakeEnv(nil), func(string) ([]byte, error) { return nil, errors.New("none") })
	if cfg.Timeout != 10*time.Minute || cfg.Concurrency != 1 || cfg.APIKey != "" {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestLoadOCRAPIConfigReadsKeyFileAndClampsConcurrency(t *testing.T) {
	env := map[string]string{
		"OCR_API_KEY_FILE":    "/run/secrets/ocr",
		"OCR_API_TIMEOUT":     "3m",
		"OCR_API_CONCURRENCY": "99",
	}
	cfg := settingspkg.LoadOCRAPIConfig(fakeEnv(env), func(p string) ([]byte, error) {
		if p != "/run/secrets/ocr" {
			return nil, errors.New("unexpected path")
		}
		return []byte("  key-from-file\n"), nil
	})
	if cfg.APIKey != "key-from-file" || cfg.Timeout != 3*time.Minute || cfg.Concurrency != 8 {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestOCRBaseURLPrefersSettingsThenDefault(t *testing.T) {
	if got := settingspkg.OCRBaseURL(" https://a.example/ ", "https://b.example"); got != "https://a.example" {
		t.Fatalf("settings url = %q", got)
	}
	if got := settingspkg.OCRBaseURL("", "https://b.example/"); got != "https://b.example" {
		t.Fatalf("default url = %q", got)
	}
}

func TestNewExtractorBuildsEndpointPerEngine(t *testing.T) {
	cfg := settingspkg.OCRAPIConfig{DefaultURL: "https://ocr.example", Timeout: time.Minute, Concurrency: 1}
	ex, err := settingspkg.NewExtractor(settingspkg.OCRSettings{Engine: "thaidoc"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := ex.(*extractionpkg.HTTPExtractor)
	if h.Endpoint != "https://ocr.example/api/v1/extract-json" || h.Engine != "thaidoc" {
		t.Fatalf("thaidoc endpoint = %q", h.Endpoint)
	}
	ex, err = settingspkg.NewExtractor(settingspkg.OCRSettings{Engine: "docflow-contract", APIURL: "https://x.example/extract"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if ex.(*extractionpkg.HTTPExtractor).Endpoint != "https://x.example/extract" {
		t.Fatalf("contract endpoint = %q", ex.(*extractionpkg.HTTPExtractor).Endpoint)
	}
}

func TestNewExtractorRejectsMissingURLAndUnknownEngine(t *testing.T) {
	if _, err := settingspkg.NewExtractor(settingspkg.OCRSettings{Engine: "thaidoc"}, settingspkg.OCRAPIConfig{}); err == nil {
		t.Fatal("expected error when no URL is configured")
	}
	if _, err := settingspkg.NewExtractor(settingspkg.OCRSettings{Engine: "nope", APIURL: "https://x"}, settingspkg.OCRAPIConfig{}); err == nil {
		t.Fatal("expected error for unknown engine")
	}
}

func TestCheckPDFLimitsRejectsMissingFile(t *testing.T) {
	err := settingspkg.CheckPDFLimits(context.Background(), "/nonexistent/file.pdf", fixedPageCount(1))
	var ee *extractionpkg.ExtractError
	if !errors.As(err, &ee) || ee.Retryable {
		t.Fatalf("err = %#v, want permanent ExtractError", err)
	}
}

func TestCheckPDFLimitsRejectsOversizeFile(t *testing.T) {
	path := writeTempPDF(t)
	if err := os.Truncate(path, settingspkg.MaxPDFBytes+1); err != nil {
		t.Fatal(err)
	}
	err := settingspkg.CheckPDFLimits(context.Background(), path, fixedPageCount(1))
	var ee *extractionpkg.ExtractError
	if !errors.As(err, &ee) || ee.Retryable || ee.Status != 413 {
		t.Fatalf("err = %#v, want permanent 413", err)
	}
}

func TestCheckPDFLimitsRejectsMoreThan100Pages(t *testing.T) {
	err := settingspkg.CheckPDFLimits(context.Background(), writeTempPDF(t), fixedPageCount(101))
	var ee *extractionpkg.ExtractError
	if !errors.As(err, &ee) || ee.Retryable || ee.Status != 413 {
		t.Fatalf("err = %#v, want permanent 413 for 101 pages", err)
	}
}

func TestCheckPDFLimitsAcceptsExactly100Pages(t *testing.T) {
	if err := settingspkg.CheckPDFLimits(context.Background(), writeTempPDF(t), fixedPageCount(100)); err != nil {
		t.Fatalf("100 pages must be accepted: %v", err)
	}
}
