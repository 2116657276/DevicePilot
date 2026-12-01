//go:build ignore

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

var sourceFiles = []string{
	"data/source-registry/voron-v24-configuration.json",
	"data/source-registry/voron-v24-startup.json",
	"data/source-registry/voron-v24-maintenance.json",
	"data/source-registry/voron-v24-troubleshooting.json",
	"data/source-registry/klipper-faq.json",
	"data/source-registry/prusa-buddy-error-codes.json",
	"data/source-registry/marlin-ender3-v2-maintenance.json",
}

type registryManifest struct {
	AllowExternalProcessing    bool     `json:"allow_external_processing"`
	SourceID                   string   `json:"source_id"`
	Title                      string   `json:"title"`
	Publisher                  string   `json:"publisher"`
	CanonicalURL               string   `json:"canonical_url"`
	TermsURL                   string   `json:"terms_url"`
	RetrievedAt                string   `json:"retrieved_at"`
	Revision                   string   `json:"revision"`
	License                    string   `json:"license"`
	AllowedUse                 string   `json:"allowed_use"`
	ContentSHA256              string   `json:"content_sha256"`
	ApplicableBrands           []string `json:"applicable_brands"`
	ApplicableModels           []string `json:"applicable_models"`
	ApplicableFirmwareFamilies []string `json:"applicable_firmware_families"`
	ApplicableFirmwareVersions []string `json:"applicable_firmware_versions"`
	KnowledgeLayer             string   `json:"knowledge_layer"`
	DocumentType               string   `json:"document_type"`
	FileMediaType              string   `json:"file_media_type"`
	Language                   string   `json:"language"`
	Visibility                 string   `json:"visibility"`
	ReviewStatus               string   `json:"review_status"`
	ReviewerID                 string   `json:"reviewer_id"`
	ReviewedAt                 string   `json:"reviewed_at"`
	Notes                      string   `json:"notes"`
}

const maxChunkChars = 900

type docChunk struct {
	Section string
	Content string
}

func main() {
	offline := flag.Bool("offline", false, "Load all frozen sources into an offline-only evaluation database")
	flag.Parse()
	ctx := context.Background()
	dsn := os.Getenv("EXP3_DATABASE_URL")
	if dsn == "" {
		must(errors.New("EXP3_DATABASE_URL must target an isolated experiment database"))
	}
	pool, err := pgxpool.New(ctx, dsn)
	must(err)
	defer pool.Close()

	var hasOtherCorpus bool
	must(pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM knowledge_sources WHERE notes NOT LIKE '[exp3-sandbox-copy]%')`).Scan(&hasOtherCorpus))
	if hasOtherCorpus {
		must(errors.New("database contains sources outside the experiment corpus"))
	}

	// Ensure evaluation product models are active.
	models := []struct {
		id, brand, model string
	}{
		{"00000000-0000-0000-0000-000000000101", "Creality", "Ender-3 V2"},
		{"00000000-0000-0000-0000-000000000501", "Voron", "V2.4"},
		{"00000000-0000-0000-0000-000000000601", "Prusa", "COREONE"},
	}
	for _, m := range models {
		tag, err := pool.Exec(ctx, `UPDATE product_models SET status = 'active' WHERE brand = $1 AND model = $2`, m.brand, m.model)
		must(err)
		if tag.RowsAffected() == 0 {
			_, err = pool.Exec(ctx, `
				INSERT INTO product_models (id, brand, model, status, created_at)
				VALUES ($1, $2, $3, 'active', now())
				ON CONFLICT (id) DO UPDATE SET status = 'active'
			`, m.id, m.brand, m.model)
			must(err)
		}
	}

	deleteSources := func(where string, args ...any) {
		_, err := pool.Exec(ctx, `
			WITH target_src AS (SELECT id FROM knowledge_sources WHERE `+where+`),
			     target_doc AS (SELECT id FROM knowledge_documents WHERE source_id IN (SELECT id FROM target_src)),
			     target_rev AS (SELECT id FROM document_revisions WHERE document_id IN (SELECT id FROM target_doc)),
			     del_emb AS (DELETE FROM document_embeddings WHERE chunk_id IN (SELECT id FROM document_chunks WHERE revision_id IN (SELECT id FROM target_rev))),
			     del_cit AS (DELETE FROM retrieval_citations WHERE revision_id IN (SELECT id FROM target_rev)),
			     del_chk AS (DELETE FROM document_chunks WHERE revision_id IN (SELECT id FROM target_rev)),
			     del_rev AS (DELETE FROM document_revisions WHERE id IN (SELECT id FROM target_rev)),
			     del_doc AS (DELETE FROM knowledge_documents WHERE id IN (SELECT id FROM target_doc))
			DELETE FROM knowledge_sources WHERE id IN (SELECT id FROM target_src)
		`, args...)
		must(err)
	}

	totalChunks := 0
	for _, path := range sourceFiles {
		rawManifest, err := os.ReadFile(path)
		must(err)
		var m registryManifest
		must(json.Unmarshal(rawManifest, &m))

		if !*offline && !m.AllowExternalProcessing {
			deleteSources(`source_id = $1`, m.SourceID)
			fmt.Printf("Excluded from external evaluation: %s %s\n", m.SourceID, m.Revision)
			continue
		}

		body, err := loadOrFetchDoc(m)
		must(err)
		sum := sha256.Sum256(body)
		gotSHA := hex.EncodeToString(sum[:])
		if !strings.EqualFold(gotSHA, m.ContentSHA256) {
			must(fmt.Errorf("sha256 mismatch for %s: got %s want %s", m.SourceID, gotSHA, m.ContentSHA256))
		}

		chunks := splitMarkdown(string(body), maxChunkChars)
		if m.DocumentType == "fault_code" && m.FileMediaType == "text/yaml" {
			chunks = splitFaultCodeYAML(string(body))
		}
		if len(chunks) == 0 {
			must(fmt.Errorf("zero chunks extracted for %s", m.SourceID))
		}

		sourceUUID := deterministicID("exp3-source", m.SourceID)
		docUUID := deterministicID("exp3-doc", m.SourceID)
		revUUID := deterministicID("exp3-rev", m.SourceID+":"+m.Revision)

		// Remove previous revision of same source_id to keep idempotent.
		deleteSources(`source_id = $1`, m.SourceID)

		brandsJSON, _ := json.Marshal(nonNil(m.ApplicableBrands))
		modelsJSON, _ := json.Marshal(nonNil(m.ApplicableModels))
		fwFamJSON, _ := json.Marshal(nonNil(m.ApplicableFirmwareFamilies))
		fwVerJSON, _ := json.Marshal(nonNil(m.ApplicableFirmwareVersions))
		layer := m.KnowledgeLayer
		if layer == "" {
			layer = "exact_model"
		}
		retrievedAt, err := time.Parse(time.RFC3339, m.RetrievedAt)
		if err != nil {
			retrievedAt = time.Now().UTC()
		}
		reviewedAt, err := time.Parse(time.RFC3339, m.ReviewedAt)
		if err != nil {
			reviewedAt = retrievedAt
		}

		reviewerID, err := uuid.Parse(m.ReviewerID)
		must(err)
		_, err = pool.Exec(ctx, `
			INSERT INTO users (id, email, password_hash, display_name, role, created_at)
			VALUES ($1, $2, '!disabled-fixture-account', 'Frozen Source Reviewer', 'admin', $3)
			ON CONFLICT (id) DO NOTHING
		`, reviewerID, "exp3-review-"+reviewerID.String()+"@example.test", reviewedAt)
		must(err)
		_, err = pool.Exec(ctx, `
			INSERT INTO knowledge_sources (
				id, source_id, title, publisher, canonical_url, terms_url, retrieved_at, revision,
				license, allowed_use, content_sha256, applicable_brands, applicable_models,
				applicable_firmware_families, applicable_firmware_versions, knowledge_layer,
				allow_external_processing, visibility, review_status, reviewer_id, reviewed_at, notes, created_at
			) VALUES (
				$1,$2,$3,$4,$5,$6,$7,$8,
				$9,$10,$11,$12::jsonb,$13::jsonb,
				$14::jsonb,$15::jsonb,$16,
				$17,'public','approved',$18,$19,$20,now()
			)
		`, sourceUUID, m.SourceID, m.Title, m.Publisher, m.CanonicalURL, m.TermsURL, retrievedAt, m.Revision,
			m.License, m.AllowedUse, strings.ToLower(m.ContentSHA256), string(brandsJSON), string(modelsJSON),
			string(fwFamJSON), string(fwVerJSON), layer,
			m.AllowExternalProcessing, reviewerID, reviewedAt, "[exp3-sandbox-copy] "+m.Notes)
		must(err)

		_, err = pool.Exec(ctx, `
			INSERT INTO knowledge_documents (id, source_id, document_type, file_media_type, language, created_at)
			VALUES ($1, $2, $3, $4, $5, now())
		`, docUUID, sourceUUID, m.DocumentType, m.FileMediaType, m.Language)
		must(err)

		_, err = pool.Exec(ctx, `
			INSERT INTO document_revisions (
				id, document_id, revision, content_sha256, status, parser_version,
				applicable_models, applicable_firmware_families, applicable_firmware_versions,
				knowledge_layer, object_key, index_batch_id, created_at, updated_at
			) VALUES (
				$1,$2,$3,$4,'active','exp3-md-v1',
				$5::jsonb,$6::jsonb,$7::jsonb,
				$8,'','exp3-corpus-v1',now(),now()
			)
		`, revUUID, docUUID, m.Revision, strings.ToLower(m.ContentSHA256),
			string(modelsJSON), string(fwFamJSON), string(fwVerJSON), layer)
		must(err)

		for idx, ch := range chunks {
			if utf8.RuneCountInString(ch.Content) > maxChunkChars {
				must(fmt.Errorf("chunk %d exceeds %d characters for %s", idx, maxChunkChars, m.SourceID))
			}
			chunkUUID := deterministicID("exp3-chunk", fmt.Sprintf("%s:%d", m.SourceID, idx))
			cSum := sha256.Sum256([]byte(ch.Content))
			cHash := hex.EncodeToString(cSum[:])
			_, err = pool.Exec(ctx, `
				INSERT INTO document_chunks (
					id, revision_id, chunk_index, title, section, content, content_hash,
					language, parser_version, applicable_models
				) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'exp3-md-v1',$9::jsonb)
			`, chunkUUID, revUUID, idx, m.Title, ch.Section, ch.Content, cHash, m.Language, string(modelsJSON))
			must(err)
		}

		totalChunks += len(chunks)
		fmt.Printf("loaded %-35s chunks=%3d sha256=%s\n", m.SourceID, len(chunks), gotSHA[:12])
	}
	fmt.Printf("TOTAL_REAL_CHUNKS=%d\n", totalChunks)
}

func loadOrFetchDoc(m registryManifest) ([]byte, error) {
	cachePath := filepath.Join("data", "local", "exp3-corpus", m.SourceID+".md")
	if b, err := os.ReadFile(cachePath); err == nil && len(b) > 0 {
		return b, nil
	}
	rawURL := strings.Replace(m.CanonicalURL, "https://github.com/", "https://raw.githubusercontent.com/", 1)
	rawURL = strings.Replace(rawURL, "/blob/", "/", 1)
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "DevicePilot-Eval/1.0")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: status %d", rawURL, resp.StatusCode)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	_ = os.MkdirAll(filepath.Dir(cachePath), 0o755)
	_ = os.WriteFile(cachePath, b, 0o644)
	return b, nil
}

var mdHeadingRe = regexp.MustCompile(`^(#{1,4})\s+(.+?)\s*$`)

func splitMarkdown(text string, maxChars int) []docChunk {
	var sections []docChunk
	curSec := "Overview"
	var curLines []string
	flush := func() {
		body := strings.TrimSpace(strings.Join(curLines, "\n"))
		if len(body) >= 40 {
			sections = append(sections, docChunk{Section: curSec, Content: body})
		}
		curLines = nil
	}
	for _, line := range strings.Split(text, "\n") {
		if m := mdHeadingRe.FindStringSubmatch(line); len(m) == 3 {
			flush()
			curSec = strings.TrimSpace(m[2])
		} else {
			curLines = append(curLines, line)
		}
	}
	flush()

	var chunks []docChunk
	for _, sec := range sections {
		var pending string
		flushChunk := func() {
			if pending != "" {
				chunks = append(chunks, docChunk{Section: sec.Section, Content: pending})
				pending = ""
			}
		}
		add := func(part, separator string) {
			if pending != "" && utf8.RuneCountInString(pending)+len(separator)+utf8.RuneCountInString(part) > maxChars {
				flushChunk()
			}
			if pending != "" {
				pending += separator
			}
			pending += part
		}
		for _, paragraph := range strings.Split(sec.Content, "\n\n") {
			paragraph = strings.TrimSpace(paragraph)
			if paragraph == "" {
				continue
			}
			if utf8.RuneCountInString(paragraph) <= maxChars {
				add(paragraph, "\n\n")
				continue
			}
			flushChunk()
			for _, line := range strings.Split(paragraph, "\n") {
				runes := []rune(line)
				for len(runes) > maxChars {
					end := maxChars
					for i := end; i > maxChars/2; i-- {
						if unicode.IsSpace(runes[i]) {
							end = i
							break
						}
					}
					add(string(runes[:end]), "\n")
					flushChunk()
					runes = runes[end:]
				}
				if len(runes) > 0 {
					add(string(runes), "\n")
				}
			}
		}
		flushChunk()
	}
	return chunks
}

var faultCodeEntry = regexp.MustCompile(`(?m)^  - code: "([^"]+)"`)

// Keep each upstream YAML entry within the excerpt returned for its code.
func splitFaultCodeYAML(body string) []docChunk {
	entries := faultCodeEntry.FindAllStringSubmatchIndex(body, -1)
	chunks := make([]docChunk, 0, len(entries)+1)
	if len(entries) > 0 && entries[0][0] > 0 {
		chunks = append(chunks, splitMarkdown(body[:entries[0][0]], maxChunkChars)...)
	}
	for i, entry := range entries {
		end := len(body)
		if i+1 < len(entries) {
			end = entries[i+1][0]
		}
		chunks = append(chunks, docChunk{Section: body[entry[2]:entry[3]], Content: strings.TrimRight(body[entry[0]:end], "\r\n \t")})
	}
	return chunks
}

func deterministicID(ns, key string) uuid.UUID {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("devicepilot:"+ns+":"+key))
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: %v\n", err)
		os.Exit(1)
	}
}
