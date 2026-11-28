#!/usr/bin/env python3
import importlib.util
import io
import json
from pathlib import Path
import tarfile
import unittest

spec = importlib.util.spec_from_file_location("docker_config", Path(__file__).with_name("docker-image-config-id.py"))
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
DIGEST = "a" * 64


def saved_manifest(value, duplicate=False, symlink=False):
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode="w") as archive:
        for _ in range(2 if duplicate else 1):
            content = json.dumps(value).encode()
            info = tarfile.TarInfo("manifest.json")
            if symlink:
                info.type = tarfile.SYMTYPE
                info.linkname = "private-config"
                archive.addfile(info)
            else:
                info.size = len(content)
                archive.addfile(info, io.BytesIO(content))
    stream.seek(0)
    return stream


class DockerConfigIdentityTest(unittest.TestCase):
    def test_supported_config_paths(self):
        for path in ("blobs/sha256/" + DIGEST, DIGEST + ".json"):
            with self.subTest(path=path):
                stream = saved_manifest([{"Config": path}])
                self.assertEqual(module.config_id(stream), "sha256:" + DIGEST)
                self.assertEqual(stream.read(), b"")

    def test_rejects_missing_or_multiple_images(self):
        for value in ([], [{"Config": DIGEST + ".json"}] * 2, {}):
            with self.subTest(value=value), self.assertRaises(ValueError):
                module.config_id(saved_manifest(value))

    def test_rejects_invalid_config_paths(self):
        for path in ("../" + DIGEST + ".json", "/blobs/sha256/" + DIGEST, "b" * 63 + ".json", None):
            with self.subTest(path=path), self.assertRaises(ValueError):
                module.config_id(saved_manifest([{"Config": path}]))

    def test_rejects_duplicate_manifest(self):
        with self.assertRaises(ValueError):
            module.config_id(saved_manifest([{"Config": DIGEST + ".json"}], duplicate=True))

    def test_rejects_manifest_symlink(self):
        with self.assertRaises(ValueError):
            module.config_id(saved_manifest([], symlink=True))

    def test_rejects_oversized_manifest(self):
        with self.assertRaises(ValueError):
            module.config_id(saved_manifest([{"Config": DIGEST + ".json", "padding": "x" * 1048576}]))

    def test_rejects_missing_manifest(self):
        stream = io.BytesIO()
        with tarfile.open(fileobj=stream, mode="w"):
            pass
        stream.seek(0)
        with self.assertRaises(ValueError):
            module.config_id(stream)

    def test_rejects_truncated_archive(self):
        stream = saved_manifest([{"Config": DIGEST + ".json"}])
        with self.assertRaises((ValueError, tarfile.TarError)):
            module.config_id(io.BytesIO(stream.getvalue()[:530]))

    def test_drains_large_trailing_padding(self):
        stream = saved_manifest([{"Config": DIGEST + ".json"}])
        padded = io.BytesIO(stream.getvalue() + b"\0" * 200000)
        self.assertEqual(module.config_id(padded), "sha256:" + DIGEST)
        self.assertEqual(padded.read(), b"")


if __name__ == "__main__":
    unittest.main()
