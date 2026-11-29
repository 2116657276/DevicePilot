import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AppErrorBoundary } from "./AppErrorBoundary";

let shouldThrow = true;

function UnstableContent() {
  if (shouldThrow) throw new Error("expected render failure");
  return <p>页面已恢复</p>;
}

describe("AppErrorBoundary", () => {
  afterEach(() => {
    shouldThrow = true;
    vi.restoreAllMocks();
  });

  it("shows a recoverable page fallback without exposing the render error", () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    render(<AppErrorBoundary><UnstableContent /></AppErrorBoundary>);

    expect(screen.getByRole("main", { name: "页面错误" })).toBeInTheDocument();
    expect(screen.getByText("页面暂时无法显示")).toBeInTheDocument();
    expect(screen.queryByText("expected render failure")).not.toBeInTheDocument();

    shouldThrow = false;
    fireEvent.click(screen.getByRole("button", { name: "重新尝试" }));
    expect(screen.getByText("页面已恢复")).toBeInTheDocument();
  });
});
