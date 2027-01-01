# 云鸢插件目录

[English](README.md)

本仓收录云鸢官方插件和自带插件。安装第三方插件时，请在自己电脑上的云鸢中使用插件包地址。

## 目录源文件

| 路径 | 内容 |
| --- | --- |
| `releases/<name>/<version>/` | 插件 GitHub Release 中的 `release.json` 和 `plugin.json` 原文。发布文件记录清单的 SHA-256。 |
| `builtin/<name>/` | `plugin.json`、`skills/`、只包含产品公开 MCP 地址的 `mcp.json`，以及 `editions.json`，其内容为 `personal`、`cloud`、`team` 的子集。 |
| `core-apps.json` | 核心发布里携带的自带应用名单，每个条目写明应用与安装包取自哪个 `coreTag`。同一应用可以为多个核心发布各列一条，让新旧版本同时保留。 |
| `revoked.json` | 由包含 `name`、`versions` 和 `reason` 的对象组成的数组。 |
| `keys/<keyId>.json` | 按签名中的 `keyId` 选择的 Ed25519 公钥。见[公钥格式](keys/README.md)。 |

这里有两类自带插件。配置类自带插件放在 `builtin/<name>/`：只有 `plugin.json`、Skill
和公开 MCP 地址，没有安装包。自带应用是核心发版时打出的、需要签名的包，
所以按发布版本的方式登记：`releases/<name>/<version>/` 里放它的 `release.json`
（`"source": "builtin"`、`"origin": "core-release"` 和核心的 `coreTag`）与 `plugin.json`。
只有 `core-apps.json` 列出的名称可以取自核心的发布。发版工作流用 `indextool fetch-core`
生成这些条目，每个应用从它的 `coreTag`（只认正式标签 `vX.Y.Z` 或候选版标签 `vX.Y.Z-rcN`，N 从 1 起）指向的核心发布里取。仓库固定为 `lumenlanai/kite`；
工具经 GitHub API 按标签读发布，草稿一律拒，每个应用只取那次发布列出的 `<name>-release.json` 与安装包，
发布里缺了指向它的应用就整体拒绝。候选版标签不拒，因为应用包要在核心正式发布之前签进目录。
核对安装包摘要与清单摘要后，条目与目录一起签名。

要上架某个应用的新版本，就在拉取请求里为它新增一条带新 `coreTag` 的条目，旧条目在旧核心还需要该版本时保留。
名称与 `coreTag` 都相同的重复条目会被拒绝。核心发版可能在版本号不变的情况下重新打包某个应用；
把已发布的版本指向这样的包会被 `check-immutable` 拒绝，所以它的 `coreTag` 保持不动。

### 较新插件协议的版本

目录里有两份发布版本列表。协议 1.0、1.1 的版本放在 `plugins`；协议 1.2 及以上的版本按协议放在
`protocolReleases`，因为 0.51 及更早的云鸢核心只读 `plugins`，也装不了它们。更新的核心两处都读，只提供自己支持的协议。
目录工具要求 `release.json` 与 `plugin.json` 都写明合法且相等的 `protocol`，按它决定放哪一处；源文件、签名、文件名和地址两处一样。
同一名称与版本在两处合起来只能出现一次，已发布版本在哪一处都保持原样。

1.2 的版本要等云鸢核心 0.52 发布之后再上架。协议 1.3 需要云鸢核心 0.53；1.3 的版本可以在该核心正式发布前上架：
0.52 及更早的核心不会提供它，0.53 候选版会提供。协议 1.4 需要云鸢核心 0.54，协议 1.5 需要云鸢核心 0.55，
协议 1.6 需要云鸢核心 0.56；1.6 新增 6 项管理权限（最多 12 项）、`app.layout`（`standard` 或 `workspace`）与
`app.placement`（`actions`）。1.5 及以后版本的 `release.json` 还可以带可选的索引字段 `app`、`fileExtensions` 与
`notifyEvents`；带了但与 `plugin.json` 不一致时 `verify` 会拒绝。名称一经上架就在之后每一版目录里保留，即使它的版本已下架。

通过拉取请求提交可公开的插件资料。内部地址、凭据及私有 Skill 应存放在各自的私有系统中。

## 校验与发布

在仓库根目录运行 `go test ./...` 和 `go run ./cmd/indextool verify`。
官方插件可以省略图标。图标可用 `assets/icon.svg` 或 `assets/icon.png`，带了的须通过校验，目录才能发布。

协议 1.3 起，带工具或应用的版本，每个安装包里都要有一份 `skills/<名字>/SKILL.md`。

对每个新增版本，`indextool check-packages` 把各平台安装包各下载一次。每个包里的 `plugin.json`
必须与登记的逐字节一致，被读取的条目（清单、`mcp.json`、视图）在压缩包里不得出现两次。协议 1.5 起，
不带 `app` 的包也由契约测试解析。带 `app` 段的应用还要：各平台的视图文件逐字节一致并通过契约测试的应用检查。声明了 `dependencies`
的应用可以只用依赖插件的工具，声明了 `permissions` 的应用可以只用这些权限开放的工具，自己的 `uses` 都可以为空。
只有 `core-apps.json` 列出、且取自核心发布的
包可以作为自带应用（`"source": "builtin"`），它的视图必须用云鸢应用界面样式库构建，即每个视图的
根元素带 `data-kite-ui`。手动运行发版工作流是演练，会在签名和上传之前停下。

插件仓发布 GitHub Release。本仓发版时将发布文件同步到源站并集中签名。
在 GitHub Actions 中，插件签名私钥只存于本仓的 `plugin-release` 环境。

发布工作流由 `v*` 标签触发，在 `plugin-release` 环境中运行。将
`PLUGIN_INDEX_URL` 设为路径是 `/v1/index.json` 的 HTTPS 发布地址，签名文件
的地址为该地址加 `.sig`。将 `PLUGIN_OSS_ENDPOINT` 设为地域对应的
公网 OSS HTTPS 端点，将 `PLUGIN_OSS_BUCKET` 设为服务该发布地址的存储桶。
目录在桶内的对象键固定为 `v1/index.json`，插件包的对象键由其发布地址路径决定。
发布时还会在 `v1/details/` 与 `v1/icons/` 下生成按内容摘要命名的文件。

工作流在生成新目录前校验上一版的签名。首次发布要求上一版目录地址返回 HTTP 404，
且没有更早的 `v*` 标签。新目录的 `generatedAt` 须晚于上一版，并保留旧目录的全部
`reserved` 名称与前缀组合。已发布版本的字段保持原样，版本可以下架。
