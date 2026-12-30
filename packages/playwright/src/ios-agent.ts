import {execFile, spawn, type ChildProcess} from 'node:child_process';
import {lstat, opendir} from 'node:fs/promises';
import {join} from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';
import {connectDeviceAgent} from './device-agent';
import type {TargetContext} from './targets';

/** Observations inside the native `server` phase. The host looks for the
 * installed runner and for its process separately, every two seconds. For
 * each, `-checked` is the last look that completed and `-incomplete` the last
 * that did not: only a completed look can report something as not there. The
 * other names are when an observation was first made. */
export const agentMilestones = ['xcodebuild', 'xcodebuild-exited', 'installed', 'runner', 'runner-exited', 'runner-restarted',
  'connected', 'identified', 'install-checked', 'install-incomplete', 'runner-checked', 'runner-incomplete'] as const;
export type AgentMilestone = typeof agentMilestones[number];

// An owned Simulator holds the app under test and the runner. A directory
// with more containers than this is reported as incomplete, never as absence.
const maxContainers = 256;
const incomplete = () => new Error('9lives iOS: incomplete_observation');

// Fixed keys and milliseconds since the phase began. Process identifiers and
// paths stay in this object, and an observation never changes the startup.
export class AgentStartup {
  private started?: number;
  private readonly at: Partial<Record<AgentMilestone, number>> = {};
  private readonly runners = new Set<string>();
  private readonly pending = new Set<string>();
  private readonly stopped = new AbortController();
  private readonly everyMs: number;
  private readonly checkMs: number;

  /** `bundles`: the owned Simulator's directory of installed app containers. */
  constructor(private readonly bundles: () => string, {everyMs = 2000, checkMs = 5000} = {}) {
    this.everyMs = everyMs;
    this.checkMs = checkMs;
  }

  /** Starts the clock. The driver calls it as it enters the `server` phase. */
  begin() { this.started ??= performance.now(); }
  mark(milestone: AgentMilestone) {
    if (this.started === undefined || this.stopped.signal.aborted) return;
    if (/-(checked|incomplete)$/.test(milestone) || this.at[milestone] === undefined) {
      this.at[milestone] = Math.round(performance.now() - this.started);
    }
  }
  stop() { this.stopped.abort(); }
  snapshot() { return {...this.at}; }

  // Waits at most checkMs, or until stopped, even for a read that cannot be
  // canceled. Such a read is not started again while it is still pending, so
  // a stuck file system or process table cannot collect work.
  private async look<T>(kind: 'install' | 'runner', work: (signal: AbortSignal) => Promise<T>, seen: (value: T) => void) {
    if (this.stopped.signal.aborted) return;
    if (this.pending.has(kind)) return this.mark(`${kind}-incomplete`);
    const limit = new AbortController(), timer = setTimeout(() => limit.abort(), this.checkMs);
    const signal = AbortSignal.any([this.stopped.signal, limit.signal]);
    this.pending.add(kind);
    const result = work(signal).finally(() => this.pending.delete(kind));
    try {
      const value = await Promise.race([result, new Promise<never>((_, no) =>
        signal.addEventListener('abort', () => no(incomplete()), {once: true}))]);
      seen(value);
      this.mark(`${kind}-checked`);
    } catch { this.mark(`${kind}-incomplete`); }
    finally { clearTimeout(timer); }
  }

  /** One read-only look at the installed runner and one at its process.
   * Neither waits for, or decides, the other. */
  async check(env: NodeJS.ProcessEnv) {
    await Promise.all([
      // Once seen, the installed runner is not looked for again.
      this.at.installed === undefined && this.look('install', signal => runnerInstalled(this.bundles(), signal),
        installed => { if (installed) this.mark('installed'); }),
      this.look('runner', () => runnerProcesses(this.bundles(), env, this.checkMs, this.stopped.signal), pids => {
        const seen = this.runners.size > 0;
        if (seen && !pids.length) this.mark('runner-exited');
        for (const pid of pids) {
          if (!this.runners.has(pid)) this.mark(seen ? 'runner-restarted' : 'runner');
          this.runners.add(pid);
        }
      }),
    ]);
  }

  async watch(env: NodeJS.ProcessEnv) {
    try {
      for (;;) {
        await delay(this.everyMs, undefined, {signal: this.stopped.signal});
        await this.check(env);
      }
    } catch { /* stopped */ }
  }
}

// Asynchronous throughout: a slow file system must not hold up the timers that
// enforce the open's deadline. Links are never followed. Throws unless it
// found the runner or read every container.
async function runnerInstalled(bundles: string, signal: AbortSignal): Promise<boolean> {
  if (!bundles || !(await lstat(bundles)).isDirectory()) throw incomplete();
  let containers = 0, unread = false;
  for await (const entry of await opendir(bundles)) {
    signal.throwIfAborted();
    if (++containers > maxContainers) throw incomplete();
    if (entry.isFile() || entry.isSymbolicLink()) continue;
    if (!entry.isDirectory()) { unread = true; continue; }
    try {
      if ((await lstat(join(bundles, entry.name, 'NineLives-Runner.app'))).isDirectory()) return true;
    } catch (error) {
      if (!['ENOENT', 'ENOTDIR'].includes((error as NodeJS.ErrnoException).code ?? '')) unread = true;
    }
  }
  if (unread) throw incomplete();
  return false;
}

// Ask only for the identifiers of processes running this Simulator's own
// runner. No other process's path or arguments are read. The executable must
// end the command line or be followed by its arguments.
async function runnerProcesses(bundles: string, env: NodeJS.ProcessEnv, timeout: number, signal: AbortSignal): Promise<string[]> {
  if (!bundles) throw incomplete();
  const literal = bundles.replace(/[\\^$.*+?()[\]{}|]/g, '\\$&');
  const pattern = `^${literal}/[A-Fa-f0-9-]+/NineLives-Runner\\.app/NineLives-Runner( |$)`;
  return new Promise((yes, no) => {
    execFile('/usr/bin/pgrep', ['-f', pattern], {signal, timeout, killSignal: 'SIGKILL', maxBuffer: 4096, env}, (error, stdout) => {
      const lines = String(stdout).split('\n').filter(Boolean);
      // Exit 1 is a completed search without a match.
      if (error && (error as {code?: unknown}).code === 1 && !lines.length) yes([]);
      else if (error || !lines.length || !lines.every(pid => /^[1-9][0-9]*$/.test(pid))) no(incomplete());
      else yes(lines);
    });
  });
}

export async function connectIOSAgent(socket: string, plan: string, derived: string,
    udid: string, bundleId: string, env: NodeJS.ProcessEnv, c: TargetContext,
    own: (process: ChildProcess) => void, startup?: AgentStartup) {
  startup?.begin();
  try {
    const channel = await connectDeviceAgent(socket, udid, bundleId, c, () => {
      const child = spawn('/usr/bin/xcodebuild', ['test-without-building', '-xctestrun', plan,
        '-destination', `platform=iOS Simulator,id=${udid}`, '-derivedDataPath', derived,
        '-parallel-testing-enabled', 'NO', '-collect-test-diagnostics', 'never'],
        {env, cwd: derived, stdio: 'ignore', detached: true});
      own(child);
      if (startup) {
        if (child.pid) startup.mark('xcodebuild');
        child.once('exit', () => startup.mark('xcodebuild-exited'));
        void startup.watch(env);
      }
      return child;
    }, () => startup?.mark('connected'));
    startup?.mark('identified');
    return channel;
  } finally { startup?.stop(); }
}
