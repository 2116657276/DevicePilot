export const EXPECTED_KNOWLEDGE_TOOLS = [
  "get_device_context",
  "lookup_fault_code",
  "search_knowledge",
  "get_document_section",
  "search_approved_cases",
  "resolve_device_model",
  "list_supported_models",
] as const;

export type KnowledgeToolName = (typeof EXPECTED_KNOWLEDGE_TOOLS)[number];

export function assertExactToolSet(actual: readonly string[]): void {
  const expected = new Set<string>(EXPECTED_KNOWLEDGE_TOOLS);
  const observed = new Set(actual);
  const unexpected = [...observed].filter((name) => !expected.has(name));
  const missing = [...expected].filter((name) => !observed.has(name));
  if (unexpected.length > 0) throw new Error(`unexpected runtime tools: ${unexpected.sort().join(",")}`);
  if (missing.length > 0) throw new Error(`missing runtime tools: ${missing.sort().join(",")}`);
  if (observed.size !== actual.length) throw new Error("unexpected duplicate runtime tool");
}
