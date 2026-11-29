import { describe, expect, it } from 'vitest';
import { handleBoard, insertWinner, newSigningKey } from './game.mjs';
import { winningIds } from '../../../public/hunt/expedition/boards.mjs';

type PublicBoard = { winners: { name: string; score: number }[] };
type Finished = PublicBoard & { next: number; score: number };
async function body<T>(response: Response): Promise<T> {
  return (await response.json()) as T;
}

function board() {
  const origin = 'https://game.example';
  const key = newSigningKey();
  type Winner = {
    id: string;
    name: string;
    elapsed: number;
    score: number;
    at: number;
  };
  let rows: Winner[] = [];
  let now = 100000;
  const store = {
    key: () => key,
    rows: () => rows,
    win: (winner: Winner) => (rows = insertWinner(rows, winner)),
  };
  const post = (body: object) =>
    handleBoard(
      new Request(origin, {
        method: 'POST',
        headers: { origin, 'content-type': 'application/json' },
        body: JSON.stringify(body),
      }),
      store,
      now,
    );
  const get = async () =>
    body<PublicBoard>(await handleBoard(new Request(origin), store, now));
  const advance = (duration: number) => {
    now += duration;
  };
  const join = async (name: string) =>
    (await body<{ ticket: string }>(await post({ action: 'join', name })))
      .ticket;
  const start = async (ticket: string, level: number) =>
    (
      await body<{ round: string }>(
        await post({ action: 'start', level, ticket }),
      )
    ).round;
  return { post, get, advance, join, start };
}

describe('public hunt leaderboard', () => {
  it('issues separate sessions and requires ordered completed levels', async () => {
    const { post, get, join, start, advance } = board();
    const ticket = await join('Детектив');
    expect(typeof ticket).toBe('string');
    expect(ticket === (await join('Детектив'))).toBe(false);
    expect((await post({ action: 'join', name: '   ' })).status).toBe(400);
    expect((await post({ action: 'start', ticket, level: 12 })).status).toBe(
      400,
    );
    expect(
      (await post({ action: 'start', ticket: ticket + '.extra', level: 1 }))
        .status,
    ).toBe(400);
    const round = await start(ticket, 1);
    expect(
      (await post({ action: 'start', ticket: round, level: 1 })).status,
    ).toBe(400);
    for (const ids of [[], Array(9).fill(0)]) {
      expect(
        (await post({ action: 'finish', ticket: round, level: 1, ids })).status,
      ).toBe(400);
    }
    advance(8 * 86400000);
    expect(
      (
        await post({
          action: 'finish',
          ticket: round,
          level: 1,
          ids: winningIds(1),
        })
      ).status,
    ).toBe(400);
    expect(await get()).toEqual({ winners: [] });
  });

  it('publishes the ten fastest finishers, with stable ties and a single entry on retry', async () => {
    const { post, get, join, start, advance } = board();
    for (let player = 0; player < 12; player++) {
      let ticket = await join('Player ' + player);
      for (let level = 1; level <= 12; level++) {
        const round = await start(ticket, level);
        const finish = {
          action: 'finish',
          level,
          ticket: round,
          ids: winningIds(level),
        };
        if (player === 0 && level === 9) {
          expect(
            (await post({ ...finish, ids: [...finish.ids].reverse() })).status,
          ).toBe(400);
          advance(33000);
          expect((await post(finish)).status).toBe(409);
          finish.ticket = await start(ticket, level);
        }
        advance((12 - Math.max(1, player)) * 100);
        const response = await post(finish);
        expect(response.status).toBe(200);
        if (level < 12) {
          const result = await body<{ next: number; ticket: string }>(response);
          ticket = result.ticket;
          expect(result.next).toBe(level + 1);
        } else {
          const result = await body<Finished>(response);
          expect(result.next).toBe(13);
          advance(30000);
          const repeat = await body<Finished>(await post(finish));
          expect(repeat.score).toBe(result.score);
          expect(repeat.winners).toEqual(result.winners);
        }
      }
    }
    const { winners } = await get();
    expect(winners.map((row: { name: string }) => row.name)).toEqual(
      Array.from({ length: 10 }, (_, i) => 'Player ' + (11 - i)),
    );
    expect(Object.keys(winners[0]).sort()).toEqual(['name', 'score']);
    expect(winners[0].score).toBe(7100 + Math.round(60000 / 60.8));
  });
});
