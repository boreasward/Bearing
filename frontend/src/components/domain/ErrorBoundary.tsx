// A part of the page that fails to render shows that it did, with a retry, instead of taking the whole page down.
import { Component, type ReactNode } from 'react'
import { DataBlock } from './DataBlock'

type Props = {
  /** When this changes (another address, another call) the failed part is tried again. */
  resetKey?: string
  className?: string
  children: ReactNode
}

export class ErrorBoundary extends Component<Props, { failed: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  componentDidUpdate(previous: Props) {
    if (this.state.failed && previous.resetKey !== this.props.resetKey) this.setState({ failed: false })
  }

  render() {
    if (!this.state.failed) return this.props.children
    return (
      <div className={this.props.className}>
        <DataBlock state="error" message="这部分内容显示出错" onRetry={() => this.setState({ failed: false })} />
      </div>
    )
  }
}
