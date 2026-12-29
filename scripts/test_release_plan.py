"""Release boundaries, using synthetic registry and Compose responses."""

import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import images
import release_graph
import release_smoke
from unittest.mock import Mock
import release_plan as planner


def digest(service, digit):
    return f"ghcr.io/example/project/{service}@sha256:" + digit * 64


class PlanTests(unittest.TestCase):
    def test_scoped_notifications_requires_private_go_code_and_verified_base(self):
        paths = ["cmd/notifications/main.go", "internal/georeminders/kafka.go", "scripts/images.py", ".env.example"]
        owners = {"cmd/notifications": {"notifications"}, "internal/georeminders": {"notifications"}}
        self.assertEqual(planner.affected(paths, owners), planner.SERVICES)
        self.assertEqual(planner.affected(paths, owners, notifications_only=True), {"notifications"})
        for path in ["compose/compose.yml", "internal/georeminders/schema.go", "internal/georeminders/query.sql"]:
            self.assertEqual(planner.affected(paths + [path], owners, notifications_only=True), planner.SERVICES)
        owners["internal/georeminders"].add("web")
        self.assertEqual(planner.affected(paths, owners, notifications_only=True), planner.SERVICES)
        with tempfile.TemporaryDirectory() as tmp, patch.object(
            planner, "Path", return_value=Path(tmp) / "selection.json"
        ), patch.dict(os.environ, RELEASE_BASE="b" * 40, GITHUB_REPOSITORY="example/project"):
            for selection in ("notifications", "notifications web", "web", ""):
                os.environ["RELEASE_SERVICES"] = selection
                with patch.object(planner, "baseline", side_effect=ValueError), self.assertRaises(ValueError):
                    planner.prepare(notifications_only=True)

    def test_handoff_requires_identical_reviewed_files_and_deployed_base(self):
        scoped = [".github/workflows/ci-cd.yml", "frontends/web/Dockerfile",
                  "monitoring/finance_grafana/overview.py"]
        other = ["cmd/web/main.go", "cmd/core/main.go", "monitoring/other.py"]
        with patch.object(planner.subprocess, "run") as run:
            self.assertEqual(planner.handoff_changes("b" * 40, scoped + other), scoped + other)
            run.assert_not_called()
            self.assertEqual(planner.handoff_changes(planner.HANDOFF_BASE, scoped + other), other)
            run.assert_any_call(["git", "merge-base", "--is-ancestor", planner.HANDOFF_HEAD, "HEAD"], check=True)
            run.assert_any_call(["git", "diff", "--quiet", planner.HANDOFF_HEAD, "HEAD", "--", *scoped], check=True)
            run.side_effect = subprocess.CalledProcessError(1, "git")
            with self.assertRaises(subprocess.CalledProcessError):
                planner.handoff_changes(planner.HANDOFF_BASE, scoped)

    def test_explicit_web_baseline_after_failed_push(self):
        base, failed = "a" * 40, "b" * 40
        tag = f"[web-base={base}]"
        subject = f"[web-only] {tag} Fix check"
        self.assertEqual(planner.release_base(subject, failed), base)
        self.assertEqual(planner.release_base("[web-only] Normal", failed), failed)
        for invalid in [tag, subject + tag, subject[:-16], "[web-only] [web-base=HEAD]"]:
            with self.assertRaises(ValueError):
                planner.release_base(invalid, failed)
        with self.assertRaises(ValueError):
            planner.release_base(subject, "")


    def test_dashboard_parent_requires_only_monitoring_paths(self):
        parent = "b" * 40
        message = parent + "\n[resources-only] dashboard\n"
        paths = b"monitoring/chart.json\0ops/annotation-progress/a.sql\0"
        with patch.object(subprocess, "check_output", side_effect=["false", message, paths]):
            self.assertEqual(planner.dashboard_parent("a" * 40), parent)
        for header, changed in [
            (message, paths + b"internal/learning/store.go\0"),
            (message, b""),
            (message.replace("[resources-only]", "ordinary"), paths),
            (parent + " " + message, paths),
        ]:
            with patch.object(subprocess, "check_output", side_effect=["false", header, changed]):
                with self.assertRaises(ValueError):
                    planner.dashboard_parent("a" * 40)

    def test_dashboard_only_skips_one_explicitly_skipped_deploy(self):
        tip, parent = "a" * 40, "b" * 40
        with tempfile.TemporaryDirectory() as tmp, patch.dict(
            os.environ, RELEASE_SERVICES="web", RELEASE_BASE=tip, GITHUB_REPOSITORY="example/project"
        ), patch.object(planner, "dashboard_parent", return_value=parent) as check:
            out = Path(tmp) / "selection.json"
            with patch.object(planner, "Path", return_value=out), patch.object(
                planner, "baseline", side_effect=[planner.ActivationSkipped(), {"images": {"web": "previous"}}]
            ) as baseline:
                planner.prepare(web_only=True)
                self.assertEqual(json.loads(out.read_text())["base"], parent)
                baseline.assert_called_with(parent, "example/project")
            for failure in [ValueError(), planner.ActivationSkipped()]:
                with patch.object(planner, "Path", return_value=out), patch.object(
                    planner, "baseline", side_effect=failure
                ), self.assertRaises(ValueError):
                    planner.prepare(web_only=True)
                self.assertFalse(out.exists())
            self.assertEqual(check.call_count, 2)

    def test_learning_is_web_only_with_verified_owners(self):
        owners = {"internal/apkg": {"web"}, "internal/learning": {"web"}}
        paths = [
            "internal/learning/store.go",
            "internal/apkg/media.go",
            "internal/apkg/testdata/audio-legacy.apkg",
            "internal/apkg/testdata/generate_compatibility.py",
            "scripts/release_plan.py",
            "scripts/test_release_plan.py",
        ]
        self.assertEqual(planner.affected(paths, owners), {"web"})
        self.assertEqual(planner.affected(paths[-2:], owners), planner.SERVICES)
        for path in ["internal/learning/schema.go", "internal/learning/sql/import.sql",
                     "internal/apkg/testdata/data.sql", "scripts/images.py"]:
            self.assertEqual(planner.affected(paths + [path], owners), planner.SERVICES)
        owners["internal/apkg"].add("core")
        self.assertEqual(planner.affected(paths, owners), planner.SERVICES)

    def test_stash_and_gallery_require_exclusive_web_ownership(self):
        paths = [
            "internal/stash/tags.go",
            "internal/galleryreview/topics.go",
            "frontends/web/webapp/mobile_stash_tags.go",
            "scripts/release_plan.py",
            "scripts/test_release_plan.py",
        ]
        owners = {"internal/galleryreview": {"web"}, "frontends/web/webapp": {"web"}}
        for consumers in (None, {"search"}, {"web", "search"}, {"core", "web"}, {"web"}):
            if consumers is not None:
                owners["internal/stash"] = consumers
            expected = {"web"} if consumers == {"web"} else planner.SERVICES
            self.assertEqual(planner.affected(paths, owners), expected)
        for path in ("internal/stash/schema.go", "internal/stash/query.sql",
                     "internal/stash/subdir/request.go", "internal/stash/generated.go"):
            self.assertEqual(planner.affected(paths + [path], owners), planner.SERVICES)

    def test_web_only_never_falls_back_to_full_build(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(
            planner, "Path", return_value=Path(tmp) / "selection.json"
        ), patch.dict(os.environ, {"RELEASE_BASE": "a" * 40,
                                  "GITHUB_REPOSITORY": "example/project"}):
            for services in ["", "web search", "web"]:
                os.environ["RELEASE_SERVICES"] = services
                with patch.object(planner, "baseline", side_effect=ValueError), self.assertRaises(ValueError):
                    planner.prepare(web_only=True)

    def test_release_gates(self):
        self.assertEqual(set(release_graph.graph({"policy": 2})), {"policy", "smoke"})
        private = release_graph.graph({"gallery": "a" * 40})
        self.assertNotIn("notes.images", private)
        jobs = release_graph.graph(
            {"gallery": "a" * 40, "notes": "b" * 40, "ios": "c" * 40}
        )
        self.assertEqual(
            set(jobs["smoke"]["needs"]),
            {"ios.prepare", "gallery.activate", "notes.activate", "compatibility"},
        )
        self.assertEqual(jobs["ios.install"]["needs"], ["smoke"])
        self.assertNotIn("gallery.activate", jobs["notes.activate"]["needs"])
        with self.assertRaises(ValueError):
            release_graph.graph({"notes": "main"})

    def test_read_only_probe(self):
        connection = Mock()
        reply = connection.getresponse.return_value
        reply.status = 200
        reply.getheader.return_value = "no-store"
        reply.read.return_value = b'{"section":"suggestions","albums":[]}'
        release_smoke.smoke(connection, "synthetic")
        calls = connection.request.call_args_list
        self.assertEqual([c.args[0] for c in calls], ["GET", "GET"])
        self.assertTrue(calls[1].args[1].endswith("&singletons=1"))
        reply.status = 503
        with self.assertRaises(ValueError):
            release_smoke.smoke(connection, "synthetic")

    def test_components_and_uncertainty(self):
        owners = {
            "internal/galleryreview": {"web"},
            "frontends/web/webapp": {"web"},
            "search": {"search"},
            "cmd/search": {"search"},
        }
        mobile = [
            "README.md",
            "docs/album-queue.md",
            "internal/galleryreview/album_queue.go",
            "frontends/web/webapp/mobile_gallery_albums.go",
        ]
        self.assertEqual(planner.affected(mobile, owners), {"web"})
        self.assertEqual(planner.affected(["search/server.go"], owners), {"search"})
        self.assertEqual(
            planner.affected(mobile + ["cmd/search/main.go"], owners), {"web", "search"}
        )
        for path in [
            "go.sum",
            "go.mod",
            "proto/a.proto",
            "search/schema.go",
            "internal/shared/x.go",
            "search/Dockerfile",
            "compose/a.yml",
            "Makefile",
            "unknown",
            "search/sql/a.sql",
        ]:
            self.assertEqual(
                planner.affected(mobile + [path], owners), planner.SERVICES
            )
        owners["internal/galleryreview"].add("core")
        self.assertEqual(planner.affected(mobile, owners), planner.SERVICES)
        self.assertEqual(planner.plan(""), planner.SERVICES)

    def test_provenance(self):
        base = "b" * 40
        manifest = {
            "revision": base,
            "platform": images.PLATFORM,
            "images": {name: digest(name, "d") for name in planner.SERVICES},
        }
        archive = io.BytesIO()
        with zipfile.ZipFile(archive, "w") as output:
            output.writestr("release.json", json.dumps(manifest))
        data = archive.getvalue()
        run = {
            "id": 11,
            "head_sha": base,
            "head_branch": "main",
            "event": "push",
            "head_repository": {"full_name": "example/project"},
            "conclusion": "success",
        }
        jobs = [{"name": "Deploy published digests to VM", "conclusion": "success"}]
        artifact = {
            "name": "image-release",
            "id": 42,
            "expired": False,
            "size_in_bytes": len(data),
            "digest": "sha256:" + hashlib.sha256(data).hexdigest(),
        }
        responses = [
            json.dumps({"workflow_runs": [run]}),
            json.dumps({"jobs": jobs}),
            json.dumps({"artifacts": [artifact]}),
        ]
        with patch.object(planner, "api", side_effect=responses + [data]):
            self.assertEqual(planner.baseline(base, "example/project"), manifest)
        with patch.object(planner, "api", side_effect=responses + [data + b"x"]):
            with self.assertRaises(ValueError):
                planner.baseline(base, "example/project")


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        self.addCleanup(patch.stopall)
        patch.dict(
            os.environ,
            {
                "IMAGE_COMPOSE_FILE": "compose.yml",
                "RELEASE_SELECTIVE": "1",
                "IMAGE_REPOSITORY": "ghcr.io/example/project",
            },
            clear=True,
        ).start()
        patch.object(images, "ROOT", root).start()
        patch.object(images, "STATE", root / ".images").start()
        patch.object(images, "revision", return_value="a" * 40).start()
        patch.object(
            images,
            "specs",
            return_value={
                name: {"context": ".", "dockerfile": name + "/Dockerfile"}
                for name in planner.SERVICES
            },
        ).start()
        self.old = {
            "revision": "b" * 40,
            "platform": images.PLATFORM,
            "images": {name: digest(name, "c") for name in planner.SERVICES},
        }
        self.selection = {
            "changed": ["web"],
            "previous": self.old["images"],
            "base": self.old["revision"],
        }
        self.release = dict(
            self.selection,
            revision=images.revision(),
            platform=images.PLATFORM,
            images=dict(self.old["images"], web=digest("web", "e")),
        )
        images.write(
            images.STATE / "selection.json",
            dict(self.selection, head=images.revision()),
        )
        images.write(images.STATE / "release.json", self.release)
        images.write(images.STATE / "current.json", self.old)

    def test_only_notifications_may_change(self):
        selection = dict(self.selection, changed=["notifications"])
        images.write(images.STATE / "selection.json", dict(selection, head=images.revision()))
        with patch.object(images, "run", return_value=json.dumps([digest("notifications", "e")])) as run:
            images.build()
            images.publish()
        self.assertEqual([call.args[1] for call in run.call_args_list], ["build", "push", "image"])
        manifest = json.loads((images.STATE / "release.json").read_text())
        self.assertEqual(images.selection_for_host(manifest, self.old, False), ["notifications"])
        self.assertEqual(manifest["images"], dict(self.old["images"], notifications=digest("notifications", "e")))
        with self.assertRaises(ValueError):
            images.selection_for_host(dict(manifest, changed=["web", "notifications"]), self.old, False)

    def test_mobile_build_and_publish(self):
        with patch.object(
            images, "run", return_value=json.dumps([digest("web", "e")])
        ) as run:
            images.build()
            images.publish()
        self.assertEqual(
            [call.args[1] for call in run.call_args_list], ["build", "push", "image"]
        )
        self.assertEqual(
            json.loads((images.STATE / "release.json").read_text()), self.release
        )

    def test_verify_only_built_image(self):
        images.write(images.STATE / "build.json", self.release)
        meta = {
            "Os": "linux",
            "Architecture": "amd64",
            "Config": {
                "Labels": {
                    "org.opencontainers.image.revision": self.release["revision"]
                }
            },
        }
        with patch.object(images, "run", return_value=json.dumps([meta])) as run:
            images.verify_built()
            self.assertEqual(run.call_count, 1)
            run.return_value = json.dumps([dict(meta, Architecture="arm64")])
            with self.assertRaises(ValueError):
                images.verify_built()

    def test_stale_and_forged_baselines(self):
        for key in ["revision", "images"]:
            with self.assertRaises(ValueError):
                images.selection_for_host(
                    self.release, dict(self.old, **{key: "wrong"}), False
                )
        self.release["images"]["search"] = digest("search", "f")
        with self.assertRaises(ValueError):
            images.selection_for_host(self.release, self.old, False)

    def test_worker_accepts_skipped_web_revisions_only_with_matching_search(self):
        worker = dict(self.old, revision="d" * 40)
        release = dict(
            self.release,
            changed=["search"],
            images=dict(self.old["images"], search=digest("search", "f")),
        )
        self.assertEqual(images.selection_for_host(release, worker, True), ["search"])
        worker["images"] = dict(worker["images"], search=digest("search", "a"))
        with self.assertRaises(ValueError):
            images.selection_for_host(release, worker, True)

    def test_no_database_or_search_recreate_and_lost_response(self):
        def respond(*args, **kwargs):
            if "ps" in args:
                return "b" * 64
            if args[:2] == ("docker", "inspect"):
                return digest("web", "e") + " healthy"
            return "web\nsearch\npostgres"

        with patch.object(images, "run", side_effect=respond) as run:
            images.deploy()
            images.deploy()
        commands = [call.args for call in run.call_args_list]
        self.assertEqual(len([cmd for cmd in commands if "pull" in cmd]), 1)
        (up,) = [cmd for cmd in commands if "up" in cmd]
        self.assertIn("--no-deps", up)
        self.assertEqual(up[-1], "web")
        self.assertNotIn("postgres", up)
        self.assertEqual(
            json.loads((images.STATE / "previous.json").read_text()), self.old
        )

    def test_stale_after_pull_never_switches(self):
        os.environ["DEPLOY_SHA"] = self.release["revision"]
        with patch.object(images, "run", return_value="web") as run:
            with self.assertRaises(ValueError):
                images.deploy()
        self.assertTrue(any("pull" in call.args for call in run.call_args_list))
        self.assertFalse(any("up" in call.args for call in run.call_args_list))

    def test_rollback_on_health_failure(self):
        activated = []

        def execute(*args, **kwargs):
            if "up" in args:
                file = Path(args[args.index("up") - 1])
                activated.append(
                    json.loads(file.read_text())["services"]["web"]["image"]
                )
                if len(activated) == 1:
                    raise subprocess.CalledProcessError(1, args)
            return "web"

        with patch.object(images, "run", side_effect=execute):
            with self.assertRaises(subprocess.CalledProcessError):
                images.deploy()
        self.assertEqual(activated, [digest("web", "e"), digest("web", "c")])
        self.assertEqual(
            json.loads((images.STATE / "current.json").read_text()), self.old
        )


if __name__ == "__main__":
    unittest.main()
