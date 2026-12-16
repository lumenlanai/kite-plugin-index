# Official verification keys / 官方验签公钥

Each public key lives in `keys/<keyId>.json` with the fields `keyId` and
`publicKey`. Use standard base64 for the 32 raw Ed25519 public key bytes.
The filename and the `keyId` in the JSON must match. Retain previous public
keys while signatures using them still need verification.

每把公钥单独放在 `keys/<keyId>.json`，字段为 `keyId` 和 `publicKey`。
`publicKey` 是 32 字节 Ed25519 公钥原始数据的标准 base64 编码。
文件名里的标识须与文件中的 `keyId` 一致。只要还有签名需要旧公钥验签，就应保留该公钥。
