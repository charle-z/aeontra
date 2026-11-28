#!/usr/bin/env python3
"""Read the config digest from Docker save metadata, not configuration contents."""

import json
import re
import sys
import tarfile


def config_id(archive):
    result = None
    with tarfile.open(fileobj=archive, mode="r|") as saved:
        for member in saved:
            if member.name != "manifest.json":
                continue
            if result is not None or not member.isfile() or member.size > 1024 * 1024:
                raise ValueError("invalid Docker save manifest")
            with saved.extractfile(member) as content:
                manifest = json.load(content)
            if not isinstance(manifest, list) or len(manifest) != 1:
                raise ValueError("expected one saved image")
            entry = manifest[0]
            config = entry.get("Config") if isinstance(entry, dict) else None
            if not isinstance(config, str):
                raise ValueError("missing config digest")
            match = re.fullmatch(r"(?:blobs/sha256/([0-9a-f]{64})|([0-9a-f]{64})\.json)", config)
            if match is None:
                raise ValueError("invalid config digest")
            result = "sha256:" + (match[1] or match[2])
    # Drain trailing tar padding so the producer cannot fail with SIGPIPE.
    while archive.read(65536):
        pass
    if result is None:
        raise ValueError("missing Docker save manifest")
    return result


if __name__ == "__main__":
    try:
        print(config_id(sys.stdin.buffer))
    except (ValueError, OSError, tarfile.TarError):
        sys.exit("docker image config identity unavailable")
