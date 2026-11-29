import {
  createHmac,
  randomBytes,
  randomUUID,
  timingSafeEqual,
} from 'node:crypto';
import { boards, winningIds } from '../../../public/hunt/expedition/boards.mjs';

const week = 7 * 86400000;
const publicRows = (rows) => rows.map(({ name, score }) => ({ name, score }));
const response = (body, status = 200) =>
  Response.json(body, { status, headers: { 'Cache-Control': 'no-store' } });
const invalid = () =>
  response(
    {
      error:
        'This checkpoint is invalid or expired. Start a new player session.',
    },
    400,
  );

function unpack(ticket, key) {
  if (typeof ticket !== 'string') return null;
  const parts = ticket.split('.');
  if (parts.length !== 2) return null;
  const [payload, signature] = parts;
  const expected = createHmac('sha256', key).update(payload).digest();
  const actual = Buffer.from(signature || '', 'base64url');
  if (actual.length !== expected.length || !timingSafeEqual(expected, actual))
    return null;
  return JSON.parse(Buffer.from(payload, 'base64url').toString());
}
function pack(state, key) {
  const payload = Buffer.from(JSON.stringify(state)).toString('base64url');
  return (
    payload +
    '.' +
    createHmac('sha256', key).update(payload).digest('base64url')
  );
}
export function insertWinner(rows, winner) {
  const old = rows.find((row) => row.id === winner.id);
  if (old && old.elapsed <= winner.elapsed) return rows;
  return [...rows.filter((row) => row.id !== winner.id), winner]
    .sort(
      (a, b) =>
        a.elapsed - b.elapsed || a.at - b.at || a.id.localeCompare(b.id),
    )
    .slice(0, 10);
}
export async function handleBoard(request, store, now = Date.now()) {
  try {
    if (request.method === 'GET')
      return response({ winners: publicRows(await store.rows()) });
    if (
      request.method !== 'POST' ||
      request.headers.get('origin') !== new URL(request.url).origin ||
      request.headers.get('content-type') !== 'application/json'
    )
      return response({ error: 'Invalid request.' }, 403);
    const reader = request.body?.getReader();
    if (!reader) return invalid();
    let raw = '',
      size = 0;
    const decode = new TextDecoder();
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      size += value.length;
      if (size > 4096) {
        await reader.cancel();
        return invalid();
      }
      raw += decode.decode(value, { stream: true });
    }
    let data;
    try {
      data = JSON.parse(raw + decode.decode());
    } catch {
      return invalid();
    }
    if (!data || typeof data !== 'object') return invalid();
    const key = await store.key();
    if (data.action === 'join') {
      const name =
        typeof data.name === 'string' ? data.name.trim().normalize('NFC') : '';
      if (!/^[\p{L}\p{N}][\p{L}\p{M}\p{N} ._-]{0,23}$/u.test(name))
        return response(
          {
            error:
              'Use 1–24 letters, numbers, spaces, dots, underscores or hyphens.',
          },
          400,
        );
      return response({
        ticket: pack(
          { id: randomUUID(), name, created: now, next: 1, elapsed: 0 },
          key,
        ),
        next: 1,
        name,
      });
    }
    const state = unpack(data.ticket, key);
    if (
      !state ||
      now - state.created > week ||
      state.next !== data.level ||
      state.next > 12
    )
      return invalid();
    if (data.action === 'start' && state.start === undefined)
      return response({ round: pack({ ...state, start: now }, key) });
    if (
      data.action !== 'finish' ||
      !Number.isFinite(state.start) ||
      now < state.start
    )
      return invalid();
    const ids = winningIds(state.next);
    if (
      !Array.isArray(data.ids) ||
      data.ids.length !== ids.length ||
      new Set(data.ids).size !== ids.length ||
      !data.ids.every((id, i) =>
        boards[state.next - 7]?.ordered ? id === ids[i] : ids.includes(id),
      )
    )
      return invalid();
    if (state.next === 12) {
      const rows = await store.rows();
      const previous = rows.find((row) => row.id === state.id);
      if (previous)
        return response({
          next: 13,
          score: previous.score,
          winners: publicRows(rows),
        });
    }
    const duration = now - state.start;
    const limit = [30, 20, ...boards.map((board) => board.seconds)][
      state.next - 5
    ];
    // Allow for the return trip of a final click on a slow connection.
    if (limit && duration > (limit + 4) * 1000)
      return response({ error: 'The round expired. Restart this level.' }, 409);
    // The opening four levels allow pausing to watch a recorded test.
    if (limit) state.elapsed += duration;
    delete state.start;
    state.next++;
    if (state.next === 13) {
      const score = 7100 + Math.round(60000 / (60 + state.elapsed / 1000));
      const rows = await store.win({
        id: state.id,
        name: state.name,
        elapsed: state.elapsed,
        score,
        at: now,
      });
      return response({ next: 13, score, winners: publicRows(rows) });
    }
    return response({ next: state.next, ticket: pack(state, key) });
  } catch {
    return response(
      { error: 'The score service is unavailable. Please try again.' },
      503,
    );
  }
}
export const newSigningKey = () => randomBytes(32).toString('base64url');
