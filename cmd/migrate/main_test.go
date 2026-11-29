package main

import (
	"os"
	"strings"
	"testing"
)

func TestPiResultConstraintsPreserveHistoricalRows(t *testing.T) {
	content, err := os.ReadFile("../../db/migrations/0015_pi_result_contract_checks.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(content)
	for _, constraint := range []string{"agent_runs_pi_count_relation_check", "agent_runs_cancellation_reason_check"} {
		position := strings.Index(sql, "ADD CONSTRAINT "+constraint)
		if position < 0 {
			t.Fatalf("migration does not add %s", constraint)
		}
		statementEnd := strings.Index(sql[position:], ";")
		if statementEnd < 0 || !strings.Contains(sql[position:position+statementEnd], "NOT VALID") {
			t.Fatalf("%s must be added NOT VALID so historical rows remain immutable", constraint)
		}
	}
}
