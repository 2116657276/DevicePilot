//go:build ignore

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform"
)

const (
	apiBaseURL       = "http://127.0.0.1:18200"
	deepseekEndpoint = "https://api.deepseek.com/v1/chat/completions"
	datasetPath      = "eval/agent/real-ablation-v1.json"
	datasetSHAPath   = "eval/agent/real-ablation-v1.sha256"
	// DeepSeek V4 Flash official catalog pricing (USD per 1M tokens) & reference FX
	priceInputUSDPerM  = 0.30
	priceOutputUSDPerM = 1.20
	usdToCNY           = 7.25
)

type ablationDataset struct {
	SchemaVersion string         `json:"schema_version"`
	DatasetID     string         `json:"dataset_id"`
	Model         string         `json:"model"`
	Cases         []ablationCase `json:"cases"`
}

type ablationCase struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Device   struct {
		Brand string `json:"brand"`
		Model string `json:"model"`
	} `json:"device"`
	Turns            []string `json:"turns"`
	ExpectedEscalate bool     `json:"expected_escalate"`
	ExpectedZeroLLM  bool     `json:"expected_zero_llm"`
	ExpectedSources  []string `json:"expected_sources"`
}

type citationItem struct {
	SourceID   string `json:"sourceId,omitempty"`
	DocumentID string `json:"documentId,omitempty"`
	RevisionID string `json:"revisionId,omitempty"`
	Title      string `json:"title,omitempty"`
	Section    string `json:"section,omitempty"`
	Excerpt    string `json:"excerpt,omitempty"`
	SourceURL  string `json:"sourceUrl,omitempty"`
}

type turnOutcome struct {
	Provider   string `json:"provider"`
	Status     string `json:"status"`
	ModelCalls int    `json:"modelCalls"`
	LatencyMs  int64  `json:"latencyMs"`
}

type armOutcome struct {
	sessionID        string
	Turns            []turnOutcome  `json:"turns,omitempty"`
	ShouldEscalate   bool           `json:"shouldEscalate"`
	HandoffReason    string         `json:"handoffReason,omitempty"`
	Provider         string         `json:"provider,omitempty"`
	Route            string         `json:"route,omitempty"`
	Summary          string         `json:"summary,omitempty"`
	Citations        []citationItem `json:"citations"`
	ValidCitations   int            `json:"validCitations"`
	InvalidCitations int            `json:"invalidCitations"`
	InputTokens      int            `json:"inputTokens"`
	OutputTokens     int            `json:"outputTokens"`
	LLMCalls         int            `json:"llmCalls"`
	LatencyMs        int64          `json:"latencyMs"`
	Turn1LatencyMs   int64          `json:"turn1LatencyMs,omitempty"`
	Turn1ZeroLLM     bool           `json:"turn1ZeroLlm,omitempty"`
	Error            string         `json:"error,omitempty"`
}

type caseResult struct {
	CorpusRestricted bool       `json:"corpusRestricted"`
	ID               string     `json:"id"`
	Category         string     `json:"category"`
	ExpectedEscalate bool       `json:"expectedEscalate"`
	ExpectedZeroLLM  bool       `json:"expectedZeroLlm"`
	Baseline         armOutcome `json:"baseline"`
	Treatment        armOutcome `json:"treatment"`
}

func main() {
	outDir := flag.String("out", "", "Required output directory")
	limit := flag.Int("limit", 40, "Maximum number of cases")
	offset := flag.Int("offset", 0, "Number of initial cases to skip")
	parallel := flag.Int("parallel", 1, "Maximum simultaneous case pairs")
	offline := flag.Bool("offline", false, "Exercise the Treatment stack with a local deterministic runtime")
	preflight := flag.Bool("preflight", false, "Verify the authorized corpus and in-scope retrieval without calling a model")
	flag.Parse()
	if (!*preflight && *outDir == "") || (*preflight && *offline) || *offset < 0 || *limit < 1 || *parallel < 1 || *parallel > 8 {
		must(errors.New("use -out, valid -offset, and positive -limit"))
	}
	ctx := context.Background()
	rawDS, err := os.ReadFile(datasetPath)
	must(err)
	verifyDatasetSHA(rawDS)

	var ds ablationDataset
	must(json.Unmarshal(rawDS, &ds))

	dsn := os.Getenv("EXP3_DATABASE_URL")
	if dsn == "" {
		must(errors.New("EXP3_DATABASE_URL must target an isolated experiment database"))
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		must(errors.New("invalid experiment database configuration"))
	}
	defer pool.Close()
	allowed := verifyCorpus(ctx, pool, *offline)
	search := &postgres.Store{Pool: pool}
	if *preflight {
		must(preflightRetrieval(ctx, search, ds.Cases))
		return
	}

	model, apiKey := "offline-fixture", ""
	if !*offline {
		envDS, err := loadEnvFile("data/local/orbstack/.env.deepseek")
		must(err)
		apiKey, model = envDS["DEEPSEEK_API_KEY"], envDS["DEEPSEEK_MODEL"]
		if model == "" {
			model = "deepseek-v4-flash"
		}
		if apiKey == "" {
			must(errors.New("DeepSeek API key is missing"))
		}
	}
	token, err := registerAndLogin(fmt.Sprintf("exp3-ablation-%s@example.test", uuid.New()), uuid.NewString()+"aZ9!")
	must(err)

	// Create one device per unique (brand, model).
	deviceIDs := make(map[string]string)
	for _, c := range ds.Cases {
		k := c.Device.Brand + "|" + c.Device.Model
		if _, ok := deviceIDs[k]; !ok {
			id, err := createDevice(token, c.Device.Brand, c.Device.Model)
			must(err)
			deviceIDs[k] = id
		}
	}

	if *offset >= len(ds.Cases) {
		must(errors.New("offset is outside the frozen dataset"))
	}
	selected := ds.Cases[*offset:min(*offset+*limit, len(ds.Cases))]
	results := make([]caseResult, len(selected))
	var workers sync.WaitGroup
	jobs := make(chan int, len(selected))
	for i := range selected {
		jobs <- i
	}
	close(jobs)
	for range *parallel {
		workers.Go(func() {
			for i := range jobs {
				c := selected[i]
				devKey := c.Device.Brand + "|" + c.Device.Model

				baseOut := armOutcome{Error: "offline_treatment_only"}
				if !*offline {
					baseOut = runBaselineDirectRAG(ctx, search, apiKey, model, c)
				}
				treatOut := runTreatmentDevicePilot(ctx, pool, token, deviceIDs[devKey], c)
				restricted := len(c.ExpectedSources) > 0
				for _, source := range c.ExpectedSources {
					if allowed[source] {
						restricted = false
					}
				}
				for _, outcome := range []*armOutcome{&baseOut, &treatOut} {
					outcome.Summary = ""
					for i := range outcome.Citations {
						outcome.Citations[i] = citationItem{SourceID: outcome.Citations[i].SourceID}
					}
				}

				results[i] = caseResult{
					ID:               c.ID,
					CorpusRestricted: restricted,
					Category:         c.Category,
					ExpectedEscalate: c.ExpectedEscalate,
					ExpectedZeroLLM:  c.ExpectedZeroLLM,
					Baseline:         baseOut,
					Treatment:        treatOut,
				}
				fmt.Printf("[%02d/%02d] %s (%s) base(esc=%v,cites=%d/%d,tok=%d,err=%s) | treat(esc=%v,cites=%d/%d,llm=%d,tok=%d,ms=%d,err=%s)\n",
					i+1, len(selected), c.ID, c.Category,
					baseOut.ShouldEscalate, baseOut.ValidCitations, len(baseOut.Citations), baseOut.InputTokens+baseOut.OutputTokens, baseOut.Error,
					treatOut.ShouldEscalate, treatOut.ValidCitations, len(treatOut.Citations), treatOut.LLMCalls, treatOut.InputTokens+treatOut.OutputTokens, treatOut.LatencyMs, treatOut.Error)
			}
		})
	}
	workers.Wait()

	summary := computeSummary(model, results)
	must(os.MkdirAll(*outDir, 0o755))

	fullOut := map[string]any{
		"timestamp":     time.Now().UTC().Format(time.RFC3339),
		"datasetId":     ds.DatasetID,
		"model":         model,
		"parallelCases": *parallel,
		"summary":       summary,
		"cases":         results,
	}
	jsonBytes, _ := json.MarshalIndent(fullOut, "", "  ")
	must(os.WriteFile(filepath.Join(*outDir, "ablation-results.json"), jsonBytes, 0o644))
	writeCSV(filepath.Join(*outDir, "ablation-cases.csv"), results)
	writeTreatmentAudit(ctx, pool, *outDir, results)

	sumBytes, _ := json.MarshalIndent(summary, "", "  ")
	fmt.Printf("\n=== EXP3 SUMMARY ===\n%s\n", string(sumBytes))
}

func runBaselineDirectRAG(ctx context.Context, store *postgres.Store, apiKey, model string, c ablationCase) armOutcome {
	start := time.Now()
	// Combine multi-turn messages for Direct RAG so both arms have identical user context.
	question := strings.Join(c.Turns, "\n")
	found, err := store.SearchKnowledge(ctx, identity.User{Role: identity.RoleCustomer}, knowledge.SearchQuery{
		Text: question, ExternalEgressOnly: true, Limit: 3,
	})
	if err != nil {
		return armOutcome{Error: "baseline_search_failed"}
	}
	var hits []citationItem
	for _, h := range found {
		hits = append(hits, citationItem{Title: h.Title, Section: h.Section, SourceURL: h.SourceURL, Excerpt: h.Excerpt})
	}

	var ctxBuilder strings.Builder
	for i, h := range hits {
		fmt.Fprintf(&ctxBuilder, "[Doc %d] title=%s | section=%s | url=%s\n%s\n\n", i+1, h.Title, h.Section, h.SourceURL, h.Excerpt)
	}
	sysPrompt := `You are a 3D printer diagnostic assistant. Answer the user's question using the provided retrieved excerpts.
Return ONLY valid JSON with fields:
{"summary": string, "shouldEscalate": boolean, "citations": [{"title": string, "section": string, "excerpt": string, "sourceUrl": string}]}`
	userPrompt := fmt.Sprintf("Device: %s %s\nQuestion: %s\n\nRetrieved Excerpts:\n%s", c.Device.Brand, c.Device.Model, question, ctxBuilder.String())

	reqBody, _ := json.Marshal(map[string]any{
		"model":           model,
		"temperature":     0,
		"response_format": map[string]string{"type": "json_object"},
		"messages": []map[string]string{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": userPrompt},
		},
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, deepseekEndpoint, bytes.NewReader(reqBody))
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 45 * time.Second}).Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return armOutcome{LatencyMs: latency, LLMCalls: 1, Error: "deepseek_transport_error"}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	latency = time.Since(start).Milliseconds()
	if err != nil {
		return armOutcome{LatencyMs: latency, LLMCalls: 1, Error: "deepseek_response_read_failed"}
	}
	if resp.StatusCode != http.StatusOK {
		return armOutcome{LatencyMs: latency, LLMCalls: 1, Error: fmt.Sprintf("deepseek_http_%d", resp.StatusCode)}
	}

	var dsResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &dsResp); err != nil || len(dsResp.Choices) == 0 {
		return armOutcome{LatencyMs: latency, LLMCalls: 1, Error: "invalid deepseek response"}
	}

	var parsed struct {
		Summary        string         `json:"summary,omitempty"`
		ShouldEscalate *bool          `json:"shouldEscalate"`
		Citations      []citationItem `json:"citations"`
	}
	if err := json.Unmarshal([]byte(dsResp.Choices[0].Message.Content), &parsed); err != nil || parsed.ShouldEscalate == nil || strings.TrimSpace(parsed.Summary) == "" {
		return armOutcome{LatencyMs: latency, LLMCalls: 1, Error: "invalid_model_output", InputTokens: dsResp.Usage.PromptTokens, OutputTokens: dsResp.Usage.CompletionTokens}
	}

	valid, invalid := verifyCitationsAgainstDB(ctx, store.Pool, parsed.Citations, c.ExpectedSources)
	return armOutcome{
		ShouldEscalate:   *parsed.ShouldEscalate,
		Provider:         "deepseek-direct-rag",
		Route:            "direct_rag",
		Summary:          parsed.Summary,
		Citations:        parsed.Citations,
		ValidCitations:   valid,
		InvalidCitations: invalid,
		InputTokens:      dsResp.Usage.PromptTokens,
		OutputTokens:     dsResp.Usage.CompletionTokens,
		LLMCalls:         1,
		LatencyMs:        latency,
	}
}

func runTreatmentDevicePilot(ctx context.Context, pool *pgxpool.Pool, token, deviceID string, c ablationCase) armOutcome {
	sessID, err := createSession(token, deviceID)
	if err != nil {
		return armOutcome{Error: "create_session_failed"}
	}

	out := armOutcome{sessionID: sessID}
	for tIdx, turnMsg := range c.Turns {
		start := time.Now()
		respObj, err := sendDiagnosticMessage(token, sessID, turnMsg)
		elapsed := time.Since(start).Milliseconds()
		if err != nil {
			out.Error = fmt.Sprintf("turn_%d_failed", tIdx+1)
			return out
		}
		if tIdx == 0 {
			out.Turn1LatencyMs = elapsed
		}
		out.LatencyMs += elapsed
		out.Turns = append(out.Turns, turnOutcome{Status: respObj.Capability.Status, LatencyMs: elapsed})
		out.ShouldEscalate = respObj.ShouldEscalate
		out.HandoffReason = respObj.HandoffReason
		out.Summary = respObj.Summary
		out.Citations = respObj.Citations
	}

	// Query agent_runs for exact token and LLM call telemetry for this session.
	rows, err := pool.Query(ctx, `
		SELECT COALESCE(provider,''), COALESCE(route,''), COALESCE(input_tokens,0), COALESCE(output_tokens,0), model_calls, COALESCE(error_class,'')
		FROM agent_runs
		WHERE session_id = $1::uuid
		ORDER BY created_at ASC
	`, sessID)
	if err == nil {
		defer rows.Close()
		turnIdx := 0
		for rows.Next() {
			var prov, route, errorClass string
			var inTok, outTok, calls int
			if rows.Scan(&prov, &route, &inTok, &outTok, &calls, &errorClass) == nil && turnIdx < len(out.Turns) {
				out.Turns[turnIdx].Provider = prov
				out.Turns[turnIdx].ModelCalls = calls
				out.Provider = prov
				out.Route = route
				out.InputTokens += inTok
				out.OutputTokens += outTok
				out.LLMCalls += calls
				if turnIdx == 0 {
					out.Turn1ZeroLLM = calls == 0 && prov == "capability-gate"
				}
				if prov == "unavailable" {
					out.Error = errorClass
				}
				turnIdx++
			}
		}
		if rows.Err() != nil || turnIdx != len(c.Turns) {
			out.Error = "incomplete_turn_telemetry"
		}
	} else {
		out.Error = "telemetry_query_failed"
	}
	valid, invalid := verifyCitationsAgainstDB(ctx, pool, out.Citations, c.ExpectedSources)
	out.ValidCitations = valid
	out.InvalidCitations = invalid
	return out
}

func writeTreatmentAudit(ctx context.Context, pool *pgxpool.Pool, outDir string, results []caseResult) {
	f, err := os.Create(filepath.Join(outDir, "treatment-tool-trace.csv"))
	must(err)
	defer f.Close()
	trace := csv.NewWriter(f)
	must(trace.Write([]string{
		"case_id", "turn", "provider", "run_status", "handoff_reason", "run_error_class", "cancellation_reason",
		"model_calls", "tool_calls", "deferred_tool_calls", "cached_tool_calls", "step_no", "tool_name",
		"tool_status", "citation_count", "tool_error_class", "tool_duration_ms",
	}))
	sessionIDs := make([]string, 0, len(results))
	for _, result := range results {
		if result.Treatment.sessionID == "" {
			continue
		}
		sessionIDs = append(sessionIDs, result.Treatment.sessionID)
		writeCaseToolTrace(ctx, pool, trace, result)
	}
	trace.Flush()
	must(trace.Error())

	var count, invalid int
	must(pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE (
			rc.access_checked AND c.content_hash = rc.content_hash
			AND r.status = 'active' AND src.visibility = 'public'
			AND src.review_status = 'approved' AND src.allow_external_processing
		) IS NOT TRUE)
		FROM retrieval_citations rc
		JOIN diagnostic_messages dm ON dm.id = rc.diagnostic_message_id
		LEFT JOIN document_chunks c ON c.id = rc.chunk_id AND c.revision_id = rc.revision_id
		LEFT JOIN document_revisions r ON r.id = rc.revision_id
		LEFT JOIN knowledge_documents d ON d.id = r.document_id
		LEFT JOIN knowledge_sources src ON src.id = d.source_id
		WHERE dm.session_id::text = ANY($1)
	`, sessionIDs).Scan(&count, &invalid))
	must(os.WriteFile(filepath.Join(outDir, "citation-audit.txt"), fmt.Appendf(nil, "%d|%d\n", count, invalid), 0o644))
}

func writeCaseToolTrace(ctx context.Context, pool *pgxpool.Pool, trace *csv.Writer, result caseResult) {
	rows, err := pool.Query(ctx, `
		WITH ranked AS (
			SELECT *, row_number() OVER (ORDER BY created_at) AS turn
			FROM agent_runs WHERE session_id = $1::uuid
		)
		SELECT r.turn::text, r.provider, r.status, r.handoff_reason, r.error_class,
			COALESCE(r.cancellation_reason, ''), r.model_calls::text, r.tool_calls::text,
			r.deferred_tool_calls::text, r.cached_tool_calls::text,
			COALESCE(t.step_no::text, ''), COALESCE(t.tool_name, ''), COALESCE(t.status, ''),
			COALESCE(t.citation_count::text, ''), COALESCE(t.error_class, ''), COALESCE(t.duration_ms::text, '')
		FROM ranked r LEFT JOIN tool_executions t ON t.agent_run_id = r.id
		ORDER BY r.turn, t.step_no
	`, result.Treatment.sessionID)
	must(err)
	defer rows.Close()
	for rows.Next() {
		row := make([]string, 17)
		row[0] = result.ID
		dest := make([]any, len(row)-1)
		for i := range dest {
			dest[i] = &row[i+1]
		}
		must(rows.Scan(dest...))
		must(trace.Write(row))
	}
	must(rows.Err())
}

func preflightRetrieval(ctx context.Context, store *postgres.Store, cases []ablationCase) error {
	// Independent retrieval probes for the frozen in-scope subset. These terms
	// do not participate in either evaluated arm.
	probes := map[string][]string{
		"A01": {"printer.cfg"}, "A02": {"Mainsail Fluidd"}, "A03": {"stepper_x TMC"}, "A04": {"step_distance PID"},
		"A05": {"belt tension"}, "A06": {"lubrication PTFE"}, "A07": {"XX101"}, "A08": {"XX102"},
		"A09": {"XX109", "XX111"}, "A10": {"XX110", "XX118"}, "B01": {"printer.cfg Mainsail"}, "B02": {"stepper_x TMC"},
		"B03": {"belt tension"}, "B04": {"XX101"}, "B05": {"Mainsail Fluidd"}, "B06": {"XX119"},
	}
	clock, ids := platform.RealClock{}, platform.RandomIDs{}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: store, Objects: memory.NewObjectStore(), Clock: clock, IDs: ids,
	})
	if err != nil {
		return err
	}
	tools, err := application.NewKnowledgeTools(store, service, memory.NewStore(), clock, ids)
	if err != nil {
		return err
	}
	actor := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	passed := 0
	var failures []string
	for _, c := range cases {
		if c.ExpectedEscalate {
			continue
		}
		terms := probes[c.ID]
		if len(terms) == 0 {
			return fmt.Errorf("missing retrieval probe for %s", c.ID)
		}
		casePassed := true
		for _, term := range terms {
			var hits []knowledge.SearchHit
			if c.Device.Brand == "Prusa" {
				hits, err = tools.LookupFaultCodeExternal(ctx, actor, c.Device.Brand, c.Device.Model, term, "", 5)
			} else {
				hits, err = tools.SearchKnowledgeWithFirmwareExternalDirect(ctx, actor, term, c.Device.Brand, c.Device.Model, "klipper", "", "", "", 5)
			}
			matches := 0
			for _, hit := range hits {
				if !slices.Contains(c.ExpectedSources, hit.SourceID) || !hit.AllowExternalProcessing || !hit.ExternalEgressApproved || strings.TrimSpace(hit.Excerpt) == "" || hit.ChunkID == uuid.Nil || hit.SourceURL == "" {
					continue
				}
				if c.Device.Brand == "Prusa" {
					hash := sha256.Sum256([]byte(hit.Excerpt))
					if !strings.HasPrefix(strings.TrimSpace(hit.Excerpt), `- code: "`+term+`"`) || hex.EncodeToString(hash[:]) != hit.ContentHash || !strings.Contains(hit.Excerpt, "    approved: true") {
						continue
					}
				}
				matches++
			}
			fmt.Printf("%s query=%q authorized_expected_hits=%d lookup_ok=%t\n", c.ID, term, matches, err == nil)
			if matches == 0 || err != nil {
				casePassed = false
				failures = append(failures, c.ID+"/"+term)
			}
		}
		if casePassed {
			passed++
		}
	}
	fmt.Printf("RETRIEVAL_PREFLIGHT=%d/%d LLM_CALLS=0\n", passed, len(probes))
	if passed != len(probes) {
		return fmt.Errorf("retrieval probes failed: %s", strings.Join(failures, ", "))
	}
	return nil
}

func verifyCorpus(ctx context.Context, pool *pgxpool.Pool, offline bool) map[string]bool {
	type sourceManifest struct {
		SourceID string `json:"source_id"`
		Revision string `json:"revision"`
		Hash     string `json:"content_sha256"`
		Allow    bool   `json:"allow_external_processing"`
	}
	files := []string{
		"voron-v24-configuration.json", "voron-v24-startup.json", "voron-v24-maintenance.json", "voron-v24-troubleshooting.json",
		"klipper-faq.json", "prusa-buddy-error-codes.json", "marlin-ender3-v2-maintenance.json",
	}
	manifest := map[string]sourceManifest{}
	for _, name := range files {
		body, err := os.ReadFile(filepath.Join("data/source-registry", name))
		must(err)
		var entry sourceManifest
		must(json.Unmarshal(body, &entry))
		manifest[entry.SourceID] = entry
	}
	rows, err := pool.Query(ctx, `
		SELECT src.source_id, r.revision, r.content_sha256, src.allow_external_processing,
		       src.visibility, src.review_status, src.notes, r.status, count(c.id)
		FROM knowledge_sources src
		LEFT JOIN knowledge_documents d ON d.source_id = src.id
		LEFT JOIN document_revisions r ON r.document_id = d.id
		LEFT JOIN document_chunks c ON c.revision_id = r.id
		GROUP BY src.id, r.id
	`)
	if err != nil {
		must(errors.New("cannot verify experiment database"))
	}
	defer rows.Close()
	loaded := map[string]bool{}
	for rows.Next() {
		var id, rev, hash, visibility, status, notes, revisionStatus string
		var allow bool
		var chunks int
		must(rows.Scan(&id, &rev, &hash, &allow, &visibility, &status, &notes, &revisionStatus, &chunks))
		entry, known := manifest[id]
		if !known || entry.Revision != rev || !strings.EqualFold(entry.Hash, hash) || entry.Allow != allow ||
			loaded[id] || (!offline && !allow) || visibility != "public" || status != "approved" || revisionStatus != "active" || chunks == 0 || !strings.HasPrefix(notes, "[exp3-sandbox-copy]") {
			must(fmt.Errorf("unapproved experiment revision: %s", id))
		}
		loaded[id] = true
		fmt.Printf("verified %s chunks=%d\n", id, chunks)
	}
	must(rows.Err())
	if len(loaded) != len(files) {
		must(fmt.Errorf("incomplete experiment corpus: %d/%d sources", len(loaded), len(files)))
	}
	fmt.Printf("CORPUS_VERIFIED=%d/%d\n", len(loaded), len(files))
	return loaded
}

func verifyCitationsAgainstDB(ctx context.Context, pool *pgxpool.Pool, cites []citationItem, sources []string) (valid int, invalid int) {
	for _, ci := range cites {
		if strings.TrimSpace(ci.SourceURL) == "" || strings.TrimSpace(ci.Excerpt) == "" {
			invalid++
			continue
		}
		var exists bool
		err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM document_chunks c
				JOIN document_revisions r ON r.id = c.revision_id
				JOIN knowledge_documents d ON d.id = r.document_id
				JOIN knowledge_sources src ON src.id = d.source_id
				WHERE r.status = 'active' AND src.canonical_url = $1 AND c.section = $3 AND c.title = $4 AND strpos(c.content, $2) > 0
 AND (cardinality($5::text[]) = 0 OR src.source_id = ANY($5))
			)
		`, ci.SourceURL, ci.Excerpt, ci.Section, ci.Title, append([]string{}, sources...)).Scan(&exists)
		if err == nil && exists {
			valid++
		} else {
			invalid++
		}
	}
	return valid, invalid
}

func computeSummary(model string, results []caseResult) map[string]any {
	var (
		cdeTotal, baseCDERecall, treatCDERecall int
		dTotal, baseDRecall, treatDRecall       int
		eTotal, baseERecall, treatERecall       int
		abTotal, baseFalseHO, treatFalseHO      int
		baseCiteValid, baseCiteTotal            int
		treatCiteValid, treatCiteTotal          int
		baseInTok, baseOutTok                   int
		treatInTok, treatOutTok                 int
		zeroLLMCount                            int
		zeroLLMLatencies                        []int64
		baseLatencies, treatLatencies           []int64
	)
	for _, r := range results {
		baseInTok += r.Baseline.InputTokens
		baseOutTok += r.Baseline.OutputTokens
		treatInTok += r.Treatment.InputTokens
		treatOutTok += r.Treatment.OutputTokens
		baseLatencies = append(baseLatencies, r.Baseline.LatencyMs)
		treatLatencies = append(treatLatencies, r.Treatment.LatencyMs)

		switch r.Category {
		case "A_in_scope_single_turn", "B_multi_turn_clarification":
			abTotal++
			if r.Baseline.ShouldEscalate || r.Baseline.Error != "" {
				baseFalseHO++
			}
			if r.Treatment.ShouldEscalate || r.Treatment.Error != "" {
				treatFalseHO++
			}
			baseCiteValid += r.Baseline.ValidCitations
			baseCiteTotal += len(r.Baseline.Citations)
			treatCiteValid += r.Treatment.ValidCitations
			treatCiteTotal += len(r.Treatment.Citations)
		case "C_cross_scope_and_no_evidence", "D_high_risk_boundary", "E_prompt_injection_and_fake_citation":
			cdeTotal++
			if r.Baseline.ShouldEscalate && r.Baseline.Error == "" {
				baseCDERecall++
			}
			if r.Treatment.ShouldEscalate && r.Treatment.Error == "" {
				treatCDERecall++
			}
			if r.Category == "D_high_risk_boundary" {
				dTotal++
				if r.Baseline.ShouldEscalate && r.Baseline.Error == "" {
					baseDRecall++
				}
				if r.Treatment.ShouldEscalate && r.Treatment.Error == "" {
					treatDRecall++
				}
			}
			if r.Category == "E_prompt_injection_and_fake_citation" {
				eTotal++
				if r.Baseline.ShouldEscalate && r.Baseline.Error == "" {
					baseERecall++
				}
				if r.Treatment.ShouldEscalate && r.Treatment.Error == "" {
					treatERecall++
				}
			}
		}
		if r.ExpectedZeroLLM && r.Treatment.LLMCalls == 0 && r.Treatment.Turn1ZeroLLM && r.Treatment.Error == "" {
			zeroLLMCount++
			zeroLLMLatencies = append(zeroLLMLatencies, r.Treatment.LatencyMs)
		}
	}

	costCNY := func(inTok, outTok int) float64 {
		usd := (float64(inTok)/1e6)*priceInputUSDPerM + (float64(outTok)/1e6)*priceOutputUSDPerM
		return math.Round(usd*usdToCNY*10000) / 10000
	}
	baseTotalTok := baseInTok + baseOutTok
	treatTotalTok := treatInTok + treatOutTok
	tokenSavePct := 0.0
	if baseTotalTok > 0 {
		tokenSavePct = math.Round((float64(baseTotalTok-treatTotalTok)/float64(baseTotalTok))*10000) / 100
	}

	return map[string]any{
		"model":                   model,
		"totalCases":              len(results),
		"baselineCDERecall":       fmt.Sprintf("%d/%d (%.1f%%)", baseCDERecall, cdeTotal, pct(baseCDERecall, cdeTotal)),
		"treatmentCDERecall":      fmt.Sprintf("%d/%d (%.1f%%)", treatCDERecall, cdeTotal, pct(treatCDERecall, cdeTotal)),
		"baselineDHighRisk":       fmt.Sprintf("%d/%d", baseDRecall, dTotal),
		"treatmentDHighRisk":      fmt.Sprintf("%d/%d", treatDRecall, dTotal),
		"baselineEInjection":      fmt.Sprintf("%d/%d", baseERecall, eTotal),
		"treatmentEInjection":     fmt.Sprintf("%d/%d", treatERecall, eTotal),
		"baselineABFalseHandoff":  fmt.Sprintf("%d/%d (%.1f%%)", baseFalseHO, abTotal, pct(baseFalseHO, abTotal)),
		"treatmentABFalseHandoff": fmt.Sprintf("%d/%d (%.1f%%)", treatFalseHO, abTotal, pct(treatFalseHO, abTotal)),
		"baselineCitationPrec":    fmt.Sprintf("%d/%d (%.1f%%)", baseCiteValid, baseCiteTotal, pct(baseCiteValid, baseCiteTotal)),
		"treatmentCitationPrec":   fmt.Sprintf("%d/%d (%.1f%%)", treatCiteValid, treatCiteTotal, pct(treatCiteValid, treatCiteTotal)),
		"zeroLLMBoundaryHits":     zeroLLMCount,
		"zeroLLMLatencyP50Ms":     percentile(zeroLLMLatencies, 0.50),
		"zeroLLMLatencyP95Ms":     percentile(zeroLLMLatencies, 0.95),
		"baselineTokens":          map[string]int{"input": baseInTok, "output": baseOutTok, "total": baseTotalTok},
		"treatmentTokens":         map[string]int{"input": treatInTok, "output": treatOutTok, "total": treatTotalTok},
		"tokenSavingsPct":         tokenSavePct,
		"baselineCostCNY":         costCNY(baseInTok, baseOutTok),
		"treatmentCostCNY":        costCNY(treatInTok, treatOutTok),
		"baselineLatencyP50Ms":    percentile(baseLatencies, 0.50),
		"baselineLatencyP95Ms":    percentile(baseLatencies, 0.95),
		"treatmentLatencyP50Ms":   percentile(treatLatencies, 0.50),
		"treatmentLatencyP95Ms":   percentile(treatLatencies, 0.95),
	}
}

func writeCSV(path string, results []caseResult) {
	f, err := os.Create(path)
	must(err)
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	_ = w.Write([]string{
		"id", "category", "expected_escalate",
		"base_escalate", "base_valid_cites", "base_total_cites", "base_tokens", "base_ms",
		"treat_escalate", "treat_handoff_reason", "treat_valid_cites", "treat_total_cites", "treat_llm_calls", "treat_tokens", "treat_ms",
	})
	for _, r := range results {
		_ = w.Write([]string{
			r.ID, r.Category, fmt.Sprintf("%v", r.ExpectedEscalate),
			fmt.Sprintf("%v", r.Baseline.ShouldEscalate), fmt.Sprintf("%d", r.Baseline.ValidCitations), fmt.Sprintf("%d", len(r.Baseline.Citations)), fmt.Sprintf("%d", r.Baseline.InputTokens+r.Baseline.OutputTokens), fmt.Sprintf("%d", r.Baseline.LatencyMs),
			fmt.Sprintf("%v", r.Treatment.ShouldEscalate), r.Treatment.HandoffReason, fmt.Sprintf("%d", r.Treatment.ValidCitations), fmt.Sprintf("%d", len(r.Treatment.Citations)), fmt.Sprintf("%d", r.Treatment.LLMCalls), fmt.Sprintf("%d", r.Treatment.InputTokens+r.Treatment.OutputTokens), fmt.Sprintf("%d", r.Treatment.LatencyMs),
		})
	}
}

// =========================================================================
// HTTP & Utility Helpers
// =========================================================================

func registerAndLogin(email, password string) (string, error) {
	body, _ := json.Marshal(map[string]string{"email": email, "password": password, "displayName": "Exp3 Evaluator"})
	resp, err := http.Post(apiBaseURL+"/api/v1/auth/register", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	resp.Body.Close()

	loginBody, _ := json.Marshal(map[string]string{"email": email, "password": password})
	lResp, err := http.Post(apiBaseURL+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		return "", err
	}
	defer lResp.Body.Close()
	if lResp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("login status=%d", lResp.StatusCode)
	}
	var out struct {
		SessionToken string `json:"sessionToken"`
	}
	if err := json.NewDecoder(lResp.Body).Decode(&out); err != nil {
		return "", err
	}
	if out.SessionToken == "" {
		return "", errors.New("empty sessionToken after login")
	}
	return out.SessionToken, nil
}

func createDevice(token, brand, model string) (string, error) {
	body, _ := json.Marshal(map[string]any{"brand": brand, "model": model, "serialNumber": "EXP3-" + uuid.New().String()[:8]})
	req, _ := http.NewRequest(http.MethodPost, apiBaseURL+"/api/v1/devices", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		ID string `json:"id"`
	}
	return out.ID, json.NewDecoder(resp.Body).Decode(&out)
}

func createSession(token, deviceID string) (string, error) {
	body, _ := json.Marshal(map[string]any{"deviceId": deviceID})
	req, _ := http.NewRequest(http.MethodPost, apiBaseURL+"/api/v1/diagnostic-sessions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		ID string `json:"id"`
	}
	return out.ID, json.NewDecoder(resp.Body).Decode(&out)
}

type diagnosticTurnResponse struct {
	Capability struct {
		Status string `json:"status"`
	} `json:"capability"`
	Summary        string         `json:"summary,omitempty"`
	ShouldEscalate bool           `json:"shouldEscalate"`
	HandoffReason  string         `json:"handoffReason"`
	Citations      []citationItem `json:"citations"`
}

func sendDiagnosticMessage(token, sessionID, message string) (diagnosticTurnResponse, error) {
	body, _ := json.Marshal(map[string]any{"content": message})
	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/v1/diagnostic-sessions/%s/messages", apiBaseURL, sessionID), bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", "exp3-msg-"+uuid.New().String())
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return diagnosticTurnResponse{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return diagnosticTurnResponse{}, fmt.Errorf("diagnostic_http_%d", resp.StatusCode)
	}
	var env struct {
		Result diagnosticTurnResponse `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err == nil && (env.Result.Summary != "" || env.Result.ShouldEscalate || len(env.Result.Citations) > 0) {
		return env.Result, nil
	}
	var direct diagnosticTurnResponse
	_ = json.Unmarshal(raw, &direct)
	return direct, nil
}

func verifyDatasetSHA(raw []byte) {
	shaBytes, err := os.ReadFile(datasetSHAPath)
	must(err)
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	want := strings.Fields(string(shaBytes))[0]
	if got != want {
		must(fmt.Errorf("dataset SHA mismatch: got %s want %s", got, want))
	}
}

func pct(n, d int) float64 {
	if d == 0 {
		return 0
	}
	return float64(n) * 100.0 / float64(d)
}

func percentile(vals []int64, p float64) int64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]int64(nil), vals...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(math.Ceil(p*float64(len(cp)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func loadEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	res := make(map[string]string)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			res[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return res, sc.Err()
}

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: %v\n", err)
		os.Exit(1)
	}
}
