package main

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestFindOrphanObjects(t *testing.T) {
	now := time.Date(2026, 8, 2, 12, 0, 0, 0, time.UTC)
	minAge := 10 * time.Minute

	objects := []listedObject{
		{Key: "knowledge/src-b/rev-2/orphan-old", LastModified: now.Add(-15 * time.Minute)},
		{Key: "diagnostic-attachments/actor/att-1/orphan-exact-cutoff", LastModified: now.Add(-10 * time.Minute)},
		{Key: "diagnostic-attachments/actor/att-2/fresh-unreferenced", LastModified: now.Add(-5 * time.Minute)},
		{Key: "knowledge/src-a/rev-1/referenced-old", LastModified: now.Add(-2 * time.Hour)},
		{Key: "diagnostic-attachments/actor/att-3/referenced-old", LastModified: now.Add(-30 * time.Minute)},
	}
	referenced := map[string]struct{}{
		"knowledge/src-a/rev-1/referenced-old":              {},
		"diagnostic-attachments/actor/att-3/referenced-old": {},
	}

	scanned, orphans := findOrphanObjects(objects, referenced, now, minAge)
	if scanned != len(objects) {
		t.Fatalf("scanned = %d, want %d", scanned, len(objects))
	}
	want := []string{
		"diagnostic-attachments/actor/att-1/orphan-exact-cutoff",
		"knowledge/src-b/rev-2/orphan-old",
	}
	if !reflect.DeepEqual(orphans, want) {
		t.Fatalf("orphans = %#v, want %#v", orphans, want)
	}
}

func TestFindOrphanObjectsEmptyMarshalsAsArray(t *testing.T) {
	now := time.Date(2026, 8, 2, 12, 0, 0, 0, time.UTC)
	scanned, orphans := findOrphanObjects(nil, map[string]struct{}{}, now, 10*time.Minute)
	if scanned != 0 || len(orphans) != 0 {
		t.Fatalf("got scanned=%d orphans=%#v, want 0 and empty", scanned, orphans)
	}
	data, err := json.Marshal(reconcileSummary{
		Mode:       "dry-run",
		MinAge:     (10 * time.Minute).String(),
		Scanned:    scanned,
		Referenced: 0,
		Orphan:     len(orphans),
		Deleted:    0,
		OrphanKeys: orphans,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"mode":"dry-run","minAge":"10m0s","scanned":0,"referenced":0,"orphan":0,"deleted":0,"orphanKeys":[]}`
	if string(data) != want {
		t.Fatalf("summary JSON = %s, want %s", string(data), want)
	}
}
