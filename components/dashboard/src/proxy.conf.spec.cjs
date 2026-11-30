const assert = require('node:assert/strict');
const { test } = require('node:test');
const { createServer } = require('node:http');
const { createHash } = require('node:crypto');
const { mkdtemp, rm } = require('node:fs/promises');
const { tmpdir } = require('node:os');
const path = require('node:path');
const proxy = require('./proxy.conf.cjs');

const match = url => Object.entries(proxy).find(([pattern]) => new RegExp(pattern).test(url))?.[1];

test('default ng serve enables the proxy and keeps authentication page requests in the SPA', () => {
    const config = require('../angular.json');
    assert.equal(config.projects.dashboard.architect.serve.options.proxyConfig, 'src/proxy.conf.cjs');
    for (const url of ['/login', '/login?next=home', '/register']) {
        assert.equal(match(url).bypass({ method: 'GET' }), '/index.html');
        assert.equal(match(url).bypass({ method: 'HEAD' }), '/index.html');
        assert.equal(match(url).bypass({ method: 'POST' }), undefined);
        assert.equal(match(url).bypass({ method: 'OPTIONS' }), undefined);
    }
    for (const url of ['/devices/device-1', '/loginwhatever', '/registerwhatever', '/graphqlwhatever', '/api/v123']) {
        assert.equal(match(url), undefined);
    }
    assert.equal(match('/graphql').ws, true);
    for (const url of ['/graphql?query=test', '/api/v1', '/api/v1/devices/device-1/metrics']) {
        assert.ok(match(url));
        assert.equal(match(url).changeOrigin, true);
        assert.equal(match(url).pathRewrite, undefined);
        assert.equal(match(url).rewriteWsOrigin, undefined);
    }
});

test('Angular-loaded Vite proxy forwards HTTP and WebSockets without rewriting API paths', { timeout: 10000 }, async t => {
    // Both servers are disposable loopback fixtures; no app API/database is used.
    const requests = [];
    const sockets = new Set();
    const backend = createServer((req, res) => {
        requests.push({ method: req.method, url: req.url, host: req.headers.host, authorization: req.headers.authorization, workspace: req.headers['x-workspace-id'] });
        req.resume();
        res.setHeader('Content-Type', 'application/json');
        res.end(JSON.stringify({ method: req.method, url: req.url }));
    });
    backend.on('upgrade', (req, socket) => {
        requests.push({ method: 'WS', url: req.url });
        sockets.add(socket);
        socket.once('close', () => sockets.delete(socket));
        const accept = createHash('sha1').update(req.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
        socket.write('HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ' + accept + '\r\n\r\n');
        socket.once('data', () => socket.destroy());
    });
    let vite;
    const frontend = createServer((req, res) => vite.middlewares(req, res, () => {
        res.setHeader('Content-Type', 'text/html');
        res.end('frontend:' + req.url);
    }));
    const root = await mkdtemp(path.join(tmpdir(), 'iot-dev-proxy-'));
    t.after(async () => {
        for (const socket of sockets) socket.destroy();
        await vite?.close();
        for (const server of [frontend, backend]) {
            server.closeAllConnections();
            await new Promise(resolve => server.close(resolve));
        }
        await rm(root, { recursive: true, force: true });
    });
    const listen = server => new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    await listen(backend);
    const backendAddress = `127.0.0.1:${backend.address().port}`;
    const buildDir = path.dirname(require.resolve('@angular/build/package.json'));
    const { loadProxyConfiguration } = require(path.join(buildDir, 'src/utils/load-proxy-config.js'));
    const loaded = await loadProxyConfiguration(path.resolve(__dirname, '..'), 'src/proxy.conf.cjs');
    for (const options of Object.values(loaded)) options.target = `http://${backendAddress}`;
    const { createServer: createViteServer } = await import('vite');
    vite = await createViteServer({
        root, configFile: false, appType: 'custom', logLevel: 'silent',
        server: { middlewareMode: { server: frontend }, proxy: loaded, hmr: false, watch: null },
        optimizeDeps: { noDiscovery: true, include: [] },
    });
    await listen(frontend);
    const origin = `http://127.0.0.1:${frontend.address().port}`;
    assert.equal(await (await fetch(`${origin}/login`)).text(), 'frontend:/index.html');
    assert.equal(await (await fetch(`${origin}/devices/device-1`)).text(), 'frontend:/devices/device-1');
    assert.equal(requests.length, 0);

    for (const url of ['/login', '/register', '/graphql', '/api/v1/devices/device-1/metrics']) {
        const response = await fetch(origin + url, {
            method: 'POST', headers: { 'Content-Type': 'application/json', Authorization: 'Bearer synthetic', 'X-Workspace-ID': 'synthetic-workspace' }, body: '{}',
        });
        assert.equal(response.status, 200);
        assert.deepEqual(await response.json(), { method: 'POST', url });
        assert.deepEqual(requests.at(-1), { method: 'POST', url, host: backendAddress, authorization: 'Bearer synthetic', workspace: 'synthetic-workspace' });
    }
    await new Promise((resolve, reject) => {
        const socket = new WebSocket(origin.replace('http:', 'ws:') + '/graphql?subscription=test');
        socket.addEventListener('open', () => { socket.close(); resolve(); }, { once: true });
        socket.addEventListener('error', reject, { once: true });
    });
    assert.deepEqual(requests.at(-1), { method: 'WS', url: '/graphql?subscription=test' });
});
