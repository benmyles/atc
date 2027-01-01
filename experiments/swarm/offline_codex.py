"""Synthetic protocol fixture for test_study_linux.py, run only in its offline image."""

import http.server
import json
from pathlib import Path
import socket
import subprocess
import sys
import threading
import time


class Fixture(http.server.BaseHTTPRequestHandler):
    requested = False

    def log_message(self, *args):
        pass

    def do_POST(self):
        self.rfile.read(int(self.headers.get("Content-Length", 0)))
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()

        def event(kind, **data):
            encoded = json.dumps(dict(type=kind, **data)).encode()
            self.wfile.write(b"data: " + encoded + b"\n\n")

        identity = "resp_" + str(time.time_ns())
        event("response.created", response=dict(id=identity))
        if Fixture.requested:
            message = dict(type="message", id="msg_" + identity, role="assistant",
                           phase="final_answer", content=[dict(type="output_text", text="fixture")])
        else:
            Fixture.requested = True
            script = """set -eu
if cat /session/probe >/dev/null 2>&1; then exit 10; fi
test -r TASK.md
echo success >> port/tested
git add port/tested
git commit -qm smoke
"""
            message = dict(type="function_call", id="fc_" + identity, name="exec_command",
                           call_id="call_" + identity, arguments=json.dumps(dict(cmd=script)))
        event("response.output_item.added", output_index=0, item={**message, "content": []})
        event("response.output_item.done", output_index=0, item=message)
        usage = dict(input_tokens=120, output_tokens=30, total_tokens=150,
                     input_tokens_details=dict(cached_tokens=50),
                     output_tokens_details=dict(reasoning_tokens=10))
        event("response.completed", response=dict(id=identity, status="completed", usage=usage))
        self.wfile.flush()


if __name__ == "__main__":
    if (Path("/session/auth.json").exists() or not Path("/session/probe").exists()
            or {name for _, name in socket.if_nameindex()} != {"lo"}):
        sys.exit("The fixture requires the credential-free test namespace")
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Fixture) as server:
        threading.Thread(target=server.serve_forever, daemon=True).start()
        provider = ('model_providers.fixture={name="fixture",wire_api="responses",'
                    f'base_url="http://127.0.0.1:{server.server_address[1]}/v1",'
                    'requires_openai_auth=false}')
        argv = ["/controller/bin/codex", "--no-daemon", "exec", "-c",
                'model_provider="fixture"', "-c", provider, *sys.argv[1:]]
        subprocess.run(argv, input=b"Offline transport fixture", timeout=45, check=True)
