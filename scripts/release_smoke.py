"""Read-only mobile contract probe. Never log the session or response bodies."""

import http.client
import json
import os
import re
import sys


def smoke(connection, token):
    if not token or not token.isascii() or not token.isprintable():
        raise ValueError("Missing session")
    for suffix in ("", "&singletons=1"):
        connection.request(
            "GET",
            "/mobile/v1/review/gallery/albums/queue?section=suggestions" + suffix,
            headers={"Authorization": "Bearer " + token},
        )
        reply = connection.getresponse()
        if reply.status != 200 or "no-store" not in reply.getheader(
            "Cache-Control", ""
        ):
            raise ValueError("Unexpected response")
        body = reply.read(1024 * 1024 + 1)
        if len(body) > 1024 * 1024:
            raise ValueError("Oversized response")
        page = json.loads(body)
        albums = page["albums"]
        if (
            page["section"] != "suggestions"
            or not isinstance(albums, list)
            or len(albums) > 24
        ):
            raise ValueError("Invalid page")
        for album in albums:
            if album["count"] < (1 if suffix else 2):
                raise ValueError("Unexpected album size")
            suggestion = album["suggestion"]
            if not re.fullmatch("[a-f0-9]{64}", suggestion["suggestion_revision"]):
                raise ValueError("Invalid revision")
            if (
                suggestion["reference_photos"] < 2
                or suggestion["matched_photos"] != album["count"]
                or suggestion["confidence"] not in ("strong", "possible")
            ):
                raise ValueError("Insufficient independent references")


if __name__ == "__main__":
    try:
        host = os.environ["NOTES_SMOKE_HOST"]
        if not re.fullmatch("[a-zA-Z0-9.-]+", host):
            raise ValueError("Expected a TLS hostname")
        smoke(
            http.client.HTTPSConnection(host, timeout=15), sys.stdin.readline().strip()
        )
    except (OSError, http.client.HTTPException, ValueError, KeyError, TypeError):
        sys.exit("Mobile Gallery smoke failed. Keep phone activation blocked.")
    print("Both mobile Gallery read paths passed")
