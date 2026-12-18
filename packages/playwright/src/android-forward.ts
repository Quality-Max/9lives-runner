import type {TargetContext} from './targets';

type Run = (args: string[], c: TargetContext) => Promise<string>;
export type AndroidForward = {local: string; remote: string};

// ADB can include daemon diagnostics alongside the allocated port. Never
// guess between multiple candidates or accept the allocation request (0).
export function allocatedPort(output: string) {
  const ports = output.split(/\r?\n/).map(line => line.trim())
    .filter(line => /^[1-9]\d{0,4}$/.test(line) && Number(line) <= 65535);
  return ports.length === 1 ? ports[0] : undefined;
}

// Only pass forwards allocated by this attempt. ADB removes by local port
// alone, so recheck both endpoints immediately before each removal.
export async function releaseForward(run: Run, c: TargetContext, serial: string, forward: AndroidForward) {
  const list = () => run(['forward', '--list'], c);
  let rows: string;
  try { rows = await list(); }
  catch (error) {
    if (c.signal.aborted || Date.now() >= c.deadlineMs) throw error;
    rows = await list();
  }
  for (const row of rows.split('\n')) {
    const fields = row.trim().split(/\s+/);
    if (fields.length === 3 && fields[0] === serial && fields[1] === forward.local && fields[2] === forward.remote) {
      await run(['forward', '--remove', forward.local], c);
      return;
    }
  }
}
