package directory

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"unicode"

	"gorm.io/gorm"

	modelpkg "document-command-center/backend/internal/model"
	textutilpkg "document-command-center/backend/internal/textutil"
)

const (
	MatchMethodAlias     = "ALIAS"
	MatchMethodExact     = "EXACT"
	MatchMethodFuzzy     = "FUZZY"
	MatchMethodAmbiguous = "AMBIGUOUS"
	MatchMethodNotFound  = "NOT_FOUND"
	MatchMethodEmpty     = "DIRECTORY_EMPTY"
	MatchMethodManual    = "MANUAL"
	MatchMethodExOfficio = "EX_OFFICIO"

	// fuzzyScoreThreshold is the lowest combined score accepted without a
	// reviewer confirming the row. surnameScoreThreshold additionally guards
	// the surname on its own, so an identical given name cannot carry a
	// different person over the line.
	fuzzyScoreThreshold     = 0.78
	surnameScoreThreshold   = 0.75
	candidateScoreThreshold = 0.55
	firstNameWeight         = 0.4
	lastNameWeight          = 0.6
	maxCandidates           = 3
)

// directoryMatch is the full outcome of resolving one OCR name against the
// directory. Method is reported even when nothing matched so the reviewer can
// tell "this person is not in the directory" from "the directory is empty".
type DirectoryMatch struct {
	User       modelpkg.DirectoryUser
	Score      float32
	Method     string
	Matched    bool
	Candidates []modelpkg.DirectoryCandidate
}

// matchDirectoryUser checks current names, previous names, and trusted OCR aliases before fuzzy scoring.
func MatchDirectoryUser(name string, users []modelpkg.DirectoryUser, aliases map[string]uint) DirectoryMatch {
	if len(users) == 0 {
		return DirectoryMatch{Method: MatchMethodEmpty}
	}
	normalized := NormalizePersonName(name)
	if normalized == "" {
		return DirectoryMatch{Method: MatchMethodNotFound}
	}
	exact := make([]modelpkg.DirectoryUser, 0, 2)
	for _, user := range users {
		if DirectoryUserKey(user) == normalized || user.ID == aliases[normalized] && user.ID != 0 || slices.Contains(user.PreviousNames, normalized) {
			exact = append(exact, user)
		}
	}
	switch len(exact) {
	case 0:
	case 1:
		method := MatchMethodExact
		if DirectoryUserKey(exact[0]) != normalized {
			method = MatchMethodAlias
		}
		return DirectoryMatch{User: exact[0], Score: 1, Method: method, Matched: true}
	default:
		return DirectoryMatch{Method: MatchMethodAmbiguous, Candidates: candidatesFor(exact, 1)}
	}

	ocrFirst, ocrLast := splitPersonName(name)
	best := modelpkg.DirectoryUser{}
	bestScore := float32(0)
	scored := make([]modelpkg.DirectoryCandidate, 0, len(users))
	for _, user := range users {
		key := DirectoryUserKey(user)
		if key == "" {
			continue
		}
		userFirst, userLast := directoryUserNameParts(user)
		lastScore := similarityScore(ocrLast, userLast)
		score := firstNameWeight*similarityScore(ocrFirst, userFirst) + lastNameWeight*lastScore
		if score >= candidateScoreThreshold {
			scored = append(scored, modelpkg.DirectoryCandidate{UserID: user.ID, FullName: DisplayDirectoryName(user), PositionTitle: user.PositionTitle, Score: score})
		}
		// A Thai surname carries most of the identity, so a diverging one
		// rules the person out even when the given name is identical.
		if lastScore < surnameScoreThreshold || score < fuzzyScoreThreshold {
			continue
		}
		if score > bestScore {
			best, bestScore = user, score
		}
	}

	if bestScore > 0 {
		return DirectoryMatch{User: best, Score: bestScore, Method: MatchMethodFuzzy, Matched: true}
	}
	return DirectoryMatch{Method: MatchMethodNotFound, Candidates: topCandidates(scored)}
}

// splitPersonName treats the final whitespace-separated token as the surname,
// which is how Thai appointment rows are written once the honorific is gone.
func splitPersonName(value string) (first string, last string) {
	parts := strings.Fields(StripThaiNamePrefixes(value))
	if len(parts) == 0 {
		return "", ""
	}
	last = NormalizePersonName(parts[len(parts)-1])
	if len(parts) > 1 {
		first = NormalizePersonName(strings.Join(parts[:len(parts)-1], " "))
	}
	return first, last
}

func directoryUserNameParts(user modelpkg.DirectoryUser) (first string, last string) {
	if strings.TrimSpace(user.FirstName) != "" && strings.TrimSpace(user.LastName) != "" {
		return NormalizePersonName(user.FirstName), NormalizePersonName(user.LastName)
	}
	return splitPersonName(user.FullName)
}

func topCandidates(scored []modelpkg.DirectoryCandidate) []modelpkg.DirectoryCandidate {
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].Score > scored[j].Score })
	if len(scored) > maxCandidates {
		scored = scored[:maxCandidates]
	}
	return scored
}

// directoryUserKey is the name the directory considers canonical. The
// external directory's first_name/last_name are authoritative; FullName may
// carry a Thai honorific, so it is only a fallback.
func DirectoryUserKey(user modelpkg.DirectoryUser) string {
	if key := NormalizePersonName(strings.TrimSpace(user.FirstName + " " + user.LastName)); key != "" {
		return key
	}
	return NormalizePersonName(user.FullName)
}

func candidatesFor(users []modelpkg.DirectoryUser, score float32) []modelpkg.DirectoryCandidate {
	candidates := make([]modelpkg.DirectoryCandidate, 0, len(users))
	for _, user := range users {
		candidates = append(candidates, modelpkg.DirectoryCandidate{
			UserID:        user.ID,
			FullName:      DisplayDirectoryName(user),
			PositionTitle: user.PositionTitle,
			Score:         score,
		})
	}
	return candidates
}

func DisplayDirectoryName(user modelpkg.DirectoryUser) string {
	if name := strings.TrimSpace(user.FirstName + " " + user.LastName); name != "" {
		return name
	}
	return user.FullName
}

// matchAppointments จับคู่แถวที่มีชื่อกับ directory แถวที่ไม่มีชื่อ (กรรมการโดยตำแหน่ง) ข้ามไป
// คืน true ถ้ามีแถวที่มีชื่อแต่จับคู่ไม่ได้หรือคะแนนต่ำ
func MatchAppointments(appointments []modelpkg.Appointment, users []modelpkg.DirectoryUser, aliases map[string]uint) bool {
	weak := false
	for index := range appointments {
		appointment := &appointments[index]
		if strings.TrimSpace(appointment.FullName) == "" {
			continue
		}
		match := asSuggestion(MatchDirectoryUser(appointment.FullName, users, aliases))
		ApplyMatchToAppointment(appointment, match)
		if !match.Matched || match.Score < 0.90 || appointment.Confidence < 0.90 {
			weak = true
		}
	}
	return weak
}

// suggestCandidates offers matches for named rows and reopens automatic links that became ambiguous. Rows
// without a name have nothing to match by, so their method (EX_OFFICIO) is left alone.
func SuggestCandidates(appointments []modelpkg.Appointment, users []modelpkg.DirectoryUser, aliases map[string]uint) {
	for index := range appointments {
		appointment := &appointments[index]
		if appointment.NameMatchMethod == MatchMethodManual || strings.TrimSpace(appointment.FullName) == "" {
			continue
		}
		match := MatchDirectoryUser(appointment.FullName, users, aliases)
		if appointment.DirectoryUserID != nil {
			if match.Method != MatchMethodAmbiguous {
				continue
			}
			appointment.DirectoryUserID = nil
			appointment.DirectoryUser = nil
		}
		appointment.Candidates = CandidatesToOffer(match)
		appointment.NameMatchMethod = match.Method
	}
}

func ApplyMatchToAppointment(appointment *modelpkg.Appointment, match DirectoryMatch) {
	appointment.NameMatchMethod = match.Method
	appointment.Candidates = match.Candidates
	if !match.Matched {
		appointment.DirectoryUserID = nil
		appointment.NameMatchScore = 0
		return
	}
	userID := match.User.ID
	appointment.DirectoryUserID = &userID
	appointment.NameMatchScore = match.Score
	appointment.Confidence = textutilpkg.MinConfidence(appointment.Confidence, match.Score)
	if appointment.Position == "" {
		appointment.Position = textutilpkg.ChooseNonEmpty(match.User.PositionTitle, match.User.JobTitle)
	}
}

// normalizeBoundingBox guards the JSON columns that store OCR boxes. MySQL
// rejects an empty string outright, and a row without a box is ordinary: OCR
// may miss one, and a reviewer can add a person by hand.
func NormalizeBoundingBox(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || !json.Valid([]byte(value)) {
		return "[]"
	}
	return value
}

// candidatesToOffer is what the reviewer gets to click on an unlinked row.
// When the name does resolve, the resolved person is the offer: the row is
// unlinked but matchable, which happens when somebody joined the directory
// after this document was processed.
func CandidatesToOffer(match DirectoryMatch) []modelpkg.DirectoryCandidate {
	if match.Matched {
		return candidatesFor([]modelpkg.DirectoryUser{match.User}, match.Score)
	}
	return match.Candidates
}

// rememberNameAlias stores the spelling OCR produced, not the name the
// reviewer may have typed over it, so the next document with the same slip
// resolves without help.
func RememberNameAlias(tx *gorm.DB, previous modelpkg.Appointment, input modelpkg.AppointmentRequest, match DirectoryMatch, changedBy string) error {
	sourceText := strings.TrimSpace(previous.FullName)
	if sourceText == "" {
		sourceText = strings.TrimSpace(input.FullName)
	}
	key := NormalizePersonName(sourceText)
	if key == "" || key == DirectoryUserKey(match.User) {
		return nil
	}
	alias := modelpkg.PersonNameAlias{NormalizedName: key}
	return tx.Where(modelpkg.PersonNameAlias{NormalizedName: key}).
		Assign(map[string]any{"directory_person_id": match.User.ID, "source_text": sourceText, "created_by": changedBy}).
		FirstOrCreate(&alias).Error
}

func FindDirectoryUser(name string, users []modelpkg.DirectoryUser) (modelpkg.DirectoryUser, float32, string, bool) {
	normalizedName := NormalizePersonName(name)
	if normalizedName == "" {
		return modelpkg.DirectoryUser{}, 0, "", false
	}
	best := modelpkg.DirectoryUser{}
	bestScore := float32(0)
	bestMethod := ""
	for _, user := range users {
		// The external directory's first_name/last_name are the canonical
		// identity. FullName may contain a Thai honorific, so use it only as
		// a fallback when one of the canonical parts is missing.
		candidate := NormalizePersonName(strings.TrimSpace(user.FirstName + " " + user.LastName))
		if candidate == "" {
			candidate = NormalizePersonName(user.FullName)
		}
		if candidate == "" {
			continue
		}
		if candidate == normalizedName {
			return user, 1, "EXACT", true
		}
		score := similarityScore(normalizedName, candidate)
		if score > bestScore {
			best = user
			bestScore = score
			bestMethod = "FUZZY"
		}
	}
	if bestScore < 0.78 {
		return modelpkg.DirectoryUser{}, 0, "", false
	}
	return best, bestScore, bestMethod, true
}

func NormalizePersonName(value string) string {
	value = StripThaiNamePrefixes(value)
	var builder strings.Builder
	for _, character := range strings.ToLower(strings.TrimSpace(value)) {
		if unicode.IsSpace(character) || unicode.IsPunct(character) {
			continue
		}
		builder.WriteRune(character)
	}
	return builder.String()
}

func StripThaiNamePrefixes(value string) string {
	_, name := SplitThaiHonorific(value)
	return strings.TrimSpace(strings.TrimPrefix(name, "ดร."))
}

func similarityScore(left, right string) float32 {
	leftRunes, rightRunes := []rune(left), []rune(right)
	if len(leftRunes) == 0 || len(rightRunes) == 0 {
		return 0
	}
	previous := make([]int, len(rightRunes)+1)
	for index := range previous {
		previous[index] = index
	}
	for leftIndex, leftRune := range leftRunes {
		current := make([]int, len(rightRunes)+1)
		current[0] = leftIndex + 1
		for rightIndex, rightRune := range rightRunes {
			cost := 0
			if leftRune != rightRune {
				cost = 1
			}
			current[rightIndex+1] = textutilpkg.MinInt(current[rightIndex]+1, previous[rightIndex+1]+1, previous[rightIndex]+cost)
		}
		previous = current
	}
	distance := previous[len(rightRunes)]
	maxLength := len(leftRunes)
	if len(rightRunes) > maxLength {
		maxLength = len(rightRunes)
	}
	return 1 - float32(distance)/float32(maxLength)
}

// resolveAppointmentDirectoryUser decides who an edited row belongs to. A
// reviewer who picked somebody has already answered the question, so that
// choice is kept as-is; re-matching it by name would silently overwrite it.
func ResolveAppointmentDirectoryUser(input modelpkg.AppointmentRequest, users []modelpkg.DirectoryUser, aliases map[string]uint) DirectoryMatch {
	if input.DirectoryUserID != nil && *input.DirectoryUserID != 0 {
		for _, user := range users {
			if user.ID == *input.DirectoryUserID {
				return DirectoryMatch{User: user, Score: 1, Method: MatchMethodManual, Matched: true}
			}
		}
	}
	return asSuggestion(MatchDirectoryUser(input.FullName, users, aliases))
}

// asSuggestion: ชื่อที่แค่ใกล้เคียงอาจเป็นคนนามสกุลเดียวกัน จึงไม่ผูกเอง แต่เสนอให้ผู้ตรวจกด "ใช่คนนี้"
// ผูกเองเฉพาะชื่อที่ตรงเป๊ะกับคนเดียวในระบบ หรือชื่อที่เคยผูกไว้แล้ว
func asSuggestion(match DirectoryMatch) DirectoryMatch {
	if match.Method != MatchMethodFuzzy || !match.Matched {
		return match
	}
	return DirectoryMatch{Method: MatchMethodFuzzy, Score: match.Score, Candidates: candidatesFor([]modelpkg.DirectoryUser{match.User}, match.Score)}
}

// resolveAppointmentMatch is resolveAppointmentDirectoryUser for a saved row. A row with no
// name and no reviewer choice cannot be matched by name, so it keeps the method it already had
// (EX_OFFICIO for ex-officio members) instead of being reported as NOT_FOUND.
func ResolveAppointmentMatch(input modelpkg.AppointmentRequest, previousMethod string, users []modelpkg.DirectoryUser, aliases map[string]uint) DirectoryMatch {
	chosen := input.DirectoryUserID != nil && *input.DirectoryUserID != 0
	if strings.TrimSpace(input.FullName) == "" && !chosen {
		return DirectoryMatch{Method: previousMethod}
	}
	return ResolveAppointmentDirectoryUser(input, users, aliases)
}
