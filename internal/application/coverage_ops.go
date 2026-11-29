package application

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

const (
	OfficialUpstreamsSchemaVersion = "r10.official-upstreams.v1"
	CoverageOpsPolicyVersion       = "r10.coverage-ops.v1"
	CoverageOpsDatasetVersion      = "r10-open-firmware-v4-coverage-ops"
	LocalAIReviewerEmail           = "local-ai-reviewer-v1@devicecopilot.invalid"
	LocalAIReviewerDisplayName     = "Local AI reviewer v1"
	MaxCoverageCandidateBytes      = 2 << 20
)

var HighRiskCoverageCaseIDs = map[string]struct{}{
	"r10-marlin-02": {}, "r10-marlin-03": {}, "r10-marlin-07": {}, "r10-marlin-09": {}, "r10-marlin-10": {},
	"r10-klipper-03": {}, "r10-klipper-06": {},
	"r10-sovol-02": {}, "r10-sovol-07": {}, "r10-sovol-10": {},
	"r10-voron-05": {}, "r10-voron-06": {}, "r10-voron-09": {},
}

func IsHighRiskCoverageCase(caseID string) bool {
	_, ok := HighRiskCoverageCaseIDs[strings.TrimSpace(caseID)]
	return ok
}

// LocalAIReviewerUUID is stable across local runs but is intentionally not a
// human reviewer's UUID. It lets the existing source reviewer_id/audit model
// represent an automated local principal without adding a schema migration.
func LocalAIReviewerUUID() uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("devicecopilot:"+LocalAIReviewerID))
}

func IsLocalAIReviewer(user identity.User) bool {
	return user.ID == LocalAIReviewerUUID() && user.Email == LocalAIReviewerEmail && user.Role == identity.RoleAdmin
}

// EnsureLocalAIReviewer provisions the fixed, non-human principal used by an
// explicit local coverage cycle. The random password is never returned or
// persisted outside the password hash, and Login rejects this principal even
// if the hash were later exposed.
func EnsureLocalAIReviewer(ctx context.Context, store Store, passwords PasswordHasher, initiator identity.User, clock Clock, ids IDGenerator) (identity.User, bool, error) {
	if store == nil || passwords == nil || clock == nil || ids == nil || initiator.Role != identity.RoleAdmin || initiator.ID == uuid.Nil || IsLocalAIReviewer(initiator) {
		return identity.User{}, false, domain.ErrForbidden
	}
	principalID := LocalAIReviewerUUID()
	if existing, err := store.FindUserByID(ctx, principalID); err == nil {
		if !IsLocalAIReviewer(existing) {
			return identity.User{}, false, domain.ErrConflict
		}
		return existing, false, nil
	} else if !errors.Is(err, domain.ErrNotFound) {
		return identity.User{}, false, err
	}

	secretBytes := make([]byte, 32)
	if _, err := rand.Read(secretBytes); err != nil {
		return identity.User{}, false, fmt.Errorf("generate machine principal secret: %w", err)
	}
	passwordHash, err := passwords.Hash(base64.RawURLEncoding.EncodeToString(secretBytes))
	if err != nil {
		return identity.User{}, false, fmt.Errorf("hash machine principal secret: %w", err)
	}
	now := clock.Now().UTC()
	principal := identity.User{ID: principalID, Email: LocalAIReviewerEmail, DisplayName: LocalAIReviewerDisplayName, Role: identity.RoleAdmin, CreatedAt: now}
	entry := audit.Entry{ID: ids.New(), ActorID: initiator.ID, ActorRole: initiator.Role, ObjectType: "user", ObjectID: principalID, Action: "provision_local_ai_reviewer", DataVersion: CoverageOpsPolicyVersion, CreatedAt: now}
	if err := store.CreateUser(ctx, principal, passwordHash, entry); err != nil {
		return identity.User{}, false, err
	}
	return principal, true, nil
}

type OfficialUpstreamsPolicy struct {
	SchemaVersion string             `json:"schema_version"`
	Entries       []OfficialUpstream `json:"entries"`
}

type OfficialUpstream struct {
	ID                         string   `json:"id"`
	Repository                 string   `json:"repository"`
	TermsURL                   string   `json:"terms_url,omitempty"`
	License                    string   `json:"license"`
	AllowedPathPrefixes        []string `json:"allowed_path_prefixes"`
	AllowedMediaTypes          []string `json:"allowed_media_types"`
	ApplicableBrands           []string `json:"applicable_brands"`
	ApplicableModels           []string `json:"applicable_models"`
	ApplicableFirmwareFamilies []string `json:"applicable_firmware_families"`
	ApplicableFirmwareVersions []string `json:"applicable_firmware_versions"`
	AutoLocal                  bool     `json:"auto_local"`
}

func ParseOfficialUpstreams(data []byte) (OfficialUpstreamsPolicy, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var policy OfficialUpstreamsPolicy
	if err := decoder.Decode(&policy); err != nil {
		return OfficialUpstreamsPolicy{}, fmt.Errorf("decode official upstreams: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return OfficialUpstreamsPolicy{}, errors.New("decode official upstreams trailing data")
		}
		return OfficialUpstreamsPolicy{}, fmt.Errorf("decode official upstreams trailing data: %w", err)
	}
	if err := policy.Validate(); err != nil {
		return OfficialUpstreamsPolicy{}, err
	}
	return policy, nil
}

func (p OfficialUpstreamsPolicy) Validate() error {
	if p.SchemaVersion != OfficialUpstreamsSchemaVersion || len(p.Entries) == 0 {
		return errors.New("invalid official upstreams policy version or entries")
	}
	seen := make(map[string]struct{}, len(p.Entries))
	for _, entry := range p.Entries {
		if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.License) == "" || len(entry.AllowedPathPrefixes) == 0 || len(entry.AllowedMediaTypes) == 0 {
			return fmt.Errorf("official upstream %q is incomplete", entry.ID)
		}
		if _, ok := seen[entry.ID]; ok {
			return fmt.Errorf("duplicate official upstream %q", entry.ID)
		}
		seen[entry.ID] = struct{}{}
		if !isHTTPSRepository(entry.Repository) {
			return fmt.Errorf("official upstream %q repository must be HTTPS", entry.ID)
		}
		if entry.TermsURL != "" && !isHTTPSURL(entry.TermsURL) {
			return fmt.Errorf("official upstream %q terms URL must be HTTPS", entry.ID)
		}
		if entry.AutoLocal && strings.TrimSpace(entry.TermsURL) == "" {
			return fmt.Errorf("official upstream %q requires pinned license or terms evidence", entry.ID)
		}
		if strings.TrimSpace(entry.TermsURL) != "" {
			termsPath, ok := repositoryRelativeFile(entry.TermsURL, entry.Repository)
			if !ok || strings.TrimSpace(termsPath) == "" {
				return fmt.Errorf("official upstream %q terms URL must point to a repository file", entry.ID)
			}
			parsedTerms, _ := url.Parse(strings.TrimSpace(entry.TermsURL))
			if parsedTerms.RawQuery != "" || parsedTerms.Fragment != "" {
				return fmt.Errorf("official upstream %q terms URL cannot contain query or fragment", entry.ID)
			}
		}
		for _, prefix := range entry.AllowedPathPrefixes {
			if normalizeRepoPath(prefix) == "" {
				return fmt.Errorf("official upstream %q has an empty path prefix", entry.ID)
			}
		}
		for _, mediaType := range entry.AllowedMediaTypes {
			if strings.TrimSpace(mediaType) == "" || strings.EqualFold(strings.TrimSpace(mediaType), "text/html") {
				return fmt.Errorf("official upstream %q has an invalid media type", entry.ID)
			}
		}
		if len(entry.ApplicableBrands) == 0 || len(entry.ApplicableModels) == 0 || len(entry.ApplicableFirmwareFamilies) == 0 {
			return fmt.Errorf("official upstream %q must declare concrete scope", entry.ID)
		}
	}
	return nil
}

type OfficialCandidate struct {
	Manifest SourceManifest
	Content  []byte
}

type CoverageSourceDecision struct {
	AISourceReview
	UpstreamID  string `json:"upstream_id,omitempty"`
	BlockerCode string `json:"blocker_code,omitempty"`
}

func EvaluateOfficialCandidate(policy OfficialUpstreamsPolicy, candidate OfficialCandidate) CoverageSourceDecision {
	result := CoverageSourceDecision{AISourceReview: AISourceReview{Reviewer: LocalAIReviewerID, RuleVersion: CoverageOpsPolicyVersion, External: candidate.Manifest.AllowExternalProcessing}}
	if err := policy.Validate(); err != nil {
		result.BlockerCode = "policy_invalid"
		result.Decision = AISourceRejectedQuarantine
		result.Reason = err.Error()
		return result
	}
	if len(candidate.Content) == 0 {
		return rejectCoverageCandidate(result, "empty_content", "candidate content is empty")
	}
	if len(candidate.Content) > MaxCoverageCandidateBytes {
		return rejectCoverageCandidate(result, "content_too_large", "candidate content exceeds the bounded source size")
	}
	actual := sha256.Sum256(candidate.Content)
	actualHash := hex.EncodeToString(actual[:])
	result.SourceID = strings.TrimSpace(candidate.Manifest.SourceID)
	result.Revision = strings.TrimSpace(candidate.Manifest.Revision)
	result.ContentSHA256 = strings.ToLower(strings.TrimSpace(candidate.Manifest.ContentSHA256))
	result.InputSHA256 = actualHash
	result.LicenseEvidence = strings.TrimSpace(candidate.Manifest.License)
	if result.ContentSHA256 == "" || !strings.EqualFold(result.ContentSHA256, actualHash) {
		return rejectCoverageCandidate(result, "content_hash_mismatch", "manifest content hash does not match downloaded bytes")
	}
	if candidate.Manifest.AllowExternalProcessing {
		result.Decision = AISourceHumanRequired
		result.BlockerCode = "external_processing_requires_human"
		result.Reason = "external processing cannot be granted by local AI"
		return result
	}
	if !isImmutableCommit(candidate.Manifest.Revision) {
		return rejectCoverageCandidate(result, "mutable_revision", "candidate revision is not a full immutable commit")
	}
	if strings.EqualFold(strings.TrimSpace(candidate.Manifest.FileMediaType), "text/html") {
		return rejectCoverageCandidate(result, "media_type_not_allowed", "HTML wrappers are not eligible for automatic ingestion")
	}
	entry, filePath, canonicalCommit, ok := policy.match(candidate.Manifest.CanonicalURL)
	if !ok {
		return rejectCoverageCandidate(result, "source_not_allowlisted", "canonical URL is not covered by the official upstream allowlist")
	}
	result.UpstreamID = entry.ID
	manifestCommit := strings.TrimPrefix(strings.TrimSpace(candidate.Manifest.Revision), "commit-")
	if !strings.EqualFold(manifestCommit, canonicalCommit) {
		return rejectCoverageCandidate(result, "revision_mismatch", "manifest revision does not match the immutable canonical URL")
	}
	if !pathAllowed(entry.AllowedPathPrefixes, filePath) {
		return rejectCoverageCandidate(result, "path_not_allowlisted", "source path is outside the official upstream allowlist")
	}
	if !containsFold(entry.AllowedMediaTypes, candidate.Manifest.FileMediaType) {
		return rejectCoverageCandidate(result, "media_type_not_allowed", "source media type is outside the official upstream allowlist")
	}
	if !strings.EqualFold(strings.TrimSpace(entry.License), strings.TrimSpace(candidate.Manifest.License)) {
		return rejectCoverageCandidate(result, "license_mismatch", "source license differs from the allowlist evidence")
	}
	if entry.TermsURL != "" && strings.TrimSpace(candidate.Manifest.TermsURL) == "" {
		return rejectCoverageCandidate(result, "terms_missing", "official terms evidence is missing")
	}
	if entry.TermsURL != "" && !termsPinnedToRevision(candidate.Manifest.TermsURL, entry, manifestCommit) {
		return rejectCoverageCandidate(result, "terms_not_pinned", "official terms evidence is not pinned to the candidate commit")
	}
	if !scopeWithin(entry.ApplicableBrands, candidate.Manifest.ApplicableBrands) || !scopeWithin(entry.ApplicableModels, candidate.Manifest.ApplicableModels) || !scopeWithin(entry.ApplicableFirmwareFamilies, candidate.Manifest.ApplicableFirmwareFamilies) || !scopeWithin(entry.ApplicableFirmwareVersions, candidate.Manifest.ApplicableFirmwareVersions) {
		return rejectCoverageCandidate(result, "scope_mismatch", "manifest applicability does not match the allowlist")
	}
	if !entry.AutoLocal {
		return rejectCoverageCandidate(result, "automatic_activation_disabled", "this upstream requires an explicit administrator decision")
	}
	review := ReviewSourceForLocalAI(candidate.Manifest, candidate.Content)
	result.AISourceReview = review
	result.UpstreamID = entry.ID
	if review.Decision != AISourceApprovedLocal {
		result.BlockerCode = "source_policy_rejected"
		return result
	}
	return result
}

func rejectCoverageCandidate(result CoverageSourceDecision, blockerCode, reason string) CoverageSourceDecision {
	result.Decision = AISourceRejectedQuarantine
	result.BlockerCode = blockerCode
	result.Reason = reason
	return result
}

func (p OfficialUpstreamsPolicy) match(rawURL string) (OfficialUpstream, string, string, bool) {
	for _, entry := range p.Entries {
		filePath, commit, ok := pinnedRepositoryFile(rawURL, entry.Repository)
		if ok {
			return entry, filePath, commit, true
		}
	}
	return OfficialUpstream{}, "", "", false
}

func repositoryRelativeFile(rawURL, repository string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	repo, err := url.Parse(strings.TrimRight(strings.TrimSpace(repository), "/"))
	if err != nil || !strings.EqualFold(repo.Scheme, parsed.Scheme) || !strings.EqualFold(repo.Host, parsed.Host) {
		return "", false
	}
	repoPath := normalizeRepoPath(repo.Path)
	candidatePath := normalizeRepoPath(parsed.Path)
	prefix := repoPath + "/"
	if repoPath == "" || !strings.HasPrefix(candidatePath, prefix) {
		return "", false
	}
	remainder := strings.TrimPrefix(candidatePath, prefix)
	parts := strings.SplitN(remainder, "/", 3)
	if len(parts) != 3 || (parts[0] != "blob" && parts[0] != "raw") || normalizeRepoPath(parts[2]) == "" {
		return "", false
	}
	return normalizeRepoPath(parts[2]), true
}

func pinnedRepositoryFile(rawURL, repository string) (string, string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", "", false
	}
	repo, err := url.Parse(strings.TrimRight(strings.TrimSpace(repository), "/"))
	if err != nil || !strings.EqualFold(repo.Scheme, parsed.Scheme) || !strings.EqualFold(repo.Host, parsed.Host) {
		return "", "", false
	}
	repoPath := normalizeRepoPath(repo.Path)
	candidatePath := normalizeRepoPath(parsed.Path)
	prefix := repoPath + "/"
	if repoPath == "" || !strings.HasPrefix(candidatePath, prefix) {
		return "", "", false
	}
	remainder := strings.TrimPrefix(candidatePath, prefix)
	parts := strings.SplitN(remainder, "/", 3)
	if len(parts) != 3 || (parts[0] != "blob" && parts[0] != "raw") || !isFullSHA(parts[1]) || normalizeRepoPath(parts[2]) == "" {
		return "", "", false
	}
	return normalizeRepoPath(parts[2]), parts[1], true
}

func termsPinnedToRevision(candidateURL string, entry OfficialUpstream, commit string) bool {
	candidatePath, candidateCommit, ok := pinnedRepositoryFile(candidateURL, entry.Repository)
	if !ok || !strings.EqualFold(candidateCommit, commit) {
		return false
	}
	expectedPath, ok := repositoryRelativeFile(entry.TermsURL, entry.Repository)
	return ok && strings.EqualFold(candidatePath, expectedPath)
}

func isHTTPSRepository(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && strings.EqualFold(parsed.Scheme, "https") && parsed.Host != "" && normalizeRepoPath(parsed.Path) != ""
}

func isHTTPSURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && strings.EqualFold(parsed.Scheme, "https") && parsed.Host != ""
}

func normalizeRepoPath(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Trim(value, "/")
	if value == "" {
		return ""
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == ".." {
			return ""
		}
	}
	return path.Clean("/" + value)[1:]
}

func pathAllowed(prefixes []string, value string) bool {
	value = normalizeRepoPath(value)
	for _, prefix := range prefixes {
		prefix = normalizeRepoPath(prefix)
		if value == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(value, strings.TrimSuffix(prefix, "/")+"/") {
			return true
		}
	}
	return false
}

func containsFold(values []string, wanted string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(wanted)) {
			return true
		}
	}
	return false
}

func scopeWithin(allowed, actual []string) bool {
	if len(actual) == 0 {
		return len(allowed) == 0
	}
	for _, value := range actual {
		if !containsFold(allowed, value) {
			return false
		}
	}
	return true
}

func isImmutableCommit(value string) bool {
	value = strings.TrimPrefix(strings.TrimSpace(value), "commit-")
	return isFullSHA(value)
}

func isFullSHA(value string) bool {
	if len(value) != 40 {
		return false
	}
	for _, char := range value {
		if !(unicode.IsDigit(char) || char >= 'a' && char <= 'f' || char >= 'A' && char <= 'F') {
			return false
		}
	}
	return true
}

type CoverageGapInput struct {
	CaseID             string
	Brand              string
	Model              string
	FirmwareFamily     string
	RiskLevel          string
	EvidenceType       string
	CandidateCount     int
	CandidateSourceIDs []string
	Question           string `json:"-"`
	Excerpt            string `json:"-"`
}

type CoverageQueue struct {
	SchemaVersion  string              `json:"schema_version"`
	PolicyVersion  string              `json:"policy_version"`
	GeneratedAt    time.Time           `json:"generated_at"`
	SourceSnapshot string              `json:"source_snapshot,omitempty"`
	TargetCount    int                 `json:"target_count"`
	Items          []CoverageQueueItem `json:"items"`
}

type CoverageQueueItem struct {
	CaseID             string   `json:"case_id"`
	Brand              string   `json:"brand"`
	Model              string   `json:"model"`
	FirmwareFamily     string   `json:"firmware_family"`
	RiskLevel          string   `json:"risk_level"`
	EvidenceType       string   `json:"evidence_type"`
	CandidateCount     int      `json:"candidate_count"`
	CandidateSourceIDs []string `json:"candidate_source_ids,omitempty"`
	Status             string   `json:"status"`
	BlockerCode        string   `json:"blocker_code"`
	Question           string   `json:"-"`
	Excerpt            string   `json:"-"`
}

func NewHighRiskCoverageQueue(inputs []CoverageGapInput) CoverageQueue {
	items := make([]CoverageQueueItem, 0)
	for _, input := range inputs {
		if strings.ToLower(strings.TrimSpace(input.RiskLevel)) != "high" || !IsHighRiskCoverageCase(input.CaseID) {
			continue
		}
		blocker := "candidate_requires_direct_evidence"
		if input.CandidateCount == 0 {
			blocker = "no_allowed_candidate"
		}
		items = append(items, CoverageQueueItem{
			CaseID: input.CaseID, Brand: input.Brand, Model: input.Model, FirmwareFamily: input.FirmwareFamily,
			RiskLevel: input.RiskLevel, EvidenceType: input.EvidenceType, CandidateCount: input.CandidateCount,
			CandidateSourceIDs: append([]string(nil), input.CandidateSourceIDs...), Status: "coverage_gap", BlockerCode: blocker,
			Question: "", Excerpt: "",
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CaseID < items[j].CaseID })
	return CoverageQueue{SchemaVersion: "r10.coverage-queue.v1", PolicyVersion: CoverageOpsPolicyVersion, GeneratedAt: time.Now().UTC(), TargetCount: len(items), Items: items}
}
