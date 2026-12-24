"""Read only the diary section of explicitly selected completed days over SSH."""
import datetime
import json
import os
import re
import stat
import sys

ROOT = "/home/maxim/Yandex.Disk/notes/Daily"
LIMIT = 512 * 1024
RECEIPT = re.compile(r"<!-- notes-bot:append:[0-9a-f]{64}:[0-9a-f]{64} -->")


def body(directory, iso):
    date = datetime.date.fromisoformat(iso)
    name = date.strftime("%d-%b-%Y.md")
    try:
        fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=directory)
    except FileNotFoundError:
        return ""
    with os.fdopen(fd, "rb") as f:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_size > LIMIT:
            return ""
        raw = f.read(LIMIT + 1)
    if len(raw) > LIMIT:
        return ""
    parts = re.split(r"^---[ \t]*\r?$", raw.decode("utf-8-sig"), maxsplit=3, flags=re.M)
    if len(parts) != 4 or parts[0].strip():
        return ""
    lines = parts[3].splitlines()
    # Receipts mark the boundary between successive appends, even without a blank line.
    text = "\n".join("" if RECEIPT.fullmatch(line) else line for line in lines)
    if "<!-- notes-bot:" in text or "\0" in text:
        return ""
    return text


if __name__ == "__main__":
    with_dir = os.open(ROOT, os.O_DIRECTORY | os.O_NOFOLLOW | os.O_RDONLY)
    try:
        json.dump({day: body(with_dir, day) for day in sys.argv[1:]}, sys.stdout, ensure_ascii=False)
    finally:
        os.close(with_dir)
