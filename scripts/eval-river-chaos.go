//go:build ignore

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	minio "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	minioadapter "github.com/2116657276/DevicePilot/internal/adapters/minio"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
	"github.com/2116657276/DevicePilot/internal/platform"
)

const (
	apiBaseURL       = "http://127.0.0.1:18200"
	pgHostPort       = "127.0.0.1:15432"
	minioHostPort    = "127.0.0.1:19000"
	minioBucket      = "devicepilot-fixture"
	workerContainer  = "devicepilot-orbstack-worker-1"
	mockParserAddr   = "0.0.0.0:18199"
	defaultOutPath   = "/Users/zhoujianlin/Desktop/简历/03-实测证据库/DevicePilot/artifacts/exp2/river-chaos-results.json"
	voronModelID     = "00000000-0000-0000-0000-000000000501"
	sigkillCountEach = 10
)

type killTrial struct {
	Index           int    `json:"index"`
	Kind            string `json:"kind"`
	EntityID        string `json:"entityId"`
	JobID           int64  `json:"jobId"`
	FinalStatus     string `json:"finalStatus"`
	FinalJobState   string `json:"finalJobState"`
	Attempts        int    `json:"attempts"`
	RecoveryMs      int64  `json:"recoveryMs"`
	RecordCount     int    `json:"recordCount"`
	ChunkCount      int    `json:"chunkCount,omitempty"`
	EmbeddingCount  int    `json:"embeddingCount,omitempty"`
	ZeroDuplicates  bool   `json:"zeroDuplicates"`
	Passed          bool   `json:"passed"`
	Error           string `json:"error,omitempty"`
}

type latencySummary struct {
	Count int   `json:"count"`
	MinMs int64 `json:"minMs"`
	P50Ms int64 `json:"p50Ms"`
	P95Ms int64 `json:"p95Ms"`
	MaxMs int64 `json:"maxMs"`
}

type missingObjectResult struct {
	AttachmentID  string `json:"attachmentId"`
	ObjectKey     string `json:"objectKey"`
	FinalStatus   string `json:"finalStatus"`
	FailureReason string `json:"failureReason"`
	JobState      string `json:"jobState"`
	JobAttempt    int    `json:"jobAttempt"`
	Passed        bool   `json:"passed"`
}

type dbFailRollbackResult struct {
	AttachmentRollbackDeleted bool `json:"attachmentRollbackDeleted"`
	KnowledgeRollbackDeleted  bool `json:"knowledgeRollbackDeleted"`
	OrphansLeft               int  `json:"orphansLeft"`
	Passed                    bool `json:"passed"`
}

type reconcileResult struct {
	PlantedOrphans       int            `json:"plantedOrphans"`
	DryRunOrphanCount    int            `json:"dryRunOrphanCount"`
	DryRunDeletedCount   int            `json:"dryRunDeletedCount"`
	ApplyDeletedCount    int            `json:"applyDeletedCount"`
	PlantedOrphansGone   int            `json:"plantedOrphansGone"`
	LegitObjectsChecked  int            `json:"legitObjectsChecked"`
	LegitObjectsIntact   int            `json:"legitObjectsIntact"`
	DryRunRaw            map[string]any `json:"dryRunRaw"`
	ApplyRaw             map[string]any `json:"applyRaw"`
	Passed               bool           `json:"passed"`
}

type idempotencyStormResult struct {
	Concurrency         int            `json:"concurrency"`
	IdempotencyKey      string         `json:"idempotencyKey"`
	StatusCodeCounts    map[int]int    `json:"statusCodeCounts"`
	False409Count       int            `json:"false409Count"`
	UniqueAttachmentIDs int            `json:"uniqueAttachmentIds"`
	AttachmentID        string         `json:"attachmentId"`
	DBAttachmentRows    int            `json:"dbAttachmentRows"`
	RiverJobRows        int            `json:"riverJobRows"`
	FinalStatus         string         `json:"finalStatus"`
	MinIODeltaObjects   int            `json:"minioDeltaObjects"`
	Passed              bool           `json:"passed"`
}

type chaosReport struct {
	Timestamp              string                 `json:"timestamp"`
	GitCommit              string                 `json:"gitCommit"`
	WorkerJobTimeoutSec    int                    `json:"workerJobTimeoutSec"`
	WorkerRescueAfterSec   int                    `json:"workerRescueAfterSec"`
	ChaosAttachmentDelayMs int                    `json:"chaosAttachmentDelayMs"`
	Scenario2AAttachments  []killTrial            `json:"scenario2aAttachments"`
	Scenario2AKnowledge    []killTrial            `json:"scenario2aKnowledge"`
	Scenario2ASummary      map[string]any         `json:"scenario2aSummary"`
	Scenario2BMissingObj   missingObjectResult    `json:"scenario2bMissingObject"`
	Scenario2BDBRollback   dbFailRollbackResult   `json:"scenario2bDbRollback"`
	Scenario2BReconcile    reconcileResult        `json:"scenario2bReconcile"`
	Scenario2CIdempotency  idempotencyStormResult `json:"scenario2cIdempotency"`
	AllPassed              bool                   `json:"allPassed"`
}

type mockParserServer struct {
	secret     string
	mu         sync.Mutex
	attempts   map[string]int
	enteredCh  chan string
	server     *http.Server
}

func startMockParser(secret string) (*mockParserServer, error) {
	mp := &mockParserServer{
		secret:    secret,
		attempts:  make(map[string]int),
		enteredCh: make(chan string, 64),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/v1/documents/parse", mp.handleParse)
	ln, err := net.Listen("tcp", mockParserAddr)
	if err != nil {
		return nil, err
	}
	mp.server = &http.Server{Handler: mux}
	go func() { _ = mp.server.Serve(ln) }()
	return mp, nil
}

func (m *mockParserServer) Close() {
	if m.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = m.server.Shutdown(ctx)
	}
}

func (m *mockParserServer) handleParse(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Internal-Shared-Secret") != m.secret {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		SchemaVersion    string    `json:"schemaVersion"`
		RevisionID       uuid.UUID `json:"revisionId"`
		ContentSHA256    string    `json:"contentSha256"`
		ParserVersion    string    `json:"parserVersion"`
		Language         string    `json:"language"`
		ApplicableModels []string  `json:"applicableModels"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	revStr := req.RevisionID.String()
	m.mu.Lock()
	m.attempts[revStr]++
	attempt := m.attempts[revStr]
	m.mu.Unlock()

	if attempt == 1 {
		select {
		case m.enteredCh <- revStr:
		default:
		}
		// Hold the request open until SIGKILL drops the connection.
		select {
		case <-r.Context().Done():
			return
		case <-time.After(30 * time.Second):
			http.Error(w, "chaos timeout", http.StatusGatewayTimeout)
			return
		}
	}

	// Second attempt (after River rescue): return deterministic valid ParsedDocument.
	c1ID := uuid.New()
	c2ID := uuid.New()
	c1Text := fmt.Sprintf("Chaos eval chunk 1 for revision %s: verify Klipper printer.cfg includes and Voron V2.4 gantry alignment.", revStr)
	c2Text := fmt.Sprintf("Chaos eval chunk 2 for revision %s: confirm thermistor type and bed PID tuning parameters.", revStr)
	h1 := sha256Hex([]byte(c1Text))
	h2 := sha256Hex([]byte(c2Text))
	vec1 := unitVector(1024, 1)
	vec2 := unitVector(1024, 2)
	models := req.ApplicableModels
	if len(models) == 0 {
		models = []string{"Voron V2.4"}
	}
	resp := map[string]any{
		"schemaVersion": "document.parse.v1",
		"revisionId":    req.RevisionID,
		"contentSha256": req.ContentSHA256,
		"parserVersion": req.ParserVersion,
		"quality": map[string]any{
			"emptyDocument":     false,
			"garbledRatio":      0.0,
			"pages":             1,
			"duplicateHash":     false,
			"tableDamage":       false,
			"ocrConfidence":     nil,
			"modelMatched":      true,
			"licenseRegistered": true,
			"warnings":          []string{},
		},
		"chunks": []map[string]any{
			{
				"chunkId":          c1ID,
				"revisionId":       req.RevisionID,
				"chunkIndex":       0,
				"title":            "Chaos Eval Section 1",
				"section":          "Configuration",
				"page":             1,
				"content":          c1Text,
				"contentHash":      h1,
				"language":         req.Language,
				"parserVersion":    req.ParserVersion,
				"applicableModels": models,
			},
			{
				"chunkId":          c2ID,
				"revisionId":       req.RevisionID,
				"chunkIndex":       1,
				"title":            "Chaos Eval Section 2",
				"section":          "Calibration",
				"page":             1,
				"content":          c2Text,
				"contentHash":      h2,
				"language":         req.Language,
				"parserVersion":    req.ParserVersion,
				"applicableModels": models,
			},
		},
		"embeddings": []map[string]any{
			{
				"chunkId":      c1ID,
				"model":        "BAAI/bge-m3",
				"modelVersion": "chaos-eval-v1",
				"dimensions":   1024,
				"vector":       vec1,
				"batchId":      "chaos-" + revStr[:8],
				"normalized":   true,
			},
			{
				"chunkId":      c2ID,
				"model":        "BAAI/bge-m3",
				"modelVersion": "chaos-eval-v1",
				"dimensions":   1024,
				"vector":       vec2,
				"batchId":      "chaos-" + revStr[:8],
				"normalized":   true,
			},
		},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func main() {
	ctx := context.Background()
	envVars, err := loadEnvFile("data/local/orbstack/.env")
	must(err)
	dbPass := envVars["DEVICEPILOT_DB_PASSWORD"]
	minioPass := envVars["DEVICEPILOT_MINIO_PASSWORD"]
	internalSecret := envVars["DEVICEPILOT_INTERNAL_SECRET"]
	if dbPass == "" || minioPass == "" || internalSecret == "" {
		must(errors.New("missing required credentials in data/local/orbstack/.env"))
	}

	dsn := fmt.Sprintf("postgres://devicepilot:%s@%s/devicepilot?sslmode=disable", dbPass, pgHostPort)
	pool, err := pgxpool.New(ctx, dsn)
	must(err)
	defer pool.Close()

	minioClient, err := minio.New(minioHostPort, &minio.Options{
		Creds:  credentials.NewStaticV4("devicepilot", minioPass, ""),
		Secure: false,
	})
	must(err)

	if len(os.Args) > 1 && os.Args[1] == "--only-2b2" {
		outPath := os.Getenv("CHAOS_OUT_PATH")
		if outPath == "" {
			outPath = defaultOutPath
		}
		res := runDBFailRollbackTest(ctx, minioClient, minioPass, fmt.Sprintf("%d", time.Now().Unix()))
		fmt.Printf("[db-rollback] attDeleted=%v ksDeleted=%v orphansLeft=%d pass=%v\n",
			res.AttachmentRollbackDeleted, res.KnowledgeRollbackDeleted, res.OrphansLeft, res.Passed)
		if raw, err := os.ReadFile(outPath); err == nil {
			var existing chaosReport
			if json.Unmarshal(raw, &existing) == nil {
				existing.Scenario2BDBRollback = res
				existing.AllPassed = existing.Scenario2BMissingObj.Passed &&
					existing.Scenario2BDBRollback.Passed &&
					existing.Scenario2BReconcile.Passed &&
					existing.Scenario2CIdempotency.Passed &&
					len(existing.Scenario2AAttachments) == sigkillCountEach &&
					len(existing.Scenario2AKnowledge) == sigkillCountEach
				for _, t := range existing.Scenario2AAttachments {
					if !t.Passed {
						existing.AllPassed = false
					}
				}
				for _, t := range existing.Scenario2AKnowledge {
					if !t.Passed {
						existing.AllPassed = false
					}
				}
				enc, _ := json.MarshalIndent(existing, "", "  ")
				must(os.WriteFile(outPath, enc, 0o644))
				fmt.Printf("Updated %s | AllPassed=%v\n", outPath, existing.AllPassed)
			}
		}
		if !res.Passed {
			os.Exit(1)
		}
		return
	}

	mp, err := startMockParser(internalSecret)
	must(err)
	defer mp.Close()
	fmt.Printf("[init] mock slow parser listening on %s\n", mockParserAddr)

	// Ensure worker is up before starting.
	must(dockerCmd("start", workerContainer))
	time.Sleep(1500 * time.Millisecond)

	// Register a fresh test user, promote to admin, login, create device & diagnostic session.
	runTag := fmt.Sprintf("%d", time.Now().Unix())
	email := fmt.Sprintf("chaos-eval-%s@example.test", runTag)
	password := "ChaosEvalPass!2026"
	token, userID, err := registerPromoteAndLogin(ctx, pool, email, password)
	must(err)
	deviceID, err := createDevice(token, "Chaos Voron V2.4 "+runTag)
	must(err)
	sessionID, err := createDiagnosticSession(token, deviceID)
	must(err)
	fmt.Printf("[init] user=%s device=%s session=%s\n", userID, deviceID, sessionID)

	gitCommit := strings.TrimSpace(runCmdOutput("git", "rev-parse", "--short", "HEAD"))
	report := chaosReport{
		Timestamp:              time.Now().UTC().Format(time.RFC3339),
		GitCommit:              gitCommit,
		WorkerJobTimeoutSec:    10,
		WorkerRescueAfterSec:   15,
		ChaosAttachmentDelayMs: 2500,
	}

	// =========================================================================
	// Scenario 2A-1: 10x SIGKILL during Attachment Validation
	// =========================================================================
	fmt.Println("\n=== Scenario 2A-1: Attachment Validation SIGKILL (10 trials) ===")
	var attLatencies []int64
	attPassed := 0
	for i := 1; i <= sigkillCountEach; i++ {
		trial := runAttachmentSigkillTrial(ctx, pool, token, sessionID, runTag, i)
		report.Scenario2AAttachments = append(report.Scenario2AAttachments, trial)
		if trial.Passed {
			attPassed++
			attLatencies = append(attLatencies, trial.RecoveryMs)
		}
		fmt.Printf("  [att %02d/10] id=%s job=%d status=%s jobState=%s attempts=%d recovery=%dms pass=%v %s\n",
			i, trial.EntityID, trial.JobID, trial.FinalStatus, trial.FinalJobState, trial.Attempts, trial.RecoveryMs, trial.Passed, trial.Error)
	}

	// =========================================================================
	// Scenario 2A-2: 10x SIGKILL during Knowledge Ingestion
	// =========================================================================
	fmt.Println("\n=== Scenario 2A-2: Knowledge Ingestion SIGKILL (10 trials) ===")
	var ksLatencies []int64
	ksPassed := 0
	for i := 1; i <= sigkillCountEach; i++ {
		trial := runKnowledgeSigkillTrial(ctx, pool, mp, token, runTag, i)
		report.Scenario2AKnowledge = append(report.Scenario2AKnowledge, trial)
		if trial.Passed {
			ksPassed++
			ksLatencies = append(ksLatencies, trial.RecoveryMs)
		}
		fmt.Printf("  [ks  %02d/10] id=%s job=%d status=%s jobState=%s attempts=%d chunks=%d emb=%d recovery=%dms pass=%v %s\n",
			i, trial.EntityID, trial.JobID, trial.FinalStatus, trial.FinalJobState, trial.Attempts, trial.ChunkCount, trial.EmbeddingCount, trial.RecoveryMs, trial.Passed, trial.Error)
	}

	allLatencies := append(append([]int64(nil), attLatencies...), ksLatencies...)
	report.Scenario2ASummary = map[string]any{
		"totalTrials":      sigkillCountEach * 2,
		"totalPassed":      attPassed + ksPassed,
		"attachmentPassed": attPassed,
		"knowledgePassed":  ksPassed,
		"attachmentLatency": summarizeLatencies(attLatencies),
		"knowledgeLatency":  summarizeLatencies(ksLatencies),
		"combinedLatency":   summarizeLatencies(allLatencies),
		"passed":           attPassed == sigkillCountEach && ksPassed == sigkillCountEach,
	}

	// =========================================================================
	// Scenario 2B-1: Missing MinIO Object -> Immediate JobCancel (attempt=1)
	// =========================================================================
	fmt.Println("\n=== Scenario 2B-1: Missing MinIO Object Fast-Fail ===")
	report.Scenario2BMissingObj = runMissingObjectTest(ctx, pool, minioClient, token, sessionID, runTag)
	fmt.Printf("  [missing-obj] id=%s status=%s reason=%s jobState=%s attempt=%d pass=%v\n",
		report.Scenario2BMissingObj.AttachmentID, report.Scenario2BMissingObj.FinalStatus,
		report.Scenario2BMissingObj.FailureReason, report.Scenario2BMissingObj.JobState,
		report.Scenario2BMissingObj.JobAttempt, report.Scenario2BMissingObj.Passed)

	// =========================================================================
	// Scenario 2B-2: DB Transaction Failure -> Automatic MinIO Rollback Delete
	// =========================================================================
	fmt.Println("\n=== Scenario 2B-2: DB Failure Automatic MinIO Rollback ===")
	report.Scenario2BDBRollback = runDBFailRollbackTest(ctx, minioClient, minioPass, runTag)
	fmt.Printf("  [db-rollback] attDeleted=%v ksDeleted=%v orphansLeft=%d pass=%v\n",
		report.Scenario2BDBRollback.AttachmentRollbackDeleted,
		report.Scenario2BDBRollback.KnowledgeRollbackDeleted,
		report.Scenario2BDBRollback.OrphansLeft,
		report.Scenario2BDBRollback.Passed)

	// =========================================================================
	// Scenario 2B-3: Orphan Object Reconciliation (10 planted orphans)
	// =========================================================================
	fmt.Println("\n=== Scenario 2B-3: MinIO Orphan Reconciliation (10 planted) ===")
	report.Scenario2BReconcile = runOrphanReconcileTest(ctx, pool, minioClient, dsn, minioPass, runTag)
	fmt.Printf("  [reconcile] planted=%d dryRunOrphans=%d applyDeleted=%d plantedGone=%d legitIntact=%d/%d pass=%v\n",
		report.Scenario2BReconcile.PlantedOrphans,
		report.Scenario2BReconcile.DryRunOrphanCount,
		report.Scenario2BReconcile.ApplyDeletedCount,
		report.Scenario2BReconcile.PlantedOrphansGone,
		report.Scenario2BReconcile.LegitObjectsIntact,
		report.Scenario2BReconcile.LegitObjectsChecked,
		report.Scenario2BReconcile.Passed)

	// =========================================================================
	// Scenario 2C: 20-Concurrency Same Idempotency-Key Upload Storm
	// =========================================================================
	fmt.Println("\n=== Scenario 2C: 20-Concurrency Same Idempotency-Key Upload Storm ===")
	report.Scenario2CIdempotency = runIdempotencyStormTest(ctx, pool, minioClient, token, sessionID, runTag)
	fmt.Printf("  [idemp-20] statuses=%v false409=%d uniqueIDs=%d dbRows=%d jobs=%d finalStatus=%s minioDelta=%d pass=%v\n",
		report.Scenario2CIdempotency.StatusCodeCounts,
		report.Scenario2CIdempotency.False409Count,
		report.Scenario2CIdempotency.UniqueAttachmentIDs,
		report.Scenario2CIdempotency.DBAttachmentRows,
		report.Scenario2CIdempotency.RiverJobRows,
		report.Scenario2CIdempotency.FinalStatus,
		report.Scenario2CIdempotency.MinIODeltaObjects,
		report.Scenario2CIdempotency.Passed)

	report.AllPassed = (attPassed == sigkillCountEach &&
		ksPassed == sigkillCountEach &&
		report.Scenario2BMissingObj.Passed &&
		report.Scenario2BDBRollback.Passed &&
		report.Scenario2BReconcile.Passed &&
		report.Scenario2CIdempotency.Passed)

	outPath := os.Getenv("CHAOS_OUT_PATH")
	if outPath == "" {
		outPath = defaultOutPath
	}
	must(os.MkdirAll(filepath.Dir(outPath), 0o755))
	encoded, err := json.MarshalIndent(report, "", "  ")
	must(err)
	must(os.WriteFile(outPath, encoded, 0o644))
	fmt.Printf("\n=== DONE | AllPassed=%v | Saved to %s ===\n", report.AllPassed, outPath)
	if !report.AllPassed {
		os.Exit(1)
	}
}

func runAttachmentSigkillTrial(ctx context.Context, pool *pgxpool.Pool, token, sessionID, runTag string, idx int) killTrial {
	trial := killTrial{Index: idx, Kind: "attachment_validation"}
	content := []byte(fmt.Sprintf("Klipper diagnostic log #%d run=%s\n[printer]\nkinematics: corexy\nmax_velocity: 300\n", idx, runTag))
	idempKey := fmt.Sprintf("chaos-att-kill-%s-%02d", runTag, idx)
	attID, status, err := uploadAttachment(token, sessionID, fmt.Sprintf("chaos-att-%02d.log", idx), content, idempKey)
	if err != nil || status != http.StatusAccepted {
		trial.Error = fmt.Sprintf("upload failed: status=%d err=%v", status, err)
		return trial
	}
	trial.EntityID = attID

	// Wait until attachment is processing AND river_job is running.
	var jobID int64
	deadline := time.Now().Add(30 * time.Second)
	entered := false
	for time.Now().Before(deadline) {
		var aStatus, jState string
		err := pool.QueryRow(ctx, `
			SELECT a.status, COALESCE(a.task_id, 0), COALESCE(j.state::text, '')
			FROM diagnostic_attachments a
			LEFT JOIN river_job j ON j.id = a.task_id
			WHERE a.id = $1
		`, attID).Scan(&aStatus, &jobID, &jState)
		if err == nil && aStatus == "processing" && jState == "running" {
			entered = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	trial.JobID = jobID
	if !entered {
		trial.Error = "timed out waiting for attachment processing + running job"
		return trial
	}

	killStart := time.Now()
	if err := dockerCmd("kill", "-s", "KILL", workerContainer); err != nil {
		trial.Error = fmt.Sprintf("docker kill: %v", err)
		return trial
	}
	if err := dockerCmd("start", workerContainer); err != nil {
		trial.Error = fmt.Sprintf("docker start: %v", err)
		return trial
	}

	// Poll until rescued and completed.
	recoverDeadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(recoverDeadline) {
		var aStatus, jState string
		var attempt int
		err := pool.QueryRow(ctx, `
			SELECT a.status, COALESCE(j.state::text, ''), COALESCE(j.attempt, 0)
			FROM diagnostic_attachments a
			LEFT JOIN river_job j ON j.id = a.task_id
			WHERE a.id = $1
		`, attID).Scan(&aStatus, &jState, &attempt)
		if err == nil && aStatus == "ready" && jState == "completed" {
			trial.RecoveryMs = time.Since(killStart).Milliseconds()
			trial.FinalStatus = aStatus
			trial.FinalJobState = jState
			trial.Attempts = attempt
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if trial.FinalStatus != "ready" {
		trial.Error = fmt.Sprintf("did not converge to ready within 90s (last=%s/%s)", trial.FinalStatus, trial.FinalJobState)
		return trial
	}

	var recCount int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM diagnostic_attachments WHERE id = $1`, attID).Scan(&recCount)
	trial.RecordCount = recCount
	trial.ZeroDuplicates = recCount == 1
	trial.Passed = trial.FinalStatus == "ready" && trial.FinalJobState == "completed" && trial.Attempts >= 2 && trial.ZeroDuplicates
	return trial
}

func runKnowledgeSigkillTrial(ctx context.Context, pool *pgxpool.Pool, mp *mockParserServer, token, runTag string, idx int) killTrial {
	trial := killTrial{Index: idx, Kind: "knowledge_ingestion"}
	sourceID := fmt.Sprintf("chaos-ks-%s-%02d", runTag, idx)
	content := []byte(fmt.Sprintf("# Chaos Knowledge Eval %s #%02d\n\nVoron V2.4 Klipper configuration reference for chaos recovery trial %d.\n", runTag, idx, idx))
	revID, status, err := uploadKnowledgeSource(token, sourceID, content, fmt.Sprintf("chaos-ks-kill-%s-%02d", runTag, idx))
	if err != nil || status != http.StatusAccepted {
		trial.Error = fmt.Sprintf("upload knowledge failed: status=%d err=%v", status, err)
		return trial
	}
	trial.EntityID = revID

	// Wait for mock parser to receive attempt 1 (proves revision is processing and river_job is running).
	entered := false
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	for !entered {
		select {
		case got := <-mp.enteredCh:
			if got == revID {
				entered = true
			}
		case <-timer.C:
			trial.Error = "timed out waiting for mock parser to receive revision"
			return trial
		}
	}

	var jobID int64
	_ = pool.QueryRow(ctx, `
		SELECT id FROM river_job
		WHERE kind = 'knowledge_revision_parse' AND args->>'revision_id' = $1
		ORDER BY id DESC LIMIT 1
	`, revID).Scan(&jobID)
	trial.JobID = jobID

	killStart := time.Now()
	if err := dockerCmd("kill", "-s", "KILL", workerContainer); err != nil {
		trial.Error = fmt.Sprintf("docker kill: %v", err)
		return trial
	}
	if err := dockerCmd("start", workerContainer); err != nil {
		trial.Error = fmt.Sprintf("docker start: %v", err)
		return trial
	}

	recoverDeadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(recoverDeadline) {
		var rStatus, jState string
		var attempt int
		err := pool.QueryRow(ctx, `
			SELECT r.status, COALESCE(j.state::text, ''), COALESCE(j.attempt, 0)
			FROM document_revisions r
			LEFT JOIN river_job j ON j.id = $2
			WHERE r.id = $1
		`, revID, jobID).Scan(&rStatus, &jState, &attempt)
		if err == nil && rStatus == "active" && jState == "completed" {
			trial.RecoveryMs = time.Since(killStart).Milliseconds()
			trial.FinalStatus = rStatus
			trial.FinalJobState = jState
			trial.Attempts = attempt
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if trial.FinalStatus != "active" {
		trial.Error = fmt.Sprintf("did not converge to active within 90s (last=%s/%s)", trial.FinalStatus, trial.FinalJobState)
		return trial
	}

	var revCount, chunkCount, embCount int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM document_revisions WHERE id = $1`, revID).Scan(&revCount)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM document_chunks WHERE revision_id = $1`, revID).Scan(&chunkCount)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM document_embeddings e JOIN document_chunks c ON c.id = e.chunk_id WHERE c.revision_id = $1`, revID).Scan(&embCount)
	trial.RecordCount = revCount
	trial.ChunkCount = chunkCount
	trial.EmbeddingCount = embCount
	trial.ZeroDuplicates = revCount == 1 && chunkCount == 2 && embCount == 2
	trial.Passed = trial.FinalStatus == "active" && trial.FinalJobState == "completed" && trial.Attempts >= 2 && trial.ZeroDuplicates
	return trial
}

func runMissingObjectTest(ctx context.Context, pool *pgxpool.Pool, minioClient *minio.Client, token, sessionID, runTag string) missingObjectResult {
	var res missingObjectResult
	must(dockerCmd("stop", workerContainer))

	content := []byte("missing-object-chaos-test-" + runTag)
	attID, status, err := uploadAttachment(token, sessionID, "missing-obj.log", content, "chaos-missing-obj-"+runTag)
	must(err)
	if status != http.StatusAccepted {
		must(fmt.Errorf("unexpected upload status: %d", status))
	}
	res.AttachmentID = attID

	var objKey string
	var jobID int64
	must(pool.QueryRow(ctx, `SELECT object_key, task_id FROM diagnostic_attachments WHERE id = $1`, attID).Scan(&objKey, &jobID))
	res.ObjectKey = objKey

	// Delete the object from MinIO before worker consumes the job.
	must(minioClient.RemoveObject(ctx, minioBucket, objKey, minio.RemoveObjectOptions{}))

	must(dockerCmd("start", workerContainer))

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var aStatus, reason, jState string
		var attempt int
		err := pool.QueryRow(ctx, `
			SELECT a.status, COALESCE(a.failure_reason, ''), COALESCE(j.state::text, ''), COALESCE(j.attempt, 0)
			FROM diagnostic_attachments a
			LEFT JOIN river_job j ON j.id = a.task_id
			WHERE a.id = $1
		`, attID).Scan(&aStatus, &reason, &jState, &attempt)
		if err == nil && aStatus == "failed" && jState == "cancelled" {
			res.FinalStatus = aStatus
			res.FailureReason = reason
			res.JobState = jState
			res.JobAttempt = attempt
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	res.Passed = res.FinalStatus == "failed" && res.FailureReason == "object_read_failed" && res.JobState == "cancelled" && res.JobAttempt == 1
	return res
}

type failingAttachmentStore struct {
	*memory.Store
	capturedKey string
}

func (f *failingAttachmentStore) RegisterAttachmentAndEnqueue(_ context.Context, value attachment.Attachment, _ audit.Entry, _ application.ProcessAttachmentArgs, _, _ string) (application.AttachmentRegistrationOutcome, error) {
	f.capturedKey = value.ObjectKey
	return application.AttachmentRegistrationOutcome{}, errors.New("injected postgres transaction failure")
}

type failingKnowledgeStore struct {
	*memory.Store
	capturedKey string
}

func (f *failingKnowledgeStore) RegisterKnowledgeAndEnqueue(_ context.Context, _ knowledge.SourceRegistration, _ knowledge.Document, revision knowledge.DocumentRevision, _ audit.Entry, _ application.ParseRevisionArgs) (application.KnowledgeRegistrationOutcome, error) {
	f.capturedKey = revision.ObjectKey
	return application.KnowledgeRegistrationOutcome{}, errors.New("injected postgres transaction failure")
}

func (f *failingKnowledgeStore) RegisterKnowledgeAndEnqueueIdempotent(_ context.Context, _ knowledge.SourceRegistration, _ knowledge.Document, revision knowledge.DocumentRevision, _ audit.Entry, _ application.ParseRevisionArgs, _, _ string) (application.KnowledgeRegistrationOutcome, error) {
	f.capturedKey = revision.ObjectKey
	return application.KnowledgeRegistrationOutcome{}, errors.New("injected postgres transaction failure")
}

type allowAllAuthorizer struct{}

func (allowAllAuthorizer) GetDiagnosticSession(_ context.Context, _ identity.User, id uuid.UUID) (diagnosis.Session, error) {
	return diagnosis.Session{ID: id}, nil
}

func (allowAllAuthorizer) GetWorkOrder(_ context.Context, _ identity.User, id uuid.UUID) (workorder.WorkOrder, error) {
	return workorder.WorkOrder{ID: id}, nil
}

func runDBFailRollbackTest(ctx context.Context, minioClient *minio.Client, minioPass, runTag string) dbFailRollbackResult {
	var res dbFailRollbackResult
	objStore, err := minioadapter.New(minioHostPort, "devicepilot", minioPass, minioBucket, false)
	must(err)

	now := time.Now().UTC()
	admin := identity.User{ID: uuid.New(), Email: "rollback@example.test", Role: identity.RoleAdmin, CreatedAt: now}

	// 1. Attachment Upload DB failure -> MinIO rollback delete.
	attStore := &failingAttachmentStore{Store: memory.NewStore()}
	attSvc, err := application.NewAttachmentService(application.AttachmentServiceOptions{
		Store:      attStore,
		Objects:    objStore,
		Authorizer: allowAllAuthorizer{},
		Clock:      platform.RealClock{},
		IDs:        platform.RandomIDs{},
		MaxBytes:   1024 * 1024,
	})
	must(err)
	sessID := uuid.New()
	_, uploadErr := attSvc.Upload(ctx, application.UploadAttachmentCommand{
		Actor:          admin,
		SessionID:      &sessID,
		FileName:       "rollback-test.log",
		MediaType:      "text/x-log",
		Content:        []byte("rollback-attachment-" + runTag),
		IdempotencyKey: "chaos-rollback-att-" + runTag,
	})
	if uploadErr != nil && attStore.capturedKey != "" {
		_, statErr := minioClient.StatObject(ctx, minioBucket, attStore.capturedKey, minio.StatObjectOptions{})
		if statErr != nil {
			res.AttachmentRollbackDeleted = true
		} else {
			res.OrphansLeft++
		}
	} else {
		fmt.Printf("  [db-rollback-debug] att err=%v capturedKey=%q\n", uploadErr, attStore.capturedKey)
		res.OrphansLeft++
	}

	// 2. Knowledge RegisterSource DB failure -> MinIO rollback delete.
	ksStore := &failingKnowledgeStore{Store: memory.NewStore()}
	ksSvc, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store:   ksStore,
		Objects: objStore,
		Clock:   platform.RealClock{},
		IDs:     platform.RandomIDs{},
	})
	must(err)
	content := []byte("# Rollback Knowledge Test " + runTag + "\n\nVerify MinIO object deleted on DB failure.")
	_, ksErr := ksSvc.RegisterSource(ctx, application.RegisterKnowledgeSourceCommand{
		Actor:            admin,
		SourceID:         "chaos-rollback-ks-" + runTag,
		Title:            "Rollback Knowledge Test",
		Publisher:        "ChaosEval",
		CanonicalURL:     "https://example.test/chaos-rollback",
		RetrievedAt:      now,
		Revision:         "v1",
		License:          "MIT",
		AllowedUse:       "internal test",
		DeclaredSHA256:   sha256Hex(content),
		ApplicableBrands: []string{"Voron"},
		ApplicableModels: []string{"Voron V2.4"},
		KnowledgeLayer:   knowledge.LayerExactModel,
		DocumentType:     "manual",
		Language:         "en",
		Visibility:       knowledge.VisibilityInternal,
		ReviewStatus:     knowledge.ReviewApproved,
		ReviewerID:       &admin.ID,
		ReviewedAt:       &now,
		ContentType:      "text/markdown",
		Content:          content,
	})
	if ksErr != nil && ksStore.capturedKey != "" {
		_, statErr := minioClient.StatObject(ctx, minioBucket, ksStore.capturedKey, minio.StatObjectOptions{})
		if statErr != nil {
			res.KnowledgeRollbackDeleted = true
		} else {
			res.OrphansLeft++
		}
	} else {
		fmt.Printf("  [db-rollback-debug] ks err=%v capturedKey=%q\n", ksErr, ksStore.capturedKey)
		res.OrphansLeft++
	}

	res.Passed = res.AttachmentRollbackDeleted && res.KnowledgeRollbackDeleted && res.OrphansLeft == 0
	return res
}

func runOrphanReconcileTest(ctx context.Context, pool *pgxpool.Pool, minioClient *minio.Client, dsn, minioPass, runTag string) reconcileResult {
	var res reconcileResult
	res.PlantedOrphans = 10

	// Collect currently referenced legitimate keys that actually exist in MinIO.
	rows, err := pool.Query(ctx, `
		SELECT object_key FROM diagnostic_attachments WHERE object_key <> '' AND status = 'ready'
		UNION
		SELECT object_key FROM document_revisions WHERE object_key <> '' AND status = 'active'
	`)
	must(err)
	var legitKeys []string
	for rows.Next() {
		var k string
		must(rows.Scan(&k))
		if _, err := minioClient.StatObject(ctx, minioBucket, k, minio.StatObjectOptions{}); err == nil {
			legitKeys = append(legitKeys, k)
		}
	}
	rows.Close()

	// Plant 10 orphan objects (5 diagnostic-attachments/, 5 knowledge/).
	planted := make([]string, 0, 10)
	for i := 1; i <= 5; i++ {
		k := fmt.Sprintf("diagnostic-attachments/chaos-orphan-%s-%02d.log", runTag, i)
		payload := []byte("orphan-att-" + k)
		_, err := minioClient.PutObject(ctx, minioBucket, k, bytes.NewReader(payload), int64(len(payload)), minio.PutObjectOptions{ContentType: "text/plain"})
		must(err)
		planted = append(planted, k)
	}
	for i := 1; i <= 5; i++ {
		k := fmt.Sprintf("knowledge/chaos-orphan-%s-%02d.md", runTag, i)
		payload := []byte("# orphan-ks-" + k)
		_, err := minioClient.PutObject(ctx, minioBucket, k, bytes.NewReader(payload), int64(len(payload)), minio.PutObjectOptions{ContentType: "text/markdown"})
		must(err)
		planted = append(planted, k)
	}

	// Wait > 5s so objects satisfy --min-age=5s.
	time.Sleep(6 * time.Second)

	reconcileEnv := append(os.Environ(),
		"DATABASE_URL="+dsn,
		"MINIO_ENDPOINT="+minioHostPort,
		"MINIO_ACCESS_KEY=devicepilot",
		"MINIO_SECRET_KEY="+minioPass,
		"MINIO_BUCKET="+minioBucket,
		"MINIO_USE_SSL=false",
	)

	// 1. Dry-run first.
	dryOut := runGoReconcile(reconcileEnv, "--min-age=5s")
	var dryJSON map[string]any
	must(json.Unmarshal(dryOut, &dryJSON))
	res.DryRunRaw = dryJSON
	res.DryRunOrphanCount = int(dryJSON["orphan"].(float64))
	res.DryRunDeletedCount = int(dryJSON["deleted"].(float64))

	// 2. Apply cleanup.
	applyOut := runGoReconcile(reconcileEnv, "--min-age=5s", "--apply")
	var applyJSON map[string]any
	must(json.Unmarshal(applyOut, &applyJSON))
	res.ApplyRaw = applyJSON
	res.ApplyDeletedCount = int(applyJSON["deleted"].(float64))

	// Verify all 10 planted orphans are gone.
	gone := 0
	for _, k := range planted {
		if _, err := minioClient.StatObject(ctx, minioBucket, k, minio.StatObjectOptions{}); err != nil {
			gone++
		}
	}
	res.PlantedOrphansGone = gone

	// Verify all legitimate objects are intact (0 false deletes).
	intact := 0
	for _, k := range legitKeys {
		if _, err := minioClient.StatObject(ctx, minioBucket, k, minio.StatObjectOptions{}); err == nil {
			intact++
		}
	}
	res.LegitObjectsChecked = len(legitKeys)
	res.LegitObjectsIntact = intact
	res.Passed = res.DryRunOrphanCount >= 10 && res.DryRunDeletedCount == 0 && res.PlantedOrphansGone == 10 && res.LegitObjectsIntact == res.LegitObjectsChecked && res.LegitObjectsChecked > 0
	return res
}

func runIdempotencyStormTest(ctx context.Context, pool *pgxpool.Pool, minioClient *minio.Client, token, sessionID, runTag string) idempotencyStormResult {
	const concurrency = 20
	idempKey := fmt.Sprintf("chaos-idemp-storm-%s-20", runTag)
	content := []byte(fmt.Sprintf("Idempotency storm payload run=%s\nVoron V2.4 Klipper log snippet.\n", runTag))

	beforeKeys := listMinIOKeys(ctx, minioClient, "diagnostic-attachments/")

	var wg sync.WaitGroup
	startCh := make(chan struct{})
	type respRec struct {
		status int
		attID  string
		err    error
	}
	results := make([]respRec, concurrency)
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startCh
			attID, status, err := uploadAttachment(token, sessionID, "idemp-storm.log", content, idempKey)
			results[idx] = respRec{status: status, attID: attID, err: err}
		}(i)
	}
	close(startCh)
	wg.Wait()

	statusCounts := make(map[int]int)
	uniqueIDs := make(map[string]struct{})
	false409 := 0
	var canonicalID string
	for _, r := range results {
		statusCounts[r.status]++
		if r.status == http.StatusConflict {
			false409++
		}
		if r.attID != "" {
			uniqueIDs[r.attID] = struct{}{}
			canonicalID = r.attID
		}
	}

	// Wait for the single attachment to reach ready.
	var finalStatus string
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if err := pool.QueryRow(ctx, `SELECT status FROM diagnostic_attachments WHERE id = $1`, canonicalID).Scan(&finalStatus); err == nil && finalStatus == "ready" {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}

	var dbRows, jobRows int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM diagnostic_attachments WHERE idempotency_key = $1`, idempKey).Scan(&dbRows)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = 'diagnostic_attachment_process' AND args->>'attachment_id' = $1`, canonicalID).Scan(&jobRows)

	afterKeys := listMinIOKeys(ctx, minioClient, "diagnostic-attachments/")
	delta := 0
	for k := range afterKeys {
		if _, existed := beforeKeys[k]; !existed {
			delta++
		}
	}

	res := idempotencyStormResult{
		Concurrency:         concurrency,
		IdempotencyKey:      idempKey,
		StatusCodeCounts:    statusCounts,
		False409Count:       false409,
		UniqueAttachmentIDs: len(uniqueIDs),
		AttachmentID:        canonicalID,
		DBAttachmentRows:    dbRows,
		RiverJobRows:        jobRows,
		FinalStatus:         finalStatus,
		MinIODeltaObjects:   delta,
	}
	res.Passed = statusCounts[http.StatusAccepted] == concurrency &&
		false409 == 0 &&
		len(uniqueIDs) == 1 &&
		dbRows == 1 &&
		jobRows == 1 &&
		finalStatus == "ready" &&
		delta == 1
	return res
}

// =========================================================================
// Helpers
// =========================================================================

func registerPromoteAndLogin(ctx context.Context, pool *pgxpool.Pool, email, password string) (string, string, error) {
	regBody, _ := json.Marshal(map[string]string{
		"email":       email,
		"password":    password,
		"displayName": "Chaos Evaluator",
	})
	resp, err := http.Post(apiBaseURL+"/api/v1/auth/register", "application/json", bytes.NewReader(regBody))
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", "", fmt.Errorf("register status=%d body=%s", resp.StatusCode, string(b))
	}
	var userID string
	if err := pool.QueryRow(ctx, `UPDATE users SET role = 'admin' WHERE email = $1 RETURNING id::text`, email).Scan(&userID); err != nil {
		return "", "", err
	}
	// Login again so session reflects admin role if needed.
	loginBody, _ := json.Marshal(map[string]string{"email": email, "password": password})
	lResp, err := http.Post(apiBaseURL+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		return "", "", err
	}
	defer lResp.Body.Close()
	var loginOut struct {
		SessionToken string `json:"sessionToken"`
	}
	if err := json.NewDecoder(lResp.Body).Decode(&loginOut); err != nil {
		return "", "", err
	}
	return loginOut.SessionToken, userID, nil
}

func createDevice(token, name string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"brand":        "Voron",
		"model":        "V2.4",
		"serialNumber": "CHAOS-" + uuid.New().String()[:8],
		"notes":        name,
	})
	req, _ := http.NewRequest(http.MethodPost, apiBaseURL+"/api/v1/devices", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("create device status=%d body=%s", resp.StatusCode, string(b))
	}
	var out struct {
		ID string `json:"id"`
	}
	return out.ID, json.NewDecoder(resp.Body).Decode(&out)
}

func createDiagnosticSession(token, deviceID string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"deviceId": deviceID,
	})
	req, _ := http.NewRequest(http.MethodPost, apiBaseURL+"/api/v1/diagnostic-sessions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("create session status=%d body=%s", resp.StatusCode, string(b))
	}
	var out struct {
		ID string `json:"id"`
	}
	return out.ID, json.NewDecoder(resp.Body).Decode(&out)
}

func uploadAttachment(token, sessionID, fileName string, content []byte, idempKey string) (string, int, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, fileName))
	h.Set("Content-Type", "text/x-log")
	part, err := writer.CreatePart(h)
	if err != nil {
		return "", 0, err
	}
	_, _ = part.Write(content)
	_ = writer.Close()

	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/v1/diagnostic-sessions/%s/attachments", apiBaseURL, sessionID), &body)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", idempKey)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	var out struct {
		ID string `json:"id"`
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode != http.StatusAccepted {
		return out.ID, resp.StatusCode, fmt.Errorf("body=%s", string(raw))
	}
	return out.ID, resp.StatusCode, nil
}

func uploadKnowledgeSource(token, sourceID string, content []byte, idempKey string) (string, int, error) {
	manifest := map[string]any{
		"sourceId":         sourceID,
		"title":            "Chaos Eval " + sourceID,
		"publisher":        "ChaosEval",
		"canonicalUrl":     "https://example.test/" + sourceID,
		"retrievedAt":      time.Now().UTC().Format(time.RFC3339),
		"revision":         "v1",
		"license":          "MIT",
		"allowedUse":       "internal chaos test",
		"contentSha256":    sha256Hex(content),
		"applicableBrands": []string{"Voron"},
		"applicableModels": []string{"Voron V2.4"},
		"documentType":     "manual",
		"language":         "en",
		"visibility":       "internal",
		"reviewStatus":     "approved",
		"fileMediaType":    "text/markdown",
	}
	manifestBytes, _ := json.Marshal(manifest)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("manifest", string(manifestBytes))
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="chaos.md"`)
	h.Set("Content-Type", "text/markdown")
	part, _ := writer.CreatePart(h)
	_, _ = part.Write(content)
	_ = writer.Close()

	req, err := http.NewRequest(http.MethodPost, apiBaseURL+"/api/v1/knowledge/sources", &body)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", idempKey)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &out)
	if resp.StatusCode != http.StatusAccepted {
		return out.ID, resp.StatusCode, fmt.Errorf("body=%s", string(raw))
	}
	return out.ID, resp.StatusCode, nil
}

func runGoReconcile(env []string, extraArgs ...string) []byte {
	args := append([]string{"run", "./cmd/reconcile-objects"}, extraArgs...)
	cmd := exec.Command("go", args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		must(fmt.Errorf("reconcile-objects %v failed: %v\n%s", extraArgs, err, string(out)))
	}
	return out
}

func listMinIOKeys(ctx context.Context, client *minio.Client, prefix string) map[string]struct{} {
	res := make(map[string]struct{})
	for info := range client.ListObjects(ctx, minioBucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if info.Err == nil && info.Key != "" {
			res[info.Key] = struct{}{}
		}
	}
	return res
}

func dockerCmd(args ...string) error {
	full := append([]string{"--context", "orbstack"}, args...)
	cmd := exec.Command("docker", full...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker %v: %v (%s)", args, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func runCmdOutput(name string, args ...string) string {
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return "unknown"
	}
	return string(out)
}

func loadEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	res := make(map[string]string)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			res[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return res, scanner.Err()
}

func summarizeLatencies(vals []int64) latencySummary {
	if len(vals) == 0 {
		return latencySummary{}
	}
	cp := append([]int64(nil), vals...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	pct := func(p float64) int64 {
		idx := int(math.Ceil(p*float64(len(cp)))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(cp) {
			idx = len(cp) - 1
		}
		return cp[idx]
	}
	return latencySummary{
		Count: len(cp),
		MinMs: cp[0],
		P50Ms: pct(0.50),
		P95Ms: pct(0.95),
		MaxMs: cp[len(cp)-1],
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func unitVector(dim int, hotIdx int) []float32 {
	v := make([]float32, dim)
	v[hotIdx%dim] = 1.0
	return v
}

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: %v\n", err)
		os.Exit(1)
	}
}
