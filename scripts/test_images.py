"""Synthetic delivery checks; never contact a registry or start a service."""

import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location(
    "images", Path(__file__).with_name("images.py")
)
images = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(images)


class DeliveryTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.manifest = {
            "revision": "a" * 40,
            "platform": "linux/amd64",
            "images": {"app": "ghcr.io/example/project/app@sha256:" + "b" * 64},
        }
        self.addCleanup(patch.stopall)
        patch.object(images, "ROOT", self.root).start()
        patch.object(images, "STATE", self.root / ".images").start()
        patch.object(images, "revision", return_value="a" * 40).start()
        patch.object(images, "specs", return_value={"app": {"context": "."}}).start()
        patch.dict(
            os.environ, {"IMAGE_COMPOSE_FILE": "compose.yaml"}, clear=True
        ).start()

    def save_manifest(self):
        path = self.root / "manifest.json"
        path.write_text(json.dumps(self.manifest))
        os.environ["IMAGE_MANIFEST"] = str(path)

    def test_rejects_other_revision_and_mutable_tag(self):
        self.manifest["revision"] = "c" * 40
        with self.assertRaises(ValueError):
            images.validate(self.manifest)
        self.manifest["revision"] = "a" * 40
        self.manifest["images"]["app"] = "ghcr.io/example/project/app:latest"
        with self.assertRaises(ValueError):
            images.validate(self.manifest)

    def test_runtime_uses_make_resolved_overlays_without_changing_build_inputs(self):
        os.environ["IMAGE_RUNTIME_COMPOSE_FILES"] = "compose.yaml compose/compose.russia.yml"
        self.assertNotIn("compose/compose.russia.yml", images.compose())
        self.assertIn("compose/compose.russia.yml", images.compose(runtime=True))

    def test_rejects_missing_services(self):
        self.manifest["images"] = {}
        with self.assertRaises(ValueError):
            images.validate(self.manifest)

    def test_search_worker_only_pulls_and_activates_search(self):
        self.manifest["images"] = {
            "search": "ghcr.io/example/project/search@sha256:" + "b" * 64,
            "core": "ghcr.io/example/project/core@sha256:" + "c" * 64,
        }
        os.environ["IMAGE_RUNTIME_ROLE"] = "search-worker"
        self.save_manifest()
        with patch.object(images, "specs", return_value={"search": {}, "core": {}}), patch.object(images, "run") as run:
            images.deploy()
        pulls = [call.args for call in run.call_args_list if call.args[:2] == ("docker", "pull")]
        self.assertEqual(len(pulls), 1)
        self.assertEqual(pulls[0][-1], self.manifest["images"]["search"])
        override = json.loads((images.STATE / "compose.json").read_text())
        self.assertEqual(set(override["services"]), {"search"})

    def test_pull_failure_never_activates_or_overwrites_current(self):
        self.save_manifest()
        current = images.STATE / "current.json"
        images.write(current, {"old": True})
        with patch.object(
            images, "run", side_effect=subprocess.CalledProcessError(1, "pull")
        ) as run:
            with self.assertRaises(subprocess.CalledProcessError):
                images.deploy()
        self.assertEqual(json.loads(current.read_text()), {"old": True})
        self.assertEqual(run.call_count, 1)

    def test_retired_source_never_pulls_or_activates(self):
        (self.root / ".retired").write_text("migrated")
        with patch.object(images, "run") as run:
            with self.assertRaises(ValueError):
                images.deploy()
        run.assert_not_called()

    def test_activation_failure_keeps_current(self):
        self.save_manifest()
        current = images.STATE / "current.json"
        images.write(current, {"old": True})

        def fail_activation(*args, **kwargs):
            if args[0] == "make":
                raise subprocess.CalledProcessError(1, "make")

        with patch.object(images, "run", side_effect=fail_activation):
            with self.assertRaises(subprocess.CalledProcessError):
                images.deploy()
        self.assertEqual(json.loads(current.read_text()), {"old": True})

    def test_success_preserves_override_and_previous_manifest(self):
        self.save_manifest()
        images.write(images.STATE / "current.json", {"old": True})
        (self.root / "compose").mkdir(exist_ok=True)
        (self.root / "compose/docker-compose.override.yml").write_text("services: {}")
        with patch.object(images, "run") as run:
            images.deploy()
        calls = [call.args for call in run.call_args_list]
        self.assertEqual(calls[0][:2], ("docker", "pull"))
        self.assertEqual(calls[-1][:2], ("make", "image-activate"))
        self.assertIn("compose/docker-compose.override.yml", calls[-1][2])
        self.assertEqual(
            json.loads((images.STATE / "current.json").read_text()), self.manifest
        )
        self.assertEqual(
            json.loads((images.STATE / "previous.json").read_text()), {"old": True}
        )

    def test_build_deduplicates_migration_image_and_uses_exported_versions(self):
        os.environ["GO_VERSION"] = "synthetic-version"
        spec = {"context": ".", "args": {"GO_VERSION": "${GO_VERSION:?Run via make}"}}
        with patch.object(images, "specs", return_value={"app": spec, "migrate": spec}):
            with patch.object(images, "run") as run:
                images.build()
        self.assertEqual(run.call_count, 1)
        self.assertIn("GO_VERSION=synthetic-version", run.call_args.args)
        manifest = json.loads((images.STATE / "build.json").read_text())
        self.assertEqual(manifest["images"]["app"], manifest["images"]["migrate"])

    def test_publish_pushes_existing_images_and_records_digest_without_building(self):
        manifest = dict(self.manifest)
        manifest["images"] = {"app": "ghcr.io/example/project/app:checked"}
        images.write(images.STATE / "build.json", manifest)
        os.environ["GITHUB_OUTPUT"] = str(self.root / "output")

        def docker(*args, **kwargs):
            if args[:3] == ("docker", "image", "inspect"):
                return json.dumps([self.manifest["images"]["app"]])

        with patch.object(images, "run", side_effect=docker) as run:
            images.publish()
        self.assertEqual(run.call_count, 2)
        self.assertEqual(run.call_args_list[0].args[:2], ("docker", "push"))
        self.assertEqual(
            json.loads((images.STATE / "release.json").read_text()), self.manifest
        )
        self.assertTrue((self.root / "output").read_text().startswith("manifest="))

    def test_explicit_migration_uses_active_release_without_build_or_pull(self):
        images.write(images.STATE / "current.json", self.manifest)
        os.environ["IMAGE_ARGS"] = "run --rm app migrate"
        with patch.object(images, "run") as run:
            images.operate()
        self.assertIn(str(images.STATE / "compose.json"), run.call_args.args)
        self.assertIn("--no-build", run.call_args.args)
        self.assertIn("never", run.call_args.args)

    def test_alias_is_required_in_manifest(self):
        os.environ["IMAGE_ALIASES"] = "migrate=app"
        with self.assertRaises(ValueError):
            images.validate(self.manifest)
        self.manifest["images"]["migrate"] = self.manifest["images"]["app"]
        images.validate(self.manifest)
        self.manifest["images"]["migrate"] = (
            "ghcr.io/example/project/app@sha256:" + "c" * 64
        )
        with self.assertRaises(ValueError):
            images.validate(self.manifest)

    def test_manual_deploy_holds_the_same_lock_as_cd(self):
        os.environ["IMAGE_DEPLOY_LOCK"] = str(self.root / "deploy.lock")

        def assert_locked():
            with (self.root / "deploy.lock").open("a") as lock:
                with self.assertRaises(BlockingIOError):
                    images.fcntl.flock(
                        lock, images.fcntl.LOCK_EX | images.fcntl.LOCK_NB
                    )

        with patch.object(images, "deploy", side_effect=assert_locked):
            images.locked_deploy()

    def test_cd_reuses_its_existing_checkout_lock(self):
        os.environ["IMAGE_DEPLOY_LOCKED"] = "1"
        with patch.object(images, "deploy") as deploy:
            images.locked_deploy()
        deploy.assert_called_once()


    def test_legacy_selector_resolves_moved_file(self):
        (self.root / "compose").mkdir(exist_ok=True)
        (self.root / "compose/compose.yaml").write_text("services: {}")
        with patch.dict(os.environ, {"COMPOSE_FILE": "compose.yaml"}):
            command = images.compose(runtime=True)
        self.assertEqual(command[-2:], ["-f", "compose/compose.yaml"])


class WebPairTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.addCleanup(patch.stopall)
        self.state = self.root / ".images"
        patch.object(images, "STATE", self.state).start()
        patch.object(images, "ROOT", self.root).start()
        patch.dict(os.environ, {
            "IMAGE_DEPLOY_WEB_PAIR": "1",
            "IMAGE_RUNTIME_ROLE": "application",
            "IMAGE_COMPOSE_FILE": "compose/docker-compose.yml",
            "IMAGE_RUNTIME_COMPOSE_FILES": "compose/docker-compose.yml compose/compose.russia.yml",
            "NOTES_MOBILE_IMAGE": "stale",
        }, clear=True).start()
        base = "ghcr.io/mralexandrovorganization/notes-bot/"
        refs = {name: base + name + "@sha256:" + "a" * 64
                for name in ("web", "core", "telegram", "search", "english", "notifications")}
        self.before = refs["web"]
        self.after = base + "web@sha256:" + "c" * 64
        self.old = dict(revision="b" * 40, platform=images.PLATFORM, images=refs)
        self.release = dict(revision="d" * 40, base=self.old["revision"], changed=["web"],
                            previous=refs, images=dict(refs, web=self.after), platform=images.PLATFORM)
        patch.object(images, "revision", return_value=self.release["revision"]).start()
        patch.object(images, "specs", return_value=dict.fromkeys(refs)).start()
        images.write(self.state / "current.json", self.old)
        images.write(self.state / "previous.json", {"prior": True})
        images.write(self.state / "compose.json", {"original": True})
        images.write(self.state / "release.json", self.release)
        self.snapshots = {p: p.read_bytes() for p in self.state.iterdir()}
        self.roles = dict.fromkeys(images.PAIR, self.before)
        self.ids = {self.before: "sha256:" + "e" * 64, self.after: "sha256:" + "f" * 64}
        self.containers = {"1" * 64: "web", "2" * 64: "mobile"}
        self.switches = []
        self.failure = None
        self.docker = patch.object(images, "run", side_effect=self.respond).start()

    def respond(self, *args, **kwargs):
        if args[:2] == ("docker", "pull"):
            self.assertEqual(args[-1], self.after)
        elif args[:3] == ("docker", "image", "inspect"):
            rev = self.release["revision"] if self.failure != "provenance" else "0" * 40
            return json.dumps([dict(Id=self.ids[args[-1]], Os="linux", Architecture="amd64",
                                    Config={"Labels": {"org.opencontainers.image.revision": rev}})])
        elif args[:2] == ("docker", "inspect"):
            name = self.containers[args[-1]]
            ref = self.roles[name]
            status = "unhealthy" if self.failure == name and ref == self.after else "healthy"
            return f"{name} {ref} {self.ids[ref]} true {status}"
        elif args[0] == "env":
            self.assertIn("compose/compose.russia.yml", args)
            self.assertIn("compose/compose.mobile.yml", args)
            ref = args[1].split("=", 1)[1]
            if "ps" in args:
                return next(k for k, v in self.containers.items() if v == args[-1])
            self.assertIn("up", args)
            self.assertEqual(args[-2:], images.PAIR)
            self.assertIn("--no-build", args)
            self.assertIn("--no-deps", args)
            self.assertIn("--wait", args)
            self.assertEqual(args[args.index("--pull") + 1], "never")
            override = json.loads(Path(args[args.index("up") - 1]).read_text())
            self.assertEqual({k: v["image"] for k, v in override["services"].items()},
                             dict.fromkeys(images.PAIR, ref))
            self.switches.append(ref)
            self.roles["web"] = ref
            if self.failure == "partial" and ref == self.after:
                raise subprocess.CalledProcessError(1, args)
            self.roles["mobile"] = ref
        else:
            self.fail(f"Unexpected operation {args[:2]}")

    def test_mobile_make_prefers_current_digest_and_preserves_explicit_override(self):
        # Exercise the actual make fragment in an isolated tree with a fake CLI.
        (self.root / "scripts").mkdir()
        (self.root / "scripts/images.py").write_bytes(Path(images.__file__).read_bytes())
        fake = self.root / "fake-compose"
        fake.write_text('#!/bin/sh\nprintf "%s\\n" "$NOTES_MOBILE_IMAGE"\n')
        fake.chmod(0o700)
        fragment = Path(__file__).resolve().parents[1] / "makefiles/mobile.mk"
        command = ["make", "-s", "-f", str(fragment), "DOCKER_COMPOSE_BASE=./fake-compose",
                   "mobile-config-check"]
        env = {"PATH": str(Path(sys.executable).parent) + os.pathsep + os.defpath}
        self.assertEqual(subprocess.check_output(command, cwd=self.root, env=env, text=True).strip(),
                         self.before)
        env["NOTES_MOBILE_IMAGE"] = self.after
        self.assertEqual(subprocess.check_output(command, cwd=self.root, env=env, text=True).strip(),
                         self.after)

    def test_pair_health_and_idempotent_retry(self):
        images.deploy()
        images.deploy()
        self.assertEqual(self.switches, [self.after])
        self.assertEqual(self.roles, dict.fromkeys(images.PAIR, self.after))
        self.assertEqual(json.loads((self.state / "previous.json").read_text()), self.old)
        self.assertEqual(json.loads((self.state / "current.json").read_text()), self.release)
        model = json.loads((self.state / "compose.json").read_text())
        self.assertEqual(set(model["services"]), set(self.old["images"]))
        self.assertEqual(model["services"]["web"]["image"], self.after)
        self.roles["mobile"] = self.before
        with self.assertRaisesRegex(ValueError, "mobile"):
            images.deploy()
        self.assertEqual(self.switches, [self.after])

    def test_drift_or_wrong_provenance_never_switches(self):
        self.roles["mobile"] = self.after
        with self.assertRaisesRegex(ValueError, "mobile"):
            images.deploy()
        self.roles["mobile"] = self.before
        self.failure = "provenance"
        with self.assertRaisesRegex(ValueError, "revision"):
            images.deploy()
        self.assertFalse(self.switches)

    def test_rejects_mixed_and_forged_releases(self):
        for changes in ({"changed": ["web", "search"]}, {"base": "e" * 40},
                        {"images": dict(self.release["images"], web=self.old["images"]["core"])},
                        {"images": dict(self.release["images"], core=self.before)}):
            images.write(self.state / "release.json", dict(self.release, **changes))
            with self.assertRaises(ValueError):
                images.deploy()
        self.docker.assert_not_called()

    def assert_restored(self):
        self.assertEqual(self.switches, [self.after, self.before])
        self.assertEqual(self.roles, dict.fromkeys(images.PAIR, self.before))
        for path, data in self.snapshots.items():
            self.assertEqual(path.read_bytes(), data)
        self.assertEqual(self.docker.call_args.args[-1], "2" * 64)

    def test_both_rolled_back_on_partial_up_or_unhealthy_role(self):
        for failure in ("partial", "web", "mobile"):
            with self.subTest(failure=failure):
                self.switches.clear()
                self.failure = failure
                with self.assertRaises((ValueError, subprocess.CalledProcessError)):
                    images.deploy()
                self.assert_restored()

    def test_manifest_replace_failure_restores_roles_and_files(self):
        replace = Path.replace

        def fail_current(path, target):
            if target == self.state / "current.json":
                raise OSError("synthetic storage error")
            return replace(path, target)

        with patch.object(Path, "replace", fail_current), self.assertRaises(OSError):
            images.deploy()
        self.assert_restored()


if __name__ == "__main__":
    unittest.main()
