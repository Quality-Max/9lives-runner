import {spawn, type ChildProcess} from 'node:child_process';
import {randomUUID} from 'node:crypto';
import {join} from 'node:path';
import {connectDeviceAgent} from './device-agent';
import type {DeviceChannel} from './device-protocol';
import type {TargetContext} from './targets';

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
