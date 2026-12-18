package document

import (
	"os"
	"time"
)

// replacementFile is the new source file a reviewer uploaded over an existing
// document.
type ReplacementFile struct {
	Title       string
	Filename    string
	StoragePath string
	SourceType  string
	MimeType    string
	SizeBytes   int64
	Hash        string
}

// replacedFileUpdates swaps in the new file and drops everything the old one
// produced. The confirmation goes too: it was given for a document nobody has
// reviewed since.
func ReplacedFileUpdates(file ReplacementFile, importedBy string, now time.Time) map[string]any {
	retentionUntil := now.AddDate(10, 0, 0)
	updates := map[string]any{
		"title": file.Title, "original_filename": file.Filename, "storage_path": file.StoragePath,
		"source_type": file.SourceType, "mime_type": file.MimeType, "file_size_bytes": file.SizeBytes,
		"file_hash": file.Hash, "retention_until": retentionUntil, "import_source": "REUPLOAD",
		"imported_by": importedBy, "status": "PROCESSING", "processing_stage": "QUEUED",
		"confirmed_by": "", "confirmed_at": nil,
		"ocr_error": "", "ocr_provider": "", "extraction_json_path": "", "pending_extraction_json_path": "", "content_state": "UNSAVED",
		// Everything below was read out of the file being replaced.
		"order_type": "", "order_no": "", "order_year_be": 0, "committee": "", "issuing_unit": "",
		"signer_name": "", "signer_position": "", "responsibilities": "", "additional_refs": "",
		"issued_date": nil, "effective_date": nil, "expiry_date": nil,
		"page_count": 0, "person_count": 0, "confidence": 0,
		"processing_started_at": nil, "processing_finished_at": nil, "processing_duration_ms": 0,
	}
	for key, value := range RetryResetUpdates() {
		updates[key] = value
	}
	return updates
}

// removeReplacedUpload deletes the file a document used to point at once its
// row points at replacementPath. Equal paths mean nothing was replaced.
func RemoveReplacedUpload(previousPath, replacementPath string) {
	if previousPath == "" || previousPath == replacementPath {
		return
	}
	_ = os.Remove(previousPath)
}
