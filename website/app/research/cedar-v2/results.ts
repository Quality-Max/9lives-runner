import rows from './pairs.json';

export const tools = ['lives', 'e2e'] as const;
export type Tool = typeof tools[number];
export const names = { lives: '9lives', e2e: 'e2e.com' };
export const apps = ['Shop', 'Rooms', 'Stock', 'Plans', 'Claims'];
type Row = typeof rows[number];

function group(app: string) {
  const runs = rows.filter(row => row.app === app.toLowerCase());
  const controls = runs.filter(row => row.id === 'control');
  const ids = [...new Set(runs.filter(row => row.id !== 'control').map(row => row.id))].sort();
  if (ids.length !== 20 || controls.length !== 4 ||
      controls.filter(row => row.layout === 'original').length !== 2 ||
      controls.some(row => tools.some(tool => row[tool].mismatches !== 0))) {
    throw Error('Invalid Cedar controls or case count for ' + app);
  }
  const cases = ids.map(id => {
    const pair = runs.filter(row => row.id === id);
    const original = pair.find(row => row.layout === 'original');
    const changed = pair.find(row => row.layout === 'changed');
    if (pair.length !== 2 || !original || !changed) throw Error('Invalid layout pair for ' + id);
    const detected = (tool: Tool) => pair.every(row => row[tool].repeated > 0);
    const lives = detected('lives');
    const e2e = detected('e2e');
    const outcome = lives ? (e2e ? 'both' : 'lives') : (e2e ? 'e2e' : 'neither');
    return { app, id, runs: [original, changed], lives, e2e, outcome } as const;
  });
  return { app, cases, controls, runs };
}

export const groups = apps.map(group);
export const defects = groups.flatMap(group => group.cases);
export const score = (cases: typeof defects, tool: Tool) => cases.filter(item => item[tool]).length;
export function medianSeconds(runs: Row[], tool: Tool) {
  const times = runs.map(row => row[tool].ms).sort((a, b) => a - b);
  const mid = times.length / 2; // 44 runs per app
  return (times[mid - 1] + times[mid]) / 2000;
}
