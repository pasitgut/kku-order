package tests

import (
	"bytes"
	"testing"

	documentpkg "document-command-center/backend/internal/document"
)

func TestValidateFileSignatureRejectsMismatchedPDF(t *testing.T) {
	if err := documentpkg.ValidateFileSignature(bytes.NewReader([]byte("not a pdf")), ".pdf"); err == nil {
		t.Fatal("validateFileSignature accepted a non-PDF payload")
	}
}

func TestValidateFileSignatureAcceptsPDFAndOfficeZip(t *testing.T) {
	if err := documentpkg.ValidateFileSignature(bytes.NewReader([]byte("%PDF-1.7\n")), ".pdf"); err != nil {
		t.Fatalf("validateFileSignature rejected PDF: %v", err)
	}
	if err := documentpkg.ValidateFileSignature(bytes.NewReader([]byte("PK\x03\x04")), ".docx"); err != nil {
		t.Fatalf("validateFileSignature rejected DOCX container: %v", err)
	}
}
