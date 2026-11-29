import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import type { AuthState } from "../App";
import { AppShell } from "./AppShell";

function renderShell(role: AuthState["user"]["role"]) {
  const auth: AuthState = { token: "session", user: { id: "user", email: "user@example.test", displayName: "本机用户", role } };
  return render(<MemoryRouter initialEntries={["/workspace"]}><AppShell auth={auth} onLogout={vi.fn()}><div>受保护内容</div></AppShell></MemoryRouter>);
}

describe("AppShell", () => {
  it("does not advertise the operations console to a customer", async () => {
    renderShell("customer");
    await waitFor(() => expect(screen.getAllByText("诊断工作台").length).toBeGreaterThan(0));
    expect(screen.queryByText("质量与资料")).not.toBeInTheDocument();
    expect(screen.queryByText("客服队列")).not.toBeInTheDocument();
  });

  it("adds the operations console only for an administrator", async () => {
    renderShell("admin");
    await waitFor(() => expect(screen.getByText("质量与资料")).toBeInTheDocument());
    expect(screen.getByText("客服队列")).toBeInTheDocument();
  });

  it("shows the customer service queue to support staff", async () => {
    renderShell("support_agent");
    await waitFor(() => expect(screen.getByText("客服队列")).toBeInTheDocument());
    expect(screen.queryByText("质量与资料")).not.toBeInTheDocument();
  });
});
