import { CopyButton } from './copy-button';

export function Command({ label, value }: { label: string; value: string }) {
  return <div className="command-card"><span className="command-label">{label}</span><div><code>{value}</code><CopyButton value={value} /></div></div>;
}
