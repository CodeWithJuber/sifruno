#!/usr/bin/python3
# STAND-IN for WHM API 1 over HTTPS in the proofs of the migration and of the
# mailbox move: not cPanel. It
# answers in the shapes cPanel's public API documentation gives
# (https://api.docs.cpanel.net), from the stand-in whmapi1 and uapi scripts
# and root's /root/.ssh, for root's API token only ("Authorization: whm
# root:TOKEN"). With /etc/standin-whm/broken present it prints what a
# hijacked cPanel printed instead of JSON.
import base64, http.server, json, os, re, ssl, subprocess, sys, urllib.parse
TOKEN = open('/etc/standin-whm/token').read().strip()
SSH = '/root/.ssh'
KEYS = SSH + '/authorized_keys'
LOG = open('/var/log/whm-standin.log', 'a', buffering=1)

def tool(args):
    env = {'PATH': '/usr/bin:/bin'}
    return subprocess.run(args, capture_output=True, text=True, env=env, timeout=60)

def authorized():
    try:
        return [l.rstrip('\n') for l in open(KEYS)]
    except FileNotFoundError:
        return []

def write_keys(lines):
    with open(KEYS, 'w') as f:
        f.write(''.join(l + '\n' for l in lines))
    os.chmod(KEYS, 0o600)

def key_file(name):
    name = os.path.basename(name or '')
    return name if re.fullmatch(r'[A-Za-z0-9._-]{1,128}', name) else None

class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def answer(self, function, result, reason, data=None, status=200):
        body = {'metadata': {'command': function, 'version': 1, 'result': result, 'reason': reason}}
        if data is not None:
            body['data'] = data
        raw = json.dumps(body).encode()
        self.send_response(status)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def text(self, status, text):
        raw = text.encode()
        self.send_response(status)
        self.send_header('Content-Type', 'text/plain')
        self.send_header('Content-Length', str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        url = urllib.parse.urlsplit(self.path)
        q = {k: v[0] for k, v in urllib.parse.parse_qs(url.query).items()}
        if not url.path.startswith('/json-api/') or q.get('api.version') != '1':
            return self.text(404, 'Not found')
        function = url.path[len('/json-api/'):]
        if self.headers.get('Authorization', '') != 'whm root:' + TOKEN:
            LOG.write('%s refused\n' % function)
            return self.text(403, 'Access denied')
        LOG.write('%s\n' % function)
        if os.path.exists('/etc/standin-whm/broken'):
            return self.text(200, '2026/01/02 03:04:05 LD_Preload detected, refusing to run\n2026/01/02 03:04:05 libinjected.so.1 The subprocess reported error number 3 when it ended. at bin/apitool.pl line 369.\n')
        if function in ('listaccts', 'domainuserdata', 'php_get_vhost_versions', 'fetch_vhost_ssl_components', 'export_zone_files'):
            args = ['/usr/local/cpanel/bin/whmapi1', '--output=json', function]
            if function == 'domainuserdata':
                args.append('domain=' + q.get('domain', ''))
            if function == 'export_zone_files':
                args.append('zone=' + q.get('zone', ''))
            for k in ('api.filter.enable', 'api.filter.a.field', 'api.filter.a.arg0', 'api.filter.a.type'):
                if function == 'fetch_vhost_ssl_components' and k in q:
                    args.append('%s=%s' % (k, q[k]))
            out = tool(args)
            if out.returncode != 0:
                return self.answer(function, 0, 'The function failed.')
            body = json.loads(out.stdout)
            if function == 'listaccts' and q.get('search'):
                if q.get('searchtype') != 'user' or q.get('searchmethod') != 'exact':
                    return self.answer(function, 0, 'The proof stand-in searches by exact user only.')
                body['data']['acct'] = [a for a in body['data']['acct'] if a['user'] == q['search']]
            meta = body['metadata']
            return self.answer(function, meta['result'], meta['reason'], body.get('data'))
        if function == 'uapi_cpanel':
            out = tool(['/usr/local/cpanel/bin/uapi', '--output=json', '--user=' + q.get('cpanel.user', ''), q.get('cpanel.module', ''), q.get('cpanel.function', '')]
                       + ['%s=%s' % (k, v) for k, v in sorted(q.items()) if not k.startswith(('api.', 'cpanel.'))])
            if out.returncode != 0:
                return self.answer(function, 0, 'The function failed.')
            return self.answer(function, 1, 'OK', {'uapi': json.loads(out.stdout)['result']})
        if function == 'importsshkey':
            name, key = key_file(q.get('name')), q.get('key', '')
            if not name or not re.fullmatch(r'ssh-ed25519 [A-Za-z0-9+/=]+ [A-Za-z0-9._-]+', key):
                return self.answer(function, 0, 'Invalid key or name.')
            with open('%s/%s.pub' % (SSH, name), 'w') as f:
                f.write(key + '\n')
            return self.answer(function, 1, 'Key imported.')
        if function == 'authorizesshkey':
            name, text = key_file(q.get('file')), q.get('text', '')
            if not text and name and os.path.exists('%s/%s' % (SSH, name)):
                text = open('%s/%s' % (SSH, name)).read().strip()
            if not re.fullmatch(r'ssh-ed25519 [A-Za-z0-9+/=]+ [A-Za-z0-9._-]+', text):
                return self.answer(function, 0, 'The key does not exist.')
            lines = [l for l in authorized() if not l.endswith(text)]
            if q.get('authorize') == '1':
                options = q.get('options', '')
                lines.append((options + ' ' if options else '') + text)
            write_keys(lines)
            return self.answer(function, 1, 'OK', {'file': name or '', 'authorized': 1 if q.get('authorize') == '1' else 0})
        if function == 'deletesshkey':
            name = key_file(q.get('file'))
            path = '%s/%s' % (SSH, name) if name else None
            if not path or not os.path.exists(path):
                return self.answer(function, 0, 'The key file does not exist.')
            text = open(path).read().strip()
            os.remove(path)
            if q.get('leave_authorized') == '0':
                write_keys([l for l in authorized() if not l.endswith(text)])
            return self.answer(function, 1, 'OK', {'file': path})
        if function == 'listsshkeys':
            keys = []
            for name in sorted(os.listdir(SSH)):
                if name.endswith('.pub'):
                    text = open('%s/%s' % (SSH, name)).read().strip()
                    keys.append({'file': name, 'authorized': 1 if any(l.endswith(text) for l in authorized()) else 0,
                                 'comment': text.split(' ')[-1], 'private': 0, 'text': text if q.get('public_texts') == '1' else ''})
            return self.answer(function, 1, 'OK', {'keys': keys})
        return self.answer(function, 0, 'The proof stand-in does not offer ' + function + '.')

context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
context.load_cert_chain('/etc/standin-whm/cert.pem', '/etc/standin-whm/key.pem')
server = http.server.ThreadingHTTPServer(('0.0.0.0', 2087), Handler)
server.socket = context.wrap_socket(server.socket, server_side=True)
server.serve_forever()
