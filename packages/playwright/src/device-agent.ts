import type {ChildProcess} from 'node:child_process';
import {createServer} from 'node:net';
import {once} from 'node:events';
import {DeviceChannel, DeviceReplyError, deviceRequestContext, type DeviceRequest} from './device-protocol';
import {controlPattern, validAlertWait, type TargetContext, type TargetDriver, type TargetHandle, type TargetLayerEvidence} from './targets';

type ProcessProbe = (c: TargetContext) => Promise<TargetLayerEvidence['appProcess']>;
const fail = (code: string) => new Error(`9lives device: ${code}`);

function validateButton(button: string) {
  if (typeof button !== 'string' || !button.trim() || button.length > 64 ||
      /[\x00-\x1f\x7f-\x9f\ud800-\udfff]/u.test(button)) throw fail('invalid_value');
}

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
    const [device, bundle] = await channel.call(deviceRequestContext({...c, signal}), 'hello');
    if (device !== identity || bundle !== app) throw fail('foreign_session');
    return channel;
  } catch (error) {
    channel?.close();
    throw error;
  } finally { listener.close(); }
}

export type TextLabels = Record<string, string | {contains: string}>;
type Label = {kind: 'button' | 'text' | 'contains'; value: string};

function aliases(buttons: Record<string, string>, texts: TextLabels) {
  const result = new Map<string, Label>();
  for (const [kind, entries] of [['button', buttons], ['text', texts]] as const) {
    const code = 'invalid_' + kind + '_labels';
    if (!entries || typeof entries !== 'object' || Array.isArray(entries) ||
        ![null, Object.prototype].includes(Object.getPrototypeOf(entries))) throw fail(code);
    for (const [id, raw] of Object.entries(entries)) {
      if (!controlPattern.test(id) || result.size >= 128) throw fail(code);
      const partial = kind === 'text' && raw && typeof raw === 'object' && !Array.isArray(raw) &&
        Object.keys(raw).length === 1 && Object.hasOwn(raw, 'contains');
      const value = partial ? raw.contains : raw;
      if (result.has(id) || typeof value !== 'string' || !value.trim() || Buffer.byteLength(value) > 256 ||
          /[\x00-\x09\x0b-\x1f\x7f-\x9f\ud800-\udfff]/u.test(value)) throw fail(code + ': ' + id);
      result.set(id, {kind: partial ? 'contains' : kind, value});
    }
  }
  return result;
}

export function deviceAgentActions(current: () => DeviceChannel, appProcess: ProcessProbe, platform: 'ios' | 'android',
    buttonLabels: Record<string, string> = {}, textLabels: TextLabels = {}):
    Pick<TargetDriver, 'observeTestId' | 'keyboardShown' | 'answerAlert' | 'answerAlertIfShown' | 'declineSavePassword' | 'probe'> {
  // Copy the explicit mapping once. A label never participates in ordinary
  // ID lookup and never appears in a step title, receipt or error.
  const labels = aliases(buttonLabels, textLabels);
  const count = (id: string): DeviceRequest => {
    const label = labels.get(id);
    return label ? [`${label.kind}-count`, label.value] : ['count', id];
  };
  let lookupBefore: TargetLayerEvidence['lookupBefore'] = 'none';
  let failed = false;
  const call = async (c: TargetContext, ...args: DeviceRequest) => {
    try {
      const fields = await current().call(c, ...args);
      failed = false;
      return fields[0];
    } catch (error) { failed = true; throw error; }
  };
  const fill = async (op: 'fill' | 'fill-submit', id: string, value: string, ctx: TargetContext) => {
    if (typeof value !== 'string' || Buffer.byteLength(value) > 4096 || /[\x00-\x1f\x7f-\x9f\ud800-\udfff]/u.test(value)) throw fail('invalid_value');
    await call(ctx, op, id, value);
  };
  return {
    ...(platform === 'ios' ? {
      async declineSavePassword(c: TargetContext, waitMs?: number) {
        if (waitMs !== undefined) {
          if (!validAlertWait(waitMs)) throw fail('invalid_value');
          return await call(c, 'decline-save-password', String(waitMs)) === 'true';
        }
        return await call(c, 'decline-save-password') === 'true';
      },
      async answerAlertIfShown(button: string, c: TargetContext, waitMs: number) {
        validateButton(button);
        if (!validAlertWait(waitMs)) throw fail('invalid_value');
        return await call(c, 'answer-alert-if-shown', button, String(waitMs)) === 'true';
      },
      async answerAlert(button: string, c: TargetContext) {
        validateButton(button);
        await call(c, 'answer-alert', button);
      },
    } : {}),
    async keyboardShown(c) { return await call(c, 'keyboard') === 'true'; },
    async observeTestId(id, c) {
      if (!controlPattern.test(id)) throw fail('invalid_control');
      let n: string;
      try { n = await call(c, ...count(id)); lookupBefore = 'ok'; }
      catch (error) { lookupBefore = 'failed'; throw error; }
      const label = labels.get(id);
      if (label !== undefined) return Array.from({length: Number(n)}, (): TargetHandle => ({
        async tap(ctx) {
          if (label.kind === 'contains') throw fail('unsupported_operation');
          await call(ctx, `${label.kind}-tap`, label.value);
        },
        async visible(ctx) { return await call(ctx, `${label.kind}-visible`, label.value) === 'true'; },
        async state(name, ctx) {
          if (name !== 'enabled' || label.kind === 'contains') throw fail('unsupported_state');
          return await call(ctx, `${label.kind}-enabled`, label.value) === 'true';
        },
        async text() { throw fail('unsupported_operation'); },
        async fill() { throw fail('unsupported_operation'); },
      }));
      return Array.from({length: Number(n)}, (): TargetHandle => ({
        async tap(ctx) { await call(ctx, 'tap', id); },
        fill: (value, ctx) => fill('fill', id, value, ctx),
        ...(platform === 'ios' ? {
          fillAndSubmit: (value: string, ctx: TargetContext) => fill('fill-submit', id, value, ctx),
        } : {}),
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
      // These reads are serial. A local timeout closes the only stream, so
      // let each read use the remaining probe budget, reserving time to report.
      const request = {signal: c.signal, deadlineMs: c.deadlineMs - 250};
      const channel = current();
      // macOS symbol resolution can stall past the sample timeout. Leave
      // room to return a completed XCTest probe even on a loaded host.
      const sampleDeadline = Math.min(request.deadlineMs, Date.now() + (platform === 'ios' ? 5000 : 7500));
      const sample = () => processState(appProcess, {signal: c.signal, deadlineMs: sampleDeadline});
      // For a completed comparison, check the live agent first. Timeouts
      // and failed commands still need the independent host read in parallel.
      const deferSample = failure.reason === 'assertion_failed' && !failed && lookupBefore === 'ok';
      const state = deferSample ? undefined : sample();
      // A deadline closes the stream to stop a pending input. That result
      // does not independently show that the agent was unreachable.
      const available = () => !c.signal.aborted && !channel.canceled && Date.now() < request.deadlineMs;
      if (available()) {
        try {
          await channel.call(request, 'ping');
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
          const [matches] = await channel.call(request, ...count(failure.control));
          result.control = matches === '0' ? 'absent' : matches === '1' ? 'present' : 'ambiguous';
        } catch (error) {
          if (rejected(error)) result.control = 'failed';
        }
        if (result.control === 'absent' && !labels.has(failure.control) && available()) {
          try {
            if ((await channel.call(request, 'label', failure.control))[0] === 'true') result.twin = 'label';
          } catch { /* Optional label evidence stays unread. */ }
        }
      }
      if (result.agent === 'alive' && available()) {
        try {
          const [ok] = await channel.call(request, 'snapshot');
          result.snapshot = ok === 'true' ? 'ok' : 'failed';
        } catch (error) {
          if (rejected(error)) result.snapshot = 'failed';
        }
      }
      // With a successful command, a present control and a readable snapshot,
      // every possible process state gives the same app classification.
      if (deferSample && result.control === 'present' && result.snapshot === 'ok') return result;
      result.appProcess = await (state ?? sample());
      return result;
    },
  };
}
