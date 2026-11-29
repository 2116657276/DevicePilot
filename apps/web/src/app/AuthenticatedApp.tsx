import { lazy, Suspense } from "react";
import { Navigate, Outlet, Route, Routes, useLocation } from "react-router-dom";
import { App as AntApp, ConfigProvider, Skeleton } from "antd";
import type { AuthState } from "../App";
import { AppShell } from "./AppShell";
import { AppErrorBoundary } from "./AppErrorBoundary";
import { appTheme } from "./theme";
import "antd/dist/reset.css";

const DiagnosticWorkspace = lazy(() => import("../features/workspace/DiagnosticWorkspace").then(({ DiagnosticWorkspace: page }) => ({ default: page })));
const OperationsPage = lazy(() => import("../features/operations/OperationsPage").then(({ OperationsPage: page }) => ({ default: page })));
const WorkOrderQueuePage = lazy(() => import("../features/work-orders/WorkOrderQueuePage").then(({ WorkOrderQueuePage: page }) => ({ default: page })));

function AdminRoute({ user }: { user: AuthState["user"] }) {
  return user.role === "admin" ? <Outlet /> : <Navigate to="/workspace" replace />;
}

function StaffRoute({ user }: { user: AuthState["user"] }) {
  return ["support_agent", "technician", "admin"].includes(user.role) ? <Outlet /> : <Navigate to="/workspace" replace />;
}

function RouteLoading({ label }: { label: string }) {
  return (
    <section className="route-loading" aria-busy="true" aria-label={label}>
      <Skeleton active title={{ width: "38%" }} paragraph={{ rows: 4 }} />
      <span>{label}…</span>
    </section>
  );
}

export function AuthenticatedApp({ auth, onLogout }: { auth: AuthState; onLogout: () => Promise<void> }) {
  const location = useLocation();
  return (
    <ConfigProvider theme={appTheme}>
      <AntApp>
        <AppShell auth={auth} onLogout={onLogout}>
          <AppErrorBoundary resetKey={location.pathname}>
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
          </AppErrorBoundary>
        </AppShell>
      </AntApp>
    </ConfigProvider>
  );
}
