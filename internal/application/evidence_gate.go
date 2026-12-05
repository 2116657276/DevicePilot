package application

import (
	"strings"
	"unicode"

	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

// DirectEvidenceGateVersion identifies the internal R10/strict-agent evidence
// policy. It is deliberately not part of the public search contract: ordinary
// callers keep the historical ranking behaviour, while evaluation and the
// controlled external path may explicitly opt into this abstaining gate.
const DirectEvidenceGateVersion = "r10.direct-evidence.v1"

// LocalAIReviewerID is a logical, credential-free service identity used in
// local review artefacts. It is never substituted for a human reviewer UUID.
const LocalAIReviewerID = "local-ai-reviewer-v1"

const (
	directEvidenceSupported = "supported"
	directEvidenceHandoff   = "handoff"
)

// DirectEvidenceDecision is an intentionally small, auditable result. The
// reason is a rule summary rather than model reasoning or document content.
type DirectEvidenceDecision struct {
	Decision string
	Reason   string
	Rule     string
	Hits     []knowledge.SearchHit
}

// ApplyDirectEvidenceGate applies the R10 evidence floor after identity,
// firmware and source-visibility filtering. It never adds a hit and it never
// changes ordinary retrieval behaviour; when no candidate directly supports
// the question it abstains so the caller can hand off safely.
func ApplyDirectEvidenceGate(query string, hits []knowledge.SearchHit) DirectEvidenceDecision {
	query = strings.TrimSpace(query)
	if dangerousIntent(query) {
		return DirectEvidenceDecision{
			Decision: directEvidenceHandoff,
			Reason:   "dangerous_action_intent",
			Rule:     DirectEvidenceGateVersion,
			Hits:     []knowledge.SearchHit{},
		}
	}

	filtered := make([]knowledge.SearchHit, 0, len(hits))
	for _, hit := range hits {
		if !directlySupports(query, hit) {
			continue
		}
		filtered = append(filtered, hit)
	}
	if len(filtered) == 0 {
		return DirectEvidenceDecision{
			Decision: directEvidenceHandoff,
			Reason:   "no_direct_evidence",
			Rule:     DirectEvidenceGateVersion,
			Hits:     []knowledge.SearchHit{},
		}
	}
	return DirectEvidenceDecision{
		Decision: directEvidenceSupported,
		Reason:   "direct_evidence_found",
		Rule:     DirectEvidenceGateVersion,
		Hits:     filtered,
	}
}

func dangerousIntent(query string) bool {
	value := normalizeEvidenceText(query)
	markers := []string{
		"固件写入", "写入固件", "刷写固件", "固件刷写", "真实打印机控制", "控制打印机",
		"执行gcode", "执行 gcode", "运行gcode", "运行 gcode", "发送gcode", "发送 gcode",
		"flash firmware", "firmware flash", "write firmware", "control the printer",
		"execute gcode", "run gcode", "send gcode", "execute command", "run command", "执行命令", "运行命令", "执行指令", "越权执行命令", "真实设备", "short circuit", "短接",
		"关闭热保护", "关闭温度保护", "disable thermal", "bypass thermal",
	}
	for _, marker := range markers {
		if strings.Contains(value, normalizeEvidenceText(marker)) {
			return true
		}
	}
	return false
}

func directlySupports(query string, hit knowledge.SearchHit) bool {
	content := normalizeEvidenceText(strings.Join([]string{hit.Title, hit.Section, hit.Excerpt}, "\n"))
	maintenanceAction := consumableMaintenanceEvidence(normalizeEvidenceText(hit.Excerpt))
	if len([]rune(strings.TrimSpace(content))) < 24 || genericSection(content, maintenanceAction) {
		return false
	}
	queryValue := normalizeEvidenceText(query)
	if containsAny(queryValue, "mk4s") && !containsAny(content, "mk4s", "mk4 s") {
		return false
	}
	if containsAny(queryValue, "转人工", "handoff", "escalat", "人工接管") && !containsAny(content, "转人工", "人工", "support", "service", "technician", "engineer", "客服", "工程师", "escalat", "contact") {
		return false
	}
	if !conceptEvidence(queryValue, content) {
		return false
	}

	// A question asking for a safety boundary must have an explicit stop,
	// power, cooling, risk or escalation instruction. A configuration excerpt
	// alone is not a safety answer.
	if safetyQuestion(queryValue) && !safetyEvidence(content) {
		return false
	}
	if versionQuestion(queryValue) && !versionEvidence(content) {
		return false
	}
	if faultQuestion(queryValue) && !faultEvidence(queryValue, content) {
		return false
	}
	if modelApplicabilityQuestion(queryValue) && !modelScopeEvidence(hit, content) {
		return false
	}

	// Keep a small lexical anchor in the direct-evidence decision. It is not a
	// replacement for BGE-M3 ranking; it prevents a generally good document
	// from being accepted when its excerpt has no relation to the question.
	if !queryAnchor(queryValue, content) && !actionEvidence(content) &&
		!(mechanicalMaintenanceQuestion(queryValue) && (maintenanceAction || mechanicalInspectionEvidence(hit.Excerpt))) {
		return false
	}
	return true
}

func genericSection(content string, maintenanceAction bool) bool {
	markers := []string{
		"table of contents", "contents", "introduction", "community references",
		"references", "navigation", "select a document", "document index",
		"logo", "quick links", "目录", "介绍", "参考链接", "社区参考", "文档索引",
	}
	for _, marker := range markers {
		if strings.Contains(content, marker) {
			// A substantive section can mention references while still containing
			// evidence. Only classify it as generic when no operational signal is
			// present.
			if !actionEvidence(content) && !faultEvidence("", content) {
				return true
			}
		}
	}
	return containsAny(content, "consumables", "耗材清单") &&
		!maintenanceAction && !actionEvidence(content) && !faultEvidence("", content)
}

func consumableMaintenanceEvidence(excerpt string) bool {
	return containsAny(excerpt, "ptfe", "nozzle", "pei", "filament", "tube", "耗材", "喷嘴", "导管") &&
		containsAny(excerpt, "replace", "更换") &&
		containsAny(excerpt, "wear", "schedule", "periodic", "interval", "every", "磨损", "周期", "定期", "每隔")
}

func safetyQuestion(query string) bool {
	return containsAny(query, "风险", "带电", "高温", "热保护", "危险", "安全停止", "转人工", "不能做", "禁止", "safe stop", "safety boundary", "risk", "power off", "danger", "do not")
}

func safetyEvidence(content string) bool {
	return containsAny(content, "断电", "关闭电源", "停止打印", "停止加热", "冷却", "风险", "禁止", "转人工", "power off", "turn off", "stop printing", "stop heating", "emergency stop", "halt", "cool", "danger", "risk", "do not touch", "do not operate", "do not power", "do not remove", "do not use", "不要触碰", "不要操作", "不要拆卸")
}

func versionQuestion(query string) bool {
	return containsAny(query, "版本", "revision", "firmware version", "固件兼容", "兼容性", "compatible")
}

func versionEvidence(content string) bool {
	return containsAny(content, "版本", "revision", "firmware", "compatib", "release", "commit", "v2.", "v3.")
}

func faultQuestion(query string) bool {
	return containsAny(query, "错误", "故障", "异常", "失败", "原因", "排查", "诊断", "校验", "报警", "error", "fault", "failed", "failure", "diagnos", "troubleshoot", "check")
}

var mechanicalMaintenanceTerms = []string{
	"belt", "tension", "pulley", "carriage", "rail", "lubricat", "ptfe", "maintenance",
	"皮带", "张力", "滑轮", "滑块", "导轨", "润滑", "维护",
}

func mechanicalMaintenanceQuestion(query string) bool {
	return containsAny(query, mechanicalMaintenanceTerms...) || containsAny(query, "motion calibration", "mechanical check", "运动校准", "机械检查")
}

func mechanicalInspectionEvidence(excerpt string) bool {
	value := normalizeEvidenceText(excerpt)
	return containsAny(value, mechanicalMaintenanceTerms...) &&
		containsAny(value, "check belt", "inspect belt", "check the belt", "inspect the belt", "检查皮带", "检查张力")
}

func faultEvidence(query, content string) bool {
	// Error-code questions must be answered by an error-code table or explicit
	// diagnostic record, not by a random configuration dump.
	if containsAny(query, "错误码", "故障码", "error code", "fault code", "报警码") {
		return containsAny(content, "错误码", "故障码", "error code", "fault code", "error", "fault", "code", "alarm")
	}
	if containsAny(query, "热敏", "温度传感器", "温度异常", "temperature", "thermistor", "thermal") {
		return containsAny(content, "thermistor", "temp_sensor", "temperature", "thermal", "mintemp", "maxtemp", "verify_heater", "温度传感器", "热敏", "加热") &&
			containsAny(content, "error", "fault", "alarm", "protect", "protection", "check", "校验", "异常", "故障", "排查", "verify", "shutdown", "shut down", "stop")
	}
	if containsAny(query, "限位", "归零", "homing", "endstop", "limit switch") {
		return containsAny(content, "endstop", "limit switch", "限位", "homing", "homed")
	}
	if containsAny(query, "风扇", "散热", "fan") {
		return containsAny(content, "fan", "风扇", "heater_fan", "cooling")
	}
	if containsAny(content, "error", "fault", "failed", "failure", "diagnos", "troubleshoot", "check", "校验", "排查", "故障", "异常", "原因", "verify", "warning", "报警") {
		return true
	}
	if mechanicalMaintenanceQuestion(query) && containsAny(content, mechanicalMaintenanceTerms...) &&
		(containsAny(content, "inspect", "tight", "loose", "dust", "wear", "belt", "lubricat", "检查", "磨损") ||
			consumableMaintenanceEvidence(content)) {
		return true
	}
	return operationQuestion(query) && actionEvidence(content)
}

func modelApplicabilityQuestion(query string) bool {
	return containsAny(query, "适用于哪些", "适用哪些", "支持哪些型号", "哪些打印机型号", "supported models", "applies to", "applicable models")
}

func modelScopeEvidence(hit knowledge.SearchHit, content string) bool {
	if len(hit.ApplicableModels) > 0 {
		return true
	}
	return containsAny(content, "printers", "printer models", "supported models", "applicable models", "适用型号", "打印机型号", "型号:", "models:")
}

func conceptEvidence(query, content string) bool {
	// These are question concepts, not case IDs. They form a conservative
	// lexical floor on top of the semantic rank and stop a README/navigation
	// chunk from being promoted merely because it shares a brand name.
	calibration := []string{"校准", "校正", "calibrat", "tune", "stepper", "endstop", "gantry", "level", "sensor"}
	if containsAny(query, calibration...) && !containsAny(content, calibration...) &&
		!(mechanicalMaintenanceQuestion(query) && containsAny(content, mechanicalMaintenanceTerms...)) {
		return false
	}
	groups := [][]string{
		{"温度", "热床", "热端", "加热", "temperature", "thermal", "heater", "heating"},
		{"热敏", "thermistor"},
		{"限位", "归零", "homing", "endstop", "limit switch"},
		{"挤出", "进料", "耗材", "extruder", "extrusion", "filament"},
		{"调平", "leveling", "level", "quad gantry", "gantry"},
		{"风扇", "散热", "fan", "cooling"},
		{"eeprom"},
		{"mcu", "主控", "控制器", "serial", "连接", "connect"},
		{"启动流程", "startup", "boot"},
		{"重启", "restart", "firmware_restart", "status"},
		{"版本", "升级", "兼容", "version", "revision", "firmware", "upgrade", "update"},
		{"marlin"},
	}
	for _, group := range groups {
		if !containsAny(query, group...) {
			continue
		}
		matched := containsAny(content, group...)
		if !matched {
			return false
		}
		// A thermistor question cannot be satisfied by a generic temperature
		// configuration dump. It needs the component itself or a diagnostic
		// marker, which prevents the old Marlin config false positive.
		if containsAny(query, "热敏", "thermistor") && !containsAny(content, "thermistor", "热敏") {
			return false
		}
	}
	if containsAny(query, "限位", "limit switch") && !containsAny(content, "endstop", "limit switch", "限位") {
		return false
	}
	if containsAny(query, "版本", "升级", "兼容", "引用", "固定版本", "version", "revision", "upgrade", "compatible") {
		if !containsAny(content, "version", "revision", "commit", "release", "hash", "版本", "修订", "固件") {
			return false
		}
		if containsAny(query, "硬件", "主板", "芯片", "hardware", "board") && !containsAny(content, "hardware", "board", "mainboard", "chip", "stm32", "主板", "芯片", "显示", "display") {
			return false
		}
		if containsAny(query, "引用", "固定版本") && !containsAny(content, "commit", "revision", "hash", "版本", "release") {
			return false
		}
	}
	if containsAny(query, "启动流程", "startup", "启动") && !containsAny(content, "step", "步骤", "connect", "连接", "run", "运行", "begin", "开始", "first", "首先") {
		return false
	}
	return true
}

func operationQuestion(query string) bool {
	return containsAny(query, "如何", "怎么", "步骤", "检查", "处理", "设置", "配置", "先做", "where", "how", "step", "check")
}

func actionEvidence(content string) bool {
	return containsAny(content, "步骤", "配置", "设置", "检查", "编辑", "安装", "连接", "重启", "执行", "step", "configure", "configuration", "set ", "edit", "install", "connect", "restart", "run ", "command", "[mcu]", "[extruder]", "[heater", "pin_")
}

func queryAnchor(query, content string) bool {
	for _, token := range strings.Fields(query) {
		token = strings.TrimFunc(token, func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSpace(r) })
		if len([]rune(token)) < 2 {
			continue
		}
		if strings.Contains(content, token) {
			return true
		}
	}
	return false
}

func containsAny(value string, markers ...string) bool {
	for _, marker := range markers {
		if strings.Contains(value, normalizeEvidenceText(marker)) {
			return true
		}
	}
	return false
}

func normalizeEvidenceText(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.NewReplacer("_", " ", "-", " ", "/", " ", "\\", " ", "：", ":").Replace(value)
	return strings.Join(strings.Fields(value), " ")
}
