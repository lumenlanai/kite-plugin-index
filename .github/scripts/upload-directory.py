"""Publish details, icons, packages, release signatures, and the directory to OSS in order."""

import argparse
import json
import os
from pathlib import Path
import re
from urllib.parse import unquote, urlsplit

import oss2


parser = argparse.ArgumentParser()
parser.add_argument("stage", type=Path, help="directory produced by indextool stage and sign")
stage = parser.parse_args().stage

endpoint = os.environ["PLUGIN_OSS_ENDPOINT"]
origin = urlsplit(endpoint)
region = re.fullmatch(r"oss-([a-z0-9-]+)\.aliyuncs\.com", origin.netloc)
if not region or origin.scheme != "https" or origin.path not in ("", "/") or origin.query or origin.fragment:
    raise SystemExit("PLUGIN_OSS_ENDPOINT must be an HTTPS regional Alibaba Cloud OSS endpoint.")

index_url = urlsplit(os.environ["PLUGIN_INDEX_URL"])
if (
    index_url.scheme != "https"
    or not index_url.hostname
    or index_url.username is not None
    or index_url.query
    or index_url.fragment
    or index_url.path.rsplit("/", 1)[-1] != "index.json"
):
    raise SystemExit("PLUGIN_INDEX_URL must be an HTTPS URL ending in /index.json.")

index_key = unquote(index_url.path.removeprefix("/"))
signature_key = index_key + ".sig"
auth = oss2.AuthV4(os.environ["PLUGIN_OSS_ACCESS_KEY_ID"], os.environ["PLUGIN_OSS_ACCESS_KEY_SECRET"])
bucket = oss2.Bucket(auth, endpoint, os.environ["PLUGIN_OSS_BUCKET"], region=region[1])
headers = {"Content-Type": "application/json", "Cache-Control": "no-cache"}
index = Path("index.json").read_bytes()
signature = Path("index.json.sig").read_bytes()


def upload_staged(path, immutable, extra_headers=None):
    key = path.relative_to(stage).as_posix()
    data = path.read_bytes()
    try:
        existing = bucket.get_object(key).read()
    except oss2.exceptions.NoSuchKey:
        existing = None
    if existing == data:
        return
    if immutable and existing is not None:
        raise SystemExit(f"Published object differs from staged bytes: {key}")
    object_headers = {"Content-Type": "application/json" if path.name in (
        "release.json", "plugin.json", "release.json.sig"
    ) else "application/zip"}
    object_headers.update(extra_headers or {})
    if immutable:
        object_headers["x-oss-forbid-overwrite"] = "true"
    bucket.put_object(key, data, headers=object_headers)


packages = stage / "v1" / "packages"
if not packages.is_dir():
    raise SystemExit(f"Staged packages directory is missing: {packages}")
details = stage / "v1" / "details"
icons = stage / "v1" / "icons"
if not details.is_dir() or not icons.is_dir():
    raise SystemExit(f"Staged details or icons directory is missing under {stage}")

# Details and icons are named after their content, so they never change once published.
content_cache = "public, max-age=31536000, immutable"
icon_types = {
    summary["icon"]["sha256"]: summary["icon"]["type"]
    for summary in json.loads(index)["summaries"] if "icon" in summary
}
for path in sorted(details.iterdir()):
    upload_staged(path, immutable=True, extra_headers={
        "Content-Type": "application/json", "Cache-Control": content_cache,
    })
for path in sorted(icons.iterdir()):
    upload_staged(path, immutable=True, extra_headers={
        "Content-Type": icon_types[path.name], "Cache-Control": content_cache,
    })

files = sorted(path for path in packages.rglob("*") if path.is_file())
signatures = [path for path in files if path.suffix == ".sig"]
for path in files:
    if path.suffix != ".sig":
        upload_staged(path, immutable=True)

# A formatting-only edit can pass the field-level immutability check. Confirm
# that each signature covers the original bytes stored at the origin.
for path in signatures:
    release_key = path.relative_to(stage).with_suffix("").as_posix()
    source = Path("releases").joinpath(*path.relative_to(packages).with_suffix("").parts)
    if bucket.get_object(release_key).read() != source.read_bytes():
        raise SystemExit(f"Published release bytes differ from the signing source: {release_key}")

for path in signatures:
    upload_staged(path, immutable=False)

try:
    bucket.put_object(signature_key, signature, headers=headers)
    bucket.put_object(index_key, index, headers=headers)
except oss2.exceptions.OssError:
    # A network failure during PUT can leave the object written. Read back
    # before attempting to restore the previous signature.
    try:
        if bucket.get_object(index_key).read() == index and bucket.get_object(signature_key).read() == signature:
            raise SystemExit(0)
        if os.environ["HAS_PREVIOUS"] == "true":
            previous = Path(os.environ["RUNNER_TEMP"]) / "previous-index.json"
            if bucket.get_object(index_key).read() == previous.read_bytes():
                bucket.put_object(signature_key, Path(str(previous) + ".sig").read_bytes(), headers=headers)
    except oss2.exceptions.OssError:
        pass
    raise SystemExit("OSS publication failed. Check the deployed directory and signature.")
