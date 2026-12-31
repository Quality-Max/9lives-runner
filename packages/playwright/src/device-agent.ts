import {setTimeout as delay} from 'node:timers/promises';
import type {ChildProcess} from 'node:child_process';
import {createServer} from 'node:net';
import {once} from 'node:events';
import {DeviceChannel, DeviceDisconnectedError, DeviceReplyError, deviceRequestContext, type DeviceRequest} from './device-protocol';
import {controlPattern, refused, validAlertWait, type TargetContext, type ControlState, type TargetDriver, type TargetHandle, type TargetLayerEvidence} from './targets';

/** @internal */
export type ProcessProbe = (c: TargetContext) => Promise<TargetLayerEvidence['appProcess']>;
const fail = (code: string) => new Error(`9lives device: ${code}`);

function validateButton(button: string) {
  if (typeof button !== 'string' || !button.trim() || button.length > 64 ||
      /[\x00-\x1f\x7f-\x9f\ud800-\udfff]/u.test(button)) throw refused('invalid_value');
}

// A host process sampler can take longer to exit than its command timeout.
// Cancel it within its share and keep any independent agent observations.
/** @internal */
export async function processState(probe: ProcessProbe, c: TargetContext): Promise<TargetLayerEvidence['appProcess']> {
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
    c: TargetContext, start: () => ChildProcess, connected?: () => void): Promise<DeviceChannel> {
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
    const stop = () => { stopped.abort(); channel?.close('transport'); };
    child.once('error', stop);
    child.once('exit', stop);
    const [peer] = await once(listener, 'connection', {signal});
    connected?.();
    channel = new DeviceChannel(peer);
    const [device, bundle] = await channel.call(deviceRequestContext({...c, signal}), 'hello');
    if (device !== identity || bundle !== app) throw fail('foreign_session');
    return channel;
  } catch (error) {
    channel?.close();
    throw error;
  } finally { listener.close(); }
}

export type TextLabels = Record<string, string | {contains: string} | {prefix: string}>;
type Label = {kind: 'button' | 'text' | 'contains' | 'prefix'; value: string};

function aliases(buttons: Record<string, string>, texts: TextLabels) {
  const result = new Map<string, Label>();
  for (const [kind, entries] of [['button', buttons], ['text', texts]] as const) {
    const code = 'invalid_' + kind + '_labels';
    if (!entries || typeof entries !== 'object' || Array.isArray(entries) ||
        ![null, Object.prototype].includes(Object.getPrototypeOf(entries))) throw fail(code);
    for (const [id, raw] of Object.entries(entries)) {
      if (!controlPattern.test(id) || result.size >= 128) throw fail(code);
      const partial = kind === 'text' && raw && typeof raw === 'object' && !Array.isArray(raw) &&
        Object.keys(raw).length === 1;
      const match = partial && Object.hasOwn(raw, 'contains') && 'contains' in raw ? {kind: 'contains', value: raw.contains} as const :
        partial && Object.hasOwn(raw, 'prefix') && 'prefix' in raw ? {kind: 'prefix', value: raw.prefix} as const : {kind, value: raw};
      const {value} = match;
      if (result.has(id) || typeof value !== 'string' || !value.trim() || Buffer.byteLength(value) > 256 ||
          /[\x00-\x09\x0b-\x1f\x7f-\x9f\ud800-\udfff]/u.test(value)) throw fail(code + ': ' + id);
      result.set(id, {kind: match.kind, value});
    }
  }
  return result;
}

export function deviceAgentActions(current: () => DeviceChannel, appProcess: ProcessProbe, platform: 'ios' | 'android',
    buttonLabels: Record<string, string> = {}, textLabels: TextLabels = {}):
    Pick<TargetDriver, 'resolveExactLabel' | 'keyboardDone' | 'browserState' | 'browserAddress' | 'focusAddress' | 'notificationVisible' | 'tapNotification' | 'allowNotifications' |
      'observeTestId' | 'observeTestIdVisibility' | 'screenElements' | 'touch' | 'fillOnlyField' | 'keyboardShown' | 'answerAlert' | 'answerAlertIfShown' | 'declineSavePassword' | 'probe'> {
  // Copy the explicit mapping once. A label never participates in ordinary
  // ID lookup and never appears in a step title, receipt or error.
  const labels = aliases(buttonLabels, textLabels);
  const count = (id: string): DeviceRequest => {
    const label = labels.get(id);
    return label ? [`${label.kind}-count`, label.value] : ['count', id];
  };
  let lookupBefore: TargetLayerEvidence['lookupBefore'] = 'none';
  let failed = false;
  const exchange = async (c: TargetContext, ...args: DeviceRequest) => {
    try {
      const fields = await current().call(c, ...args);
      failed = false;
      return fields;
    } catch (error) { failed = true; throw error; }
  };
  const call = async (c: TargetContext, ...args: DeviceRequest) => (await exchange(c, ...args))[0];
  // A transition can invalidate a lookup between count and visibility. Only a
  // fresh successful read can establish absence. Never replay any input.
  // An Android screen that keeps redrawing gets the two seconds that a tap
  // gets in the agent: the read before a tap must not give up earlier.
  const readFields = async (c: TargetContext, ...args: DeviceRequest) => {
    const settled = Date.now() + 2000;
    for (let i = 0; ; i++) {
      try { return await exchange(c, ...args); }
      catch (error) {
        if (!(error instanceof DeviceReplyError) || c.deadlineMs - Date.now() <= 150) throw error;
        const changed = error.code === 'changed', android = platform === 'android';
        if (!(changed || (android && error.code === 'missing')) ||
            (i >= 3 && !(android && changed && Date.now() < settled))) throw error;
        await delay(100, undefined, {signal: c.signal});
      }
    }
  };
  const read = async (c: TargetContext, ...args: DeviceRequest) => (await readFields(c, ...args))[0];
  const validateInput = (value: string) => {
    if (typeof value !== 'string' || Buffer.byteLength(value) > 4096 || /[\x00-\x1f\x7f-\x9f\ud800-\udfff]/u.test(value)) throw refused('invalid_value');
  };
  const fill = async (op: 'fill' | 'fill-submit', id: string, value: string, ctx: TargetContext) => {
    validateInput(value);
    await call(ctx, op, id, value);
  };
  const guarded = (value: string, prefix: '' | 'button-' | 'text-') => {
    const encode = ({enabled, checked}: ControlState) =>
      [enabled, checked].map(flag => flag === undefined ? '*' : flag ? '1' : '0').join('');
    return {
      async matchesState(when: ControlState, ctx: TargetContext) {
        return await read(ctx, `${prefix}matches-state`, value, encode(when)) === 'true';
      },
      async tapWhen(when: ControlState, ctx: TargetContext) {
        await call(ctx, `${prefix}tap-when`, value, encode(when));
      },
    };
  };
  return {
    resolveExactLabel(text) {
      let match: string | undefined;
      for (const [id, label] of labels) {
        if ((label.kind === 'button' || label.kind === 'text') && label.value === text) {
          if (match !== undefined) throw fail('ambiguous_label');
          match = id;
        }
      }
      return match;
    },
    ...(platform === 'android' ? {
      async allowNotifications(c: TargetContext) { return await call(c, 'allow-notifications') === 'true'; },
      async notificationVisible(title: string, c: TargetContext) {
        validateButton(title);
        return await call(c, 'notification-visible', title) === 'true';
      },
      async tapNotification(title: string, c: TargetContext) {
        validateButton(title);
        await call(c, 'notification-tap', title);
      },
      async browserAddress(c: TargetContext, pkg?: string) {
        if (!pkg || pkg.length > 200 || !/^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z0-9_]+)+$/.test(pkg)) throw refused('invalid_value');
        const value = await call(c, 'browser-link', pkg);
        return value ? {id: '', value} : undefined;
      },
    } : {
      async keyboardDone(c: TargetContext) { return await call(c, 'keyboard-done') === 'true'; },
      async browserState(c: TargetContext) { return await call(c, 'browser-state') as 'app' | 'browser' | 'other'; },
      async browserAddress(c: TargetContext) {
        const [id, value] = await current().call(c, 'safari-address');
        return id ? {id, value} : undefined;
      },
      async focusAddress(c: TargetContext) { await call(c, 'focus-address'); },
    }),
    async screenElements(c) {
      const fields = await readFields(c, 'elements');
      const nodes = [];
      for (let i = 0; i < fields.length; i += 10) {
        const [kind, id, label, x, y, width, height, enabled, scrollable, clickable] = fields.slice(i, i + 10);
        nodes.push({kind, id, label, x: Number(x), y: Number(y), width: Number(width), height: Number(height),
          enabled: enabled === 'true', scrollable: scrollable === 'true', clickable: clickable === 'true'});
      }
      return nodes;
    },
    async fillOnlyField(value, c, submit = false) {
      validateInput(value);
      if (typeof submit !== 'boolean' || (submit && platform !== 'ios')) throw refused('unsupported_operation');
      await call(c, submit ? 'fill-only-submit' : 'fill-only', value);
    },
    ...(platform === 'ios' ? {
      async touch(point: {x: number; y: number}, c: TargetContext, to?: {x: number; y: number}) {
        const encode = ({x, y}: typeof point) => {
          if (![x, y].every(n => Number.isInteger(n) && n >= 0 && n < 100000)) throw refused('invalid_value');
          return [x, y].join(',');
        };
        if (to !== undefined) await call(c, 'drag', encode(point), encode(to));
        else await call(c, 'touch', encode(point));
      },
      async declineSavePassword(c: TargetContext, waitMs?: number) {
        if (waitMs !== undefined) {
          if (!validAlertWait(waitMs)) throw refused('invalid_value');
          return await call(c, 'decline-save-password', String(waitMs)) === 'true';
        }
        return await call(c, 'decline-save-password') === 'true';
      },
      async answerAlertIfShown(button: string, c: TargetContext, waitMs: number) {
        validateButton(button);
        if (!validAlertWait(waitMs)) throw refused('invalid_value');
        return await call(c, 'answer-alert-if-shown', button, String(waitMs)) === 'true';
      },
      async answerAlert(button: string, c: TargetContext) {
        validateButton(button);
        await call(c, 'answer-alert', button);
      },
    } : {}),
    async keyboardShown(c) { return await call(c, 'keyboard') === 'true'; },
    // Android's visible operations already check the owned window and match
    // count. A second lookup would walk a different tree during transitions.
    ...(platform === 'android' ? {
      async observeTestIdVisibility(id: string, c: TargetContext) {
        if (!controlPattern.test(id)) throw fail('invalid_control');
        const label = labels.get(id);
        const request: DeviceRequest = label ? [`${label.kind}-visible`, label.value] : ['visible', id];
        try {
          const value = await read(c, ...request);
          lookupBefore = 'ok';
          return value === 'true';
        } catch (error) {
          if (error instanceof DeviceReplyError && error.code === 'ambiguous') {
            lookupBefore = 'ok';
            failed = false;
            return 'ambiguous' as const;
          }
          lookupBefore = 'failed';
          throw error;
        }
      },
    } : {}),
    async observeTestId(id, c) {
      if (!controlPattern.test(id)) throw fail('invalid_control');
      let n: string;
      try { n = await read(c, ...count(id)); lookupBefore = 'ok'; }
      catch (error) { lookupBefore = 'failed'; throw error; }
      const label = labels.get(id);
      if (label !== undefined) return Array.from({length: Number(n)}, (): TargetHandle => ({
        ...(label.kind === 'button' || label.kind === 'text' ? guarded(label.value, `${label.kind}-`) : {}),
        async tap(ctx) {
          if ((label.kind === 'contains' || label.kind === 'prefix')) throw refused('unsupported_operation');
          await call(ctx, `${label.kind}-tap`, label.value);
        },
        async visible(ctx) { return await read(ctx, `${label.kind}-visible`, label.value) === 'true'; },
        async state(name, ctx) {
          if (name !== 'enabled' || (label.kind === 'contains' || label.kind === 'prefix')) throw refused('unsupported_state');
          return await read(ctx, `${label.kind}-enabled`, label.value) === 'true';
        },
        async text() { throw refused('unsupported_operation'); },
        async fill() { throw refused('unsupported_operation'); },
      }));
      return Array.from({length: Number(n)}, (): TargetHandle => ({
        ...guarded(id, ''),
        async tap(ctx) { await call(ctx, 'tap', id); },
        fill: (value, ctx) => fill('fill', id, value, ctx),
        ...(platform === 'ios' ? {
          fillAndSubmit: (value: string, ctx: TargetContext) => fill('fill-submit', id, value, ctx),
        } : {}),
        async visible(ctx) { return await read(ctx, 'visible', id) === 'true'; },
        async text(ctx) { return call(ctx, 'text', id); },
        async state(name, ctx) {
          if (name !== 'enabled' && name !== 'checked') throw refused('unsupported_state');
          return await read(ctx, name, id) === 'true';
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
      // Local shutdown (including protocol rejection) says nothing about reachability.
      const available = () => !c.signal.aborted && !channel.locallyClosed && Date.now() < request.deadlineMs;
      if (available()) {
        try {
          await channel.call(request, 'ping');
          result.agent = 'alive';
        } catch (error) {
          if (available() && error instanceof DeviceDisconnectedError) result.agent = 'unreachable';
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
