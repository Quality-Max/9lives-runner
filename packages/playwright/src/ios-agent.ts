import {execFile, spawn, type ChildProcess} from 'node:child_process';
import {readdirSync} from 'node:fs';
import {join} from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';
import {connectDeviceAgent} from './device-agent';
import type {TargetContext} from './targets';

/** The steps inside the native `server` phase. The host reads `installed`
 * and the `runner` states from outside the agent every two seconds, so those
 * times are when a check first saw them. `checked` is the last completed
 * check: a step missing before it was not there, not merely unread. */
export const agentMilestones = ['xcodebuild', 'xcodebuild-exited', 'installed', 'runner', 'runner-exited', 'runner-restarted',
  'connected', 'identified', 'checked'] as const;
export type AgentMilestone = typeof agentMilestones[number];

const checkEveryMs = 2000, checkMs = 5000;

// Fixed keys and milliseconds since the phase began. Process identifiers and
// paths stay in this object, and an observation never changes the startup.
export class AgentStartup {
  private started?: number;
  private readonly at: Partial<Record<AgentMilestone, number>> = {};
  private readonly runners = new Set<string>();
  private readonly stopped = new AbortController();

  /** `bundles`: the owned Simulator's directory of installed app containers. */
  constructor(private readonly bundles: () => string, private readonly now = () => performance.now()) {}

  begin() { this.started ??= this.now(); }
  mark(milestone: AgentMilestone) {
    if (this.started === undefined || this.stopped.signal.aborted) return;
    if (milestone === 'checked' || this.at[milestone] === undefined) this.at[milestone] = Math.round(this.now() - this.started);
  }
  stop() { this.stopped.abort(); }
  snapshot() { return {...this.at}; }

  /** One read-only look at the installed runner and its process. */
  async check(env: NodeJS.ProcessEnv) {
    const bundles = this.bundles();
    if (!bundles) return;
    try {
      const installed = readdirSync(bundles).slice(0, 64).some(name => {
        try { return readdirSync(join(bundles, name)).includes('NineLives-Runner.app'); } catch { return false; }
      });
      const pids = await runnerProcesses(bundles, env, this.stopped.signal);
      if (installed) this.mark('installed');
      const seen = this.runners.size > 0;
      if (seen && !pids.length) this.mark('runner-exited');
      for (const pid of pids) {
        if (!this.runners.has(pid)) this.mark(seen ? 'runner-restarted' : 'runner');
        this.runners.add(pid);
      }
      this.mark('checked');
    } catch { /* diagnostic only: `checked` keeps the last completed look */ }
  }

  async watch(env: NodeJS.ProcessEnv) {
    try {
      for (;;) {
        await delay(checkEveryMs, undefined, {signal: this.stopped.signal});
        await this.check(env);
      }
    } catch { /* stopped */ }
  }
}

// Ask only for the identifiers of processes running this Simulator's own
// runner. No other process's path or arguments are read.
function runnerProcesses(bundles: string, env: NodeJS.ProcessEnv, signal: AbortSignal): Promise<string[]> {
  const literal = (text: string) => text.replace(/[\\^$.*+?()[\]{}|]/g, '\\$&');
  const pattern = `^${literal(bundles)}/[A-Fa-f0-9-]+/NineLives-Runner\\.app/NineLives-Runner`;
  return new Promise((yes, no) => {
    execFile('/usr/bin/pgrep', ['-f', pattern], {signal, timeout: checkMs, maxBuffer: 4096, env}, (error, stdout) => {
      // Exit 1 is a completed search without a match.
      if (error && (error as {code?: unknown}).code !== 1) no(error);
      else yes(String(stdout).split('\n').filter(pid => /^[1-9][0-9]*$/.test(pid)));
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
