#!/bin/sh
# Optional Linux smoke test with the real CLIs. Only version, schema, and
# configuration commands run, inside a disposable offline mount namespace.
set -eu
for name in atc codex claude droid agy bwrap; do
    command -v "$name" >/dev/null || { echo "Missing $name" >&2; exit 1; }
done
set -- --unshare-all --die-with-parent --clearenv --ro-bind /usr /usr \
    --symlink usr/bin /bin --symlink usr/lib /lib --symlink usr/lib64 /lib64 \
    --dev /dev --proc /proc --tmpfs /tmp --tmpfs /home --chdir /tmp \
    --setenv HOME /home --setenv PATH /tools:/usr/bin --setenv LANG C
for name in atc codex claude droid agy; do
    set -- "$@" --ro-bind "$(readlink -f "$(command -v "$name")")" "/tools/$name"
done
exec timeout 90s bwrap "$@" -- /usr/bin/python3 -I - <<'PY'
import ctypes
import json
import os
from pathlib import Path
import shutil
import subprocess


def run(*args):
    return subprocess.check_output(args, stdin=subprocess.DEVNULL, text=True, timeout=15)


run("atc", "install")
personal = [Path.home() / base / "skills/atc-setup/SKILL.md" for base in (".agents", ".claude")]
guide = run("atc", "help", "setup")
assert all(file.read_text() == guide for file in personal)
plain = Path.home() / "unrelated"
plain.mkdir()

# Claude Code lists available commands on initialization. Send only the
# metadata request, never a user message.
request = dict(type="control_request", request_id="setup", request=dict(subtype="initialize"))
output = subprocess.check_output(
    ["claude", "--print", "--input-format", "stream-json", "--output-format", "stream-json",
     "--verbose", "--no-session-persistence"],
    cwd=plain, input=json.dumps(request) + "\n", text=True, timeout=15)
response, = [msg["response"] for msg in map(json.loads, output.splitlines())
             if msg["type"] == "control_response"]
assert response["request_id"] == "setup"
assert [cmd["name"] for cmd in response["response"]["commands"]
        if cmd["name"].startswith("atc-")] == ["atc-setup"]
print("Claude Code listed the personal setup skill outside a project.")

# Droid's offline tool listing advertises the skill tool but omits
# individual names. Confirm that it reads the actual shared file.
libc = ctypes.CDLL(None, use_errno=True)
fd = libc.inotify_init1(os.O_NONBLOCK | os.O_CLOEXEC)
assert fd >= 0
try:
    assert libc.inotify_add_watch(fd, os.fsencode(personal[0]), 1) > 0  # IN_ACCESS
    tools = json.loads(run("droid", "exec", "--list-tools", "--output-format", "json"))
    assert any(t["id"] == "skill" for t in tools)
    assert os.read(fd, 4096)
finally:
    os.close(fd)
print("Droid read the shared personal guide during tool discovery.")

run("git", "init", "-q", "-b", "main")
run("git", "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid",
    "commit", "-qm", "Fixture", "--allow-empty")
run("atc", "add", "all")
run("atc", "init")
for host in ("codex", "claude", "droid", "agy"):
    version = run("atc", "--as", "W1", "launch", host, "--", "--version").strip()
    assert version and version == run(host, "--version").strip(), host
    print(host, version)

# Use a throwaway Codex home for metadata inspection. The project is never
# trusted and there is no thread, model request, or tool call.
home = Path.home() / ".codex"
home.mkdir(exist_ok=True)
shutil.copyfile(".codex/hooks.json", home / "hooks.json")
with subprocess.Popen(["codex", "app-server", "--stdio"], cwd="/home",
                      stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as app:
    def request(n, method, params):
        app.stdin.write(json.dumps(dict(id=n, method=method, params=params)) + "\n")
        app.stdin.flush()
        for line in app.stdout:
            m = json.loads(line)
            if m.get("id") == n:
                return m["result"]
        raise RuntimeError("Codex closed before returning hooks")

    request(1, "initialize", dict(clientInfo=dict(name="atc-check", version="1.0")))
    entry, = request(2, "hooks/list", dict(cwds=["/home"]))["data"]
    found, = request(3, "skills/list", dict(cwds=["/tmp"]))["data"]
    outside, = request(4, "skills/list", dict(cwds=[str(plain)]))["data"]
    app.stdin.close()
    app.wait(timeout=5)
    assert not entry["errors"], entry
    hooks = entry["hooks"]
    assert len(hooks) == 4 and {h["eventName"] for h in hooks} == {
        "preToolUse", "postToolUse", "sessionEnd", "subagentStop"}, entry
    assert all(h["trustStatus"] == "untrusted" for h in hooks), entry
    assert not found["errors"], found["errors"]
    assert {s["name"] for s in found["skills"] if s["scope"] == "repo" and s["enabled"]} == {
        "atc-lead", "atc-worker"}
    for result in (found, outside):
        assert not result["errors"], result["errors"]
        setup, = [s for s in result["skills"] if s["name"] == "atc-setup"]
        assert setup["enabled"] and setup["scope"] == "user" and Path(setup["path"]) == personal[0]
    assert not any(s["name"] in ("atc-lead", "atc-worker") for s in outside["skills"])
print("Codex recognized the personal guide, both project roles and four untrusted hooks.")
(home / "hooks.json").unlink()

# Exercise Antigravity's native parser via a sandbox-only manifest.
manifest = json.dumps(dict(name="atc", version="1.0.0", description="ATC test"))
shared = Path.home() / ".agents"
(shared / "plugin.json").write_text(manifest)
report = json.loads(run("agy", "plugin", "validate", "--strict", "--json", str(shared)))
assert report["components"]["skills"] == 1, report
(shared / "plugin.json").unlink()
print("Antigravity validated the personal skill with a temporary manifest.")
run("atc", "uninstall", "--keep-binary")
assert all(not file.parent.exists() for file in personal)
assert run("atc", "version").startswith("atc ")

# Negative controls ensure these diagnostic commands really read the files.
assert "Invalid settings" not in run("claude", "doctor")
Path(".claude/settings.json").write_text("invalid")
assert "Invalid settings" in run("claude", "doctor")
print("Claude Code accepted generated settings and detected malformed JSON.")


def droid_checks():
    report = json.loads(run("droid", "doctor", "--checks", "config", "--json"))
    return {r["id"]: r["status"] for r in report["results"]}


assert droid_checks().get("configuration.valid") == "pass"
Path(".factory/hooks.json").write_text("invalid")
assert "configuration.hook-invalid" in droid_checks()
print("Droid accepted generated settings and detected malformed JSON.")

# Validate native hooks and skill discovery without installing a plugin.
Path(".agents/plugin.json").write_text(manifest)
report = json.loads(run("agy", "plugin", "validate", "--strict", "--json", ".agents"))
assert report["components"]["hooks"] and report["components"]["skills"] == 2, report
print("Antigravity validated the generated hook group and both skills.")
PY
