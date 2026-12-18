package extraction

import (
	"time"

	modelpkg "document-command-center/backend/internal/model"
)

type CommandMetadata struct {
	Title            string
	OrderType        string
	OrderNo          string
	OrderYearBE      int
	Signer           string
	SignerPosition   string
	Responsibilities string
	AdditionalRefs   string
	IssuedDate       *time.Time
	EffectiveDate    *time.Time
	ExpiryDate       *time.Time
	LowConfidence    bool
	Fields           []modelpkg.ExtractedField
	Appointments     []modelpkg.Appointment
}

func NeedsReview(averageConfidence float32, lowConfidence bool, threshold float64) bool {
	return lowConfidence || float64(averageConfidence) < threshold
}

// lowConfidenceAt re-checks extracted fields and names against the admin's
// threshold; extraction itself flags them at the fixed 0.90 default.
func LowConfidenceAt(metadata CommandMetadata, threshold float64) bool {
	for _, field := range metadata.Fields {
		if float64(field.Confidence) < threshold {
			return true
		}
	}
	for _, appointment := range metadata.Appointments {
		// Names missing from the directory, or only fuzzily matched, always need a reviewer.
		if float64(appointment.Confidence) < threshold || appointment.DirectoryUserID == nil || appointment.NameMatchScore < 0.90 {
			return true
		}
	}
	return false
}
