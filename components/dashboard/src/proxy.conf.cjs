// Development only. Browser requests remain on the Angular dev-server origin;
// the server forwards them to the local API or k3d ingress without CORS changes.
const target = process.env.IOT_API_TARGET || 'http://localhost:8080';
const backend = { target, changeOrigin: true };

module.exports = {
    '^/(?:login|register)(?:\\?|$)': {
        ...backend,
        // GET /login is an Angular page, while POST /login is authentication.
        // Returning a path skips the proxy and lets Angular serve its SPA.
        bypass(req) {
            if (req.method === 'GET' || req.method === 'HEAD') return '/index.html';
        },
    },
    '^/graphql(?:\\?|$)': { ...backend, ws: true },
    '^/api/v1(?:/|\\?|$)': { ...backend },
};
