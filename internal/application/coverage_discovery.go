package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

var ErrOfficialUpstreamRedirect = errors.New("official upstream request redirected")

// CoverageCaseSearch is the redacted case context used by the bounded source
// discovery step. It intentionally contains no user/session data or chunk
// text; the question is held only in memory for candidate ranking and the
// direct evidence pre-check.
type CoverageCaseSearch struct {
	CaseID         string
	Question       string
	Brand          string
	Model          string
	FirmwareFamily string
	EvidenceType   string
}

// RankOfficialPaths deterministically ranks repository paths before any raw
// file is downloaded. It is a path allowlist operation, not a web search.
func RankOfficialPaths(paths []string, allowedPrefixes []string, query CoverageCaseSearch, limit int) []string {
	if limit <= 0 {
		return []string{}
	}
	type scoredPath struct {
		value string
		score int
	}
	items := make([]scoredPath, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	terms := pathTerms(query)
	for _, raw := range paths {
		value := normalizeRepoPath(raw)
		if value == "" || !pathAllowed(allowedPrefixes, value) || !officialTextPath(value) {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		lower := strings.ToLower(value)
		score := 0
		for _, term := range terms {
			if strings.Contains(lower, term) {
				score++
			}
		}
		if strings.EqualFold(path.Base(value), "readme.md") {
			score++
		}
		items = append(items, scoredPath{value: value, score: score})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		return items[i].value < items[j].value
	})
	if len(items) > limit {
		items = items[:limit]
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		result = append(result, item.value)
	}
	return result
}

func pathTerms(query CoverageCaseSearch) []string {
	words := []string{}
	appendWords := func(value string) {
		for _, word := range strings.FieldsFunc(strings.ToLower(value), func(r rune) bool {
			return !(unicode.IsLetter(r) || unicode.IsDigit(r))
		}) {
			if len(word) >= 3 {
				words = append(words, word)
			}
		}
	}
	appendWords(query.Question)
	appendWords(query.EvidenceType)
	switch strings.ToLower(strings.TrimSpace(query.EvidenceType)) {
	case "safety_boundary":
		words = append(words, "safety", "thermal", "heater", "stop", "power", "emergency", "fault")
	case "operation_steps":
		words = append(words, "setup", "install", "configure", "maintenance", "troubleshoot", "check")
	case "version_compatibility":
		words = append(words, "version", "compatibility", "release", "config")
	case "configuration_field":
		words = append(words, "config", "configuration", "pin", "eeprom", "printer", "cfg")
	case "fault_cause":
		words = append(words, "fault", "error", "troubleshoot", "diagnostic")
	}
	seen := make(map[string]struct{}, len(words))
	result := make([]string, 0, len(words))
	for _, word := range words {
		word = strings.TrimSpace(word)
		if word == "" {
			continue
		}
		if _, ok := seen[word]; ok {
			continue
		}
		seen[word] = struct{}{}
		result = append(result, word)
	}
	return result
}

func officialTextPath(value string) bool {
	extension := strings.ToLower(path.Ext(value))
	if strings.EqualFold(path.Base(value), "readme") {
		return true
	}
	switch extension {
	case ".md", ".markdown", ".txt", ".rst", ".c", ".cc", ".cpp", ".h", ".hpp", ".cfg", ".ini", ".conf", ".yaml", ".yml":
		return true
	default:
		return false
	}
}

func inferOfficialMediaType(value string) string {
	switch strings.ToLower(path.Ext(value)) {
	case ".md", ".markdown":
		return "text/markdown"
	case ".txt", ".rst":
		return "text/plain"
	case ".c", ".cc", ".cpp", ".h", ".hpp":
		return "text/x-c"
	case ".cfg", ".ini", ".conf", ".yaml", ".yml":
		return "text/x-config"
	default:
		return ""
	}
}

type OfficialCandidateMaterial struct {
	Path      string
	Commit    string
	Content   []byte
	MediaType string
}

type GitHubOfficialFetcherOptions struct {
	HTTPClient            *http.Client
	APIBaseURL            string
	RawBaseURL            string
	MaxBytes              int64
	AllowNonOfficialHosts bool
}

type GitHubOfficialFetcher struct {
	client                *http.Client
	apiBaseURL            string
	rawBaseURL            string
	maxBytes              int64
	apiMaxBytes           int64
	allowNonOfficialHosts bool
}

func NewGitHubOfficialFetcher(options GitHubOfficialFetcherOptions) (*GitHubOfficialFetcher, error) {
	client := options.HTTPClient
	if client == nil {
		client = &http.Client{}
	} else {
		copy := *client
		client = &copy
	}
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return ErrOfficialUpstreamRedirect }
	apiBaseURL := strings.TrimRight(strings.TrimSpace(options.APIBaseURL), "/")
	if apiBaseURL == "" {
		apiBaseURL = "https://api.github.com"
	}
	rawBaseURL := strings.TrimRight(strings.TrimSpace(options.RawBaseURL), "/")
	if rawBaseURL == "" {
		rawBaseURL = "https://raw.githubusercontent.com"
	}
	if !options.AllowNonOfficialHosts && (!officialHost(apiBaseURL, "api.github.com") || !officialHost(rawBaseURL, "raw.githubusercontent.com")) {
		return nil, errors.New("official fetcher requires GitHub API and raw hosts")
	}
	maxBytes := options.MaxBytes
	if maxBytes <= 0 {
		maxBytes = MaxCoverageCandidateBytes
	}
	if maxBytes > MaxCoverageCandidateBytes {
		return nil, errors.New("official fetcher max bytes exceed coverage bound")
	}
	return &GitHubOfficialFetcher{client: client, apiBaseURL: apiBaseURL, rawBaseURL: rawBaseURL, maxBytes: maxBytes, apiMaxBytes: 16 << 20, allowNonOfficialHosts: options.AllowNonOfficialHosts}, nil
}

func officialHost(raw, expected string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && strings.EqualFold(parsed.Scheme, "https") && strings.EqualFold(parsed.Host, expected)
}

type githubRepositoryInfo struct {
	DefaultBranch string `json:"default_branch"`
}

type githubCommitInfo struct {
	SHA string `json:"sha"`
}

type githubTreeInfo struct {
	Tree []struct {
		Path string `json:"path"`
		Type string `json:"type"`
	} `json:"tree"`
}

// Discover resolves a default branch to a full commit, lists only repository
// tree paths, and downloads at most the requested number of bounded text
// files. The resolved commit is returned in every material so the caller can
// create an immutable manifest before registration.
func (f *GitHubOfficialFetcher) Discover(ctx context.Context, entry OfficialUpstream, query CoverageCaseSearch, limit int) ([]OfficialCandidateMaterial, error) {
	owner, repo, err := githubRepositoryParts(entry.Repository)
	if err != nil {
		return nil, err
	}
	var repository githubRepositoryInfo
	if err := f.getJSON(ctx, f.apiURL("repos", owner, repo), &repository); err != nil {
		return nil, fmt.Errorf("read official repository metadata: %w", err)
	}
	if strings.TrimSpace(repository.DefaultBranch) == "" {
		return nil, errors.New("official repository has no default branch")
	}
	var commit githubCommitInfo
	if err := f.getJSON(ctx, f.apiURL("repos", owner, repo, "commits", repository.DefaultBranch), &commit); err != nil {
		return nil, fmt.Errorf("resolve official commit: %w", err)
	}
	if !isFullSHA(commit.SHA) {
		return nil, errors.New("official repository did not return a full commit")
	}
	var tree githubTreeInfo
	treeURL := f.apiURL("repos", owner, repo, "git", "trees", commit.SHA) + "?recursive=1"
	if err := f.getJSON(ctx, treeURL, &tree); err != nil {
		return nil, fmt.Errorf("read official repository tree: %w", err)
	}
	paths := make([]string, 0, len(tree.Tree))
	for _, item := range tree.Tree {
		if strings.EqualFold(strings.TrimSpace(item.Type), "blob") {
			paths = append(paths, item.Path)
		}
	}
	selected := RankOfficialPaths(paths, entry.AllowedPathPrefixes, query, limit)
	result := make([]OfficialCandidateMaterial, 0, len(selected))
	for _, selectedPath := range selected {
		mediaType := inferOfficialMediaType(selectedPath)
		if !containsFold(entry.AllowedMediaTypes, mediaType) {
			continue
		}
		content, contentType, err := f.getRaw(ctx, owner, repo, commit.SHA, selectedPath)
		if err != nil {
			return nil, fmt.Errorf("read official file %s: %w", selectedPath, err)
		}
		if contentType != "" && !strings.EqualFold(contentType, mediaType) && !strings.HasPrefix(contentType, "text/") {
			continue
		}
		result = append(result, OfficialCandidateMaterial{Path: selectedPath, Commit: commit.SHA, Content: content, MediaType: mediaType})
	}
	return result, nil
}

func githubRepositoryParts(raw string) (string, string, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || !strings.EqualFold(parsed.Host, "github.com") {
		return "", "", errors.New("official repository must be a GitHub HTTPS repository")
	}
	parts := strings.Split(strings.Trim(normalizeRepoPath(parsed.Path), "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.Contains(parts[1], ".") {
		return "", "", errors.New("official repository must have owner and repository")
	}
	return parts[0], parts[1], nil
}

func (f *GitHubOfficialFetcher) apiURL(parts ...string) string {
	values := make([]string, 0, len(parts))
	for _, value := range parts {
		values = append(values, url.PathEscape(value))
	}
	return f.apiBaseURL + "/" + strings.Join(values, "/")
}

func (f *GitHubOfficialFetcher) rawURL(owner, repo, commit, filePath string) string {
	segments := []string{owner, repo, commit}
	for _, value := range strings.Split(normalizeRepoPath(filePath), "/") {
		segments = append(segments, url.PathEscape(value))
	}
	return f.rawBaseURL + "/" + strings.Join(segments, "/")
}

func (f *GitHubOfficialFetcher) getJSON(ctx context.Context, rawURL string, target any) error {
	data, contentType, err := f.get(ctx, rawURL, f.apiMaxBytes)
	if err != nil {
		return err
	}
	if contentType != "" && !strings.Contains(contentType, "json") {
		return errors.New("official API response is not JSON")
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("decode official API response: %w", err)
	}
	return nil
}

func (f *GitHubOfficialFetcher) getRaw(ctx context.Context, owner, repo, commit, filePath string) ([]byte, string, error) {
	data, contentType, err := f.get(ctx, f.rawURL(owner, repo, commit, filePath), f.maxBytes)
	if err != nil {
		return nil, "", err
	}
	if bytesContainNUL(data) || !utf8.Valid(data) {
		return nil, "", errors.New("official file is not bounded UTF-8 text")
	}
	if contentType == "" {
		contentType = inferOfficialMediaType(filePath)
	}
	return data, contentType, nil
}

func (f *GitHubOfficialFetcher) get(ctx context.Context, rawURL string, limit int64) ([]byte, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	response, err := f.client.Do(request)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		return nil, "", ErrOfficialUpstreamRedirect
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, "", fmt.Errorf("official upstream returned HTTP %d", response.StatusCode)
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(content)) > limit {
		return nil, "", errors.New("official upstream file exceeds bounded size")
	}
	return content, strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]), nil
}

func bytesContainNUL(data []byte) bool {
	for _, value := range data {
		if value == 0 {
			return true
		}
	}
	return false
}

func BuildOfficialCandidateManifest(entry OfficialUpstream, material OfficialCandidateMaterial, query CoverageCaseSearch, runID, initiatorID string, reviewerID uuid.UUID) SourceManifest {
	now := time.Now().UTC()
	hash := sha256Hex(material.Content)
	commit := strings.TrimPrefix(strings.TrimSpace(material.Commit), "commit-")
	canonical := fixedOfficialFileURL(entry.Repository, "blob", commit, material.Path)
	terms := fixedOfficialTermsURL(entry, commit)
	brand := firstAllowedScope(entry.ApplicableBrands, query.Brand)
	model := firstAllowedScope(entry.ApplicableModels, query.Model)
	family := firstAllowedScope(entry.ApplicableFirmwareFamilies, query.FirmwareFamily)
	pathSlug := slugOfficialPath(material.Path)
	sourceID := fmt.Sprintf("r10-v4-%s-%s-%s", slugOfficialPath(entry.ID), pathSlug, hash[:10])
	if len(sourceID) > 120 {
		sourceID = sourceID[:120]
	}
	notes := fmt.Sprintf("coverage_ops=%s; run_id=%s; initiated_by=%s; upstream_id=%s; candidate_path=%s; rule_version=%s", CoverageOpsDatasetVersion, sanitizeNote(runID), sanitizeNote(initiatorID), sanitizeNote(entry.ID), sanitizeNote(material.Path), CoverageOpsPolicyVersion)
	manifest := SourceManifest{
		SourceID: sourceID, Title: fmt.Sprintf("%s %s", entry.ID, material.Path), Publisher: publisherFromRepository(entry.Repository), CanonicalURL: canonical, TermsURL: terms,
		RetrievedAt: now, Revision: "commit-" + commit, License: entry.License, AllowedUse: "local indexing and citation only", ContentSHA256: hash,
		ApplicableBrands: brand, ApplicableModels: model, ApplicableFirmwareFamilies: family, ApplicableFirmwareVersions: append([]string(nil), entry.ApplicableFirmwareVersions...), KnowledgeLayer: knowledge.LayerExactModel,
		DocumentType: "manual", FileMediaType: material.MediaType, Language: "en", AllowExternalProcessing: false, Visibility: knowledge.VisibilityPublic,
		ReviewStatus: knowledge.ReviewApproved, ReviewedAt: &now, Notes: notes,
	}
	if reviewerID != uuid.Nil {
		id := reviewerID
		manifest.ReviewerID = &id
	}
	return manifest
}

func firstAllowedScope(allowed []string, requested string) []string {
	requested = strings.TrimSpace(requested)
	if requested != "" && containsFold(allowed, requested) {
		return []string{requested}
	}
	if len(allowed) > 0 {
		return []string{allowed[0]}
	}
	return nil
}

func fixedOfficialFileURL(repository, action, commit, filePath string) string {
	return strings.TrimRight(strings.TrimSpace(repository), "/") + "/" + action + "/" + commit + "/" + normalizeRepoPath(filePath)
}

func fixedOfficialTermsURL(entry OfficialUpstream, commit string) string {
	if strings.TrimSpace(entry.TermsURL) == "" {
		return ""
	}
	filePath, ok := repositoryRelativeFile(entry.TermsURL, entry.Repository)
	if !ok {
		return entry.TermsURL
	}
	return fixedOfficialFileURL(entry.Repository, "blob", commit, filePath)
}

func publisherFromRepository(repository string) string {
	parts := strings.Split(strings.Trim(normalizeRepoPath(repository), "/"), "/")
	if len(parts) > 0 && parts[0] != "" {
		return parts[0]
	}
	return "Official upstream"
}

func slugOfficialPath(value string) string {
	var builder strings.Builder
	for _, char := range strings.ToLower(value) {
		if unicode.IsLetter(char) || unicode.IsDigit(char) {
			builder.WriteRune(char)
		} else {
			builder.WriteByte('-')
		}
	}
	value = strings.Trim(builder.String(), "-")
	if len(value) > 42 {
		value = value[len(value)-42:]
	}
	if value == "" {
		return "source"
	}
	return value
}

func sanitizeNote(value string) string {
	value = strings.TrimSpace(value)
	value = strings.NewReplacer(";", "_", "\n", "_", "\r", "_").Replace(value)
	if len(value) > 160 {
		return value[:160]
	}
	return value
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
