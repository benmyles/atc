"""Public preflight commitments and private, one-time corpus preparation."""

from pathlib import Path
import secrets
import shutil
import sys

from . import review
from .common import APPS, HERE, digest, load, save, sha256, tree_hash
from .corpus import read_case, rehearse, verify_cases, workload
from .policy import CACHES
from .runtime import Box, bwrap


REFERENCE = {"gojq": ["/app/gojq"], "ripgrep": ["/app/rg"],
             "credo": ["/app/run"], "commitlint": ["/app/run"]}
VERSIONS = {"gojq": [["rustc", "--version"], ["cargo", "--version"]],
            "ripgrep": [["go", "version"]],
            "credo": [["node", "--version"], ["npm", "--version"]],
            "commitlint": [["mix", "--version"]]}


def policy(root, app):
    data = load(root / "policy.json")[app]
    if (set(data) != {"tools", "env", "packages"}
            or not isinstance(data["tools"], str) or not data["tools"].strip()
            or not isinstance(data["env"], dict) or not isinstance(data["packages"], dict)
            or any(not isinstance(x, str) or not x for table in (data["env"], data["packages"])
                   for pair in table.items() for x in pair)):
        raise ValueError("Invalid target tool and package policy")
    return data


def target(root, app):
    return Box(root / app / "target", policy(root, app)["env"])


def reference(root, app):
    folder = root / app
    manifest = load(folder / "build.json")
    image = folder / "reference"
    executable = image / REFERENCE[app][0].lstrip("/")
    if (manifest["commit"] != APPS[app]["commit"]
            or manifest["archive_sha256"] != APPS[app]["sha256"]
            or manifest["argv"] != REFERENCE[app]
            or manifest["sha256"] != sha256(executable)
            or not manifest["build"] or not manifest["fetch"]):
        raise ValueError(f"Missing or mismatched reference provenance for {app}")
    if app in ("credo", "commitlint"):
        if tree_hash(image / "app") != manifest["tree_sha256"]:
            raise ValueError("Reference tree does not match its isolated build")
        if app == "commitlint" and (
                sha256(HERE / "linters_reference.mjs") != sha256(image / "app/linters_reference.mjs")):
            raise ValueError("Rebuild the changed reference adapter")
    else:
        for notice, expected in manifest["notices"].items():
            if sha256(image / "notices" / notice) != expected:
                raise ValueError("Missing reference notices")
    return Box(image, {})


def installed(root):
    reviewer = root / "reviewer"
    review.ready(reviewer)
    files = {p.name: sha256(p) for p in [*HERE.glob("*.py"), HERE / "linters_reference.mjs",
                                        HERE.parent / "apps.json"]}
    files.update(reviewer=sha256(reviewer), policy=sha256(root / "policy.json"),
                 bwrap=sha256(bwrap()), git=sha256(Path(shutil.which("git", path="/usr/bin:/bin"))),
                 python=sha256(Path(sys.executable)))
    images = {}
    for name in APPS:
        ref, port = reference(root, name), target(root, name)
        for cache in CACHES[name]:
            if not (port.image / "opt/offline" / cache).is_dir():
                raise ValueError(f"Missing {name} offline {cache} cache")
        if (port.image / "app").exists() or (port.image / "app").is_symlink():
            raise ValueError("The target image must not contain an application")
        versions = []
        for argv in VERSIONS[name]:
            result = port.run(argv)
            if result.code or not result.stdout.strip():
                raise ValueError(f"Target image for {name} lacks required tools")
            versions.append(result.stdout.decode())
        images[name] = dict(reference=tree_hash(ref.image), target=tree_hash(port.image),
                            build=sha256(root / name / "build.json"), tools=versions)
    return dict(files=files, images=images)


def rehearsal(root, app, seed):
    suite = workload(app)
    return rehearse(suite, list(suite.cases(seed)), reference(root, app), REFERENCE[app])


def freeze(root, plan):
    """Generate hidden cases separately for each pair. Never log the hidden seed."""
    cases = {name: [] for name in APPS}
    for block in load(plan)["blocks"]:
        seed = block["seed"]
        if type(seed) is not int or seed < 0 or str(seed) in cases[block["case"]]:
            raise ValueError("Need distinct nonnegative public seeds for each app")
        cases[block["case"]].append(str(seed))
    if any(not values for values in cases.values()):
        raise ValueError("Plan must include all four applications")
    install = installed(root)
    frozen = root / "frozen"
    frozen.mkdir(mode=0o700)
    corpora = {}
    for app, seeds in cases.items():
        for seed in seeds:
            record = rehearsal(root, app, secrets.randbits(256))
            file = frozen / f"{app}-{seed}.json"
            save(file, record)
            corpora[file.name] = sha256(file)
    if installed(root) != install:
        raise ValueError("Judge inputs changed during preparation")
    save(frozen / "catalog.json", dict(version=1, installation=install,
                                       cases=cases, corpora=corpora))


def verify_corpus(record):
    entries = record["entries"]
    verify_cases([read_case(row["input"]) for row in entries])
    failures = set()
    for row, good, faulty in zip(entries, record["reference_replay"],
                                 record["faulty_replay"], strict=True):
        if (good["passed"] is not True or good["actual_digest"] != digest(row["expected"])
                or good["input_digest"] != digest(row["input"])
                or faulty["input_digest"] != good["input_digest"]):
            raise ValueError("Unverified reference replay")
        if faulty["passed"] is False:
            failures.add(row["input"]["group"])
    if failures != set(range(1, 9)):
        raise ValueError("Missing negative controls")


def preflight(root):
    frozen = root / "frozen"
    catalog = load(frozen / "catalog.json")
    install = installed(root)
    if catalog["version"] != 1 or install != catalog["installation"]:
        raise ValueError("Frozen judge code, policy, images or tools changed")
    for name in APPS:
        seeds = catalog["cases"][name]
        if not seeds or len(set(seeds)) != len(seeds):
            raise ValueError("Incomplete public seed coverage")
        for seed in seeds:
            if not seed.isdecimal():
                raise ValueError("Invalid public seed")
            file = frozen / f"{name}-{seed}.json"
            if catalog["corpora"][file.name] != sha256(file):
                raise ValueError("Frozen test corpus changed")
            verify_corpus(load(file))
    return dict(ready=True, freeze_sha256=digest(catalog), cases=catalog["cases"],
                target_sha256={k: v["target"] for k, v in install["images"].items()})
