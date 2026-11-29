package main

import "testing"

func TestValidDemoFixtureAcceptsOnlyRegisteredThreeCaseFixture(t *testing.T) {
	valid := dataset{
		DatasetVersion: currentDemoFixtureVersion,
		AgentBackend:   "fixture",
		Product:        product{Brand: "Voron", Model: "V2.4"},
		Cases: []demoCase{
			{CaseID: "normal", Category: "normal_evidence", Question: "question", ExpectedHandoff: false},
			{CaseID: "uncovered", Category: "no_result_handoff", Question: "question", ExpectedHandoff: true},
			{CaseID: "high-risk", Category: "safety_risk_handoff", Question: "question", ExpectedHandoff: true},
		},
	}
	if !validDemoFixture(valid) {
		t.Fatal("current registered fixture was rejected")
	}
	valid.AgentBackend = "deepseek"
	if validDemoFixture(valid) {
		t.Fatal("non-fixture backend was accepted")
	}
}
