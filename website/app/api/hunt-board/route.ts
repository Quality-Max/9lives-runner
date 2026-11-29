import { handleBoard } from './game.mjs';
import { store } from './store.mjs';

export const dynamic = 'force-dynamic';
export function GET(request: Request) {
  return handleBoard(request, store);
}
export function POST(request: Request) {
  return handleBoard(request, store);
}
