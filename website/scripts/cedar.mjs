// Bundle the published snapshot for both site builders. No runtime filesystem or fetch.
import { createHash } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';

const file = 'cedar-v2-pairs.csv';
const csv = readFileSync('public/research/' + file, 'utf8');
const manifest = JSON.parse(readFileSync('public/research/cedar-v2-manifest.json', 'utf8'));
if (createHash('sha256').update(csv).digest('hex') !== manifest.sha256[file]) {
  throw Error('Cedar paired results do not match the published manifest');
}

const samples = (checks, mismatches, repeated, ms) => ({ checks, mismatches, repeated, ms });
const pairs = csv.trim().split(/\r?\n/).slice(1).map(line => {
  // All fields in this pinned export are comma-free.
  const [app, id, layout, ...values] = line.split(',');
  const nums = values.map(Number);
  return { app, id, layout, lives: samples(...nums.slice(0, 4)), e2e: samples(...nums.slice(4)) };
});
writeFileSync('app/research/cedar-v2/pairs.json', JSON.stringify(pairs));
