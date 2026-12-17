# 云鸢插件目录

[English](README.md)

本仓收录云鸢官方插件和自带插件。安装第三方插件时，请在自己电脑上的云鸢中使用插件包地址。

## 目录源文件

| 路径 | 内容 |
| --- | --- |
| `releases/<name>/<version>/` | 插件 GitHub Release 中的 `release.json` 和 `plugin.json` 原文。发布文件记录清单的 SHA-256。 |
| `builtin/<name>/` | `plugin.json`、`skills/`、只包含产品公开 MCP 地址的 `mcp.json`，以及 `editions.json`，其内容为 `personal`、`cloud`、`team` 的子集。 |
| `revoked.json` | 由包含 `name`、`versions` 和 `reason` 的对象组成的数组。 |
| `keys/<keyId>.json` | 按签名中的 `keyId` 选择的 Ed25519 公钥。见[公钥格式](keys/README.md)。 |

通过拉取请求提交可公开的插件资料。内部地址、凭据及私有 Skill 应存放在各自的私有系统中。

## 校验与发布

在仓库根目录运行 `go test ./...` 和 `go run ./cmd/indextool verify`。
官方插件可以省略图标。带图标的插件须通过校验，目录才能发布。

插件仓发布 GitHub Release。本仓发版时将发布文件同步到源站并集中签名。
在 GitHub Actions 中，插件签名私钥只存于本仓的 `plugin-release` 环境。

发布工作流由 `v*` 标签触发，在 `plugin-release` 环境中运行。将
`PLUGIN_INDEX_URL` 设为以 `/index.json` 结尾的 HTTPS 发布地址，签名文件
的地址为该地址加 `.sig`。将 `PLUGIN_OSS_ENDPOINT` 设为地域对应的
公网 OSS HTTPS 端点，将 `PLUGIN_OSS_BUCKET` 设为服务该发布地址的存储桶。
目录与插件包的发布地址路径决定桶内的对象键。

工作流在生成新目录前校验上一版的签名。首次发布要求上一版目录地址返回 HTTP 404，
且没有更早的 `v*` 标签。新目录的 `generatedAt` 须晚于上一版，并保留旧目录的全部
`reserved` 名称与前缀组合。已发布版本的字段保持原样，版本可以下架。
