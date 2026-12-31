# A synthetic shop. It stores nothing outside its volume.
import http.server
import os
import socket
import sqlite3
import urllib.parse

PAGE = b"""<!doctype html><title>Shop</title><form method="post" action="/sign-in">
<label>Name <input name="name"></label><label>Password <input name="password" type="password"></label>
<button>Sign in</button></form>"""


class Shop(http.server.BaseHTTPRequestHandler):
    def reply(self, status, body):
        self.send_response(status)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/healthz":
            socket.create_connection((os.environ["DATABASE_HOST"], 5432), 2).close()
            self.reply(200, b"ok")
        elif self.path == "/origin":
            self.reply(200, os.environ["PUBLIC_ORIGIN"].encode())
        elif self.path == "/":
            self.reply(200, PAGE)
        else:
            self.reply(404, b"")

    def do_POST(self):
        form = urllib.parse.parse_qs(self.rfile.read(int(self.headers["Content-Length"])).decode())
        row = (form.get("name", [""])[0], form.get("password", [""])[0])
        with sqlite3.connect("/data/shop.db") as db:
            found = db.execute("SELECT name FROM shoppers WHERE name = ? AND password = ?", row).fetchone()
        self.reply(200 if found else 403, b"<h1>Welcome, robin</h1>" if found else b"<h1>Refused</h1>")

    def log_message(self, *_):
        pass


http.server.ThreadingHTTPServer(("", 3000), Shop).serve_forever()
