import { describe, expect, it } from "vitest";
import { DEMO_PRODUCTS } from "./catalog";

describe("workspace demo catalog", () => {
  it("marks boundary entries explicitly instead of presenting them as full coverage", () => {
    const boundary = DEMO_PRODUCTS.filter((product) => product.boundary);

    expect(boundary.length).toBeGreaterThan(0);
    expect(boundary.every((product) => product.coverage !== "完整型号")).toBe(true);
  });
});
