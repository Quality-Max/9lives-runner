import { get, put, BlobPreconditionFailedError } from '@vercel/blob';
import { insertWinner, newSigningKey } from './game.mjs';

const options = { access: 'private', addRandomSuffix: false };
const prefix = 'picture-hunt/v1/';
export function createStore(readBlob = get, writeBlob = put) {
  async function read(file) {
    const blob = await readBlob(prefix + file, {
      access: 'private',
      useCache: false,
    });
    return blob
      ? { data: await new Response(blob.stream).json(), etag: blob.blob.etag }
      : null;
  }
  async function create(file, data) {
    try {
      await writeBlob(prefix + file, JSON.stringify(data), options);
    } catch (error) {
      // Another instance may have created it first. Propagate storage failures.
      if (!(await read(file))) throw error;
    }
  }
  let cachedKey;
  return {
    async key() {
      if (cachedKey) return cachedKey;
      let saved = await read('signing-key');
      if (!saved) {
        await create('signing-key', newSigningKey());
        saved = await read('signing-key');
      }
      cachedKey = saved.data;
      return cachedKey;
    },
    async confirm(nonce, time) {
      const file = 'rounds/' + nonce;
      if (time !== null) await create(file, time);
      return (await read(file))?.data ?? null;
    },
    async rows() {
      return (await read('top-ten'))?.data ?? [];
    },
    async win(winner) {
      for (let attempt = 0; attempt < 8; attempt++) {
        const saved = await read('top-ten');
        if (!saved) {
          await create('top-ten', [winner]);
          continue;
        }
        const rows = insertWinner(saved.data, winner);
        if (JSON.stringify(rows) === JSON.stringify(saved.data)) return rows;
        try {
          await writeBlob(prefix + 'top-ten', JSON.stringify(rows), {
            ...options,
            ifMatch: saved.etag,
            allowOverwrite: true,
          });
          return rows;
        } catch (error) {
          if (!(error instanceof BlobPreconditionFailedError)) throw error;
        }
      }
      throw Error('Leaderboard busy');
    },
  };
}
export const store = createStore();
