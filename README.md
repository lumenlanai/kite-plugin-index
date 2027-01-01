# Kite plugin directory

[简体中文](README.zh-CN.md)

This repository lists official and bundled Kite plugins. To install a
third-party plugin, use its package address in Kite on your computer.

## Directory sources

| Path | Contents |
| --- | --- |
| `releases/<name>/<version>/` | The original `release.json` and `plugin.json` from the plugin's GitHub Release. The release file pins the manifest's SHA-256. |
| `builtin/<name>/` | `plugin.json`, `skills/`, `mcp.json` with public product MCP endpoints, and `editions.json` containing a subset of `personal`, `cloud`, and `team`. |
| `core-apps.json` | The bundled apps that core releases carry, each entry naming an app and the `coreTag` its package is taken from. An app may be listed for several core releases so that each version stays listed. |
| `revoked.json` | An array of entries with `name`, `versions`, and `reason`. |
| `keys/<keyId>.json` | The Ed25519 public key selected by the signature's `keyId`. See [the key format](keys/README.md). |

Two kinds of bundled plugins live here. Configuration plugins sit in
`builtin/<name>/`: they ship `plugin.json`, Skills and public MCP endpoints, and
have no package. Bundled apps are signed packages built by the core release, so
they are registered like releases instead: `releases/<name>/<version>/` holds
`release.json` (`"source": "builtin"`, `"origin": "core-release"` and the core
`coreTag`) and `plugin.json`. Only the names in `core-apps.json` may come from a
core release. The publication workflow creates these entries with
`indextool fetch-core`, which takes each app from the core release named by its
`coreTag` (an official `vX.Y.Z` tag or a release candidate `vX.Y.Z-rcN`, N at least 1). The repository is fixed to `lumenlanai/kite`. The
tool reads a release by tag through the GitHub API, refuses a draft, and for each
listed app fetches only `<name>-release.json` and the packages that release lists;
a release that lacks an app listed for it is refused. A pre-release is accepted,
because the apps are signed into the directory before the core release becomes
official. It checks the package digest and the manifest digest, and the entries are
signed with the rest of the directory.

To publish a new version of an app, add an entry for it with the new `coreTag` in a
pull request and keep the older entry while older cores still need that version.
Two entries with the same name and `coreTag` are refused. A core release may rebuild
an app without changing its version; pointing a published version at such a build
fails `check-immutable`, so leave its `coreTag` as it is.

### Releases on newer plugin protocols

The directory has two release lists. `plugins` holds releases on protocol 1.0 and
1.1. Releases on protocol 1.2 and later are listed in `protocolReleases`, keyed by
protocol, because Kite core 0.51 and earlier read only `plugins` and cannot install
them. Newer cores read both and offer only the protocols they support. The directory tool requires a
valid `protocol` in both `release.json` and `plugin.json` and checks that they match; it chooses the
list from that protocol. Source files, signatures, file names and addresses are the same for both. A name and version
may appear only once across the two lists, and published releases stay unchanged in
either of them.

Publish 1.2 releases only after the Kite core 0.52 release is available. Protocol 1.3
needs Kite core 0.53. A 1.3 release may be listed before that core release is final:
cores up to 0.52 do not offer it, and a 0.53 release candidate does. Protocol 1.4
needs Kite core 0.54. Protocol 1.5 needs Kite core 0.55. Protocol 1.6 needs Kite core
0.56; it adds six management permissions (up to twelve in total), `app.layout`
(`standard` or `workspace`) and `app.placement` (`actions`). A 1.5 or later
`release.json` may also carry the optional index fields `app`, `fileExtensions` and
`notifyEvents`; `verify` rejects a present field that disagrees with `plugin.json`. Listing a name reserves it
in every later directory, even after its versions are removed.

Submit public plugin material through a pull request. Keep internal addresses,
credentials and private Skills out of these files.

## Verification and publication

Run `go test ./...` and `go run ./cmd/indextool verify` from the repository root.
Official plugins may omit icons. A plugin may include `assets/icon.svg` or
`assets/icon.png`, and any icons it includes must pass validation for the
directory to publish.

From protocol 1.3, a release with tools or an app must ship one `skills/<name>/SKILL.md` in every
package.

For every added release, `indextool check-packages` downloads each platform package once. Each
package must carry the registered `plugin.json` byte for byte, and no entry that is read (the
manifest, `mcp.json`, a view) may appear twice in the archive. From protocol 1.5, non-app packages
are parsed by the contract suite too. Apps (plugins with an `app` section) get more: all platforms
carry byte-identical view files that pass the contract suite's app checks. An app that declares `dependencies` may use only their tools, and an app that declares
`permissions` gets the tools they open; either may list no tools of its own in `uses`. Only a
package listed in `core-apps.json` and taken from a core release may be a
bundled app (`"source": "builtin"`); its views must be built with the Kite app UI library, so the root element of each
view carries `data-kite-ui`. A manual run of the publication workflow is a rehearsal that stops
before signing and uploading.

Plugin repositories publish GitHub Releases. The directory's release workflow
syncs release files to the origin and signs them. This repository's
`plugin-release` environment is the sole location for the plugin signing key
in GitHub Actions.

The publication workflow runs on `v*` tags in the `plugin-release` environment.
Set `PLUGIN_INDEX_URL` to the published HTTPS URL whose path is `/v1/index.json`;
the adjacent file ending in `.sig` holds the signature. Set
`PLUGIN_OSS_ENDPOINT` to the public regional HTTPS OSS endpoint and
`PLUGIN_OSS_BUCKET` to the bucket that serves that URL. The index is stored at
the object key `v1/index.json`; package URL paths determine their object keys.
Publication also produces files named by content digest under `v1/details/` and
`v1/icons/`.

The workflow verifies the previous signed directory before building its
successor. A first release requires the previous index URL to return HTTP 404
and no earlier `v*` tag. Each successor has a later `generatedAt`, preserves
prior `reserved` name and prefix pairs, and keeps the fields of published
versions intact. Versions can be removed from the directory.
