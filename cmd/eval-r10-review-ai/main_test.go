package main

import "testing"

func TestRequireLocalAIEndpoint(t *testing.T) {
	if err := requireLocalAIEndpoint("http://127.0.0.1:18090"); err != nil {
		t.Fatalf("local endpoint should be accepted: %v", err)
	}
	if err := requireLocalAIEndpoint("https://api.example.com"); err == nil {
		t.Fatal("external endpoint should be rejected")
	}
}

func TestLexicalCoverageRecognizesChineseAndCodes(t *testing.T) {
	score := lexicalCoverage("热敏电阻错误如何检查", "本节说明热敏电阻错误时的检查步骤以及 MINTEMP 报警处理。")
	if score <= 0 {
		t.Fatalf("lexical coverage = %f, want a positive match", score)
	}
}
