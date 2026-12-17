export type Entry = { path: string; title: string; heading: string; text: string };

export function search(entries: Entry[], query: string) {
  const text = query.toLowerCase().trim();
  if (!text) return entries.filter(item => !item.path.includes('#')).slice(0, 8);
  const terms = text.split(/\s+/);
  const ranked = [];
  for (const item of entries) {
    const title = item.title.toLowerCase(), heading = item.heading.toLowerCase(), body = item.text.toLowerCase();
    let score = Number(!item.path.includes('#')) * 2;
    for (const term of terms) {
      if (heading.includes(term)) score += 12;
      else if (title.includes(term)) score += 7;
      else if (body.includes(term)) score += 1;
      else { score = 0; break; }
    }
    if (!score) continue;
    if (heading.includes(text)) score += 15;
    if (body.includes(text)) score += 3;
    ranked.push({ item, score });
  }
  return ranked.sort((a, b) => b.score - a.score).slice(0, 20).map(hit => hit.item);
}
