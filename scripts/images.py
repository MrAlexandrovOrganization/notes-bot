"""Build Compose application images once and activate their published digests."""

import base64
import fcntl
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
STATE = ROOT / ".images"
PLATFORM = "linux/amd64"


def run(*args, capture=False):
    return subprocess.run(
        args,
        cwd=ROOT,
        check=True,
        text=True,
        stdout=subprocess.PIPE if capture else None,
    ).stdout


def compose(runtime=False):
    files = os.environ.get("COMPOSE_FILE", os.environ["IMAGE_COMPOSE_FILE"]).split(
        os.pathsep
    )
    if not runtime and os.environ.get("IMAGE_RUNTIME_ROLE") == "search-worker":
        files = os.environ["IMAGE_COMPOSE_FILE"].split(os.pathsep)
    if runtime and os.environ.get("IMAGE_RUNTIME_COMPOSE_FILES"):
        files = shlex.split(os.environ["IMAGE_RUNTIME_COMPOSE_FILES"])
    elif runtime and "COMPOSE_FILE" not in os.environ:
        override = ROOT / "compose/docker-compose.override.yml"
        if override.exists():
            files.append(str(override.relative_to(ROOT)))
    command = ["docker", "compose", "--project-directory", str(ROOT)]
    if os.environ.get("IMAGE_PROJECT_NAME"):
        command += ["-p", os.environ["IMAGE_PROJECT_NAME"]]
    for file in files:
        # Preserve existing private COMPOSE_FILE selectors after the layout move.
        if Path(file).name == file and (ROOT / "compose" / file).is_file():
            file = "compose/" + file
        command += ["-f", file]
    return command


def model():
    # Read only build definitions. No .env, runtime secrets or env_file contents.
    return json.loads(
        run(
            *compose(),
            "--profile",
            "*",
            "--env-file",
            "/dev/null",
            "config",
            "--no-interpolate",
            "--no-env-resolution",
            "--no-path-resolution",
            "--format",
            "json",
            capture=True,
        )
    )


def expand(value):
    def replace(match):
        key, operator, default = match.groups()
        value = os.environ.get(key, "")
        if not value and operator == ":?":
            raise ValueError(f"Missing build variable: {key}; run through Make")
        return value or (default if operator == ":-" else "")

    return re.sub(r"\$\{([A-Z_][A-Z_0-9]*)(:\?|:-)?([^}]*)\}", replace, str(value))


def specs():
    result = {
        name: service["build"]
        for name, service in model()["services"].items()
        if service.get("build")
    }
    if not result:
        raise ValueError("No application images")
    return result


def write(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(mode="w", dir=path.parent, delete=False) as tmp:
        json.dump(value, tmp, indent=2)
        tmp.write("\n")
    Path(tmp.name).replace(path)


def revision():
    return run("git", "rev-parse", "HEAD", capture=True).strip()


def valid_selection(changed):
    services = set(changed)
    return bool(services) and (services <= {"web", "search"} or services == {"notifications"})


def build():
    repo = os.environ.get("IMAGE_REPOSITORY", f"local/{ROOT.name}").lower()
    sha = revision()
    run_id = os.environ.get("GITHUB_RUN_ID", "local")
    attempt = os.environ.get("GITHUB_RUN_ATTEMPT", "1")
    tag = f"{sha}-{run_id}-{attempt}"
    images, built = {}, {}
    definitions = specs()
    selection = None
    if (
        os.environ.get("RELEASE_SELECTIVE") == "1"
        and (STATE / "selection.json").exists()
    ):
        selection = json.loads((STATE / "selection.json").read_text())
        if selection.pop("head") != sha or set(selection) != {
            "previous",
            "changed",
            "base",
        }:
            raise ValueError("Stale or malformed release selection")
        if not valid_selection(selection["changed"]):
            raise ValueError("Invalid services")
        if set(selection["previous"]) != set(definitions):
            raise ValueError("Service graph changed")
        images.update(selection["previous"])
    for name, spec in definitions.items():
        if selection and name not in selection["changed"]:
            continue
        key = json.dumps(spec, sort_keys=True)
        if key not in built:
            image = f"{repo}/{name}:{tag}"
            command = [
                "docker",
                "build",
                "--platform",
                PLATFORM,
                "-t",
                image,
                "--label",
                f"org.opencontainers.image.revision={sha}",
            ]
            if os.environ.get("GITHUB_REPOSITORY"):
                command += [
                    "--label",
                    "org.opencontainers.image.source=https://github.com/"
                    + os.environ["GITHUB_REPOSITORY"],
                ]
            context = ROOT / expand(spec["context"])
            command += ["-f", str(context / spec.get("dockerfile", "Dockerfile"))]
            if spec.get("target"):
                command += ["--target", spec["target"]]
            for arg, value in spec.get("args", {}).items():
                command += [
                    "--build-arg",
                    f"{arg}={expand(value) if value is not None else os.environ[arg]}",
                ]
            run(*command, str(context))
            built[key] = image
        images[name] = built[key]
    for alias in os.environ.get("IMAGE_ALIASES", "").split():
        target, source = alias.split("=")
        images[target] = images[source]
    manifest = {"revision": sha, "platform": PLATFORM, "images": images}
    if selection:
        manifest.update(selection)
    write(STATE / "build.json", manifest)
    if os.environ.get("GITHUB_OUTPUT"):
        search = not selection or "search" in selection["changed"]
        with open(os.environ["GITHUB_OUTPUT"], "a") as output:
            output.write(f"search={str(search).lower()}\n")


def verify_built():
    manifest = json.loads((STATE / "build.json").read_text())
    if manifest["revision"] != revision() or manifest["platform"] != PLATFORM:
        raise ValueError("Unexpected build revision or platform")
    for name in manifest.get("changed", manifest["images"]):
        image = manifest["images"][name]
        metadata = json.loads(run("docker", "image", "inspect", image, capture=True))[0]
        if (
            metadata["Os"] + "/" + metadata["Architecture"] != PLATFORM
            or metadata["Config"]["Labels"]["org.opencontainers.image.revision"]
            != revision()
        ):
            raise ValueError("Built image platform or provenance mismatch")


def publish():
    manifest = json.loads((STATE / "build.json").read_text())
    if manifest["revision"] != revision():
        raise ValueError("Build revision differs from checkout")
    resolved = {}
    changed = manifest.get("changed", manifest["images"])
    for tag in {manifest["images"][name] for name in changed}:
        if not tag.startswith("ghcr.io/"):
            raise ValueError("Publication requires IMAGE_REPOSITORY=ghcr.io/owner/repo")
        run("docker", "push", tag)
        digests = json.loads(
            run(
                "docker",
                "image",
                "inspect",
                "--format",
                "{{json .RepoDigests}}",
                tag,
                capture=True,
            )
        )
        repository = tag.rsplit(":", 1)[0]
        resolved[tag] = next(
            ref for ref in digests if ref.startswith(repository + "@sha256:")
        )
    manifest["images"] = {
        name: resolved.get(tag, tag) for name, tag in manifest["images"].items()
    }
    write(STATE / "release.json", manifest)
    if os.environ.get("GITHUB_OUTPUT"):
        encoded = base64.b64encode(json.dumps(manifest).encode()).decode()
        with open(os.environ["GITHUB_OUTPUT"], "a") as output:
            output.write(f"manifest={encoded}\n")


def validate(manifest):
    if manifest["revision"] != revision() or manifest["platform"] != PLATFORM:
        raise ValueError("Release revision/platform differs from checkout")
    expected = set(specs())
    expected.update(
        alias.split("=")[0] for alias in os.environ.get("IMAGE_ALIASES", "").split()
    )
    if set(manifest["images"]) != expected:
        raise ValueError("Release service list differs from Compose")
    for name, ref in manifest["images"].items():
        if not re.fullmatch(r"[a-z0-9][a-z0-9_-]*", name):
            raise ValueError("Invalid service name")
        if not re.fullmatch(r"ghcr\.io/[a-z0-9_.\-/]+@sha256:[0-9a-f]{64}", ref):
            raise ValueError("Release must contain GHCR digests")
    for alias in os.environ.get("IMAGE_ALIASES", "").split():
        target, source = alias.split("=")
        if manifest["images"][target] != manifest["images"][source]:
            raise ValueError("Migration alias must use the application digest")


def selection_for_host(manifest, current, worker):
    if "changed" not in manifest:
        return None
    changed = set(manifest["changed"])
    if not valid_selection(changed):
        raise ValueError("Invalid selective release")
    prior = manifest["previous"]
    if set(prior) != set(manifest["images"]):
        raise ValueError("Incomplete prior release")
    for name, ref in prior.items():
        if name not in changed and manifest["images"][name] != ref:
            raise ValueError("Unplanned digest change")
    if worker:
        if "search" not in changed or current["images"]["search"] != prior["search"]:
            raise ValueError("Worker baseline mismatch")
        return ["search"]
    if current["revision"] != manifest["base"] or current["images"] != prior:
        raise ValueError("Active release diverged from verified baseline")
    return sorted(changed)


def check_tip():
    # The checkout was checked under the host lock before pulling. Pulls can be long.
    if os.environ.get("DEPLOY_SHA"):
        tip = run(
            "git", "ls-remote", "--exit-code", "origin", "refs/heads/main", capture=True
        )
        if (
            tip.split() != [revision(), "refs/heads/main"]
            or revision() != os.environ["DEPLOY_SHA"]
        ):
            raise ValueError("Stale deployment after pull")


def switch(command, names):
    if names:
        run(
            *command,
            "up",
            "-d",
            "--no-deps",
            "--no-build",
            "--pull",
            "never",
            "--wait",
            "--wait-timeout",
            "180",
            *names,
        )


WEB_IMAGE = r"ghcr\.io/mralexandrovorganization/notes-bot/web@sha256:[0-9a-f]{64}"
PAIR = ("web", "mobile")


def web_digest(manifest):
    ref = manifest["images"]["web"]
    if manifest["platform"] != PLATFORM or not re.fullmatch(WEB_IMAGE, ref):
        raise ValueError("Expected the immutable Notes web image")
    return ref


def pair_image_id(ref, expected_revision=None):
    # The registry manifest digest may differ from the Docker config ID.
    metadata = json.loads(run("docker", "image", "inspect", ref, capture=True))[0]
    if (metadata["Os"] + "/" + metadata["Architecture"] != PLATFORM
            or not re.fullmatch("sha256:[0-9a-f]{64}", metadata["Id"])):
        raise ValueError("Unexpected local web image")
    if expected_revision:
        labels = metadata["Config"]["Labels"] or {}
        if labels.get("org.opencontainers.image.revision") != expected_revision:
            raise ValueError("Web image does not match the deployed revision")
    return metadata["Id"]


def pair_command(directory, manifest):
    ref = web_digest(manifest)
    override = directory / (manifest["revision"] + ".json")
    write(override, {"services": {name: {"image": ref, "platform": PLATFORM} for name in PAIR}})
    # Explicit interpolation takes precedence over a stale NOTES_MOBILE_IMAGE in .env.
    return ["env", "NOTES_MOBILE_IMAGE=" + ref, *compose(runtime=True),
            "-f", "compose/compose.mobile.yml", "-f", str(override)]


def check_pair(command, ref, image_id):
    for role in PAIR:
        identifier = run(*command, "ps", "-q", role, capture=True).strip()
        if not re.fullmatch("[0-9a-f]{12,64}", identifier):
            raise ValueError(f"Missing or ambiguous running {role}")
        actual = run(
            "docker", "inspect", "-f",
            '{{index .Config.Labels "com.docker.compose.service"}} '
            "{{.Config.Image}} {{.Image}} {{.State.Running}} {{.State.Health.Status}}",
            identifier, capture=True,
        ).strip()
        if actual != f"{role} {ref} {image_id} true healthy":
            raise ValueError(f"Unexpected image or health for {role}")


def deploy_web_pair(manifest, old, retry):
    if (manifest.get("changed") != ["web"]
            or os.environ.get("IMAGE_RUNTIME_ROLE") != "application"
            or not re.fullmatch("[0-9a-f]{40}", manifest["base"])
            or manifest["base"] == manifest["revision"]):
        raise ValueError("Paired deployment requires a web-only application release")
    ref = web_digest(manifest)
    prior = web_digest(old)
    with tempfile.TemporaryDirectory(dir=STATE) as tmp:
        directory = Path(tmp)
        candidate = pair_command(directory, manifest)
        check_tip()
        if retry:
            check_pair(candidate, ref, pair_image_id(ref, manifest["revision"]))
            print("Web and mobile already active and healthy")
            return

        # selection_for_host has checked the old revision and all six prior refs.
        if ref == prior:
            raise ValueError("Unchanged web digest")
        rollback = pair_command(directory, old)
        old_id = pair_image_id(prior)
        check_pair(rollback, prior, old_id)
        run("docker", "pull", "--platform", PLATFORM, ref)
        new_id = pair_image_id(ref, manifest["revision"])

        # Prepare both configurations and all file replacements before touching
        # containers. The default stack keeps its six-service manifest.
        override = {"services": {
            name: {"image": image, "platform": PLATFORM}
            for name, image in manifest["images"].items()
        }}
        files = {"previous.json": old, "compose.json": override, "current.json": manifest}
        for name, data in files.items():
            write(directory / name, data)
            if (STATE / name).exists():
                (directory / ("backup-" + name)).write_bytes((STATE / name).read_bytes())
        check_tip()
        check_pair(rollback, prior, old_id)
        replaced = []
        try:
            switch(candidate, PAIR)
            check_pair(candidate, ref, new_id)
            check_tip()
            for name in files:
                (directory / name).replace(STATE / name)
                replaced.append(name)
        except Exception:
            try:
                switch(rollback, PAIR)
                check_pair(rollback, prior, old_id)
                print("Restored and verified previous web and mobile images", file=sys.stderr)
            except Exception:
                print("Web/mobile rollback failed; inspect both roles", file=sys.stderr)
                raise
            finally:
                for name in reversed(replaced):
                    backup = directory / ("backup-" + name)
                    if backup.exists():
                        backup.replace(STATE / name)
                    else:
                        (STATE / name).unlink(missing_ok=True)
            raise
    print(f"Activated web and mobile for {manifest['revision']} at {ref}")


def locked_deploy():
    if os.environ.get("IMAGE_DEPLOY_LOCKED") == "1":
        return deploy()
    lockfile = Path(os.path.expandvars(os.environ["IMAGE_DEPLOY_LOCK"]))
    with lockfile.open("a") as lock:
        deadline = time.monotonic() + 1800
        while True:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except BlockingIOError:
                if time.monotonic() >= deadline:
                    raise ValueError("Timed out waiting for deployment lock") from None
                time.sleep(1)
        # The router's existing activation shares this same host lock.
        os.environ["DEPLOY_LOCKED"] = "1"
        deploy()


def deploy():
    if (ROOT / ".retired").exists():
        raise ValueError("Retired source checkout: deployment refused")
    if os.environ.get("IMAGE_MANIFEST_B64"):
        manifest = json.loads(
            base64.b64decode(os.environ["IMAGE_MANIFEST_B64"], validate=True)
        )
    else:
        manifest = json.loads(
            Path(os.environ.get("IMAGE_MANIFEST", STATE / "release.json")).read_text()
        )
    validate(manifest)
    current = STATE / "current.json"
    old = json.loads(current.read_text()) if current.exists() else {}
    worker = os.environ.get("IMAGE_RUNTIME_ROLE") == "search-worker"
    retry = old == manifest and "changed" in manifest
    if retry:
        selected = ["search"] if worker else sorted(manifest["changed"])
    else:
        selected = selection_for_host(manifest, old, worker)
    if os.environ.get("IMAGE_DEPLOY_WEB_PAIR") == "1":
        return deploy_web_pair(manifest, old, retry)
    active_images = manifest["images"]
    if os.environ.get("IMAGE_RUNTIME_ROLE") == "search-worker":
        if "search" not in active_images:
            raise ValueError("Search worker release lacks the search image")
        active_images = {"search": active_images["search"]}
    STATE.mkdir(exist_ok=True)
    write(STATE / "requested.json", manifest)
    # Fetch every application image before touching running services or databases.
    if selected is not None:
        enabled = run(
            *compose(runtime=True), "config", "--services", capture=True
        ).splitlines()
        if (
            "search" in selected
            and "search" not in enabled
            and "search-router" in enabled
        ):
            selected.remove("search")
        if not set(selected) <= set(enabled):
            raise ValueError("Selected service disabled")
    if retry:
        check_tip()
        for name in selected:
            identifier = run(
                *compose(runtime=True), "ps", "-q", name, capture=True
            ).strip()
            if not re.fullmatch("[0-9a-f]{12,64}", identifier):
                raise ValueError("Missing or ambiguous running container")
            actual = run(
                "docker",
                "inspect",
                "-f",
                "{{.Config.Image}} {{.State.Health.Status}}",
                identifier,
                capture=True,
            ).strip()
            if actual != active_images[name] + " healthy":
                raise ValueError("Release health or digest mismatch")
        print("Release already activated and healthy")
        return
    pulls = active_images if selected is None else selected
    for ref in sorted({active_images[name] for name in pulls}):
        run("docker", "pull", "--platform", PLATFORM, ref)
    override = {
        "services": {
            name: {"image": ref, "platform": PLATFORM}
            for name, ref in active_images.items()
        }
    }
    with tempfile.TemporaryDirectory(dir=STATE) as directory:
        candidate = Path(directory) / "compose.json"
        write(candidate, override)
        command = compose(runtime=True)
        if (ROOT / "compose/compose.images.yaml").exists():
            command += ["-f", "compose/compose.images.yaml"]
        command += ["-f", str(candidate)]
        if selected is None:
            run(*command, "pull")
            check_tip()
            run("make", "image-activate", "IMAGE_COMPOSE=" + shlex.join(command))
        else:
            for name in selected:
                run(
                    "docker",
                    "image",
                    "inspect",
                    "--format",
                    "{{.Id}}",
                    old["images"][name],
                )
            check_tip()
            try:
                switch(command, selected)
            except subprocess.CalledProcessError:
                for name in selected:
                    override["services"][name]["image"] = old["images"][name]
                write(candidate, override)
                switch(command, selected)
                raise
    if current.exists():
        write(STATE / "previous.json", old)
    write(STATE / "compose.json", override)
    write(current, manifest)
    print(f"Activated images for {manifest['revision']}")


def operate():
    """Use the active release for diagnostics and explicit one-shot commands."""
    manifest = json.loads((STATE / "current.json").read_text())
    validate(manifest)
    args = shlex.split(os.environ.get("IMAGE_ARGS", "ps"))
    if not args or args[0] not in {"ps", "logs", "exec", "run", "stop", "restart"}:
        raise ValueError(
            "Use image-deploy for activation; image-compose supports ps/logs/exec/run/stop/restart"
        )
    if args[0] == "run":
        args[1:1] = ["--no-build", "--pull", "never"]
    command = compose(runtime=True)
    if (ROOT / "compose/compose.images.yaml").exists():
        command += ["-f", "compose/compose.images.yaml"]
    run(*command, "-f", str(STATE / "compose.json"), *args)


if __name__ == "__main__":
    try:
        {
            "build": build,
            "verify": verify_built,
            "publish": publish,
            "deploy": locked_deploy,
            "compose": operate,
            "mobile-image": lambda: print(web_digest(json.loads((STATE / "current.json").read_text()))),
        }[sys.argv[1]]()
    except (
        ValueError,
        KeyError,
        OSError,
        subprocess.CalledProcessError,
        StopIteration,
    ):
        # Avoid printing environment variables, runtime Compose models or credentials.
        print(
            "Image operation failed; inspect the preceding build/pull/check result.",
            file=sys.stderr,
        )
        sys.exit(1)
