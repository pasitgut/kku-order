package tests

import (
	"encoding/json"
	"testing"
	"time"

	apipkg "document-command-center/backend/internal/api"
	directorypkg "document-command-center/backend/internal/directory"
	documentpkg "document-command-center/backend/internal/document"
	modelpkg "document-command-center/backend/internal/model"
)

func TestMatchDirectoryUserPrefersStoredAlias(t *testing.T) {
	users := []modelpkg.DirectoryUser{
		{ID: 7, FirstName: "สมชาย", LastName: "ใจดี"},
		{ID: 9, FirstName: "สมชาย", LastName: "ใจงาม"},
	}
	aliases := map[string]uint{directorypkg.NormalizePersonName("นายสมชาย ใจงม"): 9}

	match := directorypkg.MatchDirectoryUser("นายสมชาย ใจงม", users, aliases)

	if !match.Matched || match.Method != directorypkg.MatchMethodAlias || match.User.ID != 9 || match.Score != 1 {
		t.Fatalf("alias match = %+v, want user 9 via alias with score 1", match)
	}
}

func TestMatchDirectoryUserReportsAmbiguousWhenTwoPeopleShareAName(t *testing.T) {
	users := []modelpkg.DirectoryUser{
		{ID: 3, FirstName: "สมชาย", LastName: "ใจดี", PositionTitle: "อาจารย์"},
		{ID: 4, FirstName: "สมชาย", LastName: "ใจดี", PositionTitle: "นักวิชาการ"},
	}

	match := directorypkg.MatchDirectoryUser("นายสมชาย ใจดี", users, nil)

	if match.Matched || match.Method != directorypkg.MatchMethodAmbiguous {
		t.Fatalf("match = %+v, want unmatched AMBIGUOUS", match)
	}
	if len(match.Candidates) != 2 {
		t.Fatalf("candidates = %d, want both people offered to the reviewer", len(match.Candidates))
	}
}

func TestMatchDirectoryUserReportsEmptyDirectorySeparatelyFromNotFound(t *testing.T) {
	match := directorypkg.MatchDirectoryUser("นายสมชาย ใจดี", nil, nil)

	if match.Matched || match.Method != directorypkg.MatchMethodEmpty {
		t.Fatalf("match = %+v, want DIRECTORY_EMPTY", match)
	}
}

func TestMatchDirectoryUserRejectsDivergentSurnameAndOffersCandidates(t *testing.T) {
	users := []modelpkg.DirectoryUser{{ID: 11, FirstName: "วชิราวุธ", LastName: "ธรรมวิเศษ", PositionTitle: "อาจารย์"}}

	match := directorypkg.MatchDirectoryUser("นายวชิราวุธ ธรรมวิเชียร", users, nil)

	if match.Matched {
		t.Fatalf("match = %+v, want no automatic match: ธรรมวิเชียร and ธรรมวิเศษ are different people", match)
	}
	if match.Method != directorypkg.MatchMethodNotFound {
		t.Fatalf("method = %q, want NOT_FOUND", match.Method)
	}
	if len(match.Candidates) != 1 || match.Candidates[0].UserID != 11 {
		t.Fatalf("candidates = %+v, want the near miss offered to the reviewer", match.Candidates)
	}
}

func TestMatchDirectoryUserStillAcceptsOneCharacterSurnameSlip(t *testing.T) {
	users := []modelpkg.DirectoryUser{{ID: 7, FirstName: "สมชาย", LastName: "ใจดี"}}

	match := directorypkg.MatchDirectoryUser("นาย สมชาย ใจด", users, nil)

	if !match.Matched || match.Method != directorypkg.MatchMethodFuzzy || match.User.ID != 7 {
		t.Fatalf("match = %+v, want a fuzzy match on a one-character OCR slip", match)
	}
}

func TestResolveAppointmentKeepsReviewerChoiceInsteadOfRematching(t *testing.T) {
	users := []modelpkg.DirectoryUser{{ID: 7, FirstName: "สมชาย", LastName: "ใจดี"}}
	chosen := uint(7)
	input := modelpkg.AppointmentRequest{FullName: "ชอ ที่ OCR อ่านเพี้ยนจนจำไม่ได้", DirectoryUserID: &chosen}

	match := directorypkg.ResolveAppointmentDirectoryUser(input, users, nil)

	if !match.Matched || match.Method != directorypkg.MatchMethodManual || match.User.ID != 7 {
		t.Fatalf("match = %+v, want the reviewer's own choice kept verbatim", match)
	}
}

func TestResolveAppointmentFallsBackToMatchingWhenReviewerChoseNobody(t *testing.T) {
	users := []modelpkg.DirectoryUser{{ID: 7, FirstName: "สมชาย", LastName: "ใจดี"}}
	input := modelpkg.AppointmentRequest{FullName: "นายสมชาย ใจดี"}

	match := directorypkg.ResolveAppointmentDirectoryUser(input, users, nil)

	if !match.Matched || match.Method != directorypkg.MatchMethodExact || match.User.ID != 7 {
		t.Fatalf("match = %+v, want the normal matching path", match)
	}
}

func TestCandidatesToOfferGivesAnUnlinkedRowSomethingToClick(t *testing.T) {
	// A row can be unlinked while its name still resolves: the person was
	// added to the directory after the document was processed.
	match := directorypkg.DirectoryMatch{
		User:    modelpkg.DirectoryUser{ID: 1, FirstName: "สมชาย", LastName: "ใจดี", PositionTitle: "อาจารย์"},
		Score:   1,
		Method:  directorypkg.MatchMethodExact,
		Matched: true,
	}

	offered := directorypkg.CandidatesToOffer(match)

	if len(offered) != 1 || offered[0].UserID != 1 || offered[0].Score != 1 {
		t.Fatalf("offered = %+v, want the matched person offered as a one-click choice", offered)
	}
}

func TestCandidatesToOfferPassesThroughNearMissesWhenNothingMatched(t *testing.T) {
	match := directorypkg.DirectoryMatch{
		Method:     directorypkg.MatchMethodNotFound,
		Candidates: []modelpkg.DirectoryCandidate{{UserID: 11, FullName: "วชิราวุธ ธรรมวิเศษ", Score: 0.78}},
	}

	offered := directorypkg.CandidatesToOffer(match)

	if len(offered) != 1 || offered[0].UserID != 11 {
		t.Fatalf("offered = %+v, want the near miss kept", offered)
	}
}

func TestNewManualDirectoryUserStoresValidJSONPayload(t *testing.T) {
	// raw_payload is a MySQL JSON column: an empty string is rejected outright.
	user, err := apipkg.NewManualDirectoryUser(apipkg.CreateDirectoryUserRequest{FirstName: "บุษบา", LastName: "จากคณะอื่น", PositionTitle: "อาจารย์"}, "staff@kku.ac.th", time.Now())
	if err != nil {
		t.Fatalf("newManualDirectoryUser() error = %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(user.RawPayload), &decoded); err != nil {
		t.Fatalf("raw_payload = %q is not valid JSON: %v", user.RawPayload, err)
	}
	if user.Source != modelpkg.SourceManual || user.IsActive != modelpkg.ActiveUserCode || user.CreatedBy != "staff@kku.ac.th" {
		t.Fatalf("user = %+v, want a manual, active row attributed to the reviewer", user)
	}
}

func TestNormalizeBoundingBoxAlwaysProducesValidJSON(t *testing.T) {
	// bounding_box_json is a MySQL JSON column: "" is rejected, so an
	// appointment with no box on screen must still store a JSON document.
	for _, input := range []string{"", "   ", "not json", "{"} {
		if got := directorypkg.NormalizeBoundingBox(input); got != "[]" {
			t.Fatalf("normalizeBoundingBox(%q) = %q, want %q", input, got, "[]")
		}
	}
	if got := directorypkg.NormalizeBoundingBox("[120,160,260,30]"); got != "[120,160,260,30]" {
		t.Fatalf("normalizeBoundingBox() dropped a real box: %q", got)
	}
}

func TestReplacedFileUpdatesClearsEverythingDerivedFromTheOldFile(t *testing.T) {
	now := time.Now()
	updates := documentpkg.ReplacedFileUpdates(documentpkg.ReplacementFile{
		Title: "คำสั่งฉบับแก้ไข", Filename: "order-v2.pdf", StoragePath: "/storage/2-order-v2.pdf",
		SourceType: "pdf", MimeType: "application/pdf", SizeBytes: 2048, Hash: "abc123",
	}, "staff@kku.ac.th", now)

	if updates["status"] != "PROCESSING" || updates["processing_stage"] != "QUEUED" {
		t.Fatalf("status = %v/%v, want the document back in the queue", updates["status"], updates["processing_stage"])
	}
	// A confirmation belongs to the file that was reviewed, never to a new one.
	if updates["confirmed_by"] != "" || updates["confirmed_at"] != nil {
		t.Fatalf("confirmation = %v/%v, want it dropped", updates["confirmed_by"], updates["confirmed_at"])
	}
	for _, key := range []string{"ocr_error"} {
		if updates[key] != "" {
			t.Fatalf("%s = %v, want cleared", key, updates[key])
		}
	}
	for _, key := range []string{"page_count", "person_count"} {
		if updates[key] != 0 {
			t.Fatalf("%s = %v, want reset", key, updates[key])
		}
	}
	if updates["file_hash"] != "abc123" || updates["original_filename"] != "order-v2.pdf" || updates["storage_path"] != "/storage/2-order-v2.pdf" {
		t.Fatalf("updates = %#v, want the new file's identity", updates)
	}
	if updates["imported_by"] != "staff@kku.ac.th" {
		t.Fatalf("imported_by = %v, want the reviewer who replaced it", updates["imported_by"])
	}
	// Metadata read out of the old file must not survive either: if the new
	// file fails OCR, a stale order number would be read as the new one's.
	for _, key := range []string{"order_type", "order_no", "committee", "signer_name", "signer_position", "responsibilities", "additional_refs"} {
		if updates[key] != "" {
			t.Fatalf("%s = %v, want cleared with the old file", key, updates[key])
		}
	}
	if updates["order_year_be"] != 0 {
		t.Fatalf("order_year_be = %v, want cleared", updates["order_year_be"])
	}
	for _, key := range []string{"issued_date", "effective_date", "expiry_date"} {
		if updates[key] != nil {
			t.Fatalf("%s = %v, want cleared", key, updates[key])
		}
	}
}

func TestMatchAppointmentsSkipsBlankNames(t *testing.T) {
	apps := []modelpkg.Appointment{{FullName: "", Position: "เลขานุการ", NameMatchMethod: directorypkg.MatchMethodExOfficio}}
	users := []modelpkg.DirectoryUser{{ID: 7, FirstName: "สมชาย", LastName: "ใจดี"}}
	weak := directorypkg.MatchAppointments(apps, users, nil)
	if weak || apps[0].DirectoryUserID != nil || apps[0].NameMatchMethod != directorypkg.MatchMethodExOfficio {
		t.Fatalf("weak=%t apps=%+v, want the ex-officio row untouched", weak, apps[0])
	}
}

func TestEditedExOfficioRowKeepsItsMethod(t *testing.T) {
	users := []modelpkg.DirectoryUser{{ID: 7, FirstName: "สมชาย", LastName: "ใจดี"}}
	input := modelpkg.AppointmentRequest{FullName: "", Position: "เลขานุการ"}

	appointment := modelpkg.Appointment{Position: "เลขานุการ"}
	directorypkg.ApplyMatchToAppointment(&appointment, directorypkg.ResolveAppointmentMatch(input, directorypkg.MatchMethodExOfficio, users, nil))

	if appointment.NameMatchMethod != directorypkg.MatchMethodExOfficio || appointment.DirectoryUserID != nil {
		t.Fatalf("appointment = %+v, want EX_OFFICIO and no directory user", appointment)
	}
}

func TestSuggestCandidatesSkipsNamelessRows(t *testing.T) {
	users := []modelpkg.DirectoryUser{{ID: 7, FirstName: "สมชาย", LastName: "ใจดี"}}
	apps := []modelpkg.Appointment{{FullName: "", Position: "เลขานุการ", NameMatchMethod: directorypkg.MatchMethodExOfficio}}
	directorypkg.SuggestCandidates(apps, users, nil)

	if apps[0].NameMatchMethod != directorypkg.MatchMethodExOfficio || len(apps[0].Candidates) != 0 {
		t.Fatalf("apps[0] = %+v, want EX_OFFICIO kept with no candidates", apps[0])
	}
}

// A near-miss spelling is offered as a guess the reviewer accepts with one
// click; only exact names and remembered spellings are linked on their own.
func TestNearMissNamesAreSuggestedNotLinked(t *testing.T) {
	users := []modelpkg.DirectoryUser{{ID: 7, FirstName: "สมชาย", LastName: "ใจดี", FullName: "นาย สมชาย ใจดี"}}
	rows := []modelpkg.Appointment{{FullName: "สมชาย ใจด"}, {FullName: "สมชาย ใจดี"}}
	directorypkg.MatchAppointments(rows, users, nil)
	if rows[0].DirectoryUserID != nil || rows[0].NameMatchMethod != directorypkg.MatchMethodFuzzy {
		t.Fatalf("near miss = %+v, want an unlinked FUZZY suggestion", rows[0])
	}
	if rows[1].DirectoryUserID == nil || *rows[1].DirectoryUserID != 7 {
		t.Fatalf("exact name should be linked, got %+v", rows[1])
	}
	directorypkg.SuggestCandidates(rows, users, nil)
	if len(rows[0].Candidates) != 1 || rows[0].Candidates[0].UserID != 7 {
		t.Fatalf("candidates = %+v, want the near miss offered", rows[0].Candidates)
	}
}

func TestSavingANearMissWithoutAChoiceKeepsItUnlinked(t *testing.T) {
	users := []modelpkg.DirectoryUser{{ID: 7, FirstName: "สมชาย", LastName: "ใจดี", FullName: "นาย สมชาย ใจดี"}}
	match := directorypkg.ResolveAppointmentMatch(modelpkg.AppointmentRequest{FullName: "สมชาย ใจด"}, "", users, nil)
	if match.Matched || match.Method != directorypkg.MatchMethodFuzzy {
		t.Fatalf("match = %+v, want unlinked FUZZY", match)
	}
}
