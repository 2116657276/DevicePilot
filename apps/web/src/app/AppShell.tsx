import { useState, type ReactNode } from "react";
import { Alert, Button, Layout, Menu, Space, Tag, Typography } from "antd";
import { AuditOutlined, CustomerServiceOutlined, LogoutOutlined, MenuFoldOutlined, MenuUnfoldOutlined, ToolOutlined } from "@ant-design/icons";
import { useLocation, useNavigate } from "react-router-dom";
import type { AuthState } from "../App";

const { Header, Content, Sider } = Layout;
const isFixtureDemo = import.meta.env.VITE_DEMO_MODE === "true";

function roleLabel(role: AuthState["user"]["role"]) {
  return { admin: "管理员", support_agent: "客服", technician: "工程师", customer: "用户" }[role] ?? role;
}

export function AppShell({ auth, children, onLogout }: { auth: AuthState; children: ReactNode; onLogout: () => Promise<void> }) {
  const location = useLocation();
  const navigate = useNavigate();
  const [collapsed, setCollapsed] = useState(false);
  const [busy, setBusy] = useState(false);
  const isOperations = location.pathname.startsWith("/operations");
  const isWorkOrders = location.pathname.startsWith("/work-orders");
  const canAccessQueue = ["support_agent", "technician", "admin"].includes(auth.user.role);
  const items = [
    { key: "/workspace", icon: <ToolOutlined />, label: "诊断工作台" },
    ...(canAccessQueue ? [{ key: "/work-orders", icon: <CustomerServiceOutlined />, label: "客服队列" }] : []),
    ...(auth.user.role === "admin" ? [{ key: "/operations", icon: <AuditOutlined />, label: "质量与资料" }] : []),
  ];

  async function logout() {
    setBusy(true);
    try {
      await onLogout();
    } finally {
      setBusy(false);
    }
  }

  return (
    <Layout className="product-shell">
      <Sider className="product-sider" breakpoint="lg" collapsedWidth="0" collapsible collapsed={collapsed} trigger={null} onBreakpoint={(broken) => setCollapsed(broken)}>
        <div className="brand-lockup" aria-label="DeviceCopilot">
          <span className="brand-mark">DC</span>
          <span className="brand-copy"><strong>DeviceCopilot</strong><small>Evidence operations</small></span>
        </div>
        <nav aria-label="主导航">
          <Menu className="main-nav" mode="inline" theme="dark" selectedKeys={[isOperations ? "/operations" : isWorkOrders ? "/work-orders" : "/workspace"]} items={items} onClick={({ key }) => navigate(key)} />
        </nav>
        <div className="sider-footnote">
          <span className="sider-status-dot" aria-hidden="true" />本机只读知识链路
        </div>
      </Sider>
      <Layout>
        <Header className="product-header">
          <Space size="middle">
            <Button className="nav-collapse" type="text" aria-label={collapsed ? "展开导航" : "收起导航"} icon={collapsed ? <MenuUnfoldOutlined /> : <MenuFoldOutlined />} onClick={() => setCollapsed((value) => !value)} />
            <div>
              <Typography.Text className="header-eyebrow">WORKSPACE</Typography.Text>
              <Typography.Text className="header-page-title">{isOperations ? "质量与资料" : isWorkOrders ? "客服队列" : "诊断工作台"}</Typography.Text>
            </div>
          </Space>
          <Space size="middle" className="header-user-block">
            <div className="header-user-copy"><Typography.Text strong>{auth.user.displayName}</Typography.Text><Typography.Text type="secondary">{auth.user.email}</Typography.Text></div>
            <Tag className="role-tag">{roleLabel(auth.user.role)}</Tag>
            <Button icon={<LogoutOutlined />} onClick={() => void logout()} loading={busy}>退出</Button>
          </Space>
        </Header>
        <Content className="product-content">
          {isFixtureDemo && (
            <Alert
              className="fixture-demo-notice"
              type="info"
              showIcon
              message="本机 Fixture 演示"
              description="当前页面使用固定的受控旅程与已审核证据验证工作流；它不代表生产模型质量、完整设备覆盖范围或 SLA。"
            />
          )}
          {children}
        </Content>
      </Layout>
    </Layout>
  );
}
