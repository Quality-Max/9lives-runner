import type {Socket} from 'node:net';
import type {TargetContext} from './targets';
import {agentFailureCodes, type AgentFailureCode} from './target-setup';

// One connection per device. A strict string tuple avoids duplicate object
// keys, implicit coercions and unbounded structures. See docs/device-protocol.md.
export const deviceProtocol = '9l.device/1';
export const maxDeviceRequestMs = 300_000;
const maxBytes = 32_768;
const isFailureCode = (value: string): value is AgentFailureCode => (agentFailureCodes as readonly string[]).includes(value);
const fail = (code: string) => new Error(`9lives device: ${code}`);

// A cold Simulator may need more time to start than a single wire request.
// Apply the wire limit at dispatch and never extend the caller's deadline.
export function deviceRequestContext(c: TargetContext): TargetContext {
  return {signal: c.signal, deadlineMs: Math.min(c.deadlineMs, Date.now() + maxDeviceRequestMs)};
}

// A session has exactly one connection. No later observation can succeed
// after it closes, unlike a rejected read on a live channel.
// `expiredDeadlineMs`: the pending request's own deadline closed it. Absent
// for a lost transport, a cancellation and every other local close. A timer
// can fire just before Date.now() reaches its deadline, so the clock alone
// cannot tell a caller which of these happened.
export class DeviceDisconnectedError extends Error {
  constructor(code: 'connection_closed' | 'unavailable', readonly expiredDeadlineMs?: number) { super(`9lives device: ${code}`); }
}

// Only a validated error reply establishes that the agent rejected a read.
export class DeviceReplyError extends Error {
  constructor(readonly code: AgentFailureCode) { super(`9lives device: ${code}`); }
}

export type DeviceRequest = ['supports', 'screen-digest'] | ['screen-digest' | 'hello' | 'clock' | 'ping' | 'viewport' | 'activate' | 'terminate' | 'keyboard' | 'snapshot' | 'decline-save-password']
  | ['matches-state' | 'tap-when' | 'button-matches-state' | 'text-matches-state' | 'button-tap-when' | 'text-tap-when', string, string]
  | ['keyboard-done' | 'browser-state' | 'safari-address' | 'focus-address' | 'allow-notifications']
  | ['browser-link' | 'notification-visible' | 'notification-tap', string]
  | ['elements'] | ['fill-only' | 'fill-only-submit', string]
  | ['touch', string] | ['drag', string, string]
  | ['prefix-count' | 'prefix-visible', string]
  | ['text-count' | 'text-visible' | 'text-enabled' | 'text-tap' | 'contains-count' | 'contains-visible', string]
  | ['answer-alert-if-shown', string, string] | ['decline-save-password', string]
  | ['button-count' | 'button-tap' | 'button-visible' | 'button-enabled', string]
  | ['count' | 'label' | 'tap' | 'visible' | 'enabled' | 'checked' | 'text', string] | ['answer-alert', string] | ['fill' | 'fill-submit', string, string];

function validResult(op: DeviceRequest[0], fields: string[]) {
  switch (op) {
    case 'matches-state': case 'button-matches-state': case 'text-matches-state':
      return fields.length === 1 && ['true', 'false'].includes(fields[0]);
    case 'tap-when': case 'button-tap-when': case 'text-tap-when': return fields.length === 0;
    case 'supports': return fields.length === 1 && ['true', 'false'].includes(fields[0]);
    case 'screen-digest': return fields.length === 1 && /^[a-f0-9]{64}$/.test(fields[0]);
    case 'hello': return fields.length === 2;
    case 'clock': return fields.length === 1 && /^[1-9][0-9]{12}$/.test(fields[0]);
    case 'viewport': return fields.length === 2 && fields.every(s => /^[1-9][0-9]{0,4}$/.test(s));
    case 'browser-state': return fields.length === 1 && ['app', 'browser', 'other'].includes(fields[0]);
    case 'safari-address': return fields.length === 0 || (fields.length === 2 &&
      ['URL', 'TabBarItemTitle'].includes(fields[0]) && Buffer.byteLength(fields[1]) <= 4096);
    case 'browser-link': return fields.length === 0 || (fields.length === 1 && /^https?:\/\/\S+$/.test(fields[0]) && Buffer.byteLength(fields[0]) <= 4096);
    case 'keyboard-done': case 'notification-visible': case 'allow-notifications': return fields.length === 1 && ['true', 'false'].includes(fields[0]);
    case 'notification-tap': case 'focus-address': return fields.length === 0;
    case 'elements': {
      if (fields.length % 10 || fields.length > 2560) return false;
      for (let i = 0; i < fields.length; i += 10) {
        const [kind, id, label, ...rest] = fields.slice(i, i + 10);
        if (!/^[A-Za-z0-9_.$]{1,128}$/.test(kind) || Buffer.byteLength(id) > 256 || Buffer.byteLength(label) > 4096 ||
            !rest.slice(0, 2).every(s => /^-?\d{1,6}$/.test(s)) || !rest.slice(2, 4).every(s => /^[1-9]\d{0,5}$/.test(s)) ||
            !rest.slice(4).every(s => s === 'false' || s === 'true')) return false;
      }
      return true;
    }
    case 'fill-only': case 'fill-only-submit': case 'touch': case 'drag': return fields.length === 0;
    case 'prefix-visible': return fields.length === 1 && ['true', 'false'].includes(fields[0]);
    case 'prefix-count': case 'text-count': case 'contains-count': case 'button-count': case 'count': return fields.length === 1 && ['0', '1', '2'].includes(fields[0]);
    case 'text-visible': case 'text-enabled': case 'contains-visible':
    case 'button-visible': case 'button-enabled': case 'decline-save-password': case 'answer-alert-if-shown':
    case 'snapshot': case 'label': case 'keyboard': case 'visible': case 'enabled': case 'checked': return fields.length === 1 && ['true', 'false'].includes(fields[0]);
    case 'text': return fields.length === 1 && Buffer.byteLength(fields[0]) <= 4096;
    case 'answer-alert': case 'fill-submit': case 'text-tap': case 'button-tap': case 'ping': case 'activate': case 'terminate': case 'tap': case 'fill': return fields.length === 0;
  }
}

export class DeviceChannel {
  private sequence = 0;
  private clockOffsetMs = 0;
  private closedBy?: 'local' | 'transport';
  get locallyClosed() { return this.closedBy === 'local'; }
  private pending?: {accept: (frame: string[]) => void; reject: (error: Error) => void};
  private readonly buffer = Buffer.alloc(maxBytes);
  private used = 0;

  constructor(private readonly socket: Socket) {
    socket.on('error', () => this.close('transport'));
    socket.on('close', () => this.close('transport'));
    socket.on('data', (chunk: Buffer) => {
      if (!this.pending || this.used + chunk.length > maxBytes) return this.close();
      this.used += chunk.copy(this.buffer, this.used);
      const end = chunk.indexOf(10);
      if (end < 0) return;
      if (end !== chunk.length - 1) return this.close();
      try {
        const frame: unknown = JSON.parse(new TextDecoder('utf-8', {fatal: true}).decode(this.buffer.subarray(0, this.used)));
        this.clearBuffer();
        if (!Array.isArray(frame) || !frame.every(v => typeof v === 'string')) return this.close();
        this.pending.accept(frame);
      } catch { this.close(); }
    });
  }

  private clearBuffer() {
    this.buffer.fill(0, 0, this.used);
    this.used = 0;
  }

  close(source: 'local' | 'transport' = 'local', expiredDeadlineMs?: number) {
    // destroy() also emits close. Preserve the first cause for the probe.
    if (this.closedBy) return;
    this.closedBy = source;
    this.socket.destroy();
    this.pending?.reject(new DeviceDisconnectedError('connection_closed', expiredDeadlineMs));
    this.clearBuffer();
  }

  // A freshly booted emulator can be hundreds of milliseconds ahead of
  // or behind the host. Sample at receipt so transit can only shorten the
  // device's budget. Host timers and cancellation stay on the host clock.
  async syncClock(c: TargetContext) {
    try {
      const [stamp] = await this.call(c, 'clock');
      const offset = Number(stamp) - Date.now();
      if (Math.abs(offset) > 5000) throw fail('clock_skew');
      this.clockOffsetMs = offset;
    } catch (error) { this.close(); throw error; }
  }

  async call(c: TargetContext, ...request: DeviceRequest): Promise<string[]> {
    const ms = c.deadlineMs - Date.now();
    if (this.socket.destroyed) throw new DeviceDisconnectedError('unavailable');
    if (this.pending) throw fail('unavailable');
    if (c.signal.aborted || !Number.isSafeInteger(ms) || ms < 1 || ms > maxDeviceRequestMs) throw fail('deadline');
    const [op, ...args] = request;
    if ((this.sequence === 0) !== (op === 'hello')) throw fail('handshake');
    const seq = String(this.sequence + 1);
    const line = JSON.stringify([deviceProtocol, seq, op, String(c.deadlineMs + this.clockOffsetMs), ...args]) + '\n';
    if (Buffer.byteLength(line) > maxBytes) throw fail('request_limit');
    this.sequence++;
    return new Promise((resolve, reject) => {
      const abort = () => this.close();
      const expire = () => this.close('local', c.deadlineMs);
      const timer = setTimeout(expire, ms);
      const finish = () => {
        clearTimeout(timer);
        c.signal.removeEventListener('abort', abort);
        this.pending = undefined;
      };
      this.pending = {
        reject(error) { finish(); reject(error); },
        accept: ([version, id, operation, status, ...fields]) => {
          if (c.signal.aborted) return abort();
          if (Date.now() >= c.deadlineMs) return expire();
          if (version !== deviceProtocol || id !== seq || operation !== op) return this.close();
          if (status === 'error' && fields.length === 1 && isFailureCode(fields[0])) {
            finish(); reject(new DeviceReplyError(fields[0])); return;
          }
          if (status !== 'ok' || !validResult(op, fields)) return this.close();
          finish(); resolve(fields);
        },
      };
      c.signal.addEventListener('abort', abort, {once: true});
      try { this.socket.write(line); } catch { this.close('transport'); }
    });
  }
}
