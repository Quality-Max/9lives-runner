import { describe, expect, it } from "vitest";
import {
  handleBoard,
  insertWinner,
  newSigningKey,
  winningIds,
} from "./game.mjs";

type Winner = {
  id: string;
  name: string;
  score: number;
  elapsed: number;
  at: number;
};
type Reply = {
  ticket: string;
  round: string;
  next: number;
  score: number;
  spots: string[];
  cells: number[];
  winners: { name: string; score: number }[];
};
function game() {
  const key = newSigningKey(),
    finishes = new Map<string, number>();
  let rows: Winner[] = [],
    now = 100000;
  const store = {
    key: () => key,
    rows: () => rows,
    win: (winner: Winner) => (rows = insertWinner(rows, winner)),
    confirm: (nonce: string, time: number | null) => {
      if (time !== null && !finishes.has(nonce)) finishes.set(nonce, time);
      return finishes.get(nonce) ?? null;
    },
  };
  const origin = "https://game.example";
  const post = async (data: object) => {
    const response = await handleBoard(
      new Request(origin, {
        method: "POST",
        headers: { origin, "content-type": "application/json" },
        body: JSON.stringify(data),
      }),
      store,
      now,
    );
    return { status: response.status, data: (await response.json()) as Reply };
  };
  return {
    post,
    advance: (ms: number) => {
      now += ms;
    },
    winners: async () =>
      (
        (await (
          await handleBoard(new Request(origin), store, now)
        ).json()) as Reply
      ).winners,
  };
}

describe("ranked hunts", () => {
  it("rejects incomplete, foreign and expired checkpoints and duplicate finds", async () => {
    const { post, advance, winners } = game();
    const join = async () =>
      (await post({ action: "join", name: "Детектив" })).data.ticket;
    const ticket = await join();
    expect(ticket === (await join())).toBe(false);
    expect((await post({ action: "join", name: "  " })).status).toBe(400);
    expect((await post({ action: "start", ticket, level: 12 })).status).toBe(
      400,
    );
    const start = async () =>
      (await post({ action: "start", level: 1, ticket })).data;
    const a = await start(),
      b = await start();
    const find = (ticket: string, spot: string) =>
      post({ action: "find", level: 1, ticket, spot });
    expect(
      (
        await post({
          action: "finish",
          level: 1,
          ticket: a.round,
          ids: winningIds(1),
        })
      ).status,
    ).toBe(400);
    expect((await find(a.round, b.spots[0])).status).toBe(400);
    const first = await find(a.round, a.spots[0]);
    expect(first.status).toBe(200);
    expect((await find(first.data.round, a.spots[0])).status).toBe(400);
    // Rewriting a signed checkpoint cannot skip the finds or the levels.
    const [payload, signature] = first.data.round.split(".");
    const state = JSON.parse(Buffer.from(payload, "base64url").toString());
    const forge = (changes: object) =>
      Buffer.from(JSON.stringify({ ...state, ...changes })).toString(
        "base64url",
      ) +
      "." +
      signature;
    const finish = (level: number, ticket: string) =>
      post({ action: "finish", level, ticket });
    const done = { found: winningIds(1), finished: 100000 };
    expect((await finish(1, forge(done))).status).toBe(400);
    expect(
      (await finish(12, forge({ ...done, next: 12, found: winningIds(12) })))
        .status,
    ).toBe(400);
    advance(8 * 86400000);
    expect((await find(first.data.round, a.spots[1])).status).toBe(400);
    expect(await winners()).toEqual([]);
  });
  it("keeps the ten fastest finishers and preserves accepted finish times across retries", async () => {
    const { post, advance, winners } = game();
    let displaced: object = {};
    let firstScore = 0;
    for (let i = 0; i < 12; i++) {
      let ticket = (await post({ action: "join", name: "Player " + i })).data
        .ticket;
      for (let level = 1; level <= 12; level++) {
        const start = (await post({ action: "start", level, ticket })).data;
        let round = start.round;
        const ids = winningIds(level).map((id) => start.cells[id]);
        if (level === 9) {
          expect(
            (
              await post({
                action: "find",
                level,
                ticket: round,
                spot: start.spots[ids[1]],
              })
            ).status,
          ).toBe(400);
        }
        advance((12 - i) * 100);
        for (const id of ids) {
          const click = {
            action: "find",
            level,
            ticket: round,
            spot: start.spots[id],
          };
          const result = await post(click);
          expect(result.status).toBe(200);
          round = result.data.round;
          if (id === ids.at(-1)) {
            advance(40000);
            expect((await post(click)).data.round === round).toBe(true);
          }
        }
        const finish = { action: "finish", level, ticket: round };
        const result = await post(finish);
        expect(result.data.next).toBe(level + 1);
        // A lost response is retried later and must return the same result.
        advance(40000);
        expect((await post(finish)).data).toEqual(result.data);
        ticket = result.data.ticket;
        if (i === 0 && level === 12) {
          displaced = finish;
          firstScore = result.data.score;
        }
      }
    }
    expect((await post(displaced)).data.score).toBe(firstScore);
    const rows = await winners();
    expect(rows.map((r) => r.name)).toEqual(
      Array.from({ length: 10 }, (_, i) => "Player " + (11 - i)),
    );
    expect(Object.keys(rows[0]).sort()).toEqual(["name", "score"]);
    expect(rows[0].score).toBe(7100 + Math.round(60000 / 60.8));
  });
});
