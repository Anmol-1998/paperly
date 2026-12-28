"""Stand-ins for Razorpay and a mail server, used only by the browser tests."""
import base64
import json
import os
import socketserver
import threading
import uuid
from email import message_from_bytes, policy
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

payments, mail = {}, []
AUTH = "Basic " + base64.b64encode(f"{os.environ['RAZORPAY_KEY_ID']}:{os.environ['RAZORPAY_KEY_SECRET']}".encode()).decode()


class Provider(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, body, status=200):
        raw = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        if self.path == "/test/mail":
            return self.reply(mail)
        if self.path.endswith("/payments"):
            order = self.path.split("/")[3]
            return self.reply({"items": [p for p in payments.values() if p["order_id"] == order]})
        self.reply(payments.get(self.path.rsplit("/", 1)[1], {}))

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")
        if self.path == "/test/pay":
            body["id"] = "pay_" + uuid.uuid4().hex[:14]
            payments[body["id"]] = body
            return self.reply(body)
        if self.headers.get("Authorization") != AUTH:
            return self.reply({"error": {"code": "BAD_REQUEST_ERROR"}}, 401)
        if self.path == "/v1/orders":
            return self.reply({"id": "order_" + uuid.uuid4().hex[:14], "amount": body["amount"]})
        self.reply({"id": "rfnd_" + uuid.uuid4().hex[:14], "payment_id": self.path.split("/")[3], "amount": body["amount"]})


class Mail(socketserver.StreamRequestHandler):
    def handle(self):
        say = lambda text: self.wfile.write(text.encode() + b"\r\n")
        say("220 test")
        to = []
        while line := self.rfile.readline():
            command = line.decode().strip()
            if command.upper().startswith("RCPT TO:"):
                to.append(command[8:].strip(" <>"))
            if command.upper() == "DATA":
                say("354 go")
                raw = b""
                while (part := self.rfile.readline()) != b".\r\n":
                    raw += part
                message = message_from_bytes(raw, policy=policy.default)
                mail.append({"to": to, "subject": message["subject"], "body": message.get_content()})
                to = []
            if command.upper() == "QUIT":
                say("221 bye")
                return
            say("250 ok")


socketserver.ThreadingTCPServer.allow_reuse_address = True
threading.Thread(target=socketserver.ThreadingTCPServer(("127.0.0.1", 18082), Mail).serve_forever, daemon=True).start()
ThreadingHTTPServer(("127.0.0.1", 18081), Provider).serve_forever()
