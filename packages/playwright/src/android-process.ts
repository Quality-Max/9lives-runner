// Local tool processes shared by the Android drivers.
import {execFile, type ChildProcess} from 'node:child_process';
import {createServer} from 'node:net';
import {androidFailure} from './android-agent';
import type {TargetContext} from './targets';

export const timeout = (c: TargetContext) => {
  c.signal.throwIfAborted();
  const remaining = c.deadlineMs - Date.now();
  if (remaining <= 0) throw androidFailure('deadline');
  return remaining;
};
// Native command output stays in memory and never becomes an error message,
// diagnostic artifact or receipt. These commands have explicit, fixed arguments.
export function command(file: string, args: string[], c: TargetContext, env: NodeJS.ProcessEnv, streams: 'stdout' | 'both' = 'stdout'): Promise<string> {
  return new Promise((yes, no) => execFile(file, args, {
    signal: c.signal, timeout: timeout(c), maxBuffer: 64 * 1024, env,
  }, (error, stdout, stderr) => error ? no(androidFailure('device_command_failed')) : yes((streams === 'both' ? `${stdout}\n${stderr}` : stdout).trim())));
}
export async function freePort() {
  const server = createServer();
  await new Promise<void>((yes, no) => { server.once('error', no); server.listen(0, '127.0.0.1', yes); });
  const port = (server.address() as {port: number}).port;
  await new Promise<void>((yes, no) => server.close(error => error ? no(error) : yes()));
  return port;
}
export async function stop(child?: ChildProcess, graceMs = 1500) {
  if (!child || !child.pid || child.exitCode !== null || child.signalCode !== null) return;
  const exited = new Promise<void>(yes => child.once('exit', () => yes()));
  child.kill('SIGTERM');
  const timer = setTimeout(() => child.kill('SIGKILL'), graceMs);
  try { await exited; } finally { clearTimeout(timer); }
}
