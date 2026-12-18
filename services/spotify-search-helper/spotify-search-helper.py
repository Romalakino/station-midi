#!/usr/bin/env python3
"""Resolve a voice music query to a Spotify URI using Parallel MCP web search.

Fallback for Soloist Station Lite when Spotify Web API credentials are absent.
Listens on 0.0.0.0:18091; only the Midi speaker is allowed by ufw.
"""
import difflib
import json
import os
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LISTEN = os.environ.get("SPOTIFY_HELPER_LISTEN", "0.0.0.0:18091")
MCP_URL = os.environ.get("PARALLEL_MCP_URL", "https://mcp.parallel.ai/mcp")
PROXY = os.environ.get("PARALLEL_MCP_PROXY", "http://192.168.1.237:11085")
TIMEOUT = float(os.environ.get("PARALLEL_MCP_TIMEOUT", "20"))
CACHE_TTL = float(os.environ.get("SPOTIFY_HELPER_CACHE_TTL", "600"))

SPOTIFY_RE = re.compile(
    r"https?://open\.spotify\.com/(?:intl-[a-z]{2}(?:-[a-z]{2})?/)?"
    r"(track|artist|album|playlist|episode|show)/([A-Za-z0-9]+)"
)
WORD_RE = re.compile(r"[a-z0-9]+")
CACHE = {}

CYR = {
    "а": "a", "б": "b", "в": "v", "г": "g", "д": "d", "е": "e", "ё": "e",
    "ж": "zh", "з": "z", "и": "i", "й": "i", "к": "k", "л": "l", "м": "m",
    "н": "n", "о": "o", "п": "p", "р": "r", "с": "s", "т": "t", "у": "u",
    "ф": "f", "х": "h", "ц": "ts", "ч": "ch", "ш": "sh", "щ": "shch",
    "ъ": "", "ы": "i", "ь": "", "э": "e", "ю": "yu", "я": "ya",
}

PROXY_OPENER = urllib.request.build_opener(
    urllib.request.ProxyHandler({"http": PROXY, "https": PROXY})
)


def log(*parts):
    print(time.strftime("%Y-%m-%d %H:%M:%S"), *parts, file=sys.stderr, flush=True)


def norm(text):
    text = (text or "").lower().replace("ё", "е")
    out = []
    for ch in text:
        if ch in CYR:
            out.append(CYR[ch])
        else:
            out.append(ch)
    return " ".join(WORD_RE.findall("".join(out)))


def tokens(text):
    return norm(text).split()


def token_matches(qtok, ttok):
    if qtok == ttok:
        return True
    if len(qtok) >= 3 and len(ttok) >= 3:
        if qtok.startswith(ttok) or ttok.startswith(qtok):
            return True
        if difflib.SequenceMatcher(None, qtok, ttok).ratio() >= 0.65:
            return True
    return False


def title_matches(query, title):
    qts = tokens(query)
    tts = tokens(title)
    if not qts or not tts:
        return False
    for qt in qts:
        if not any(token_matches(qt, tt) for tt in tts):
            return False
    return True


def call_mcp(objective, queries):
    body = {
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/call",
        "params": {
            "name": "web_search",
            "arguments": {"objective": objective, "search_queries": queries},
        },
    }
    data = json.dumps(body, ensure_ascii=False).encode("utf-8")
    headers = {
        "Content-Type": "application/json",
        "Accept": "application/json, text/event-stream",
        "User-Agent": "spotify-search-helper/1.0",
    }
    req = urllib.request.Request(MCP_URL, data=data, headers=headers, method="POST")
    raw = None
    for attempt in range(1, 4):
        try:
            with PROXY_OPENER.open(req, timeout=TIMEOUT) as resp:
                raw = resp.read().decode("utf-8", "replace")
            break
        except urllib.error.HTTPError as exc:
            log(f"mcp request failed attempt={attempt}:", repr(exc))
            if exc.code in (429, 500, 502, 503, 504) and attempt < 3:
                time.sleep(1.5 * attempt)
                continue
            return None, True
        except Exception as exc:
            log(f"mcp request failed attempt={attempt}:", repr(exc))
            return None, True
    if raw is None:
        return None, True
    payload = None
    for line in raw.splitlines():
        line = line.strip()
        if not line.startswith("data:"):
            continue
        try:
            obj = json.loads(line[5:].strip())
        except Exception:
            continue
        if obj.get("id") == 1 and "result" in obj:
            payload = obj["result"]
            break
    if payload is None:
        log("mcp response without result, bytes=", len(raw))
        return None, True
    try:
        text = payload["content"][0]["text"]
        return json.loads(text), False
    except Exception as exc:
        log("mcp result parse failed:", repr(exc))
        return None, True


def extract_candidates(data):
    top = []
    extra = []
    seen = set()

    def add(bucket, kind, sid, title, is_top):
        if kind in ("episode", "show"):
            return
        key = (kind, sid)
        if key in seen:
            return
        seen.add(key)
        bucket.append({"kind": kind, "id": sid, "title": title, "top": is_top})

    for item in data.get("results") or []:
        title = item.get("title") or ""
        url = item.get("url") or ""
        m = SPOTIFY_RE.search(url)
        if m:
            add(top, m.group(1), m.group(2), title, True)
        blobs = [title]
        excerpts = item.get("excerpts") or []
        if isinstance(excerpts, str):
            excerpts = [excerpts]
        blobs.extend(str(x) for x in excerpts)
        for blob in blobs:
            for m in SPOTIFY_RE.finditer(blob):
                add(extra, m.group(1), m.group(2), blob, False)
    return top, extra


def choose_uri(top, extra, query, wanted, explicit):
    # Web search cannot verify that a playlist has playable tracks for this
    # account; Soloist may accept an empty/unavailable playlist context and
    # report "playing" with no current item and no audio. Only return playlists
    # for explicit playlist requests; never fall back to a random playlist.
    playable = ("track", "artist", "album")

    def uri(c):
        return f"spotify:{c['kind']}:{c['id']}"

    if explicit:
        if wanted == "playlist":
            for c in top + extra:
                if c["kind"] == "playlist" and title_matches(query, c["title"]):
                    return uri(c)
            return None
        for c in top:
            if c["kind"] == wanted and title_matches(query, c["title"]):
                return uri(c)
        for c in extra:
            if c["kind"] == wanted and title_matches(query, c["title"]):
                return uri(c)
        for c in top:
            if c["kind"] in playable and title_matches(query, c["title"]):
                return uri(c)
        for c in extra:
            if c["kind"] in playable and title_matches(query, c["title"]):
                return uri(c)
        return None

    # Default (contexts=1): pick the best match by title, preferring a matching
    # artist for a one-word query (e.g. "Кино" -> artist Kino, not a song named Кино).
    artist = next((c for c in top if c["kind"] == "artist" and title_matches(query, c["title"])), None)
    track = next((c for c in top if c["kind"] == "track" and title_matches(query, c["title"])), None)
    album = next((c for c in top if c["kind"] == "album" and title_matches(query, c["title"])), None)
    words = tokens(query)
    if artist and len(words) == 1:
        return uri(artist)
    if track:
        return uri(track)
    if artist:
        return uri(artist)
    if album:
        return uri(album)
    for c in top:
        if c["kind"] in playable and title_matches(query, c["title"]):
            return uri(c)
    for c in extra:
        if c["kind"] in playable and title_matches(query, c["title"]):
            return uri(c)
    return None


def resolve(query, wanted, explicit):
    """Return (uri, unavailable). Failed MCP requests are not cached."""
    query = " ".join(query.split())
    if not query:
        return None, False
    key = (query.lower(), wanted, explicit)
    now = time.time()
    cached = CACHE.get(key)
    if cached and now - cached[0] < CACHE_TTL:
        return cached[1], False
    if explicit:
        objective = f"Find the Spotify {wanted} page for {query}"
        queries = [f"{query} Spotify {wanted}", f"site:open.spotify.com {query}"]
    else:
        objective = f"Find the Spotify page for {query}"
        queries = [f"{query} Spotify artist", f"{query} Spotify track", f"site:open.spotify.com {query}"]
    data, failed = call_mcp(objective, queries[:3])
    if failed:
        log(f"query={query!r} type={wanted} explicit={int(explicit)} -> unavailable")
        return None, True
    uri = None
    if data:
        top, extra = extract_candidates(data)
        uri = choose_uri(top, extra, query, wanted, explicit)
    CACHE[key] = (now, uri)
    log(f"query={query!r} type={wanted} explicit={int(explicit)} -> {uri}")
    return uri, False


class Handler(BaseHTTPRequestHandler):
    server_version = "spotify-search-helper/1.0"

    def _send(self, code, text, ctype="text/plain; charset=utf-8"):
        data = text.encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        parsed = urllib.parse.urlparse(self.path)
        params = urllib.parse.parse_qs(parsed.query)
        if parsed.path == "/health":
            self._send(200, "ok\n")
            return
        if parsed.path != "/spotify":
            self._send(404, "not found\n")
            return
        q = (params.get("q") or [""])[0]
        wanted = (params.get("type") or ["track"])[0].lower()
        if wanted not in ("track", "artist", "album", "playlist"):
            wanted = "track"
        explicit = (params.get("explicit") or ["0"])[0] in ("1", "true", "yes")
        try:
            uri, unavailable = resolve(q, wanted, explicit)
        except Exception as exc:
            log("resolve failed:", repr(exc))
            self._send(500, "error\n")
            return
        if unavailable:
            self._send(503, "search unavailable\n")
        elif uri:
            self._send(200, uri + "\n")
        else:
            self._send(404, "not found\n")

    def log_message(self, fmt, *args):
        log("http", fmt % args)


def main():
    host, _, port = LISTEN.partition(":")
    srv = ThreadingHTTPServer((host, int(port or "18091")), Handler)
    log(f"listening on {host}:{port} mcp={MCP_URL} proxy={PROXY}")
    srv.serve_forever()


if __name__ == "__main__":
    main()
