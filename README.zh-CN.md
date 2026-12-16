# 云鸢插件目录

[English](README.md)

本仓收录云鸢官方插件和自带插件。安装第三方插件时，请在自己电脑上的云鸢中使用插件包地址。

## 目录源文件

| 路径 | 内容 |
| --- | --- |
| `releases/<name>/<version>/` | 版本的 `release.json`、独立签名 `release.json.sig` 和 `plugin.json` 原文。已签名的发布文件记录清单的 SHA-256。 |
| `builtin/<name>/` | `plugin.json`、`skills/`、只包含产品公开 MCP 地址的 `mcp.json`，以及 `editions.json`，其内容为 `personal`、`cloud`、`team` 的子集。 |
| `revoked.json` | 由包含 `name`、`versions` 和 `reason` 的对象组成的数组。 |
| `keys/<keyId>.json` | 按签名中的 `keyId` 选择的 Ed25519 公钥。见[公钥格式](keys/README.md)。 |

通过拉取请求提交可公开的插件资料。内部地址、凭据及私有 Skill 应存放在各自的私有系统中。

## 校验与发布

在仓库根目录运行 `go test ./...` 和 `go run ./cmd/indextool verify`。
发布工作流由 `v*` 标签触发，在 `plugin-release` 环境中运行。将
`PLUGIN_INDEX_URL` 设为以 `/index.json` 结尾的 HTTPS 发布地址，签名文件
的地址为该地址加 `.sig`。将 `PLUGIN_OSS_ENDPOINT` 设为地域对应的
公网 OSS HTTPS 端点，将 `PLUGIN_OSS_BUCKET` 设为服务该发布地址的存储桶。
发布地址的路径决定桶内的两个对象键。

工作流在生成新目录前校验上一版的签名。仅当没有更早的 `v*` 标签时，才可在
上一版不可用的情况下首次发布。每次发布都保留旧目录的全部 `reserved` 名称与前缀组合，
包括已下架插件的组合。
