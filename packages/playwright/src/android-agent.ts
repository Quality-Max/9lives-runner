import {spawn, type ChildProcess} from 'node:child_process';
import {setTimeout as delay} from 'node:timers/promises';
import {TargetSetupError} from './target-setup';
import {randomUUID} from 'node:crypto';
import {join} from 'node:path';
import {connectDeviceAgent} from './device-agent';
import type {DeviceChannel} from './device-protocol';
import type {TargetContext} from './targets';

export const androidFailure = (reason: string) => new Error(`9lives Android: ${reason}`);

// Keep diagnostics on the emulator. Only a quiet exit 1 is a completed
// negative ping. A local recvmsg error can produce the same exit code.
// Append the status inside the size bound so truncated output is unknown.
export const hostGatewayProbe = `
result=$({ LC_ALL=C ping -c 1 -W 1 10.0.2.2 2>&1 >/dev/null; echo "rc=$?"; } | head -c 1024)
case "$result" in
  rc=0) echo ready;;
  rc=1) echo no-reply;;
  rc=2|*"Network is unreachable
rc=2")
    route=$({ LC_ALL=C ip route get 10.0.2.2 2>&1; echo "rc=$?"; } | head -c 1024)
    case "$route" in
      "Network is unreachable
rc=2"|"RTNETLINK answers: Network is unreachable
rc=2") echo no-reply;;
      *) echo unknown;;
    esac;;
  *) echo unknown;;
esac`;

// Only an owned emulator can opt in. Probe its fixed host alias before
// launching the app. A transport failure is not a negative ping result.
export async function waitForHostGateway(c: TargetContext, probe: (c: TargetContext) => Promise<string>,
    stage: 'open' | 'reset' = 'open') {
  let confirmed = false;
  const end = Math.min(c.deadlineMs, Date.now() + 30000);
  for (;;) {
    c.signal.throwIfAborted();
    if (Date.now() >= end) throw androidFailure('gateway_deadline');
    const reply = await probe({signal: c.signal, deadlineMs: end});
    c.signal.throwIfAborted();
    if (Date.now() >= end) throw androidFailure('gateway_deadline');
    // A cold boot can briefly answer before losing its route. Require
    // consecutive replies across a settling interval, including on reset.
    if (reply === 'ready' && confirmed) return;
    if (reply !== 'ready' && reply !== 'no-reply') throw androidFailure('gateway_probe_failed');
    confirmed = reply === 'ready';
    const pause = confirmed ? 1000 : 250;
    if (Date.now() + pause + 1500 >= end) {
      // Only a completed negative probe during open can block setup.
      if (confirmed) throw androidFailure('gateway_deadline');
      if (stage === 'reset') throw androidFailure('reset_gateway_unreachable');
      throw new TargetSetupError({
        classification: 'blocked', reason: 'host-gateway-unreachable', stage: 'open', phase: 'gateway',
      });
    }
    await delay(pause, undefined, {signal: c.signal});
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
