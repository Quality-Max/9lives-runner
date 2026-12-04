'use strict';

const { readFile } = require('node:fs/promises');
const { join } = require('node:path');
const assert = require('node:assert/strict');

if (process.env.NINELIVES_TEST_ARCH) {
  Object.defineProperty(process, 'arch', { value: process.env.NINELIVES_TEST_ARCH });
}

globalThis.fetch = async url => {
  const fixtures = process.env.NINELIVES_TEST_ASSETS;
  if (!fixtures) throw new Error('test network is disabled');
  const { version } = require('../package.json');
  const prefix = `https://github.com/Quality-Max/9lives-runner/releases/download/v${version}/`;
  assert.ok(url.startsWith(prefix), 'launcher must fetch its own package version');
  const name = url.slice(prefix.length);
  assert.match(name, /^(SHA256SUMS|9l-(darwin|linux|windows)-(amd64|arm64)\.(tar\.gz|zip))$/);
  try {
    return new Response(await readFile(join(fixtures, name)));
  } catch (error) {
    if (error.code !== 'ENOENT') throw error;
    return new Response(null, { status: 404 });
  }
};
