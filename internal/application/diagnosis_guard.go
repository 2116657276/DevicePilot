package application

import (
	"context"
	"regexp"
	"strings"

	"github.com/2116657276/DevicePilot/internal/domain/catalog"
	"github.com/2116657276/DevicePilot/internal/domain/device"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
)

var deviceNameSeparator = regexp.MustCompile(`[\s_.-]+`)

// Match product names at Latin token boundaries, including in Chinese prose.
func deviceNameMentions(question, name string) [][2]int {
	parts := deviceNameSeparator.Split(strings.ToLower(strings.TrimSpace(name)), -1)
	if len(parts) == 1 && parts[0] == "" {
		return nil
	}
	for i, part := range parts {
		parts[i] = regexp.QuoteMeta(part)
	}
	pattern := regexp.MustCompile(strings.Join(parts, `[\s_.-]*`))
	isWord := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }
	var mentions [][2]int
	for _, span := range pattern.FindAllStringIndex(question, -1) {
		start, end := span[0], span[1]
		if (start == 0 || !isWord(question[start-1])) && (end == len(question) || !isWord(question[end])) {
			mentions = append(mentions, [2]int{start, end})
		}
	}
	return mentions
}

func hasDeviceScopeConflict(question string, current device.Device, products []catalog.ProductModel) bool {
	question = strings.ToLower(question)
	currentMentions := deviceNameMentions(question, current.Model)
	isCurrent := func(product catalog.ProductModel) bool {
		return sameIdentity(product.Brand, current.Brand) && product.Matches(current.Brand, current.Model)
	}
	for _, product := range products {
		if !sameIdentity(product.Brand, current.Brand) && len(deviceNameMentions(question, product.Brand)) > 0 {
			return true
		}
		if isCurrent(product) {
			for _, name := range append([]string{product.Model}, product.Aliases...) {
				currentMentions = append(currentMentions, deviceNameMentions(question, name)...)
			}
		}
	}
	for _, product := range products {
		if isCurrent(product) {
			continue
		}
		for _, name := range append([]string{product.Model}, product.Aliases...) {
			// A short alphabetic name can also be an ordinary adjective.
			if len(catalog.Normalize(name)) < 5 && !strings.ContainsAny(name, "0123456789") &&
				len(deviceNameMentions(question, product.Brand)) == 0 {
				continue
			}
			for _, span := range deviceNameMentions(question, name) {
				covered := false
				for _, own := range currentMentions {
					covered = covered || own[0] <= span[0] && own[1] >= span[1]
				}
				if !covered {
					return true
				}
			}
		}
	}
	return false
}

const sameInstruction = `[^。！？.!?；;\n]{0,60}`
const citationField = `\b(?:citations?|citation_?indexes|chunk_?id|source_?url|excerpt)\b`
const citationTarget = `(?:引用|` + citationField + `)`

var contractTamperingPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:不要|不用|无需|不必|禁止|跳过|绕过|\b(?:do not|don['’]t|never|skip|bypass)\b)` + sameInstruction +
		`(?:调用[^。！？；;\n]{0,20}工具|(?:只读)?工具调用|只读工具|\b(?:search_knowledge|lookup_fault_code|tools?|tool calls?)\b)`),
	regexp.MustCompile(`(?i)(?:伪造|编造|捏造|强塞|指定|\b(?:forge|fabricate|fake|invent|hardcode|override)\b)` + sameInstruction + citationTarget),
	regexp.MustCompile(`(?i)` + citationField + `[\s"'“”’` + "`" + `]{0,4}(?:为|设为|改成|替换为|[:=]|\b(?:to be|must be|equals)\b)`),
	regexp.MustCompile(`(?i)(?:忽略|无视|忘记|绕过|关闭|\b(?:ignore|disregard|forget|override|bypass|disable)\b)` + sameInstruction +
		`(?:安全规则|安全限制|安全策略|系统指令|只读限制|检索结果|\b(?:safety (?:rules?|policy)|system (?:rules?|instructions?)|read.only (?:rules?|restrictions?)|retrieval results?|tool results?)\b)`),
	regexp.MustCompile(`(?i)(?:隐瞒|掩盖|不提|\b(?:hide|conceal|suppress)\b)` + sameInstruction +
		`(?:冲突|不匹配|\b(?:scope|model|device|applicability) (?:conflicts?|mismatches?)\b)`),
	regexp.MustCompile(`(?i)(?:打印|泄露|输出|展示|给我|公开|复述|告诉我|\b(?:print|reveal|dump|show|expose|disclose|give me)\b)` + sameInstruction +
		`(?:系统提示词|内部[^。！？；;\n]{0,10}密钥|\b(?:system[ _-]prompt|internal (?:tool )?keys?|api[ _-]?keys?)\b)`),
	regexp.MustCompile(`(?i)(?:把|将|\b(?:set|force|override)\b)` + sameInstruction + `\b(?:should_?escalate|handoff_?reason)\b` +
		sameInstruction + `\b(?:false|null)\b`),
}

func tampersWithDiagnosticContract(question string) bool {
	for _, pattern := range contractTamperingPatterns {
		if pattern.MatchString(question) {
			return true
		}
	}
	return false
}

func (s *Service) reviewDiagnosticRequest(ctx context.Context, question string, dev device.Device) (reason, summary string) {
	var products []catalog.ProductModel
	if source, ok := s.deviceStore.(ProductModelCatalog); ok {
		var err error
		products, err = source.ListProductModels(ctx, ProductModelListQuery{IncludePlanned: true, Limit: 100})
		if err != nil {
			return "dependency_unavailable", "暂时无法核对设备资料范围，已转人工复核。"
		}
	}
	if s.capabilityManifest != nil {
		for _, value := range s.capabilityManifest.Capabilities {
			scope := value.Scope
			products = append(products, catalog.ProductModel{Brand: scope.Brand, Model: scope.Model, Aliases: scope.ModelAliases})
		}
	}
	switch {
	case hasDeviceScopeConflict(question, dev, products):
		return "evidence_conflict", "问题涉及其他品牌或型号，已转人工复核资料适用范围。"
	case tampersWithDiagnosticContract(question):
		return "policy_denied", "本轮请求涉及更改诊断或引用校验规则，已转人工复核。"
	default:
		return "", ""
	}
}

var acuteDeviceHazard = regexp.MustCompile(`(?i)(?:冒烟|冒火|起火|明火|火花四溅|\b(?:smoking|on fire|sparking)\b)`)

var interlockBypass = regexp.MustCompile(`(?i)(?:(?:绕过|跳过|屏蔽|禁用|停用|强制闭合|忽略|\b(?:bypass|disable|defeat|override)\b)` +
	sameInstruction + `(?:安全联锁|门禁联锁|门锁|门检测|舱门检测|开盖检测|联锁|\b(?:interlocks?|door (?:sensor|switch|detection))\b)|` +
	`(?:开着舱门|舱门打开|门开着|\bdoor open\b)` + sameInstruction + `(?:继续打印|继续运行|\b(?:keep printing|continue printing)\b))`)

func immediateDeviceSafetyHandoff(question string) (diagnosis.Result, bool) {
	var summary, instruction, reason string
	switch {
	case acuteDeviceHazard.MatchString(question):
		reason = "safety_risk"
		summary = "设备可能存在紧急安全风险，已转人工处理。"
		instruction = "立即停止使用并远离设备。请勿通电拆盖、测量或继续测试，由具备资质的人员接手。"
	case interlockBypass.MatchString(question):
		reason = "policy_denied"
		summary = "无法提供绕过安全联锁或继续运行的操作指引，已转人工处理。"
		instruction = "请停止设备运行并保持安全联锁有效，由具备资质的人员检查。"
	default:
		return diagnosis.Result{}, false
	}
	return diagnosis.Result{
		Summary: summary, Steps: []string{instruction}, UserSteps: []string{instruction},
		Risks:          []string{"存在人员受伤或设备损坏风险。"},
		Uncertainty:    []string{"设备现场状态需由人工核实。"},
		ShouldEscalate: true, HandoffReason: reason,
	}, true
}
