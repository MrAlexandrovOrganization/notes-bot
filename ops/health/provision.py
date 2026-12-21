"""Provision private per-source logins without exposing passwords to argv or logs."""
from pathlib import Path
import re
import secrets
import subprocess

root = Path.home() / ".config" / "notes-health"
root.mkdir(mode=0o700, parents=True, exist_ok=True)
if root.is_symlink() or root.stat().st_mode & 0o077:
    raise SystemExit("Expected private health config directory")

commands = []
for role in ("apple", "huawei", "grafana"):
    key = f"NOTES_HEALTH_{role.upper()}_PASSWORD="
    path = root / f"{role}.env"
    if not path.exists():
        with path.open("x", encoding="ascii") as output:
            path.chmod(0o600)
            output.write(key + secrets.token_hex(32) + "\n")
    if path.is_symlink() or path.stat().st_mode & 0o077:
        raise SystemExit("Expected private health credential file")
    line = path.read_text(encoding="ascii").strip()
    if not re.fullmatch(key + "[a-f0-9]{64}", line):
        raise SystemExit("Invalid health credential file")
    commands.append(f"\\set {role} {line[len(key):]}\n")

sql = "".join(commands) + Path("ops/health/provision.sql").read_text()
result = subprocess.run(
    ["docker", "exec", "-i", "notes-bot-english-postgres", "psql", "-X",
     "-U", "english", "-d", "postgres"], input=sql, text=True,
    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=30, check=False,
)
if result.returncode:
    raise SystemExit("Health provisioning failed (sensitive details withheld)")
