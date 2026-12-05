package retrieval

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

const (
	Protocol         = "stage3-synthetic-v1"
	NarrowRevision   = "eval-stage3-narrow-v1"
	embeddingModel   = "BAAI/bge-m3"
	querySeed        = 20261202
	queryCount       = 48
	vectorDimensions = 1024
)

var Actor = identity.User{
	ID: uuid.MustParse("00000000-0000-0000-0000-00000000e101"), Role: identity.RoleCustomer,
}

var Scopes = []string{"narrow", "model", "firmware"}

// Query binds one literal text to one precomputed vector throughout all runs.
type Query struct {
	ID     string    `json:"id"`
	Text   string    `json:"text"`
	Vector []float32 `json:"vector"`
}

type Manifest struct {
	Protocol string  `json:"protocol"`
	Seed     int64   `json:"seed"`
	Queries  []Query `json:"queries"`
}

var terms = []string{
	"printer.cfg", "quad gantry leveling", "bed mesh calibration", "thermistor PID tuning",
	"stepper driver TMC2209", "extruder rotation distance", "input shaper",
	"Z-offset probe", "thermal runaway", "canbus communication timeout",
	"chamber temperature", "homing override", "pressure advance",
	"热床传感器", "打印机配置", "XY", "QGL", "TMC", "电机",
	"literal%", "literal_", `literal\name`, "missing-topic", "unmatched terms",
}

func Generate() Manifest {
	rng := rand.New(rand.NewSource(querySeed))
	manifest := Manifest{Protocol: Protocol, Seed: querySeed, Queries: make([]Query, 0, queryCount)}
	for index := range queryCount {
		vector := make([]float32, vectorDimensions)
		var squared float64
		for i := range vector {
			value := rng.NormFloat64()
			vector[i] = float32(value)
			squared += value * value
		}
		norm := float32(math.Sqrt(squared))
		for i := range vector {
			vector[i] /= norm
		}
		manifest.Queries = append(manifest.Queries, Query{
			ID: fmt.Sprintf("q%02d", index+1), Text: terms[index%len(terms)], Vector: vector,
		})
	}
	return manifest
}

func Load(path string) (Manifest, error) {
	var manifest Manifest
	data, err := os.ReadFile(path)
	if err != nil {
		return manifest, err
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return manifest, err
	}
	if manifest.Protocol != Protocol || manifest.Seed != querySeed || len(manifest.Queries) != queryCount {
		return manifest, fmt.Errorf("unexpected retrieval manifest")
	}
	for index, query := range manifest.Queries {
		if query.ID != fmt.Sprintf("q%02d", index+1) || query.Text == "" || len(query.Vector) != vectorDimensions {
			return manifest, fmt.Errorf("invalid query at index %d", index)
		}
		var squared float64
		for _, v := range query.Vector {
			squared += float64(v) * float64(v)
		}
		if math.Abs(squared-1) > 0.0001 {
			return manifest, fmt.Errorf("non-unit vector for %s", query.ID)
		}
	}
	return manifest, nil
}

func (q Query) Search(scope string, k int, hybrid bool) (knowledge.SearchQuery, error) {
	if k != 5 && k != 10 {
		return knowledge.SearchQuery{}, fmt.Errorf("unsupported k: %d", k)
	}
	request := knowledge.SearchQuery{
		FirmwareFamily: "klipper", Limit: k, Embedding: q.Vector,
		EmbeddingModel: embeddingModel, EmbeddingModelVersion: embeddingModel,
	}
	switch scope {
	case "narrow":
		request.Revision = NarrowRevision
		fallthrough
	case "model":
		request.Brand, request.Model = "Voron", "V2.4"
	case "firmware":
	default:
		return request, fmt.Errorf("unknown scope")
	}
	if hybrid {
		request.Text = q.Text
	}
	return request, nil
}
