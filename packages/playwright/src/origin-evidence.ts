export const originAttachment = '9l.browser-origins';
export const maxOrigins = 32;
export const maxOriginBytes = 280;
export const maxOriginCount = 1_000_000;
const schemes = new Set(['http:', 'https:', 'ws:', 'wss:']);

export function originOf(raw: string): string | undefined {
  try {
    const url = new URL(raw);
    if (schemes.has(url.protocol)) return url.origin;
  } catch {}
}

export function validOrigin(origin: unknown): origin is string {
  return typeof origin === 'string' && Buffer.byteLength(origin) <= maxOriginBytes && originOf(origin) === origin &&
    /^(?:https?|wss?):\/\/(?:[a-z0-9_.-]+|\[[0-9a-f:]+\])(?::[0-9]+)?$/.test(origin);
}
