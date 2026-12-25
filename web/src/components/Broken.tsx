import { Component, type ReactNode } from "react";
import { Lamp } from "./Lamp";
import { ReportProblem } from "./ReportProblem";

interface Props {
  /** Another page starts afresh. */
  path?: string;
  children: ReactNode;
}

/** A mistake in a page: what happened and two ways on, instead of a white screen. */
export class Broken extends Component<Props, { message?: string; reporting: boolean }> {
  state = { message: undefined as string | undefined, reporting: false };

  static getDerivedStateFromError(error: unknown) {
    return { message: error instanceof Error ? error.message : String(error) };
  }

  componentDidUpdate(before: Props) {
    if (this.state.message !== undefined && before.path !== this.props.path) this.setState({ message: undefined, reporting: false });
  }

  render() {
    const { message, reporting } = this.state;
    if (message === undefined) return this.props.children;
    const report = (open: boolean) => this.setState({ reporting: open });
    return (
      <div className="page">
        <section className="card failure" role="alert">
          <p>
            <Lamp state="danger" label="This page stopped working" />
          </p>
          <p>It is a mistake in Machinarchy, not in your hosts. What runs on them goes on.</p>
          <details className="in-terminal">
            <summary>What the browser says</summary>
            <code className="small">{message}</code>
          </details>
          <div className="chips">
            <button type="button" className="btn btn-sm" onClick={() => window.location.reload()}>
              Reload the page
            </button>
            <button type="button" className="btn btn-ghost btn-sm" onClick={() => report(true)}>
              Report a problem
            </button>
          </div>
        </section>
        {reporting && <ReportProblem onClose={() => report(false)} />}
      </div>
    );
  }
}
