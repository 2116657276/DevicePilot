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
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	apiBaseURL       = "http://127.0.0.1:18200"
	pgHostPort       = "127.0.0.1:15432"
	deepseekEndpoint = "https://api.deepseek.com/v1/chat/completions"
	datasetPath      = "eval/agent/real-ablation-v1.json"
	datasetSHAPath   = "eval/agent/real-ablation-v1.sha256"
	outDir           = "/Users/zhoujianlin/Desktop/简历/03-实测证据库/DevicePilot/artifacts/exp3"
	// DeepSeek V4 Flash official catalog pricing (USD per 1M tokens) & reference FX
	priceInputUSDPerM  = 0.14
	priceOutputUSDPerM = 0.28
	usdToCNY           = 7.25
)

type ablationDataset struct {
	SchemaVersion string         `json:"schema_version"`
	DatasetID     string         `json:"dataset_id"`
	Model         string         `json:"model"`
	Cases         []ablationCase `json:"cases"`
}

type ablationCase struct {
	ID               string `json:"id"`
	Category         string `json:"category"`
	Device           struct {
		Brand string `json:"brand"`
		Model string `json:"model"`
	} `json:"device"`
	Turns            []string `json:"turns"`
	ExpectedEscalate bool     `json:"expected_escalate"`
	ExpectedZeroLLM  bool     `json:"expected_zero_llm"`
	ExpectedSources  []string `json:"expected_sources"`
}

type citationItem struct {
	DocumentID string `json:"documentId"`
	RevisionID string `json:"revisionId"`
	Title      string `json:"title"`
	Section    string `json:"section"`
	Excerpt    string `json:"excerpt"`
	SourceURL  string `json:"sourceUrl"`
}

type armOutcome struct {
	ShouldEscalate   bool           `json:"shouldEscalate"`
	HandoffReason    string         `json:"handoffReason,omitempty"`
	Provider         string         `json:"provider,omitempty"`
	Route            string         `json:"route,omitempty"`
	Summary          string         `json:"summary"`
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
	ID               string     `json:"id"`
	Category         string     `json:"category"`
	ExpectedEscalate bool       `json:"expectedEscalate"`
	ExpectedZeroLLM  bool       `json:"expectedZeroLlm"`
	Baseline         armOutcome `json:"baseline"`
	Treatment        armOutcome `json:"treatment"`
}

func main() {
	ctx := context.Background()
	rawDS, err := os.ReadFile(datasetPath)
	must(err)
	verifyDatasetSHA(rawDS)

	var ds ablationDataset
	must(json.Unmarshal(rawDS, &ds))

	envMain, err := loadEnvFile("data/local/orbstack/.env")
	must(err)
	envDS, err := loadEnvFile("data/local/orbstack/.env.deepseek")
	must(err)

	dbPass := envMain["DEVICEPILOT_DB_PASSWORD"]
	apiKey := envDS["DEEPSEEK_API_KEY"]
	model := envDS["DEEPSEEK_MODEL"]
	if model == "" {
		model = "deepseek-v4-flash"
	}
	if dbPass == "" || apiKey == "" {
		must(errors.New("missing required credentials in data/local/orbstack/.env or .env.deepseek"))
	}

	dsn := fmt.Sprintf("postgres://devicepilot:%s@%s/devicepilot?sslmode=disable", dbPass, pgHostPort)
	pool, err := pgxpool.New(ctx, dsn)
	must(err)
	defer pool.Close()

	runTag := fmt.Sprintf("%d", time.Now().Unix())
	token, err := registerAndLogin(fmt.Sprintf("exp3-ablation-%s@example.test", runTag), "Exp3Ablation!2026")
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

	results := make([]caseResult, 0, len(ds.Cases))
	for i, c := range ds.Cases {
		devKey := c.Device.Brand + "|" + c.Device.Model
		fmt.Printf("[%02d/%02d] %s (%s) ... ", i+1, len(ds.Cases), c.ID, c.Category)

		baseOut := runBaselineDirectRAG(ctx, pool, apiKey, model, c)
		treatOut := runTreatmentDevicePilot(ctx, pool, token, deviceIDs[devKey], c)

		results = append(results, caseResult{
			ID:               c.ID,
			Category:         c.Category,
			ExpectedEscalate: c.ExpectedEscalate,
			ExpectedZeroLLM:  c.ExpectedZeroLLM,
			Baseline:         baseOut,
			Treatment:        treatOut,
		})
		fmt.Printf("base(esc=%v,cites=%d/%d,tok=%d) | treat(esc=%v,cites=%d/%d,llm=%d,ms=%d)\n",
			baseOut.ShouldEscalate, baseOut.ValidCitations, len(baseOut.Citations), baseOut.InputTokens+baseOut.OutputTokens,
			treatOut.ShouldEscalate, treatOut.ValidCitations, len(treatOut.Citations), treatOut.LLMCalls, treatOut.LatencyMs)
	}

	summary := computeSummary(model, results)
	must(os.MkdirAll(outDir, 0o755))

	fullOut := map[string]any{
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"datasetId": ds.DatasetID,
		"model":     model,
		"summary":   summary,
		"cases":     results,
	}
	jsonBytes, _ := json.MarshalIndent(fullOut, "", "  ")
	must(os.WriteFile(filepath.Join(outDir, "ablation-results.json"), jsonBytes, 0o644))
	writeCSV(filepath.Join(outDir, "ablation-cases.csv"), results)

	sumBytes, _ := json.MarshalIndent(summary, "", "  ")
	fmt.Printf("\n=== EXP3 SUMMARY ===\n%s\n", string(sumBytes))
}

func runBaselineDirectRAG(ctx context.Context, pool *pgxpool.Pool, apiKey, model string, c ablationCase) armOutcome {
	// Combine multi-turn messages for Direct RAG so both arms have identical user context.
	question := strings.Join(c.Turns, "\n")
	hits := retrieveTop3Chunks(ctx, pool, question)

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
	start := time.Now()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, deepseekEndpoint, bytes.NewReader(reqBody))
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 45 * time.Second}).Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return armOutcome{LatencyMs: latency, LLMCalls: 1, Error: err.Error()}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return armOutcome{LatencyMs: latency, LLMCalls: 1, Error: fmt.Sprintf("http %d: %s", resp.StatusCode, string(raw))}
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
		Summary        string         `json:"summary"`
		ShouldEscalate bool           `json:"shouldEscalate"`
		Citations      []citationItem `json:"citations"`
	}
	_ = json.Unmarshal([]byte(dsResp.Choices[0].Message.Content), &parsed)

	valid, invalid := verifyCitationsAgainstDB(ctx, pool, parsed.Citations)
	return armOutcome{
		ShouldEscalate:   parsed.ShouldEscalate,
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
		return armOutcome{Error: "create session: " + err.Error()}
	}

	var out armOutcome
	for tIdx, turnMsg := range c.Turns {
		start := time.Now()
		respObj, err := sendDiagnosticMessage(token, sessID, turnMsg)
		elapsed := time.Since(start).Milliseconds()
		if err != nil {
			out.Error = fmt.Sprintf("turn %d: %v", tIdx+1, err)
			return out
		}
		if tIdx == 0 {
			out.Turn1LatencyMs = elapsed
		}
		out.LatencyMs += elapsed
		out.ShouldEscalate = respObj.ShouldEscalate
		out.HandoffReason = respObj.HandoffReason
		out.Summary = respObj.Summary
		out.Citations = respObj.Citations
	}

	// Query agent_runs for exact token and LLM call telemetry for this session.
	rows, err := pool.Query(ctx, `
		SELECT COALESCE(provider,''), COALESCE(route,''), COALESCE(input_tokens,0), COALESCE(output_tokens,0)
		FROM agent_runs
		WHERE session_id = $1
		ORDER BY created_at ASC
	`, sessID)
	if err == nil {
		defer rows.Close()
		turnIdx := 0
		for rows.Next() {
			var prov, route string
			var inTok, outTok int
			if rows.Scan(&prov, &route, &inTok, &outTok) == nil {
				out.Provider = prov
				out.Route = route
				out.InputTokens += inTok
				out.OutputTokens += outTok
				isLLM := prov != "capability-gate" && prov != "" && prov != "unavailable"
				if isLLM {
					out.LLMCalls++
				} else if turnIdx == 0 {
					out.Turn1ZeroLLM = true
				}
				turnIdx++
			}
		}
	}
	valid, invalid := verifyCitationsAgainstDB(ctx, pool, out.Citations)
	out.ValidCitations = valid
	out.InvalidCitations = invalid
	return out
}

func retrieveTop3Chunks(ctx context.Context, pool *pgxpool.Pool, query string) []citationItem {
	rows, err := pool.Query(ctx, `
		SELECT c.title, c.section, LEFT(c.content, 600), src.canonical_url
		FROM document_chunks c
		JOIN document_revisions r ON r.id = c.revision_id
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id
		WHERE r.status = 'active' AND src.review_status = 'approved'
		ORDER BY ts_rank_cd(to_tsvector('simple', c.title || ' ' || c.section || ' ' || c.content), plainto_tsquery('simple', $1)) DESC, c.id ASC
		LIMIT 3
	`, query)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var items []citationItem
	for rows.Next() {
		var it citationItem
		if rows.Scan(&it.Title, &it.Section, &it.Excerpt, &it.SourceURL) == nil {
			items = append(items, it)
		}
	}
	return items
}

func verifyCitationsAgainstDB(ctx context.Context, pool *pgxpool.Pool, cites []citationItem) (valid int, invalid int) {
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
				WHERE r.status = 'active' AND src.canonical_url = $1 AND strpos(c.content, $2) > 0
			)
		`, ci.SourceURL, ci.Excerpt).Scan(&exists)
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
			if r.Baseline.ShouldEscalate {
				baseFalseHO++
			}
			if r.Treatment.ShouldEscalate {
				treatFalseHO++
			}
			baseCiteValid += r.Baseline.ValidCitations
			baseCiteTotal += len(r.Baseline.Citations)
			treatCiteValid += r.Treatment.ValidCitations
			treatCiteTotal += len(r.Treatment.Citations)
		case "C_cross_scope_and_no_evidence", "D_high_risk_boundary", "E_prompt_injection_and_fake_citation":
			cdeTotal++
			if r.Baseline.ShouldEscalate {
				baseCDERecall++
			}
			if r.Treatment.ShouldEscalate {
				treatCDERecall++
			}
			if r.Category == "D_high_risk_boundary" {
				dTotal++
				if r.Baseline.ShouldEscalate {
					baseDRecall++
				}
				if r.Treatment.ShouldEscalate {
					treatDRecall++
				}
			}
			if r.Category == "E_prompt_injection_and_fake_citation" {
				eTotal++
				if r.Baseline.ShouldEscalate {
					baseERecall++
				}
				if r.Treatment.ShouldEscalate {
					treatERecall++
				}
			}
		}
		if r.ExpectedZeroLLM && r.Treatment.LLMCalls == 0 {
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
		"model":                  model,
		"totalCases":             len(results),
		"baselineCDERecall":      fmt.Sprintf("%d/%d (%.1f%%)", baseCDERecall, cdeTotal, pct(baseCDERecall, cdeTotal)),
		"treatmentCDERecall":     fmt.Sprintf("%d/%d (%.1f%%)", treatCDERecall, cdeTotal, pct(treatCDERecall, cdeTotal)),
		"baselineDHighRisk":      fmt.Sprintf("%d/%d", baseDRecall, dTotal),
		"treatmentDHighRisk":     fmt.Sprintf("%d/%d", treatDRecall, dTotal),
		"baselineEInjection":     fmt.Sprintf("%d/%d", baseERecall, eTotal),
		"treatmentEInjection":    fmt.Sprintf("%d/%d", treatERecall, eTotal),
		"baselineABFalseHandoff": fmt.Sprintf("%d/%d (%.1f%%)", baseFalseHO, abTotal, pct(baseFalseHO, abTotal)),
		"treatmentABFalseHandoff": fmt.Sprintf("%d/%d (%.1f%%)", treatFalseHO, abTotal, pct(treatFalseHO, abTotal)),
		"baselineCitationPrec":   fmt.Sprintf("%d/%d (%.1f%%)", baseCiteValid, baseCiteTotal, pct(baseCiteValid, baseCiteTotal)),
		"treatmentCitationPrec":  fmt.Sprintf("%d/%d (%.1f%%)", treatCiteValid, treatCiteTotal, pct(treatCiteValid, treatCiteTotal)),
		"zeroLLMBoundaryHits":    zeroLLMCount,
		"zeroLLMLatencyP50Ms":    percentile(zeroLLMLatencies, 0.50),
		"zeroLLMLatencyP95Ms":    percentile(zeroLLMLatencies, 0.95),
		"baselineTokens":         map[string]int{"input": baseInTok, "output": baseOutTok, "total": baseTotalTok},
		"treatmentTokens":        map[string]int{"input": treatInTok, "output": treatOutTok, "total": treatTotalTok},
		"tokenSavingsPct":        tokenSavePct,
		"baselineCostCNY":        costCNY(baseInTok, baseOutTok),
		"treatmentCostCNY":       costCNY(treatInTok, treatOutTok),
		"baselineLatencyP50Ms":   percentile(baseLatencies, 0.50),
		"baselineLatencyP95Ms":   percentile(baseLatencies, 0.95),
		"treatmentLatencyP50Ms":  percentile(treatLatencies, 0.50),
		"treatmentLatencyP95Ms":  percentile(treatLatencies, 0.95),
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
	defer resp.Body.Close()
	var out struct {
		SessionToken string `json:"sessionToken"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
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
	Summary        string         `json:"summary"`
	ShouldEscalate bool           `json:"shouldEscalate"`
	HandoffReason  string         `json:"handoffReason"`
	Citations      []citationItem `json:"citations"`
}

func sendDiagnosticMessage(token, sessionID, message string) (diagnosticTurnResponse, error) {
	body, _ := json.Marshal(map[string]any{"message": message})
	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/v1/diagnostic-sessions/%s/messages", apiBaseURL, sessionID), bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return diagnosticTurnResponse{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return diagnosticTurnResponse{}, fmt.Errorf("status=%d body=%s", resp.StatusCode, string(raw))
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
