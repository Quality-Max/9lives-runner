import { readFileSync } from 'node:fs';
import { expect, it } from 'vitest';
import { docs, pages } from '../../../.docs/content.json';
import { search, type Entry } from './search';

const index: Entry[] = JSON.parse(readFileSync('public/docs-search.json', 'utf8'));

it('finds platform setup, a nested launch diagnostic and the CLI flag for batch reuse', () => {
  expect(search(index, 'XCTest')[0].path).toBe('/docs/native-ios');
  expect(search(index, 'android launch diagnostics')[0].path).toBe('/docs/device-protocol#android-launch-diagnostics');
  expect(search(index, '--device-reuse').map(hit => hit.path)).toContain('/docs/native-batch#run-the-repository-example');
  expect(search(index, 'zz-no-such-driver')).toEqual([]);
});

it('indexes every rendered section and only links to generated anchors', () => {
  expect(new Set(index.map(entry => entry.path)).size).toBe(index.length);
  for (const { path } of docs) {
    const doc = pages[path as keyof typeof pages];
    expect(index.some(entry => entry.path === path)).toBe(true);
    for (const { id } of doc.sections) {
      expect(doc.html).toContain('id="' + id + '"');
      expect(index.some(entry => entry.path === path + '#' + id)).toBe(true);
    }
  }
});

it('keeps Appium separate and preserves shell line continuations in the native setup examples', () => {
  for (const platform of ['ios', 'android'] as const) {
    const page = pages[`/docs/native-${platform}`];
    const command = index.find(item => item.path.startsWith(page.path + '#run-'))!.text;
    expect(command).toContain('--target ' + platform + ':finance');
    expect(command).toContain('--sdk ' + String.fromCharCode(92) + ' --config');
    expect(page.html).toContain('href="/docs/' + platform + '-driver"');
    expect(page.html).toContain('href="/docs/native-batch"');
  }
});
