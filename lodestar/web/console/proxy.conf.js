var fs = require('fs');
var path = require('path');
var process = require('process');

var forwarded = {
  // This project's API, on the application's server.
  '/console/api/': {
    target: 'http://127.0.0.1:' + (process.env.API_PORT || '8090'),
    secure: false,
    logLevel: 'debug',
    changeOrigin: true,
    headers: {
      Connection: 'Keep-Alive',
    },
  },
};

// Every other browser application of the workspace that serves under a path of its own is
// forwarded to its own development server, so a link the application mails for it (the
// invitation of a second sign-in, say) opens at this address too. The workspace's
// angular.json is read when the development server starts, so a project added, moved or
// removed is followed at the next start. Live reload works through the forwarding and hot
// replacement does not, which is why every start script runs ng serve with --no-hmr.
var workspace = __dirname;
while (!fs.existsSync(path.join(workspace, 'angular.json')) && path.dirname(workspace) !== workspace) {
  workspace = path.dirname(workspace);
}
var projects = JSON.parse(fs.readFileSync(path.join(workspace, 'angular.json'), 'utf8')).projects || {};
Object.keys(projects).forEach(function (name) {
  var serve = (projects[name].architect || {}).serve || {};
  var options = serve.options || {};
  var development = (serve.configurations || {}).development || {};
  // The path is the workspace's own angular.json value, read to tell this file's own
  // project from the others: nothing from a request reaches it.
  // nosemgrep: javascript.lang.security.audit.path-traversal.path-join-resolve-traversal.path-join-resolve-traversal
  var own = options.proxyConfig && path.resolve(workspace, options.proxyConfig) === __filename;
  var mount = (options.servePath || '/').replace(/\/+$/, '');
  if (own || mount === '' || !development.port) {
    return;
  }
  forwarded[mount + '/'] = {
    target: 'http://127.0.0.1:' + development.port,
    secure: false,
    ws: true,
    changeOrigin: true,
  };
});

module.exports = forwarded;
