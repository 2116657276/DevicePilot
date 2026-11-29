package capability

import "strings"

// intentDefinition is the closed, server-side taxonomy used by a capability
// manifest. A new intent must add both a stable display label and its explicit
// matching claims here before it can be published in a manifest.
type intentDefinition struct {
	label    string
	keywords []string
}

var intentDefinitions = map[string]intentDefinition{
	"configuration_organization": {
		label:    "配置组织",
		keywords: []string{"配置如何组织", "配置文件如何组织", "配置文件应如何组织", "配置结构", "config organization", "configuration organization", "config structure", "configuration structure"},
	},
	"configuration_reference_scope": {
		label:    "配置参考范围",
		keywords: []string{"配置参考", "示例配置", "参考配置", "配置参数参考", "configuration reference", "reference configuration", "example configuration", "reference config"},
	},
	"buddy_error_code_scope": {
		label:    "故障码范围",
		keywords: []string{"错误码", "错误代码", "故障码", "error code", "buddy"},
	},
	"motion_calibration_reference": {
		label:    "运动校准",
		keywords: []string{"运动校准", "运动系统校准", "motion calibration", "motion system calibration", "步进校准"},
	},
	"firmware_board_compatibility": {
		label:    "固件/主板兼容性",
		keywords: []string{"固件升级前", "主板版本", "主板型号", "stm32f1", "stm32f4", "firmware board compatibility", "firmware hardware compatibility", "board revision"},
	},
}

// IsKnownIntent reports whether an intent has the matching and presentation
// rules required by the Go capability gate.
func IsKnownIntent(value string) bool {
	_, ok := intentDefinitions[strings.TrimSpace(value)]
	return ok
}

// IntentLabel returns the server-controlled Chinese display name for a known
// intent. Unknown values are never valid in a loaded manifest; the fallback
// keeps defensive projections from exposing an implementation identifier.
func IntentLabel(value string) string {
	if definition, ok := intentDefinitions[strings.TrimSpace(value)]; ok {
		return definition.label
	}
	return "未分类能力"
}

// IntentMatchesQuestion only recognizes explicit, audited claims. Callers
// must apply broader safety-boundary checks before invoking it.
func IntentMatchesQuestion(intent, question string) bool {
	definition, ok := intentDefinitions[strings.TrimSpace(intent)]
	if !ok {
		return false
	}
	question = strings.ToLower(strings.TrimSpace(question))
	for _, keyword := range definition.keywords {
		if strings.Contains(question, keyword) {
			return true
		}
	}
	return false
}
