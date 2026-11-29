import {
  createHmac,
  randomBytes,
  randomUUID,
  timingSafeEqual,
} from "node:crypto";
import { boards } from "../../../public/hunt/expedition/boards.mjs";

const week = 7 * 86400000;
const publicRows = (rows) => rows.map(({ name, score }) => ({ name, score }));
const response = (body, status = 200) =>
  Response.json(body, { status, headers: { "Cache-Control": "no-store" } });
const invalid = () =>
  response(
    {
      error:
        "This checkpoint is invalid or expired. Start a new player session.",
    },
    400,
  );

function unpack(ticket, key) {
  if (typeof ticket !== "string") return null;
  const parts = ticket.split(".");
  if (parts.length !== 2) return null;
  const [payload, signature] = parts;
  const expected = createHmac("sha256", key).update(payload).digest();
  const actual = Buffer.from(signature || "", "base64url");
  if (actual.length !== expected.length || !timingSafeEqual(expected, actual))
    return null;
  return JSON.parse(Buffer.from(payload, "base64url").toString());
}
function pack(state, key) {
  const payload = Buffer.from(JSON.stringify(state)).toString("base64url");
  return (
    payload +
    "." +
    createHmac("sha256", key).update(payload).digest("base64url")
  );
}
const expired = () =>
  response({ error: "The round expired. Restart this level." }, 409);
function spotHandle(round, id, key) {
  return createHmac("sha256", key)
    .update("spot/" + round.nonce + "/" + id)
    .digest("base64url");
}
function layout(round, key) {
  const cells = Array.from({ length: 9 }, (_, id) => id);
  if (round.next < 7) return cells;
  return cells.sort((a, b) =>
    spotHandle(round, a, key).localeCompare(spotHandle(round, b, key)),
  );
}
export function winningIds(level) {
  const board = boards[level - 7];
  if (board)
    return [...board.symbols].flatMap((symbol, id) =>
      symbol === "F" ? [id] : [],
    );
  if ([1, 2].includes(level)) return [0, 1, 2, 3, 4, 5, 6, 7, 8];
  if ([3, 5, 6].includes(level)) return [1, 2, 4, 5, 6, 8];
  if (level === 4) return [4];
  return [];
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
    if (request.method === "GET")
      return response({ winners: publicRows(await store.rows()) });
    if (
      request.method !== "POST" ||
      request.headers.get("origin") !== new URL(request.url).origin ||
      request.headers.get("content-type") !== "application/json"
    )
      return response({ error: "Invalid request." }, 403);
    const reader = request.body?.getReader();
    if (!reader) return invalid();
    let raw = "",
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
    if (!data || typeof data !== "object") return invalid();
    const key = await store.key();
    if (data.action === "join") {
      const name =
        typeof data.name === "string" ? data.name.trim().normalize("NFC") : "";
      if (!/^[\p{L}\p{N}][\p{L}\p{M}\p{N} ._-]{0,23}$/u.test(name))
        return response(
          {
            error:
              "Use 1–24 letters, numbers, spaces, dots, underscores or hyphens.",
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
    if (data.action === "start" && state.start === undefined) {
      const round = { ...state, nonce: randomUUID(), start: now, found: [] };
      const spots = Array.from({ length: 9 }, (_, id) =>
        spotHandle(round, id, key),
      );
      return response({
        round: pack(round, key),
        spots,
        cells: layout(round, key),
      });
    }
    if (!Number.isFinite(state.start) || now < state.start) return invalid();
    const cells = layout(state, key);
    const ids = winningIds(state.next).map((original) => cells[original]);
    const limit = [30, 20, ...boards.map((board) => board.seconds)][
      state.next - 5
    ];
    if (data.action === "find") {
      const id = ids.find((id) => spotHandle(state, id, key) === data.spot);
      if (
        id === undefined ||
        state.found.includes(id) ||
        (boards[state.next - 7]?.ordered && id !== ids[state.found.length])
      )
        return invalid();
      const inTime = !limit || now - state.start <= (limit + 4) * 1000;
      state.found.push(id);
      if (state.found.length === ids.length) {
        // Keep the first accepted finish time, including when its response was lost.
        state.finished = await store.confirm(state.nonce, inTime ? now : null);
        if (state.finished === null) return expired();
      } else if (!inTime) return expired();
      return response({ round: pack(state, key) });
    }
    if (
      data.action !== "finish" ||
      !Number.isFinite(state.finished) ||
      state.found.length !== ids.length
    )
      return invalid();
    const finished = state.finished;
    if (limit) state.elapsed += finished - state.start;
    delete state.start;
    delete state.nonce;
    delete state.found;
    delete state.finished;
    state.next++;
    if (state.next === 13) {
      const score = 7100 + Math.round(60000 / (60 + state.elapsed / 1000));
      const rows = await store.win({
        id: state.id,
        name: state.name,
        elapsed: state.elapsed,
        score,
        at: finished,
      });
      return response({ next: 13, score, winners: publicRows(rows) });
    }
    return response({ next: state.next, ticket: pack(state, key) });
  } catch {
    return response(
      { error: "The score service is unavailable. Please try again." },
      503,
    );
  }
}
export const newSigningKey = () => randomBytes(32).toString("base64url");
