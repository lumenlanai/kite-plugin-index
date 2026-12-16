# Kite plugin directory

[简体中文](README.zh-CN.md)

This repository lists official and bundled Kite plugins. To install a
third-party plugin, use its package address in Kite on your computer.

## Directory sources

| Path | Contents |
| --- | --- |
| `releases/<name>/<version>/` | The release's signed `release.json`, its detached `release.json.sig`, and the original `plugin.json`. The signed release pins the manifest's SHA-256. |
| `builtin/<name>/` | `plugin.json`, `skills/`, `mcp.json` with public product MCP endpoints, and `editions.json` containing a subset of `personal`, `cloud`, and `team`. |
| `revoked.json` | An array of entries with `name`, `versions`, and `reason`. |
| `keys/<keyId>.json` | The Ed25519 public key selected by the signature's `keyId`. See [the key format](keys/README.md). |

Submit public plugin material through a pull request. Keep internal addresses,
credentials and private Skills out of these files.

## Verification and publication

Run `go test ./...` and `go run ./cmd/indextool verify` from the repository root.
The publication workflow runs on `v*` tags in the `plugin-release` environment.
Set `PLUGIN_INDEX_URL` to the published HTTPS URL ending in `/index.json`;
the adjacent file ending in `.sig` holds the signature. Set
`PLUGIN_OSS_ENDPOINT` to the public regional HTTPS OSS endpoint and
`PLUGIN_OSS_BUCKET` to the bucket that serves that URL. The URL path
determines the two object keys in the bucket.

The workflow verifies the previous signed directory before building its
successor. The first release can start without a previous directory when there
is no earlier `v*` tag. Every publish preserves prior `reserved` name and
prefix pairs, including pairs from plugins that have since been removed.
