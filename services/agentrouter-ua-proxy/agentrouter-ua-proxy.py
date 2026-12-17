#!/usr/bin/env python3
import http.server, http.client, ssl, sys

UPSTREAM_HOST = "agentrouter.org"
UPSTREAM_PORT = 443
FORCE_UA = "opencode/2.3.2"
LISTEN = ("0.0.0.0", 18090)


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def do_GET(self):
        self.forward()

    def do_POST(self):
        self.forward()

    def do_PUT(self):
        self.forward()

    def do_DELETE(self):
        self.forward()

    def forward(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length) if length else None
        headers = {}
        for k, v in self.headers.items():
            if k.lower() in (
                "host",
                "connection",
                "proxy-connection",
                "accept-encoding",
                "transfer-encoding",
                "content-length",
            ):
                continue
            headers[k] = v
        headers["User-Agent"] = FORCE_UA
        headers["Host"] = UPSTREAM_HOST
        if body is not None:
            headers["Content-Length"] = str(len(body))
        conn = http.client.HTTPSConnection(
            UPSTREAM_HOST,
            UPSTREAM_PORT,
            timeout=120,
            context=ssl.create_default_context(),
        )
        try:
            conn.request(self.command, self.path, body=body, headers=headers)
            resp = conn.getresponse()
            data = resp.read()
            self.send_response(resp.status)
            for k, v in resp.getheaders():
                if k.lower() in ("transfer-encoding", "connection", "content-length"):
                    continue
                self.send_header(k, v)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
        except Exception as e:
            sys.stderr.write("upstream error: %r\n" % (e,))
            try:
                self.send_error(502, "upstream error")
            except Exception:
                pass
        finally:
            conn.close()

    def log_message(self, fmt, *args):
        sys.stderr.write("%s - %s\n" % (self.address_string(), fmt % args))


class Server(http.server.ThreadingHTTPServer):
    allow_reuse_address = True


if __name__ == "__main__":
    Server(LISTEN, Handler).serve_forever()
