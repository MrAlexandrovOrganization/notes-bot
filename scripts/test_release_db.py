"""Offline app-only rollout against a disposable, unexposed PostgreSQL fixture."""

import json
import os
from pathlib import Path
import tempfile
import uuid

import images


def main():
    project = "notes-release-" + uuid.uuid4().hex
    with tempfile.TemporaryDirectory() as directory:
        path = Path(directory) / "compose.json"
        command = ["docker", "compose", "-p", project, "-f", str(path)]
        db = {
            "image": "postgres:" + os.environ["POSTGRES_VERSION"],
            "tmpfs": ["/var/lib/postgresql/data"],
            "environment": {"POSTGRES_PASSWORD": "synthetic"},
            "healthcheck": {
                "test": ["CMD", "pg_isready", "-U", "postgres"],
                "interval": "1s",
            },
        }
        app = {
            "image": db["image"],
            "command": ["sleep", "600"],
            "stop_grace_period": "1s",
            "environment": {"PGPASSWORD": "synthetic"},
            "healthcheck": {
                "test": ["CMD", "pg_isready", "-h", "postgres", "-U", "postgres"],
                "interval": "1s",
            },
        }
        model = {
            "networks": {"default": {"internal": True}},
            "services": {"postgres": db, "web": app},
        }
        path.write_text(json.dumps(model))

        def identity(service):
            container = images.run(*command, "ps", "-q", service, capture=True).strip()
            return images.run(
                "docker",
                "inspect",
                "-f",
                "{{.Id}} {{.State.StartedAt}}",
                container,
                capture=True,
            ).strip()

        def query(sql):
            return images.run(
                *command,
                "exec",
                "-T",
                "web",
                "psql",
                "-h",
                "postgres",
                "-U",
                "postgres",
                "-At",
                "-v",
                "ON_ERROR_STOP=1",
                "-c",
                sql,
                capture=True,
            ).strip()

        try:
            images.switch(command, ["postgres"])
            images.switch(command, ["web"])
            before = identity("postgres")
            web = identity("web")
            query("CREATE TABLE probe (v integer); INSERT INTO probe VALUES (42)")
            app["environment"]["RELEASE"] = "next"
            path.write_text(json.dumps(model))
            images.switch(command, ["web"])
            if (
                before != identity("postgres")
                or web == identity("web")
                or query("SELECT v FROM probe") != "42"
            ):
                raise RuntimeError(
                    "Unexpected container identity or data after web replacement"
                )
            print("PostgreSQL ID and StartedAt preserved, replaced web read 42")
        finally:
            images.run(*command, "down", "-v")


if __name__ == "__main__":
    main()
