#!/usr/bin/env python3
import http.server, http.client, ssl, sys, time

UPSTREAM_HOST = "agentrouter.org"
UPSTREAM_PORT = 443
FORCE_UA = "opencode/2.3.2"
LISTEN = ("0.0.0.0", 18090)
SSL_CONTEXT = ssl.create_default_context()


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    _conn = None

    def _upstream(self):
        if self._conn is None:
            self._conn = http.client.HTTPSConnection(
                UPSTREAM_HOST, UPSTREAM_PORT, timeout=120, context=SSL_CONTEXT
            )
        return self._conn

    def _close_upstream(self):
        if self._conn is not None:
            try:
                self._conn.close()
            except Exception:
                pass
            self._conn = None

    def do_GET(self):
        self.forward()

    def do_POST(self):
        self.forward()

    def do_PUT(self):
        self.forward()

    def do_DELETE(self):
        self.forward()

    def forward(self):
        started = time.monotonic()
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
        data = None
        status = None
        upstream_started = time.monotonic()
        for attempt in range(2):
            conn = self._upstream()
            try:
                conn.request(self.command, self.path, body=body, headers=headers)
                resp = conn.getresponse()
                data = resp.read()
                status = resp.status
                resp_headers = resp.getheaders()
                if resp.will_close:
                    self._close_upstream()
                break
            except (http.client.RemoteDisconnected, BrokenPipeError, ConnectionResetError, http.client.BadStatusLine) as e:
                self._close_upstream()
                if attempt == 0:
                    continue
                sys.stderr.write("upstream error: %r\n" % (e,))
                try:
                    self.send_error(502, "upstream error")
                except Exception:
                    pass
                return
            except Exception as e:
                self._close_upstream()
                sys.stderr.write("upstream error: %r\n" % (e,))
                try:
                    self.send_error(502, "upstream error")
                except Exception:
                    pass
                return
        upstream_ms = (time.monotonic() - upstream_started) * 1000
        try:
            self.send_response(status)
            for k, v in resp_headers:
                if k.lower() in ("transfer-encoding", "connection", "content-length"):
                    continue
                self.send_header(k, v)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
        except Exception as e:
            sys.stderr.write("downstream error: %r\n" % (e,))
        total_ms = (time.monotonic() - started) * 1000
        sys.stderr.write(
            "%s %s %s bytes=%d upstream_ms=%.0f total_ms=%.0f\n"
            % (self.command, self.path, status, len(data), upstream_ms, total_ms)
        )

    def log_message(self, fmt, *args):
        return


class Server(http.server.ThreadingHTTPServer):
    allow_reuse_address = True


if __name__ == "__main__":
    Server(LISTEN, Handler).serve_forever()
