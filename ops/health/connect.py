"""Transfer one fresh OAuth grant over SSH, never via arguments or a checkout."""
import json
import os
from pathlib import Path
import stat
import subprocess
import sys
import tempfile

FILES = ("client.json", "token.json")
LIMIT = 128 * 1024


def send():
    source = Path(os.environ["HUAWEI_DIR"])
    files = {}
    if source.is_symlink() or stat.S_IMODE(source.stat().st_mode) != 0o700:
        raise ValueError
    for name in FILES:
        path = source / name
        info = path.lstat()
        if not stat.S_ISREG(info.st_mode) or stat.S_IMODE(info.st_mode) != 0o600 or info.st_size > LIMIT:
            raise ValueError
        files[name] = json.loads(path.read_bytes())
    subprocess.run(
        ["ssh", "-T", "-o", "StrictHostKeyChecking=yes", "hostkey-russia",
         "cd ~/projects/telegram-bots/notes-bot && python3 ops/health/connect.py receive"],
        input=json.dumps(files).encode(), check=True, timeout=180,
    )
    token = source / "token.json"
    if json.loads(token.read_bytes()) == files["token.json"]:
        token.unlink()


def receive():
    base = Path.home() / ".config" / "notes-health"
    dest = base / "oauth"
    if (base.is_symlink() or stat.S_IMODE(base.stat().st_mode) != 0o700 or
            not (base / "huawei.env").is_file() or dest.is_symlink()):
        raise ValueError
    files = json.loads(sys.stdin.buffer.read(4 * LIMIT))
    client_id = files["client.json"]["client_id"]
    if not client_id or files["token.json"]["client_id"] != client_id:
        raise ValueError
    with tempfile.TemporaryDirectory(dir=base) as tmp:
        for name in FILES:
            data = json.dumps(files[name], separators=(",", ":"), ensure_ascii=False).encode()
            if len(data) > LIMIT:
                raise ValueError
            (Path(tmp) / name).write_bytes(data)
        install = ["sudo", "-n", "install", "-o", "10001", "-g", "10001"]
        subprocess.run([*install, "-d", "-m", "0700", dest], check=True)
        subprocess.run(["make", "huawei-stop"], check=True)
        for name in FILES:
            subprocess.run([*install, "-m", "0600", Path(tmp) / name, dest / name], check=True)
        subprocess.run(["make", "huawei-up"], check=True)


if __name__ == "__main__":
    os.umask(0o077)
    try:
        if sys.argv[1:] == ["receive"]:
            receive()
        elif sys.argv[1:] == ["send"]:
            send()
        else:
            raise ValueError
    except (OSError, KeyError, TypeError, ValueError, subprocess.SubprocessError):
        sys.exit("Huawei connection failed. Check private files and SSH access.")
