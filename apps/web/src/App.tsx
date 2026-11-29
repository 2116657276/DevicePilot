import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useState } from "react";
import { BrowserRouter } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { AppErrorBoundary } from "./app/AppErrorBoundary";
import { api, setUnauthorizedHandler, type User } from "./api/client";
import { AuthPage } from "./features/auth/AuthPage";

const AuthenticatedApp = lazy(() => import("./app/AuthenticatedApp").then(({ AuthenticatedApp: page }) => ({ default: page })));

export type AuthState = { token: string; user: User };

export default function App() {
  const [auth, setAuth] = useState<AuthState>();
  const queryClient = useQueryClient();
  useLayoutEffect(() => {
    if (!auth) queryClient.clear();
  }, [auth, queryClient]);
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
    <BrowserRouter>
      {auth ? (
        <Suspense fallback={<section className="route-loading" aria-live="polite" aria-label="正在打开工作台"><span className="route-loading-mark" aria-hidden="true" /><span>正在打开工作台…</span></section>}>
          <AuthenticatedApp auth={auth} onLogout={logout} />
        </Suspense>
      ) : (
        <AppErrorBoundary><AuthPage onAuthenticated={setAuth} /></AppErrorBoundary>
      )}
    </BrowserRouter>
  );
}
