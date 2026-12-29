"""Plan after generation and tests. Only isolated application changes may reuse digests."""

import hashlib
import io
import json
import os
from pathlib import Path
import re
import subprocess
import zipfile

SERVICES = {"core", "english", "notifications", "search", "telegram", "web"}
SELECTIVE = {"web", "search"}


def dependencies():
    owners = {}
    for service in sorted(SERVICES):
        packages = subprocess.check_output(
            ["go", "list", "-deps", "-f", "{{.ImportPath}}", "./cmd/" + service],
            env=dict(os.environ, GOOS="linux", GOARCH="amd64", CGO_ENABLED="0"),
            text=True,
        )
        for package in packages.splitlines():
            if package.startswith("notes-bot/"):
                owners.setdefault(package[len("notes-bot/") :], set()).add(service)
    return owners


def affected(paths, owners, *, notifications_only=False):
    selected = set()
    for path in paths:
        # Explicit notifications releases also validate their activation tooling
        # and fail closed in prepare if a verified baseline is unavailable.
        if notifications_only and path in {"scripts/images.py", ".env.example"}:
            continue
        if notifications_only and path.startswith(("cmd/notifications/", "internal/georeminders/")):
            if (not path.endswith(".go") or owners.get(str(Path(path).parent)) != {"notifications"}
                    or re.search(r"migrat|schema|contract|generated", path, re.I)):
                return SERVICES
            selected.add("notifications")
            continue
        # These two files run only in CI. On their own they do not justify
        # reusing any image (the empty selection still means a full build).
        if path in {"scripts/release_plan.py", "scripts/test_release_plan.py"}:
            continue
        if path == "README.md" or (path.startswith("docs/") and path.endswith(".md")):
            continue
        if re.fullmatch(
            r"internal/(?:learning|apkg|stash)/[\w-]+\.go|"
            r"internal/apkg/testdata/(?:[\w-]+\.apkg|compatibility\.(?:json|md)|generate_compatibility\.py)",
            path,
        ):
            package = "/".join(path.split("/")[:2])
            if owners.get(package) != {"web"} or re.search(
                r"migrat|schema|contract|generated|_templ\.go", path, re.I
            ):
                return SERVICES
            selected.add("web")
            continue
        if not path.endswith(".go") or not path.startswith(
            (
                "frontends/web/",
                "internal/galleryreview/",
                "cmd/web/",
                "search/",
                "cmd/search/",
            )
        ):
            return SERVICES
        if re.search(r"migrat|schema|contract|generated|_templ\.go", path, re.I):
            return SERVICES
        consumers = owners.get(str(Path(path).parent))
        if not consumers or not consumers <= SELECTIVE:
            return SERVICES
        selected.update(consumers)
    return selected or SERVICES


# The deployed release predates the private web builder handoff. Only the
# reviewed, immutable handoff and dashboard files below may accompany a web
# recovery. Do not ignore future changes to the workflow or build context.
HANDOFF_BASE = "70df8cb77b2700525c5a301b72320ac95cf563a7"
HANDOFF_HEAD = "57ec832ff407a20049a29f91a1f537345e91625e"


def handoff_changes(base, changed):
    if base != HANDOFF_BASE:
        return changed
    candidates = [p for p in changed if p in {
        ".github/workflows/ci-cd.yml", "frontends/web/Dockerfile"
    } or p.startswith("monitoring/finance_grafana/")]
    if not candidates:
        return changed
    subprocess.run(["git", "merge-base", "--is-ancestor", HANDOFF_HEAD, "HEAD"], check=True)
    subprocess.run(
        ["git", "diff", "--quiet", HANDOFF_HEAD, "HEAD", "--", *candidates], check=True
    )
    return [p for p in changed if p not in candidates]


def plan(base, *, notifications_only=False, web_recovery=False):
    if not re.fullmatch("[0-9a-f]{40}", base) or base == "0" * 40:
        return SERVICES
    try:
        subprocess.run(["git", "merge-base", "--is-ancestor", base, "HEAD"], check=True)
        changed = (
            subprocess.check_output(
                ["git", "diff", "--no-renames", "--name-only", "-z", base, "HEAD"]
            )
            .decode()
            .split("\0")[:-1]
        )
        schema = subprocess.check_output(
            [
                "git",
                "diff",
                "--name-only",
                "--no-renames",
                "-G(CREATE|ALTER|DROP|create|alter|drop)[[:space:]]+(TABLE|INDEX|EXTENSION|SCHEMA|table|index|extension|schema)|go:generate",
                base,
                "HEAD",
                "--",
                "*.go",
            ]
        )
        if schema:
            return SERVICES
        if web_recovery:
            changed = handoff_changes(base, changed)
        result = affected(changed, dependencies(), notifications_only=notifications_only)
        if web_recovery and result != {"web"}:
            return SERVICES
        return result
    except (OSError, UnicodeError, subprocess.CalledProcessError):
        return SERVICES


def api(endpoint):
    return subprocess.check_output(
        ["gh", "api", "repos/{owner}/{repo}/actions/" + endpoint], timeout=45
    )


class ActivationSkipped(ValueError):
    pass


def dashboard_parent(base):
    """Only a single, independently deployed monitoring change may intervene."""
    if subprocess.check_output(
        ["git", "rev-parse", "--is-shallow-repository"], text=True
    ).strip() == "true":
        subprocess.run(
            ["git", "fetch", "--no-tags", "--no-write-fetch-head", "--depth=2", "origin", base],
            check=True, timeout=60,
        )
    parent, subject = subprocess.check_output(
        ["git", "show", "-s", "--format=%P%n%s", base], text=True
    ).splitlines()
    if not re.fullmatch("[0-9a-f]{40}", parent) or not subject.startswith("[resources-only] "):
        raise ValueError("Expected a single-parent resources commit")
    paths = subprocess.check_output(
        ["git", "diff", "--no-renames", "--name-only", "-z", parent, base]
    ).decode().rstrip("\0").split("\0")
    for path in paths:
        if not path.startswith(("monitoring/", "ops/annotation-progress/")) and (
            path != "scripts/build_location_blacklist_dashboard.py"
        ):
            raise ValueError("Unverified resource change")
    return parent


def baseline(base, repo):
    """Only reuse an artifact of a successful main push at the exact base SHA."""
    runs = json.loads(
        api(
            f"workflows/ci-cd.yml/runs?branch=main&event=push&head_sha={base}&status=success"
        )
    )
    run = next(
        item
        for item in runs["workflow_runs"]
        if item["head_sha"] == base
        and item["head_branch"] == "main"
        and item["event"] == "push"
        and item["conclusion"] == "success"
        and item["head_repository"]["full_name"].lower() == repo
    )
    jobs = json.loads(api(f"runs/{run['id']}/jobs?filter=all&per_page=100"))["jobs"]
    deployments = [j["conclusion"] for j in jobs if j["name"] == "Deploy published digests to VM"]
    if deployments == ["skipped"]:
        raise ActivationSkipped("Resources push did not activate an image")
    if "success" not in deployments:
        raise ValueError("No previous activation")
    artifacts = json.loads(api(f"runs/{run['id']}/artifacts"))["artifacts"]
    (artifact,) = [
        a for a in artifacts if a["name"] == "image-release" and not a["expired"]
    ]
    if artifact["size_in_bytes"] > 65536:
        raise ValueError("Oversized artifact")
    data = api(f"artifacts/{artifact['id']}/zip")
    if "sha256:" + hashlib.sha256(data).hexdigest() != artifact["digest"]:
        raise ValueError("Artifact digest mismatch")
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        if archive.getinfo("release.json").file_size > 65536:
            raise ValueError("Oversized manifest")
        manifest = json.loads(archive.read("release.json"))
    if manifest["revision"] != base or manifest["platform"] != "linux/amd64":
        raise ValueError("Unexpected baseline")
    if set(manifest["images"]) != SERVICES:
        raise ValueError("Incomplete baseline")
    for service, ref in manifest["images"].items():
        if not re.fullmatch(
            re.escape(f"ghcr.io/{repo}/{service}") + "@sha256:[a-f0-9]{64}", ref
        ):
            raise ValueError("Invalid source image")
    return manifest


def prepare(web_only=False, *, notifications_only=False):
    path = Path(".images/selection.json")
    path.unlink(missing_ok=True)
    base = os.environ.get("RELEASE_BASE", "")
    selected = set(os.environ.get("RELEASE_SERVICES", "").split())
    if notifications_only and selected != {"notifications"}:
        raise ValueError("Expected a notifications-only release plan")
    if web_only and selected != {"web"}:
        raise ValueError("Expected a web-only release plan")
    if (
        not selected
        or (not notifications_only and not selected <= SELECTIVE)
        or not re.fullmatch("[0-9a-f]{40}", base)
    ):
        if web_only or notifications_only:
            raise ValueError("Scoped release requires a valid base")
        return
    try:
        repo = os.environ["GITHUB_REPOSITORY"].lower()
        try:
            previous = baseline(base, repo)
        except ActivationSkipped:
            if not web_only:
                raise
            base = dashboard_parent(base)
            previous = baseline(base, repo)
    except (
        ValueError,
        KeyError,
        TypeError,
        OSError,
        StopIteration,
        subprocess.SubprocessError,
        zipfile.BadZipFile,
    ):
        if web_only or notifications_only:
            raise ValueError("Scoped release requires a verified baseline")
        print("No verified baseline available. Building all services.")
        return
    path.parent.mkdir(exist_ok=True)
    path.write_text(
        json.dumps(
            {
                "base": base,
                "changed": sorted(selected),
                "previous": previous["images"],
                "head": subprocess.check_output(
                    ["git", "rev-parse", "HEAD"], text=True
                ).strip(),
            }
        )
    )


def release_base(subject, event_base):
    # A failed push has no image artifact. Recompute the entire diff against
    # the specified deployed revision in plan, then verify its successful deployment
    # manifest in prepare. The host checks both revision and all prior refs.
    if "[web-base" not in subject:
        return event_base
    refs = re.findall(r"\[web-base=([0-9a-f]{40})\]", subject)
    if "[web-only]" not in subject or len(refs) != 1 or subject.count("[web-base") != 1:
        raise ValueError("Invalid web recovery baseline")
    if not re.fullmatch("[0-9a-f]{40}", event_base) or event_base == "0" * 40:
        raise ValueError("Expected push baseline")
    return refs[0]


if __name__ == "__main__":
    import sys

    if sys.argv[1] == "private-plan":
        if plan(os.environ["RELEASE_BASE"]) != {"web"}:
            raise SystemExit("Private release requires exactly web")
        print("services=web")
        raise SystemExit(0)

    subject = subprocess.check_output(["git", "log", "-1", "--format=%s"], text=True)
    os.environ["RELEASE_BASE"] = release_base(subject, os.environ.get("RELEASE_BASE", ""))
    notifications_only = "[notifications-only]" in subject
    if sys.argv[1] == "plan":
        selected = plan(
            os.environ["RELEASE_BASE"], notifications_only=notifications_only,
            web_recovery="[web-base=" in subject,
        )
        print("services=" + " ".join(sorted(selected)))
    elif sys.argv[1] == "prepare":
        prepare(web_only="[web-only]" in subject, notifications_only=notifications_only)
    else:
        raise SystemExit(2)
