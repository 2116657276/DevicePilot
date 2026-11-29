import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { api, displayApiError } from "../../api/client";
import type { AuthState } from "../../App";

export function AuthPage({ onAuthenticated }: { onAuthenticated: (auth: AuthState) => void }) {
  const navigate = useNavigate();
  const [mode, setMode] = useState<"login" | "register">("login");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function submit() {
    setBusy(true);
    setError("");
    try {
      if (mode === "register") await api.register({ email: email.trim(), password, displayName: displayName.trim() });
      const result = await api.login({ email: email.trim(), password });
      onAuthenticated({ token: result.sessionToken, user: result.user });
      navigate("/workspace", { replace: true });
    } catch (submitError) {
      setError(displayApiError(submitError));
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="auth-page">
      <section className="auth-introduction">
        <div className="auth-brand"><span className="brand-mark">DC</span><span>DeviceCopilot</span></div>
        <div className="auth-intro-copy">
          <p className="header-eyebrow">LOCAL EVIDENCE WORKBENCH</p>
          <h1>把诊断建议放回可核验的证据链里。</h1>
          <p>为设备诊断、人工交接和资料治理提供同一条受控工作路径。系统只给出带引用的建议，正式工单始终由人确认。</p>
        </div>
        <ul className="auth-proof-list" aria-label="系统能力">
          <li><span className="auth-proof-mark" aria-hidden="true">✓</span>固件与型号范围先行过滤</li>
          <li><span className="auth-proof-mark" aria-hidden="true">✓</span>引用、人工接管与工单确认分离</li>
          <li><span className="auth-proof-mark" aria-hidden="true">✓</span>管理员可审计资料与评测状态</li>
        </ul>
      </section>
      <section className="auth-form-pane">
        <section className="auth-card" aria-labelledby="auth-title">
          <p className="header-eyebrow">{mode === "login" ? "WELCOME BACK" : "LOCAL ACCOUNT"}</p>
          <h2 id="auth-title">{mode === "login" ? "进入工作台" : "创建本机账号"}</h2>
          <p className="auth-card-description">{mode === "login" ? "使用本机账号继续诊断或资料治理工作。" : "账号仅用于本机演示与权限边界验证。"}</p>
          {error && <div className="form-alert" role="alert">{error}</div>}
          <form onSubmit={(event) => { event.preventDefault(); void submit(); }}>
            <div className="auth-form-fields">
              {mode === "register" && <label className="auth-field" htmlFor="display-name"><span>显示名称</span><input id="display-name" aria-label="显示名称" autoComplete="name" placeholder="显示名称" value={displayName} onChange={(event) => setDisplayName(event.target.value)} /></label>}
              <label className="auth-field" htmlFor="email"><span>邮箱</span><input id="email" aria-label="邮箱" autoComplete="email" inputMode="email" placeholder="name@example.test" value={email} onChange={(event) => setEmail(event.target.value)} /></label>
              <label className="auth-field" htmlFor="password"><span>密码</span><input id="password" aria-label="密码" type="password" autoComplete={mode === "login" ? "current-password" : "new-password"} minLength={12} placeholder="密码（至少 12 位）" value={password} onChange={(event) => setPassword(event.target.value)} /></label>
              <button type="submit" className="auth-submit" aria-busy={busy} disabled={busy || !email.trim() || !password || (mode === "register" && !displayName.trim())}>
                {busy ? "正在验证…" : mode === "login" ? "登录并进入工作台" : "创建并登录"}
              </button>
              <button type="button" className="auth-mode-toggle" onClick={() => { setMode((value) => value === "login" ? "register" : "login"); setError(""); }}>
                {mode === "login" ? "创建本地账号" : "已有账号，返回登录"}
              </button>
            </div>
          </form>
        </section>
      </section>
    </main>
  );
}
