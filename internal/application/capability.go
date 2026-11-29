package application

import (
	"strings"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
)

// CapabilityResolution is the deterministic result of the pre-agent scope
// gate. Capability is present only when one published slice is selected.
type CapabilityResolution struct {
	Summary    diagnosis.CapabilitySummary
	Capability *capability.Capability
}

type CapabilityDecisionContext struct {
	Question                string
	Turn                    int
	ConfirmedFacts          []string
	ConfirmedIntent         string
	ConfirmedFirmwareFamily string
}

// DeviceDiagnosticCapability is the safe, user-facing projection of a
// published capability that applies to one registered device. It deliberately
// excludes evidence selectors and release metadata: those remain server-side
// gates for an actual diagnostic request.
type DeviceDiagnosticCapability struct {
	CapabilityID   string
	Intent         string
	FirmwareFamily string
	KnowledgeLayer string
	RiskLevel      string
}

// ListDeviceDiagnosticCapabilities returns only supported manifest slices
// whose brand and model scope precisely match the registered device. The
// manifest ordering is retained so the client sees a deterministic catalogue.
func ListDeviceDiagnosticCapabilities(manifest capability.Manifest, value device.Device) []DeviceDiagnosticCapability {
	result := make([]DeviceDiagnosticCapability, 0)
	for _, candidate := range manifest.Capabilities {
		if candidate.Status != capability.StatusSupported || !sameIdentity(candidate.Scope.Brand, value.Brand) || !modelMatchesScope(candidate.Scope, value.Model) {
			continue
		}
		result = append(result, DeviceDiagnosticCapability{
			CapabilityID:   candidate.ID,
			Intent:         candidate.Intent,
			FirmwareFamily: candidate.Scope.FirmwareFamily,
			KnowledgeLayer: candidate.Scope.KnowledgeLayer,
			RiskLevel:      candidate.RiskLevel,
		})
	}
	return result
}

// ResolveCapability resolves only against the versioned manifest. It does not
// infer support from a fuzzy catalogue match or from model knowledge in the
// Agent. Firmware must be explicit in the user's context before a supported
// capability can be selected.
func ResolveCapability(manifest capability.Manifest, value device.Device, question string) CapabilityResolution {
	return ResolveCapabilityWithContext(manifest, value, CapabilityDecisionContext{Question: question})
}

func ResolveCapabilityWithContext(manifest capability.Manifest, value device.Device, context CapabilityDecisionContext) CapabilityResolution {
	question := context.Question
	manifestID := manifest.ManifestID
	brandMatches := make([]capability.Capability, 0)
	exactMatches := make([]capability.Capability, 0)
	for _, candidate := range manifest.Capabilities {
		if sameIdentity(candidate.Scope.Brand, value.Brand) {
			brandMatches = append(brandMatches, candidate)
			if modelMatchesScope(candidate.Scope, value.Model) {
				exactMatches = append(exactMatches, candidate)
			}
		}
	}
	if len(exactMatches) == 0 {
		if len(brandMatches) > 0 {
			return resolution(manifestID, capability.StatusNeedsClarification, "该品牌已有受控能力，但当前型号尚未精确匹配。", nil, []string{"请补充完整型号（包含变体或版本后缀）。", "请确认当前固件族，例如 Klipper 或 Prusa Buddy。"})
		}
		return resolution(manifestID, capability.StatusBoundary, "当前设备组合不在已发布能力范围内，不能用相似型号资料替代。", nil, nil)
	}
	if questionContainsBoundaryMarker(question) {
		return resolution(manifestID, capability.StatusBoundary, "当前问题包含已发布能力未覆盖的故障边界，不能用配置或校准资料替代。", nil, nil)
	}
	firmwareMentions := firmwareMentions(question)
	if len(firmwareMentions) > 1 {
		return resolution(manifestID, capability.StatusBoundary, "用户同时提到多个固件族，适用范围无法安全确定。", nil, nil)
	}

	intentMatches := make([]capability.Capability, 0, len(exactMatches))
	for _, candidate := range exactMatches {
		if context.ConfirmedIntent == candidate.Intent || intentMatchesQuestion(candidate.Intent, question) {
			intentMatches = append(intentMatches, candidate)
		}
	}
	if len(intentMatches) == 0 {
		return resolution(manifestID, capability.StatusNeedsClarification, "型号已匹配，但问题意图尚未落入已发布能力切片。", nil, []string{"请说明是配置组织、故障码范围还是运动校准问题。"})
	}
	if len(intentMatches) > 1 {
		return resolution(manifestID, capability.StatusNeedsClarification, "当前描述同时匹配多个能力切片，需要先确认问题类型。", nil, []string{"请只选择一个问题类型：配置组织、故障码范围或运动校准。"})
	}

	selected := intentMatches[0]
	if len(firmwareMentions) == 0 && strings.TrimSpace(context.ConfirmedFirmwareFamily) != "" {
		firmwareMentions = []string{compactIdentity(context.ConfirmedFirmwareFamily)}
	}
	if len(firmwareMentions) == 1 && !sameIdentity(firmwareMentions[0], selected.Scope.FirmwareFamily) {
		return resolution(manifestID, capability.StatusBoundary, "用户明确提到的固件族与该能力的适用范围不一致。", nil, nil)
	}
	if len(firmwareMentions) == 0 {
		return resolution(manifestID, capability.StatusNeedsClarification, "该能力要求先确认固件族，避免把固件生态资料误用于其他设备。", &selected, []string{"请确认当前固件族和主要版本，例如 Klipper 或 Prusa Buddy。"})
	}
	return resolution(manifestID, capability.StatusSupported, "型号、问题意图和固件族均与已发布能力匹配。", &selected, nil)
}

func resolution(manifestID string, status capability.Status, reason string, selected *capability.Capability, questions []string) CapabilityResolution {
	summary := diagnosis.CapabilitySummary{
		SchemaVersion: capability.SchemaVersion,
		ManifestID:    manifestID,
		Status:        status,
		Reason:        reason,
		NextQuestions: append([]string(nil), questions...),
	}
	if selected != nil {
		summary.CapabilityID = selected.ID
		summary.Intent = selected.Intent
		scope := selected.Scope
		summary.Scope = &scope
	}
	return CapabilityResolution{Summary: summary, Capability: selected}
}

func sameIdentity(left, right string) bool {
	return compactIdentity(left) == compactIdentity(right)
}

func compactIdentity(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.NewReplacer(" ", "", "-", "", "_", "", ".", "").Replace(value)
	return value
}

func modelMatchesScope(scope capability.Scope, model string) bool {
	if sameIdentity(scope.Model, model) {
		return true
	}
	for _, alias := range scope.ModelAliases {
		if sameIdentity(alias, model) {
			return true
		}
	}
	return false
}

func intentMatchesQuestion(intent, question string) bool {
	value := strings.ToLower(strings.TrimSpace(question))
	keywords := map[string][]string{
		"configuration_organization":   {"配置如何组织", "配置文件如何组织", "配置文件应如何组织", "配置结构", "config organization", "configuration organization", "config structure", "configuration structure"},
		"buddy_error_code_scope":       {"错误码", "错误代码", "故障码", "error code", "buddy"},
		"motion_calibration_reference": {"运动校准", "运动系统校准", "motion calibration", "motion system calibration", "步进校准"},
	}
	// Failure symptoms are explicit boundary claims, not configuration
	// organization claims. Keeping these negative markers before the positive
	// keyword list prevents a coverage_gap question such as “配置 Klipper 后
	// 无法连接 MCU” from being routed to the configuration capability.
	if questionContainsBoundaryMarker(value) {
		return false
	}
	for _, keyword := range keywords[intent] {
		if strings.Contains(value, keyword) {
			return true
		}
	}
	return false
}

func questionContainsBoundaryMarker(question string) bool {
	value := strings.ToLower(strings.TrimSpace(question))
	for _, marker := range []string{"无法连接", "连接失败", "cannot connect", "connection failed", "mcu"} {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return false
}

func firmwareMentions(question string) []string {
	value := strings.ToLower(strings.TrimSpace(question))
	candidates := []struct {
		marker string
		value  string
	}{
		{marker: "prusa_buddy", value: "prusa_buddy"},
		{marker: "prusa buddy", value: "prusa_buddy"},
		{marker: "buddy", value: "prusa_buddy"},
		{marker: "klipper", value: "klipper"},
		{marker: "marlin", value: "marlin"},
		{marker: "reprapfirmware", value: "reprapfirmware"},
		{marker: "reprap firmware", value: "reprapfirmware"},
	}
	seen := make(map[string]struct{}, len(candidates))
	result := make([]string, 0, 2)
	for _, candidate := range candidates {
		if strings.Contains(value, candidate.marker) {
			if _, exists := seen[candidate.value]; exists {
				continue
			}
			seen[candidate.value] = struct{}{}
			result = append(result, candidate.value)
		}
	}
	return result
}

func capabilityGateResult(value CapabilityResolution) diagnosis.Result {
	shouldEscalate := value.Summary.Status == capability.StatusBoundary
	result := diagnosis.Result{
		Summary:            value.Summary.Reason,
		Evidence:           []string{},
		Steps:              []string{"请先补充范围问题中的信息；系统会在同一诊断会话中继续判断。"},
		UserSteps:          []string{"在范围和证据确认前，不要执行高温、运动或固件写入操作。"},
		Risks:              []string{"当前没有足够的已发布能力范围或证据支持设备操作。"},
		MissingInformation: append([]string(nil), value.Summary.NextQuestions...),
		NextQuestions:      append([]string(nil), value.Summary.NextQuestions...),
		Uncertainty:        []string{value.Summary.Reason},
		ShouldEscalate:     shouldEscalate,
		HandoffReason:      map[bool]string{true: "capability_boundary", false: ""}[shouldEscalate],
		Citations:          []diagnosis.Citation{},
	}
	result.Capability = &value.Summary
	result.EvidenceAssessment = assessEvidence(&value, nil)
	return result
}

func applyCapabilityMetadata(result *diagnosis.Result, value *CapabilityResolution, assessment *diagnosis.EvidenceAssessment) {
	if value == nil {
		return
	}
	summary := value.Summary
	summary.NextQuestions = append([]string(nil), value.Summary.NextQuestions...)
	if value.Summary.Scope != nil {
		scope := *value.Summary.Scope
		summary.Scope = &scope
	}
	result.Capability = &summary
	if assessment == nil {
		assessment = assessEvidence(value, result.Citations)
	}
	result.EvidenceAssessment = assessment
}

func allowsClarificationWithoutCitation(value *CapabilityResolution) bool {
	return value != nil && value.Summary.Status == capability.StatusNeedsClarification
}
