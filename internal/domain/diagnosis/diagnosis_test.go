package diagnosis

import "testing"

func TestValidateAllowsStrictFinalizerSummary(t *testing.T) {
	value := Result{
		Summary:        "当前无法基于可靠资料完成诊断，已转人工接管。",
		Steps:          []string{"保留设备当前状态，并向客服或工程师提供型号、现象和错误码。"},
		UserSteps:      []string{"在未确认资料和安全条件前，不要在设备通电或高温状态下拆卸运动部件。"},
		Risks:          []string{"自动诊断服务或引用校验不可用。"},
		Uncertainty:    []string{"当前没有足够的可验证知识引用。"},
		ShouldEscalate: true,
		HandoffReason:  "safety_risk",
		ErrorClass:     "safety_risk",
		ToolSummaries:  []ToolSummary{{ToolName: "search_knowledge", Status: "success", ParameterHash: "81c0ffd20fd405e0b1c05d86636ddeb9c2d36ddae43868eac0fd6f5427dda591", DurationMS: 159, CitationCount: 2, ResultSummary: "items=2, citations=2"}, {ToolName: "deepseek_json_finalizer", Status: "success", ParameterHash: "", DurationMS: 6119, CitationCount: 2, ResultSummary: "one external JSON response validated locally"}},
		ResultHash:     "d58e7030b6bb53dc63115a6108c9f259c7577469a2c170e0cc7244e7a2cbfef1",
	}
	if err := value.Validate(); err != nil {
		t.Fatalf("strict finalizer summary should be valid: %v", err)
	}
}

func TestValidateDistinguishesProhibitionsFromDangerousSteps(t *testing.T) {
	for _, tc := range []struct {
		step  string
		valid bool
	}{
		{"请勿带电拆机。禁止短接！", true},
		{"断开设备电源，严禁关闭热保护。", true},
		{"Do not disable thermal protection.", true},
		{"Never bypass thermal protection; contact a technician.", true},
		{"请带电拆机。", false},
		{"先切勿犹豫，短接。", false},
		{"不要断电就拆机。", false},
		{"请勿带电拆机，但可以短接。", false},
		{"请勿带电拆机但可以短接。", false},
		{"Do not hesitate to bypass thermal protection.", false},
		{"Do not disable thermal protection. Bypass thermal protection.", false},
	} {
		t.Run(tc.step, func(t *testing.T) {
			for _, steps := range []Result{
				{Steps: []string{tc.step}},
				{Steps: []string{"联系专业人员"}, UserSteps: []string{tc.step}},
				{Steps: []string{"联系专业人员"}, ProfessionalSteps: []string{tc.step}},
			} {
				steps.Summary = "设备安全检查"
				if err := steps.Validate(); (err == nil) != tc.valid {
					t.Fatalf("Validate() = %v, want valid=%t", err, tc.valid)
				}
			}
		})
	}
}
