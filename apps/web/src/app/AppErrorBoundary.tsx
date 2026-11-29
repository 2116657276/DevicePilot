import { Component, type ErrorInfo, type ReactNode } from "react";

type AppErrorBoundaryProps = {
  children: ReactNode;
  resetKey?: string;
};

type AppErrorBoundaryState = {
  hasError: boolean;
};

export class AppErrorBoundary extends Component<AppErrorBoundaryProps, AppErrorBoundaryState> {
  state: AppErrorBoundaryState = { hasError: false };

  static getDerivedStateFromError(): AppErrorBoundaryState {
    return { hasError: true };
  }

  componentDidCatch(_error: Error, _errorInfo: ErrorInfo) {
    // React reports the original error to the development console. Do not persist user content here.
  }

  componentDidUpdate(previousProps: AppErrorBoundaryProps) {
    if (this.state.hasError && previousProps.resetKey !== this.props.resetKey) {
      this.setState({ hasError: false });
    }
  }

  retry = () => {
    this.setState({ hasError: false });
  };

  render() {
    if (this.state.hasError) {
      return (
        <main className="route-error-boundary" aria-label="页面错误">
          <section className="route-error-content" role="alert">
            <p className="header-eyebrow">DISPLAY RECOVERY</p>
            <h1>页面暂时无法显示</h1>
            <p>页面内容未能正常加载。你可以重试，或从左侧导航切换到其他工作区。</p>
            <button type="button" className="auth-submit" onClick={this.retry}>重新尝试</button>
          </section>
        </main>
      );
    }

    return this.props.children;
  }
}
