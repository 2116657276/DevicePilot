import { useState } from "react";
import { Alert, Button, Card, Input, Space, Typography } from "antd";
import { ArrowRightOutlined, SafetyCertificateOutlined } from "@ant-design/icons";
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
          <Typography.Text className="header-eyebrow">LOCAL EVIDENCE WORKBENCH</Typography.Text>
          <Typography.Title>把诊断建议放回可核验的证据链里。</Typography.Title>
          <Typography.Paragraph>为设备诊断、人工交接和资料治理提供同一条受控工作路径。系统只给出带引用的建议，正式工单始终由人确认。</Typography.Paragraph>
        </div>
        <div className="auth-proof-list" aria-label="系统能力">
          <p><SafetyCertificateOutlined /> 固件与型号范围先行过滤</p>
          <p><SafetyCertificateOutlined /> 引用、人工接管与工单确认分离</p>
          <p><SafetyCertificateOutlined /> 管理员可审计资料与评测状态</p>
        </div>
      </section>
      <section className="auth-form-pane">
        <Card className="auth-card" variant="borderless">
          <Typography.Text className="header-eyebrow">{mode === "login" ? "WELCOME BACK" : "LOCAL ACCOUNT"}</Typography.Text>
          <Typography.Title level={2}>{mode === "login" ? "进入工作台" : "创建本机账号"}</Typography.Title>
          <Typography.Paragraph type="secondary">{mode === "login" ? "使用本机账号继续诊断或资料治理工作。" : "账号仅用于本机演示与权限边界验证。"}</Typography.Paragraph>
          {error && <Alert className="form-alert" type="error" showIcon message={error} />}
          <form onSubmit={(event) => { event.preventDefault(); void submit(); }}>
            <Space direction="vertical" size="middle" className="full-width">
              {mode === "register" && <Input aria-label="显示名称" autoComplete="name" placeholder="显示名称" value={displayName} onChange={(event) => setDisplayName(event.target.value)} />}
              <Input aria-label="邮箱" autoComplete="email" placeholder="name@example.test" value={email} onChange={(event) => setEmail(event.target.value)} />
              <Input.Password aria-label="密码" autoComplete={mode === "login" ? "current-password" : "new-password"} placeholder="密码（至少 12 位）" value={password} onChange={(event) => setPassword(event.target.value)} />
              <Button htmlType="submit" type="primary" block icon={<ArrowRightOutlined />} iconPosition="end" loading={busy} disabled={!email.trim() || !password || (mode === "register" && !displayName.trim())}>
                {mode === "login" ? "登录并进入工作台" : "创建并登录"}
              </Button>
              <Button type="link" block onClick={() => { setMode((value) => value === "login" ? "register" : "login"); setError(""); }}>
                {mode === "login" ? "创建本地账号" : "已有账号，返回登录"}
              </Button>
            </Space>
          </form>
        </Card>
      </section>
    </main>
  );
}
