import { lazy, Suspense, useCallback, useEffect, useState } from "react";
import { BrowserRouter, Navigate, Outlet, Route, Routes } from "react-router-dom";
import { App as AntApp, ConfigProvider, Spin } from "antd";
import { useQueryClient } from "@tanstack/react-query";
import { AppShell } from "./app/AppShell";
import { api, setUnauthorizedHandler, type User } from "./api/client";
import { AuthPage } from "./features/auth/AuthPage";

const DiagnosticWorkspace = lazy(() => import("./features/workspace/DiagnosticWorkspace").then(({ DiagnosticWorkspace: page }) => ({ default: page })));
const OperationsPage = lazy(() => import("./features/operations/OperationsPage").then(({ OperationsPage: page }) => ({ default: page })));
const WorkOrderQueuePage = lazy(() => import("./features/work-orders/WorkOrderQueuePage").then(({ WorkOrderQueuePage: page }) => ({ default: page })));

export type AuthState = { token: string; user: User };

const theme = {
  token: {
    colorPrimary: "#1C6A62",
    colorInfo: "#1C6A62",
    colorSuccess: "#277A6A",
    colorWarning: "#B96D1B",
    colorError: "#B7474A",
    colorText: "#172435",
    colorTextSecondary: "#4D6074",
    colorBorder: "#DCE3EA",
    colorBgLayout: "#F3F5F7",
    colorBgContainer: "#FFFFFF",
    borderRadius: 8,
    fontFamily: 'Inter, ui-sans-serif, -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif',
  },
  components: {
    Button: { controlHeight: 36, fontWeight: 600 },
    Card: { paddingLG: 20 },
    Input: { controlHeight: 38 },
    Menu: { itemBorderRadius: 6 },
  },
};

function AdminRoute({ user }: { user: User }) {
  return user.role === "admin" ? <Outlet /> : <Navigate to="/workspace" replace />;
}

function StaffRoute({ user }: { user: User }) {
  return ["support_agent", "technician", "admin"].includes(user.role) ? <Outlet /> : <Navigate to="/workspace" replace />;
}

function RouteLoading({ label }: { label: string }) {
  return <section className="route-loading" aria-label={label}><Spin /><span>{label}…</span></section>;
}

function AuthenticatedApp({ auth, onLogout }: { auth: AuthState; onLogout: () => Promise<void> }) {
  return (
    <AppShell auth={auth} onLogout={onLogout}>
      <Routes>
        <Route path="/workspace" element={<Suspense fallback={<RouteLoading label="正在加载诊断工作台" />}><DiagnosticWorkspace auth={auth} /></Suspense>} />
        <Route element={<AdminRoute user={auth.user} />}>
          <Route path="/operations" element={<Suspense fallback={<RouteLoading label="正在加载资料控制台" />}><OperationsPage auth={auth} /></Suspense>} />
        </Route>
        <Route element={<StaffRoute user={auth.user} />}>
          <Route path="/work-orders" element={<Suspense fallback={<RouteLoading label="正在加载客服队列" />}><WorkOrderQueuePage auth={auth} /></Suspense>} />
        </Route>
        <Route path="/login" element={<Navigate to="/workspace" replace />} />
        <Route path="*" element={<Navigate to="/workspace" replace />} />
      </Routes>
    </AppShell>
  );
}

export default function App() {
  const [auth, setAuth] = useState<AuthState>();
  const queryClient = useQueryClient();
  const expireSession = useCallback(() => {
    setAuth(undefined);
    queryClient.clear();
  }, [queryClient]);

  useEffect(() => {
    setUnauthorizedHandler(expireSession);
    return () => setUnauthorizedHandler(undefined);
  }, [expireSession]);

  async function logout() {
    if (auth) {
      try {
        await api.logout(auth.token);
      } catch {
        // Removing the local session is still safe when the API session expired.
      }
    }
    expireSession();
  }

  return (
    <ConfigProvider theme={theme}>
      <AntApp>
        <BrowserRouter>
          {auth ? (
            <AuthenticatedApp auth={auth} onLogout={logout} />
          ) : (
            <Routes>
              <Route path="*" element={<AuthPage onAuthenticated={setAuth} />} />
            </Routes>
          )}
        </BrowserRouter>
      </AntApp>
    </ConfigProvider>
  );
}
