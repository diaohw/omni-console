import React from "react";

interface Props {
  children: React.ReactNode;
}

interface State {
  error: Error | null;
}

/** 全局渲染错误边界：避免白屏，直接展示错误信息便于定位。 */
export default class ErrorBoundary extends React.Component<Props, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, info: React.ErrorInfo) {
    console.error("[AppRenderError]", error, info.componentStack);
  }

  render() {
    const { error } = this.state;
    if (!error) return this.props.children;

    return (
      <div className="mx-auto max-w-3xl p-8">
        <h2 className="text-lg font-semibold text-danger">页面渲染出错</h2>
        <p className="mt-2 text-sm text-content-secondary">{error.message}</p>
        <pre className="mt-4 max-h-80 overflow-auto whitespace-pre-wrap rounded-lg border border-line bg-surface-panel p-3 font-mono text-xs text-content-secondary">
          {error.stack}
        </pre>
        <div className="mt-4 flex gap-2">
          <button
            type="button"
            onClick={() => {
              this.setState({ error: null });
              window.location.reload();
            }}
            className="cursor-pointer rounded-lg bg-primary px-4 py-2 text-sm text-white"
          >
            重新加载
          </button>
          <button
            type="button"
            onClick={() => this.setState({ error: null })}
            className="cursor-pointer rounded-lg border border-line px-4 py-2 text-sm text-content"
          >
            尝试继续
          </button>
        </div>
      </div>
    );
  }
}
