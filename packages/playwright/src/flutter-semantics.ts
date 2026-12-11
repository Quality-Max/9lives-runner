// The app's own tree for the layer probe: whether a Flutter app's semantics
// tree holds a control by its identifier, read through the Dart VM service
// that a debug or profile build starts by itself. The dump holds screen text:
// it is compared here, in memory, and only the answer leaves this module.
import type {TargetContext} from './targets';

const maxDumpBytes = 4 * 1024 * 1024;
type Socket = {send(data: string): void; close(): void; addEventListener(type: string, listener: (event: any) => void, options?: {once?: boolean}): void};

/** The service address a Flutter app wrote to the device log when it
 * started: the last one in `log`, loopback only. The path is the service's
 * own access code; it is used once and never kept. */
export function vmServiceAddress(log: string): {port: number; path: string} | undefined {
  let found: {port: number; path: string} | undefined;
  for (const match of log.matchAll(/Dart VM service is listening on http:\/\/127\.0\.0\.1:([0-9]{1,5})\/([A-Za-z0-9_=-]{0,64})\/?/g)) {
    const port = Number(match[1]);
    if (port >= 1 && port <= 65_535) found = {port, path: match[2]};
  }
  return found;
}

/** Whether a semantics dump holds a node with exactly this identifier. */
export function dumpHasIdentifier(dump: string, id: string) {
  return dump.split('\n').some(line => line.replace(/^[\s│├└─]*/, '') === `identifier: "${id}"`);
}

/** `present` or `absent` when a semantics tree was read; `unavailable` when
 * the service did not answer, the app has no tree (a release build, or
 * semantics not enabled) or the bound ran out. Read-only: it only calls the
 * framework's own dump extension. */
export async function flutterHasIdentifier(port: number, path: string, id: string, c: TargetContext): Promise<'present' | 'absent' | 'unavailable'> {
  const WebSocketClient = (globalThis as {WebSocket?: new (url: string) => Socket}).WebSocket;
  if (!WebSocketClient || !/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$/.test(id) || c.signal.aborted || c.deadlineMs - Date.now() < 50) return 'unavailable';
  let socket: Socket | undefined;
  const stop = new AbortController();
  try {
    socket = new WebSocketClient(`ws://127.0.0.1:${port}/${path ? `${path}/` : ''}ws`);
    const client = socket;
    let seq = 0;
    const pending = new Map<string, (message: any) => void>();
    const ended = new Promise<never>((_, reject) => {
      const end = () => reject(new Error('vm service ended'));
      client.addEventListener('error', end); client.addEventListener('close', end);
      c.signal.addEventListener('abort', end, {once: true, signal: stop.signal} as AddEventListenerOptions);
      const timer = setTimeout(end, Math.max(1, c.deadlineMs - Date.now()));
      stop.signal.addEventListener('abort', () => clearTimeout(timer), {once: true});
    });
    ended.catch(() => {});
    client.addEventListener('message', event => {
      if (typeof event.data !== 'string' || event.data.length > maxDumpBytes) { pending.clear(); client.close(); return; }
      let message: any;
      try { message = JSON.parse(event.data); } catch { return; }
      const resolve = pending.get(message?.id);
      if (resolve) { pending.delete(message.id); resolve(message); }
    });
    await Promise.race([new Promise<void>(resolve => client.addEventListener('open', () => resolve(), {once: true})), ended]);
    const call = (method: string, params: Record<string, string> = {}) => Promise.race([new Promise<any>(resolve => {
      const id = String(++seq);
      pending.set(id, resolve);
      client.send(JSON.stringify({jsonrpc: '2.0', id, method, params}));
    }), ended]);
    const isolates: unknown = (await call('getVM'))?.result?.isolates;
    if (!Array.isArray(isolates) || isolates.length > 16) return 'unavailable';
    let read = false;
    for (const isolate of isolates) {
      if (typeof isolate?.id !== 'string' || isolate.id.length > 128 || isolate.isSystemIsolate === true) continue;
      const dump: unknown = (await call('ext.flutter.debugDumpSemanticsTreeInTraversalOrder', {isolateId: isolate.id}))?.result?.data;
      // An isolate without the framework has no such extension; an app whose
      // semantics are off answers with a sentence, not a tree.
      if (typeof dump !== 'string' || !dump.includes('SemanticsNode#')) continue;
      read = true;
      if (dumpHasIdentifier(dump, id)) return 'present';
    }
    return read ? 'absent' : 'unavailable';
  } catch { return 'unavailable'; } finally {
    stop.abort();
    try { socket?.close(); } catch { /* already closed */ }
  }
}
