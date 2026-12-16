"""Publish the index and its detached signature to the configured OSS bucket."""

import os
from pathlib import Path
import re
from urllib.parse import unquote, urlsplit

import oss2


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
