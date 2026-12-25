import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import notes_backup
import search_backup


class SearchBackupTests(unittest.TestCase):
    def setUp(self):
        self.addCleanup(os.umask, os.umask(0o077))
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.config = {"directory": directory.name, "host": "synthetic.invalid", "user": "backup",
                       "identity": "test-key", "known_hosts": "test-hosts"}

    @staticmethod
    def export(output, data=b"synthetic pg_dump", *, corrupt=False):
        manifest = {"format": 1, "kind": "notes-search", "created_at": "2026-01-01T00:00:00+00:00",
                    "database": {"image": "pgvector/pgvector@sha256:" + "a" * 64},
                    "sha256": search_backup.digest(io.BytesIO(data))}
        with tarfile.open(fileobj=output, mode="w|") as archive:
            for name, body in (("manifest.json", json.dumps(manifest).encode()),
                               ("search.dump", data + b"bad" if corrupt else data)):
                info = tarfile.TarInfo(name)
                info.size = len(body)
                archive.addfile(info, io.BytesIO(body))
        return manifest

    def test_independent_archive_verifies_dump_bytes(self):
        path = self.root / "index.tar"
        with path.open("wb") as stream:
            manifest = self.export(stream)
        self.assertEqual(search_backup.validate(path), manifest)
        with path.open("wb") as stream:
            self.export(stream, corrupt=True)
        with self.assertRaises(ValueError):
            search_backup.validate(path)

    @patch("builtins.print")
    @patch.object(notes_backup, "run")
    def test_interrupted_and_invalid_pulls_preserve_latest_until_successful_retry(self, run, _print):
        latest = self.root / "latest.json"
        old = self.root / ("notes-search-20200101T000000Z-" + "0" * 32 + ".tar")
        with old.open("wb") as stream:
            self.export(stream)
        status = {"file": old.name, "sha256": search_backup.checksum(old)}
        notes_backup.write_status(self.root, "latest.json", status)

        def interrupted(command, *, output, timeout):
            self.assertEqual(timeout, 3000)
            output.write(b"partial bytes")
            raise subprocess.TimeoutExpired(command, timeout)

        for transfer, error in ((interrupted, subprocess.TimeoutExpired),
                                (lambda *a, output, **kw: self.export(output, corrupt=True), ValueError)):
            run.side_effect = transfer
            with self.assertRaises(error):
                search_backup.pull(self.config)
            self.assertEqual(json.loads(latest.read_text()), status)
            self.assertEqual(search_backup.checksum(old), status["sha256"])
            self.assertEqual(list(self.root.glob("*.tar")), [old])
            self.assertEqual(list(self.root.glob("*.partial")), [])

        run.side_effect = lambda *a, output, **kw: self.export(output, b"new dump")
        search_backup.pull(self.config)
        current = json.loads(latest.read_text())
        archive = self.root / current["file"]
        self.assertNotEqual(archive, old)
        self.assertEqual(search_backup.checksum(archive), current["sha256"])
        self.assertEqual(search_backup.validate(archive)["created_at"], current["created_at"])
        self.assertFalse(old.exists())
        self.assertEqual(list(self.root.glob("*.partial")), [])

    @patch.object(notes_backup, "run")
    def test_parallel_pull_never_starts_ssh(self, run):
        with notes_backup.locked(self.root):
            with self.assertRaises(BlockingIOError):
                search_backup.pull(self.config)
        run.assert_not_called()

    def test_core_only_format_does_not_require_a_search_database(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "core.tar"
            files = {name: b"synthetic" for name in notes_backup.MEMBERS - {"manifest.json", "search.dump"}}
            manifest = {"format": 2, "search_location": "external",
                        "databases": {"notifications": {"image": "postgres@sha256:" + "a" * 64}},
                        "sha256": {name: search_backup.digest(io.BytesIO(body)) for name, body in files.items()}}
            with tarfile.open(path, "w") as archive:
                for name, body in {**files, "manifest.json": json.dumps(manifest).encode()}.items():
                    info = tarfile.TarInfo(name); info.size = len(body)
                    archive.addfile(info, io.BytesIO(body))
            self.assertEqual(set(notes_backup.validate(path)["databases"]), {"notifications"})
