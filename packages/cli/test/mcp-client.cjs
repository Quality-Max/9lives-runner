'use strict';

const assert = require('node:assert/strict');

// The tools of the release this package pins. Change the list when the pin
// moves to a release that adds or removes one.
const releasedTools = [
  'assess_test', 'confirm_finding', 'generate_playwright_repro', 'get_failure', 'heal_test', 'inspect_page',
  'inspect_screen', 'list_failures', 'prove_wrong_target', 'run_test', 'scan_url',
];

const requests = [
  {
    jsonrpc: '2.0', id: 1, method: 'initialize',
    params: { protocolVersion: '2025-03-26', capabilities: {}, clientInfo: { name: 'launcher-smoke', version: '1' } },
  },
  { jsonrpc: '2.0', method: 'notifications/initialized' },
  { jsonrpc: '2.0', id: 2, method: 'tools/list' },
].map(message => JSON.stringify(message) + '\n').join('');

// stdout must hold exactly the two replies: the server's identity at
// `version`, then `tools` and no others.
function checkReplies(stdout, version, tools = releasedTools) {
  const replies = stdout.trimEnd().split('\n').map(line => JSON.parse(line));
  assert.deepEqual(replies.map(reply => [reply.jsonrpc, reply.id, reply.error]), [['2.0', 1, undefined], ['2.0', 2, undefined]]);
  const [initialized, listed] = replies.map(reply => reply.result);
  assert.equal(initialized.protocolVersion, '2025-03-26');
  assert.deepEqual(initialized.serverInfo, { name: '9lives', title: '9lives Go runner', version });
  assert.deepEqual(listed.tools.map(tool => tool.name).sort(), [...tools].sort());
  for (const tool of listed.tools) {
    assert.ok(tool.description, `${tool.name} description`);
    assert.equal(tool.inputSchema.type, 'object', `${tool.name} input schema`);
  }
}

module.exports = { releasedTools, requests, checkReplies };
