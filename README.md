# ssoServer

基于 [ssoAPI](https://github.com/Hacinsl/ssoAPI) 的ECNU统一认证服务端。

用户可用账号密码(Account)或硬件密钥(Passkey)在服务端注册 UUID，并使用 UUID 换取 CAS TGC 凭据。

## 配置

服务端使用工作目录下的`.config`文件存储配置，该文件不存在时会自动生成默认配置。

配置文件在启动时读取一次，修改后需重启生效。

```json
{
  "logLevel": 3,
  "listenPort": 8080,
  "users": [
    {
      "uuid": "550e8400-e29b-41d4-a716-446655440000",
      "passkey": "AES-GCM 密文（base64）",
      "tgc": "AES-GCM 密文（base64）"
    }
  ]
}
```

| 字段 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `logLevel` | int | `3` | `1` 仅错误、`2` 加警告、`3` 加信息、`4` 全部（含调试） |
| `listenPort` | int | `8080` | HTTP 监听端口，默认绑定全部网卡 |
| `users` | array | 空 | 注册用户，由服务端自动维护，`passkey` 与 `tgc` 均为密文 |

- 日志等级会同步给内部的 ssoAPI 库，同时也会影响 Playwright 相关输出。
- 不要手工编辑 `users`，除非你能处理 AES 密文。特殊地，可以通过整体删除对应用户的记录来注销用户。

## 接口

服务端实现如下接口：

| 接口 | 说明 |
| --- | --- |
| `POST /register` | 用账号密码或 Passkey 注册，返回 UUID |
| `GET /tgc` | 用 UUID 对应的 Passkey 登录，返回 TGC |
| `GET /tgcWithCheck` | 优先复用客户端传入的 TGC，失效时用 Passkey 重新登录 |

### 通用响应

统一为 JSON 信封，`msg` 为业务数据或错误描述：

```json
{ "ok": true,  "msg": { ... } }
{ "ok": false, "msg": "Invalid uuid." }
```

| 状态码 | 含义 |
| --- | --- |
| 200 | 成功 |
| 400 | 请求体或参数非法、用户不存在 |
| 401 | 账号密码或 Passkey 校验失败 |
| 405 | 方法不允许（纯文本响应） |
| 500 | 调用 ssoAPI 失败 |

### `POST /register`

支持账号密码与注册过的硬件密钥，`type` 二选一。

#### 请求

```jsonc
// type=passkey：使用已有硬件密钥
{
  "type": "passkey",
  "passkey": {
    "Username": "1021xxxx",
    "DeviceName": "ssoAPI2026-11-20_06-50-56",
    "BaseUrl": "https://sso.ecnu.edu.cn/",
    "CredentialId": "base64url 无 padding 的凭证 ID",
    "RpId": "sso.ecnu.edu.cn",
    "UserId": "base64url 无 padding 的 user handle",
    "Alg": -8,
    "PrivateKeyPem": "-----BEGIN PRIVATE KEY-----\n...\n-----END PRIVATE KEY-----\n",
    "SignCount": 12,
    "CreateAt": "2026-11-20T06:50:56Z"
  }
}

// type=account：用学工号与密码换取 Passkey
{ "type": "account", "account": { "username": "1021xxxx", "password": "***" } }
```

`passkey` 对应 ssoAPI 的 `KeyStore`。

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `Username` | string | 学工号，注册时按它判重 |
| `DeviceName` | string | 凭证昵称，注册时作为 `credentialNickname`，ssoAPI 自动生成 `ssoAPI<时间>` |
| `BaseUrl` | string | SSO 基地址，固定 `https://sso.ecnu.edu.cn/` |
| `CredentialId` | string | 凭证 ID，base64url 无 padding |
| `RpId` | string | 依赖方 ID，`sso.ecnu.edu.cn`，参与 `rpIdHash` 计算 |
| `UserId` | string | user handle，base64url 无 padding，登录时随断言回传 |
| `Alg` | int | COSE 算法，ssoAPI 固定 `-8`（EdDSA / Ed25519） |
| `PrivateKeyPem` | string | PKCS#8 格式的 Ed25519 私钥，最敏感字段 |
| `SignCount` | int | 签名计数器，每次登录 +1，必须回写，否则会报 `Signature counter must increase` |
| `CreateAt` | string | 创建时间，RFC3339 UTC，仅作记录 |

- 账号为服务端区分不同用户的唯一标识，重复注册会更新 Passkey。

#### 响应

```json
{ "ok": true, "msg": { "uuid": "550e8400-e29b-41d4-a716-446655440000", "passkey": { ... } } }
```

`msg.passkey` 与请求中的 `KeyStore` 同构（`type=account` 时由 ssoAPI 注册生成），`SignCount` 为校验/注册后的最新值。服务端返回的 Passkey 可由客户端回显并由用户妥善保存。

### `GET /tgc?uuid=<uuid>`

直接用该用户的 Passkey 登录 CAS，得到新的 TGC。

#### 响应

```json
{ "ok": true, "msg": { "tgc": "SOURCEID_TGC 的值" } }
```

### `GET /tgcWithCheck?uuid=<uuid>&tgc=<tgc>`

先验证传入的 TGC 是否有效，若有效则直接返回该 TGC，如无效则重新生成。

若客户端未实现响应检测逻辑，则建议使用本接口以复用有效凭据，而不是上方的强制刷新接口。

#### 响应

响应同 `/tgc`。

### 安全提示

- 服务端自身不支持 TLS，公网部署**务必**前置 Nginx 等进行 HTTPS 加密以确保凭据安全。
- 服务端自身不内置接口限频，可考虑在上层或客户端进行限速。
- 服务端在存储用户凭据时会进行 AES 加密，仅提供基本安全保障。需要注意密文仍然可由逆向服务端或源码仓库**轻易解密**，请务必妥善保管服务端配置。
- 服务端会在日志中打印用户 UUID 与用户名以供调试，请务必对日志进行访问控制。