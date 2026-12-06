import { Component, type ErrorInfo, type ReactNode } from 'react';
import styles from './ErrorBoundary.module.css';

type ErrorBoundaryProps = {
  children: ReactNode;
};

type ErrorBoundaryState = {
  hasError: boolean;
};

/**
 * Top-level error boundary. Prevents a render-time throw (e.g. in markdown
 * rendering or decryption) from collapsing the whole app to a blank screen.
 */
export class ErrorBoundary extends Component<ErrorBoundaryProps, ErrorBoundaryState> {
  constructor(props: ErrorBoundaryProps) {
    super(props);
    this.state = { hasError: false };
  }

  static getDerivedStateFromError(): ErrorBoundaryState {
    return { hasError: true };
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    // Surface for diagnostics without leaking details to the UI.
    console.error('Unhandled render error:', error, info.componentStack);
  }

  private handleReload = (): void => {
    window.location.reload();
  };

  render(): ReactNode {
    if (!this.state.hasError) {
      return this.props.children;
    }

    return (
      <div className={styles.shell} role="alert">
        <div className={styles.card}>
          <p className="kicker">Unexpected Error</p>
          <h1 className={styles.title}>出了点问题</h1>
          <p className={styles.lead}>
            页面遇到了意外错误。你的消息与密钥仍安全地保存在本地，重新加载即可恢复。
          </p>
          <button className="primary-btn" onClick={this.handleReload} type="button">
            重新加载
          </button>
        </div>
      </div>
    );
  }
}
