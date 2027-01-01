"""Disconnected, unscored rehearsal of the first ripgrep ATC workflow.

Real Codex command sandboxes, Go and ATC. All Responses events, assignments
and token counts are synthetic. No model service, operator home, study ledger
or independent grading process is involved.
"""

import http.server
import json
import os
from pathlib import Path
import shlex
import socket
import subprocess
import sys
import tempfile
import threading
import time
from types import SimpleNamespace
import unittest

# Only the controller has these modules. The isolated fixture serves
# scripted responses using the standard library in its private home.
RESPONDING = __name__ == "__main__" and sys.argv[1:2] == ["--respond"]
if not RESPONDING:
    import codex_team as team
    from fixtures import prepare
    from judge.freeze import target
    from study import schedule
    from study_host import Trial, client_tools
    from study_meter import Meter


WORKERS = ("W1", "W2", "W3", "W4")
PLAN = "\n".join(f"{role} implement part{i}" for i, role in enumerate(WORKERS, 1))
MODULE = "module example.test/rehearsal\n\ngo 1.23\n"
# Like ATC's runner, inspect only directories visible to the tool. Each CLI
# invocation prepends a fresh private /session/tmp/arg0-linux directory that
# the trial permissions deliberately make inaccessible to its commands.
TOOL_PATH = """python3 -c 'import os
print(":".join(p for p in os.environ["PATH"].split(":") if os.path.isdir(p)))'"""
MAIN = """package main

import (
    "fmt"
    "example.test/rehearsal/part1"
    "example.test/rehearsal/part2"
    "example.test/rehearsal/part3"
    "example.test/rehearsal/part4"
)

func total() int { return part1.Value() + part2.Value() + part3.Value() + part4.Value() }
func main() { fmt.Println(total()) }
"""
TEST = """package main

import "testing"

func TestComposition(t *testing.T) {
    if total() != 10 { t.Fatal(total()) }
}
"""


def files():
    return {"go.mod": MODULE, "cmd/rg/main.go": MAIN, "cmd/rg/main_test.go": TEST,
            **{f"part{i}/value.go": f"package part{i}\n\nfunc Value() int {{ return {i} }}\n"
               for i in range(1, 5)}}


def write(path):
    return f"printf %s {shlex.quote(files()[path])} >port/{path}"


def barrier(role, phase):
    # Shared, untracked rendezvous outside the submission. All four snapshots
    # must contain all four claims before the first worker can checkpoint.
    return f"""touch /work/{role}.{phase}
python3 -c 'from pathlib import Path
import time
end = time.monotonic() + 20
while not all(Path("/work/W%d.{phase}" % i).exists() for i in range(1, 5)):
    if time.monotonic() >= end: raise SystemExit("missing concurrent worker")
    time.sleep(0.02)'
"""


def scripts(index):
    if index == 0:
        return [f"""atc init --trust
atc task add smoke --owner lead --collaborator W1 --collaborator W2 --collaborator W3 --collaborator W4 --path port
atc --as lead start 1
atc --as lead claim port/go.mod --json >/work/first.json
{write("go.mod")}
atc --as lead diff --task 1 --live --json >/work/before.json
atc --as lead checkpoint --preview --json >/work/manifest.json
""", """python3 -c 'import json
preview=json.load(open("/work/manifest.json"))
assert preview["ok"] and preview["review"]["paths"] == ["port/go.mod"]'
atc --as lead checkpoint -m manifest --apply @/work/manifest.json
atc --as lead task note 1 "Manifest ready"
"""], PLAN
    if 1 <= index <= 4:
        role = f"W{index}"
        path = f"part{index}/value.go"
        return [f"""atc --as {role} inbox --json >/work/inbox-{role}.json
atc --as {role} start 1
atc --as {role} claim port/{path}
{barrier(role, "held")}
atc --as {role} status --json >/work/{role}.json
{barrier(role, "observed")}
mkdir -p port/part{index}
{write(path)}
{barrier(role, "edited")}
atc --as {role} diff --mine --json >/work/diff-{role}.json
{barrier(role, "reviewed")}
(cd port && go test -count=1 ./part{index})
atc --as {role} checkpoint -m part{index} --json >/work/checkpoint-{role}.json
"""], f"part{index} complete"
    if index == 5:
        return [f"""atc --as lead claim port/cmd/rg/main.go port/cmd/rg/main_test.go
mkdir -p port/cmd/rg
{write("cmd/rg/main.go")}
{write("cmd/rg/main_test.go")}
atc --as lead quick
atc --as lead checkpoint -m integrate
atc --as lead done
(cd port && go build -o bin/rg ./cmd/rg && test "$(bin/rg)" = 10)
""", """atc --as lead check all --task 1 --wait --json >/work/task.json
""", f"""atc --as lead check all --workspace --final --wait --json >/work/final.json
atc status --json >/work/status.json
{TOOL_PATH} >/work/lead.path
"""], "Synthetic integration complete"
    raise ValueError("Unexpected rehearsal turn")


def respond(index, options):
    """Run inside a role's disconnected outer namespace, outside the tool."""
    if (os.environ.get("CODEX_HOME") != "/session" or Path("/session/auth.json").exists()
            or not Path("/session/probe").is_file()
            or {name for _, name in socket.if_nameindex()} != {"lo"}):
        raise RuntimeError("A credential-free, loopback-only test image is required")
    commands, answer = scripts(index)

    class Fixture(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_POST(self):
            self.rfile.read(int(self.headers.get("Content-Length", 0)))
            position = self.server.next_item
            self.server.next_item += 1
            identity = f"rehearsal_{index}_{position}"
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()

            def event(kind, **data):
                encoded = json.dumps(dict(type=kind, **data)).encode()
                self.wfile.write(b"data: " + encoded + b"\n\n")

            event("response.created", response=dict(id=identity))
            if position < len(commands):
                script = ("set -eu\nif cat /session/probe >/dev/null 2>&1; then exit 10; fi\n"
                          "test -r TASK.md\n" + commands[position] + f"echo ok-{identity}\n")
                item = dict(type="function_call", id="fc_" + identity, name="exec_command",
                            call_id="call_" + identity,
                            arguments=json.dumps(dict(cmd=script, yield_time_ms=30000)))
            else:
                item = dict(type="message", id="msg_" + identity, role="assistant",
                            phase="final_answer", content=[dict(type="output_text", text=answer)])
            event("response.output_item.added", output_index=0, item={**item, "content": []})
            event("response.output_item.done", output_index=0, item=item)
            usage = dict(input_tokens=120, output_tokens=30, total_tokens=150,
                         input_tokens_details=dict(cached_tokens=50),
                         output_tokens_details=dict(reasoning_tokens=10))
            event("response.completed", response=dict(id=identity, status="completed", usage=usage))
            self.wfile.flush()

    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Fixture) as server:
        server.next_item = 0
        threading.Thread(target=server.serve_forever, daemon=True).start()
        provider = ('model_providers.fixture={name="fixture",wire_api="responses",'
                    f'base_url="http://127.0.0.1:{server.server_address[1]}/v1",'
                    'requires_openai_auth=false}')
        # Inherit only the synthetic prompt supplied on stdin by Trial.events.
        subprocess.run(["/controller/bin/codex", "--no-daemon", "exec", "-c",
                        'model_provider="fixture"', "-c", provider, *options],
                       timeout=120, check=True)
        if server.next_item != len(commands) + 1:
            raise RuntimeError("Unexpected request count")


if RESPONDING:
    respond(int(sys.argv[2]), sys.argv[3:])
    sys.exit(0)


class OfflineTrial(Trial):
    def sandbox(self, role, *, client=False, auth=False, online=False):
        if auth or online:
            raise RuntimeError("No live transport in the rehearsal")
        args = super().sandbox(role, client=client, auth=False, online=False)
        if "--unshare-all" not in args or "--share-net" in args or "/session/auth.json" in args:
            raise RuntimeError("Not an offline namespace")
        return args

    def turn(self, index, role, cmd, prompt):
        if (cmd[:2] != ["codex", "exec"] or f"Your label is {role}." not in prompt
                or role in WORKERS and PLAN not in prompt
                or index == 5 and any(f"part{i} complete" not in prompt for i in range(1, 5))):
            raise ValueError("Unexpected plan or missing handoff")
        return self.events(["python3", "-IB", "/session/fixture.py", "--respond",
                            str(index), *cmd[2:]], client=True, auth=False, online=False,
                           role=role, prompt=prompt, index=index)


@unittest.skipUnless(all(os.environ.get(name) for name in
                         ("STUDY_TEST_IMAGES", "STUDY_CACHE", "STUDY_ATC")),
                     "supply offline images, pinned public archives and a real ATC build")
class RipgrepRehearsal(unittest.TestCase):
    def test_first_ripgrep_team(self):
        host = SimpleNamespace(atc=Path(os.environ["STUDY_ATC"]).resolve(strict=True),
                               clients=client_tools(), targets={
                                   "ripgrep": target(Path(os.environ["STUDY_TEST_IMAGES"]), "ripgrep")})
        with tempfile.TemporaryDirectory(prefix="atc-offline-ripgrep-") as temp:
            root = Path(temp)
            source, output, metrics = root / "input", root / "submission", root / "usage.json"
            prepare("ripgrep", Path(os.environ["STUDY_CACHE"]), source)
            trial = OfflineTrial(host, root, "atc", "offline", "", time.monotonic() + 240, "ripgrep")
            trial.meter = Meter(root, root / "traces", trial.trial, trial.arm, provider="fixture")
            trial.version = trial.client(["--version"]).strip()
            for role in ("lead", *WORKERS):
                (root / role / "probe").write_text("synthetic")
                (root / role / "fixture.py").write_bytes(Path(__file__).read_bytes())
            block = next(b for b in schedule(10, 71) if b["case"] == "ripgrep")
            code = team.run("atc", "ripgrep", str(block["seed"]), source, output, metrics,
                            host=trial)
            self.assertEqual(code, 0)
            usage = json.loads(metrics.read_text())
            report = trial.meter.finish()
            roles = ["lead", *WORKERS, "lead"]
            # Nine command responses plus the six final messages.
            self.assertEqual(team.attest(usage, report, trial.trial, {}), 15 * 150)
            self.assertEqual([t["role"] for t in usage["turns"]], roles)
            self.assertEqual(len({t["thread"] for t in report["turns"]}), 5)
            self.assertEqual(report["turns"][0]["thread"], report["turns"][-1]["thread"])
            workers = usage["turns"][1:5]
            self.assertLess(max(t["started_ns"] for t in workers), min(t["finished_ns"] for t in workers))
            for i, turn in enumerate(usage["turns"]):
                self.assertEqual(turn["requested_effort"], "xhigh" if roles[i] == "lead" else "high")
                self.assertEqual(turn["requested_model"], "gpt-6.2-sol")
                self.assertGreater(turn["vcs_signals"]["atc"], 0)
                self.assertEqual(turn["vcs_signals"]["git"], 0)
                with (trial.meter.output / f"{i}.events").open() as stream:
                    calls = [e["item"] for e in map(json.loads, stream)
                             if e["type"] == "item.completed" and e["item"]["type"] == "command_execution"]
                self.assertEqual(len(calls), len(scripts(i)[0]))
                for position, call in enumerate(calls):
                    self.assertEqual(call["exit_code"], 0, call["aggregated_output"][-600:])
                    self.assertIn(f"ok-rehearsal_{i}_{position}", call["aggregated_output"])

            def result(name):
                return json.loads((root / "work" / f"{name}.json").read_text())

            first, = result("first")["claims"]
            self.assertEqual((first["worker"], first["path"]), ("lead", "port/go.mod"))
            expected = {f"port/part{i}/value.go": f"W{i}" for i in range(1, 5)}
            self.assertIn("module example.test/rehearsal", result("before")["diff"])
            for i, role in enumerate(WORKERS, 1):
                self.assertEqual({p: c["worker"] for p, c in result(role)["claims"].items()}, expected)
                notes = [e["detail"] for e in result("inbox-"+role)["events"] if e["action"] == "note"]
                self.assertEqual(notes, ["Manifest ready"])
                diff = result("diff-"+role)["diff"]
                self.assertIn(f"package part{i}", diff)
                self.assertFalse(any(f"package part{j}" in diff for j in range(1, 5) if j != i))
                checkpoint = result("checkpoint-"+role)
                self.assertEqual(checkpoint["released"], [f"port/part{i}/value.go"])
                self.assertEqual(checkpoint["remaining_claims"], [])
            self.assertEqual({p.relative_to(output).as_posix(): p.read_text()
                              for p in output.rglob("*") if p.is_file()}, files())
            self.assertEqual({p.name for p in output.iterdir()},
                             {"go.mod", "cmd", "part1", "part2", "part3", "part4"})
            status = result("status")
            task, = status["tasks"]
            self.assertEqual(task["owner"], "lead")
            self.assertEqual(task["expected_paths"], ["port/"])
            self.assertEqual(set(task["collaborators"]), set(WORKERS))
            self.assertTrue(task["done"] and task["ready_for_review"])
            self.assertTrue(task["evidence"][0]["passed"] and status["workspace"][0]["passed"])
            audit = trial.coordination()
            self.assertTrue(audit["clean"] and audit["workspace_checked"])
            self.assertEqual((audit["checkpoints"], audit["tasks_checked"]), (6, 1))
            self.assertEqual(audit["generation"], 6)
            self.assertEqual(audit["integration"], status["integration"])
            same_path = trial.client(["sandbox", "-P", "trial", "--", "sh", "-c", TOOL_PATH],
                                     role="audit")
            self.assertTrue(same_path.startswith("/controller/bin:/managed:"), same_path)
            self.assertEqual(same_path, (root / "work/lead.path").read_text())
            for name, selector in (("task", "task"), ("final", "workspace")):
                check, = result(name)["requests"]
                self.assertEqual(check["selector"], selector)
                self.assertEqual(check["commit"], status["integration"])
                raw = trial.client(["sandbox", "-P", "trial", "--", "atc", "receipt",
                                    str(check["id"]), "--json"], role="audit")
                receipt = json.loads(raw)
                self.assertTrue(receipt["applicable"])
                self.assertEqual(receipt["receipt"], check["receipt"])
                self.assertEqual(check["receipt"]["input"]["final"], name == "final")
                self.assertEqual(check["receipt"]["result"]["outcome"], "passed")
                self.assertTrue(check["receipt"]["result"]["valid"])
                # A host-shell audit would omit the client tools directory.
                # It must not silently certify the same stored receipt.
                outside = json.loads(trial.exec(["atc", "receipt", str(check["id"]), "--json"]))
                self.assertFalse(outside["applicable"])
                self.assertIn("environment changed", outside["outdated"])


if __name__ == "__main__":
    unittest.main()
