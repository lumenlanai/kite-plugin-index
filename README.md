# Kite plugin directory

[简体中文](README.zh-CN.md)

This repository lists official and bundled Kite plugins. To install a
third-party plugin, use its package address in Kite on your computer.

## Directory sources

| Path | Contents |
| --- | --- |
| `releases/<name>/<version>/` | The original `release.json` and `plugin.json` from the plugin's GitHub Release. The release file pins the manifest's SHA-256. |
| `builtin/<name>/` | `plugin.json`, `skills/`, `mcp.json` with public product MCP endpoints, and `editions.json` containing a subset of `personal`, `cloud`, and `team`. |
| `revoked.json` | An array of entries with `name`, `versions`, and `reason`. |
| `keys/<keyId>.json` | The Ed25519 public key selected by the signature's `keyId`. See [the key format](keys/README.md). |

Two kinds of bundled plugins live here. Configuration plugins sit in
`builtin/<name>/`: they ship `plugin.json`, Skills and public MCP endpoints, and
have no package. The bundled `ops` app is a signed package built by the core
release, so it is registered like a release instead: `releases/ops/<version>/`
holds its `release.json` (`"source": "builtin"`, `"origin": "core-release"` and the
core `coreTag`) and `plugin.json`. Only `ops` may come from a core release. The
publication workflow creates this entry with `indextool fetch-core --tag <tag>`
when the `PLUGIN_CORE_RELEASE_TAG` variable of the `plugin-release` environment
names the core release tag (strictly `vX.Y.Z`). The repository is fixed to
`lumenlanai/kite`. The tool reads the release by tag through the GitHub API, refuses a
draft, and fetches only `ops-release.json` and the packages that release lists. A
pre-release is accepted, because the ops package is signed into the directory before the
core release becomes official. It checks the package digest and the manifest digest, and the
entry is signed with the rest of the directory. Keep the variable set, because a directory published
without it no longer lists `ops`.

### Releases on newer plugin protocols

The directory has two release lists. `plugins` holds releases on protocol 1.0 and
1.1. Releases on protocol 1.2 are listed in `protocolReleases["1.2"]`, because Kite
core 0.51 and earlier read only `plugins` and cannot install them. Newer cores read
both. The directory tool chooses the list from `protocol` in `release.json`; source
files, signatures, file names and addresses are the same for both. A name and version
may appear only once across the two lists, and published releases stay unchanged in
either of them.

Publish 1.2 releases only after the Kite core 0.52 release is available.

Submit public plugin material through a pull request. Keep internal addresses,
credentials and private Skills out of these files.

## Verification and publication

Run `go test ./...` and `go run ./cmd/indextool verify` from the repository root.
Official plugins may omit icons. A plugin may include `assets/icon.svg` or
`assets/icon.png`, and any icons it includes must pass validation for the
directory to publish.

For every added release, `indextool check-packages` downloads each platform package once. Each
package must carry the registered `plugin.json` byte for byte, and no entry that is read (the
manifest, `mcp.json`, a view) may appear twice in the archive. Apps (plugins with an `app`
section) get more: all platforms carry byte-identical view files that pass the contract suite's
app checks. Only the `ops` package taken from a core release may be a bundled app (`"source":
"builtin"`); its views must be built with the Kite app UI library, so the root element of each
view carries `data-kite-ui`. A manual run of the publication workflow is a rehearsal that stops
before signing and uploading.

Plugin repositories publish GitHub Releases. The directory's release workflow
syncs release files to the origin and signs them. This repository's
`plugin-release` environment is the sole location for the plugin signing key
in GitHub Actions.

The publication workflow runs on `v*` tags in the `plugin-release` environment.
Set `PLUGIN_INDEX_URL` to the published HTTPS URL ending in `/index.json`;
the adjacent file ending in `.sig` holds the signature. Set
`PLUGIN_OSS_ENDPOINT` to the public regional HTTPS OSS endpoint and
`PLUGIN_OSS_BUCKET` to the bucket that serves that URL. The index and package
URL paths determine their object keys in the bucket.

The workflow verifies the previous signed directory before building its
successor. A first release requires the previous index URL to return HTTP 404
and no earlier `v*` tag. Each successor has a later `generatedAt`, preserves
prior `reserved` name and prefix pairs, and keeps the fields of published
versions intact. Versions can be removed from the directory.
