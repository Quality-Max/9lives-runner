import type {ChildProcess} from 'node:child_process';
import {createServer} from 'node:net';
import {once} from 'node:events';
import {DeviceChannel, DeviceReplyError, type DeviceRequest} from './device-protocol';
import {controlPattern, type TargetContext, type TargetDriver, type TargetHandle, type TargetLayerEvidence} from './targets';

type ProcessProbe = (c: TargetContext) => Promise<TargetLayerEvidence['appProcess']>;
const fail = (code: string) => new Error(`9lives device: ${code}`);

// A host process sampler can take longer to exit than its command timeout.
// Cancel it within its share and keep any independent agent observations.
async function processState(probe: ProcessProbe, c: TargetContext): Promise<TargetLayerEvidence['appProcess']> {
  const ms = c.deadlineMs - Date.now();
  if (ms <= 0 || c.signal.aborted) return 'unread';
  const signal = AbortSignal.any([c.signal, AbortSignal.timeout(ms)]);
  try {
    const state = await Promise.race([
      probe({...c, signal}),
      new Promise<'unread'>(resolve => signal.addEventListener('abort', () => resolve('unread'), {once: true})),
    ]);
    return signal.aborted || Date.now() >= c.deadlineMs ? 'unread' : state;
  } catch { return 'unread'; }
}

// Only the first peer can identify this attempt and app. Never reconnect
// after a failure, even if a command may not have reached the device.
export async function connectDeviceAgent(socket: string, identity: string, app: string,
    c: TargetContext, start: () => ChildProcess): Promise<DeviceChannel> {
  const stopped = new AbortController();
  const signal = AbortSignal.any([c.signal, stopped.signal, AbortSignal.timeout(Math.max(1, c.deadlineMs - Date.now()))]);
  const listener = createServer();
  listener.maxConnections = 1;
  let channel: DeviceChannel | undefined;
  try {
    signal.throwIfAborted();
    await new Promise<void>((resolve, reject) => {
      listener.once('error', reject);
      listener.listen(socket, resolve);
    });
    signal.throwIfAborted();
    const child = start();
    const stop = () => { stopped.abort(); channel?.close(); };
    child.once('error', stop);
    child.once('exit', stop);
    const [peer] = await once(listener, 'connection', {signal});
    channel = new DeviceChannel(peer);
    const [device, bundle] = await channel.call({...c, signal}, 'hello');
    if (device !== identity || bundle !== app) throw fail('foreign_session');
    return channel;
  } catch (error) {
    channel?.close();
    throw error;
  } finally { listener.close(); }
}

export function deviceAgentActions(current: () => DeviceChannel, appProcess: ProcessProbe, platform: 'ios' | 'android'):
    Pick<TargetDriver, 'observeTestId' | 'keyboardShown' | 'probe'> {
  let lookupBefore: TargetLayerEvidence['lookupBefore'] = 'none';
  let failed = false;
  const call = async (c: TargetContext, ...args: DeviceRequest) => {
    try {
      const fields = await current().call(c, ...args);
      failed = false;
      return fields[0];
    } catch (error) { failed = true; throw error; }
  };
  return {
    async keyboardShown(c) { return await call(c, 'keyboard') === 'true'; },
    async observeTestId(id, c) {
      if (!controlPattern.test(id)) throw fail('invalid_control');
      let n: string;
      try { n = await call(c, 'count', id); lookupBefore = 'ok'; }
      catch (error) { lookupBefore = 'failed'; throw error; }
      return Array.from({length: Number(n)}, (): TargetHandle => ({
        async tap(ctx) { await call(ctx, 'tap', id); },
        async fill(value, ctx) {
          if (typeof value !== 'string' || Buffer.byteLength(value) > 4096 || /[\x00-\x1f\x7f-\x9f]/.test(value)) throw fail('invalid_value');
          await call(ctx, 'fill', id, value);
        },
        async visible(ctx) { return await call(ctx, 'visible', id) === 'true'; },
        async text(ctx) { return call(ctx, 'text', id); },
        async state(name, ctx) {
          if (name !== 'enabled' && !(platform === 'android' && name === 'checked')) throw fail('unsupported_state');
          return await call(ctx, name, id) === 'true';
        },
      }));
    },
    async probe(failure, c) {
      const result: TargetLayerEvidence = {server: 'unread', agent: 'unread', command: failed ? 'failed' : 'none',
        lookupBefore, control: failure.control === undefined ? 'none' : 'unread', twin: 'unread',
        snapshot: 'unread', appTree: 'unread', appProcess: 'unread'};
      const within = (ms: number) => ({signal: c.signal, deadlineMs: Math.min(c.deadlineMs - 250, Date.now() + ms)});
      const channel = current();
      const state = processState(appProcess, within(7500));
      // A deadline closes the stream to stop a pending input. That result
      // does not independently show that the agent was unreachable.
      const available = () => !c.signal.aborted && !channel.canceled && c.deadlineMs - Date.now() > 250;
      if (available()) {
        try {
          await channel.call(within(1500), 'ping');
          result.agent = 'alive';
        } catch (error) {
          if (available() && !(error instanceof DeviceReplyError && error.code === 'expired')) result.agent = 'unreachable';
        }
      }
      // An explicit rejection leaves the connection usable for the next
      // independent observation. A missing or expired reply is inconclusive.
      const rejected = (error: unknown) => error instanceof DeviceReplyError && error.code !== 'expired';
      if (result.agent === 'alive' && available() && failure.control !== undefined && controlPattern.test(failure.control)) {
        try {
          const [count] = await channel.call(within(2000), 'count', failure.control);
          result.control = count === '0' ? 'absent' : count === '1' ? 'present' : 'ambiguous';
        } catch (error) {
          if (rejected(error)) result.control = 'failed';
        }
        if (result.control === 'absent' && available()) {
          try {
            if ((await channel.call(within(1500), 'label', failure.control))[0] === 'true') result.twin = 'label';
          } catch { /* Optional label evidence stays unread. */ }
        }
      }
      if (result.agent === 'alive' && available()) {
        try {
          const [ok] = await channel.call(within(2250), 'snapshot');
          result.snapshot = ok === 'true' ? 'ok' : 'failed';
        } catch (error) {
          if (rejected(error)) result.snapshot = 'failed';
        }
      }
      result.appProcess = await state;
      return result;
    },
  };
}
