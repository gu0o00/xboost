# Host.json 自定义域名映射说明

`Host.json` 是**用户本地手工创建/编辑**的文件，xboost 不会从网络下载它（区别于 `IP.*.txt`，后者由 `xboost refresh` 拉取）。用于把任意域名固定解析到指定 IP，补充内置规则表未覆盖的域名。

## 位置

由 `config.yaml` 的 `host_file` 字段指定，默认：

```
host_file: /var/lib/xboost/Host.json
```

文件不存在时静默跳过（不报错）；文件存在但 JSON 格式非法时，`run`/热重载会失败并保留上一次的有效快照继续服务。

## 格式

顶层是 JSON 数组，每个元素对应一条映射：

```json
[
  {
    "IsEnabled": true,
    "HostName": "example.com",
    "Ip": "10.0.0.1,10.0.0.2",
    "Note": "备注，不参与解析"
  },
  {
    "IsEnabled": true,
    "HostName": "*.example.org",
    "Ip": "10.0.0.3",
    "Note": "通配符示例"
  }
]
```

| 字段 | 说明 |
|---|---|
| `IsEnabled` | `false` 时整条记录被忽略，可用于临时禁用而不删除 |
| `HostName` | 域名，见下方"通配符规则"；大小写不敏感 |
| `Ip` | 一个或多个 IP，用半角 `,` 或**全角 `，`** 分隔，混用也合法；非法 IP 片段会被静默跳过，不影响其余条目 |
| `Note` | 备注，纯说明用途，不影响解析 |

## 通配符规则

| 写法 | 匹配范围 | 示例 |
|---|---|---|
| `example.com` | 精确匹配该域名 | 只命中 `example.com` |
| `*example.com` | 精确匹配 `example.com` + 后缀匹配所有子域名 | `example.com`、`a.example.com`、`a.b.example.com` |
| `*.example.com` | 同上 | 同上 |

多条通配符规则后缀冲突时，**后缀最长的优先匹配**（例如 `*.a.example.com` 优先于 `*.example.com`）。

## 何时读取

只有两个时机会加载这份文件：

1. `xboost run` 启动时（构建初始 DNS 映射快照）
2. **SIGHUP 热重载**时——编辑后需要手动触发：

   ```bash
   sudo kill -HUP $(cat /run/xboost.pid)
   # 或
   systemctl kill -s HUP xboost
   ```

`xboost speedtest --apply` 也会触发同一次热重载。除此之外没有其他时机会重新读取，也不支持自动检测文件变动。

## 优先级与冲突

查询匹配顺序为：**服务规则表精确匹配 → Host.json 精确匹配 → 通配符后缀匹配（最长优先）**。

需要留意：如果 Host.json 里的域名和内置服务规则表（`internal/rules/rules.go`，XboxGlobal/XboxCn1/XboxCn2/XboxApp 四组的域名）重名，该域名的解析结果会变成**内置规则解析结果 + Host.json 解析结果合并**，而非 Host.json 覆盖内置。因此建议只对**内置规则表未覆盖**的域名使用 Host.json，避免与加速规则混用。

## 示例：给自家内网域名加速/绕过

```json
[
  {"IsEnabled": true, "HostName": "mycdn.example.net", "Ip": "198.51.100.10", "Note": "固定到指定 CDN"},
  {"IsEnabled": false, "HostName": "*.old.example.net", "Ip": "127.0.0.1", "Note": "临时禁用"}
]
```
