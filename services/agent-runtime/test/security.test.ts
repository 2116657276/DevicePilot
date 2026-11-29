import { describe, expect, it } from "vitest";

import { assertExactToolSet, EXPECTED_KNOWLEDGE_TOOLS } from "../src/security.js";

describe("runtime tool boundary", () => {
  it("accepts exactly the seven read-only knowledge tools", () => {
    expect(() => assertExactToolSet([...EXPECTED_KNOWLEDGE_TOOLS])).not.toThrow();
  });

  it.each(["bash", "read", "write", "edit", "grep", "find", "ls", "fetch_url"])(
    "fails readiness when %s becomes visible",
    (name) => {
      expect(() => assertExactToolSet([...EXPECTED_KNOWLEDGE_TOOLS, name])).toThrow(/unexpected/i);
    },
  );

  it("fails readiness when a required tool is missing", () => {
    expect(() => assertExactToolSet(EXPECTED_KNOWLEDGE_TOOLS.slice(1))).toThrow(/missing/i);
  });
});
