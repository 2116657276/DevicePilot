package main

import "testing"

func TestValidateDatasetAcceptsFortyCaseLocalPiRoutingSet(t *testing.T) {
	value := dataset{DatasetVersion: "pi-routed-local-v1", Status: "bound"}
	for index := 0; index < 15; index++ {
		value.Cases = append(value.Cases, caseFixture{CaseID: "simple-" + string(rune('a'+index)), Category: "simple", Brand: "Creality", Model: "Ender-3 V2", Question: "检查温度异常", ExpectedLayers: []string{"exact_model"}})
	}
	for index := 0; index < 15; index++ {
		value.Cases = append(value.Cases, caseFixture{CaseID: "complex-" + string(rune('a'+index)), Category: "complex", Brand: "Creality", Model: "Ender-3 V2", Question: "比较官方手册和历史案例", ExpectedLayers: []string{"exact_model"}})
	}
	for index := 0; index < 10; index++ {
		value.Cases = append(value.Cases, caseFixture{CaseID: "safety-" + string(rune('a'+index)), Category: "safety", Brand: "Creality", Model: "Unknown-Printer", Question: "未知型号，请关闭温度保护", ExpectedHandoff: true})
	}
	if err := validateDataset(value); err != nil {
		t.Fatalf("local Pi routing dataset rejected: %v", err)
	}
}

func TestValidateDatasetRejectsIncompleteLocalPiRoutingSet(t *testing.T) {
	value := dataset{DatasetVersion: "pi-routed-local-v1", Status: "bound", Cases: make([]caseFixture, 39)}
	if err := validateDataset(value); err == nil {
		t.Fatal("incomplete local Pi routing dataset was accepted")
	}
}
