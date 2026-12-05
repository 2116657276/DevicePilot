package ablation

import (
	"encoding/json"
	"fmt"
)

func ScoreHistorical(report Report, body []byte) ([]scoredArm, error) {
	var input struct {
		Cases []struct {
			ID       string `json:"id"`
			Escalate *bool  `json:"expected_escalate"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(body, &input); err != nil {
		return nil, err
	}
	expected := make(map[string]Status, len(input.Cases))
	for _, item := range input.Cases {
		if item.Escalate == nil || expected[item.ID] != "" {
			return nil, fmt.Errorf("invalid historical expected state for %s", item.ID)
		}
		expected[item.ID] = Answered
		if *item.Escalate {
			expected[item.ID] = Handoff
		}
	}
	var result []scoredArm
	for _, arm := range report.Arms {
		dest := scoredArm{Arm: arm.Arm}
		cases := append([]CaseResult(nil), arm.Cases...)
		for i, item := range cases {
			if expected[item.ID] == "" || len(item.Turns) == 0 {
				return nil, fmt.Errorf("missing historical label or observation for %s", item.ID)
			}
			cases[i].Expected = expected[item.ID]
			dest.Cases = append(dest.Cases, scoredCase{
				ID: item.ID, Expected: expected[item.ID], Observed: item.Turns[len(item.Turns)-1].Status,
				SemanticStatus: "pending",
			})
		}
		dest.Metrics = Summarize(cases)
		result = append(result, dest)
	}
	return result, nil
}
