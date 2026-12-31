// A synthetic checkout on loopback. `--broken` serves the build with defects.
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');

function createApp(build) {
  const page = fs.readFileSync(path.join(__dirname, `${build}.html`));
  return http.createServer((request, response) => {
    const answer = (status, type, body) => response.writeHead(status, {'content-type': type}).end(body);
    request.resume();
    const {pathname} = new URL(request.url, 'http://localhost');
    if (pathname === '/checkout') return answer(200, 'text/html; charset=utf-8', page);
    if (pathname === '/api/cart') return answer(200, 'application/json', '[{"name":"Blue mug"}]');
    if (pathname === '/api/orders' && request.method === 'POST') return answer(201, 'application/json', '{"id":"A-1"}');
    return answer(404, 'text/plain', 'not found');
  });
}

module.exports = {createApp};

if (require.main === module) {
  const build = process.argv.includes('--broken') ? 'broken' : 'healthy';
  createApp(build).listen(Number(process.env.PORT) || 0, '127.0.0.1', function () {
    console.log(`${build} checkout on http://127.0.0.1:${this.address().port}`);
  });
}
