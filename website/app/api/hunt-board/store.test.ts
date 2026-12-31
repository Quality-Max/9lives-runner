import { BlobPreconditionFailedError, type get, type put } from "@vercel/blob";
import { describe, expect, it } from "vitest";
import { createStore } from "./store.mjs";

function storage() {
  const objects = new Map<string, { body: string; etag: string }>();
  let sequence = 0;
  let conflicts = 0;
  let readError: Error | undefined;
  let writeError: Error | undefined;
  const read = async (path: string) => {
    if (readError) throw readError;
    const item = objects.get(path);
    return (
      item && {
        stream: new Response(item.body).body,
        blob: { etag: item.etag },
      }
    );
  };
  const write = async (
    path: string,
    body: string,
    options: { ifMatch?: string },
  ) => {
    if (writeError) throw writeError;
    const prior = objects.get(path);
    if (prior && !options.ifMatch) throw Error("Already exists");
    if (options.ifMatch && (options.ifMatch !== prior?.etag || conflicts > 0)) {
      if (conflicts > 0) conflicts--;
      throw new BlobPreconditionFailedError();
    }
    objects.set(path, { body, etag: String(++sequence) });
  };
  return {
    board: createStore(
      read as unknown as typeof get,
      write as unknown as typeof put,
    ),
    blockWrites: (n: number) => {
      conflicts = n;
    },
    failReads: (error?: Error) => {
      readError = error;
    },
    failWrites: (error?: Error) => {
      writeError = error;
    },
  };
}
const player = (id: string, elapsed: number) => ({
  id,
  name: id,
  elapsed,
  score: 8000,
  at: 123,
});
describe("private leaderboard storage", () => {
  it("keeps all simultaneous finishes on creation and conditional updates", async () => {
    const { board } = storage();
    const players = ["a", "b", "c", "d"].map((id, i) => player(id, i + 1));
    await Promise.all(players.slice(0, 2).map((row) => board.win(row)));
    await Promise.all(players.slice(2).map((row) => board.win(row)));
    expect(await board.rows()).toEqual(players);
  });
  it("gives up after repeated conflicts and accepts a later retry", async () => {
    const { board, blockWrites } = storage();
    await board.win(player("a", 1));
    blockWrites(8);
    await expect(board.win(player("b", 2))).rejects.toThrow("Leaderboard busy");
    expect(await board.rows()).toEqual([player("a", 1)]);
    await board.win(player("b", 2));
    expect(await board.rows()).toHaveLength(2);
  });
  it("reports storage failures instead of retrying or accepting them", async () => {
    const { board, failReads, failWrites } = storage();
    const offline = Error("Storage offline");
    // Nothing exists yet, so a failed creation is not a lost race.
    failWrites(offline);
    await expect(board.win(player("a", 1))).rejects.toBe(offline);
    await expect(board.confirm("round", 100)).rejects.toBe(offline);
    await expect(board.key()).rejects.toBe(offline);
    failWrites();
    expect(await board.rows()).toEqual([]);
    expect(await board.confirm("round", null)).toBeNull();
    await board.win(player("a", 1));
    // A failed conditional update is not a conflict either.
    failWrites(offline);
    await expect(board.win(player("b", 2))).rejects.toBe(offline);
    failWrites();
    failReads(offline);
    await expect(board.rows()).rejects.toBe(offline);
    await expect(board.win(player("b", 2))).rejects.toBe(offline);
    failReads();
    expect(await board.rows()).toEqual([player("a", 1)]);
  });
  it("retains the first accepted finish across readbacks and retries", async () => {
    const { board } = storage();
    expect(await board.confirm("first", null)).toBeNull();
    expect(await board.confirm("first", 100)).toBe(100);
    expect(await board.confirm("first", 200)).toBe(100);
    expect(await board.confirm("first", null)).toBe(100);
  });
});
