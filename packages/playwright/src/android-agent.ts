import {spawn, type ChildProcess} from 'node:child_process';
import {setTimeout as delay} from 'node:timers/promises';
import {TargetSetupError} from './target-setup';
import {randomUUID} from 'node:crypto';
import {join} from 'node:path';
import {connectDeviceAgent} from './device-agent';
import type {DeviceChannel} from './device-protocol';
import type {TargetContext} from './targets';

// Only an owned emulator can opt in. Probe its fixed host alias before
// launching the app. A transport failure is not a negative ping result.
export async function waitForHostGateway(c: TargetContext, probe: (c: TargetContext) => Promise<string>) {
  const end = Math.min(c.deadlineMs, Date.now() + 30000);
  for (;;) {
    c.signal.throwIfAborted();
    if (Date.now() >= end) throw new Error('9lives android: gateway_deadline');
    const reply = await probe({signal: c.signal, deadlineMs: end});
    c.signal.throwIfAborted();
    if (Date.now() >= end) throw new Error('9lives android: gateway_deadline');
    if (reply === 'ready') return;
    if (reply !== 'no-reply') throw new Error('9lives android: gateway_probe_failed');
    // Keep room for a one-second ping, ADB and cleanup. Only a completed
    // negative observation can yield a blocked setup record.
    if (Date.now() + 1750 >= end) throw new TargetSetupError({
      classification: 'blocked', reason: 'host-gateway-unreachable', stage: 'open', phase: 'boot',
    });
    await delay(250, undefined, {signal: c.signal});
  }
}

export const agentPackage = 'dev.ninelives.agent';

// Workers share the attempt directory. Keep each listener private and
// shorter than the console socket for which the engine reserves space.
export function androidAgentSocket(directory: string) {
  return join(directory, `agent-${randomUUID().slice(0, 8)}`);
}

// adbd owns the abstract socket on this emulator. Remove the route as soon
// as the peer connects.
export async function connectAndroidAgent(socket: string, adb: string, serial: string, app: string,
    env: NodeJS.ProcessEnv, c: TargetContext, run: (args: string[], c: TargetContext) => Promise<string>,
    own: (process: ChildProcess) => void) {
  const name = '9l-' + randomUUID(), identity = randomUUID();
  const remote = 'localabstract:' + name;
  await run(['reverse', '--no-rebind', remote, 'localfilesystem:' + socket], c);
  let channel: DeviceChannel | undefined;
  try {
    channel = await connectDeviceAgent(socket, identity, app, c, () => {
      const child = spawn(adb, ['-s', serial, 'shell', 'am', 'instrument', '-w',
        '-e', 'socket', name, '-e', 'session', identity, '-e', 'target', app, agentPackage + '/.Agent'],
        {env, stdio: 'ignore'});
      own(child);
      return child;
    });
  } finally {
    // Closing a failed open also discards the whole read-only emulator.
    try {
      c.signal.throwIfAborted();
      await run(['reverse', '--remove', remote], c);
    } catch (error) {
      channel?.close();
      throw error;
    }
  }
  await channel.syncClock(c);
  return channel;
}
