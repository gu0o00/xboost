# 原版行为对照档案（XboxDownload C# → xboost Go）

> 用途：排查"原版为什么这么做/某个域名应该返回什么"时查这份档案，避免重读原 C# 源码（约 2 万行）。
> 原项目源码位于 `/home/home/XboxDownload/XboxDownload/`，本文所有行号以 2026-12 的工作副本为准。
> 范围决策（v1 含 Xbox 四组、排除 EA/PS/NS 等）见根目录 `AGENTS.md`。

## 域名规则表

来源：`Services/DnsMappingGenerator.cs` `HostRules`（14–114 行）。v1 移植 XboxGlobal / XboxCn1 / XboxCn2 / XboxApp 四组，逐字对齐：

| Key | Hosts（映射到指定IP） | Redirects（映射到本机IP） | Blacklist（空应答） |
|---|---|---|---|
| XboxGlobal | assets1/2, xvcf1/2, d1/d2, dlassets/dlassets2 .xboxlive.com | 5.xb.delivery.microsoft.com, assets1.xboxlive.com.edgesuite.net, cl-glcb907925.gcdn.co, fg.microsoft.map.fastly.net | — |
| XboxCn1 | assets1/2, d1/d2 .xboxlive.cn | — | — |
| XboxCn2 | dlassets, dlassets2 .xboxlive.cn | — | — |
| XboxApp | dl.delivery.mp.microsoft.com, tlu.dl.delivery.mp.microsoft.com, 1d.tlu.dl.delivery.mp.microsoft.com | — | — |

未移植（v1 排除，表结构已支持直接追加）：Ps / Ns / Ea / Battle 四组，完整域名清单在原文件 57–113 行。
"Akamai" 别名（`ResolveKeys`，220–223 行）：原版 = XboxGlobal + XboxApp + Ps + Ns + Ea + Battle；xboost v1 = XboxGlobal + XboxApp。

## IP 映射优先级

来源：`DnsConnectionListener.cs` `AddDnsMappings`（951–1000 行）与启动解析（443–474 行）。xboost 在 `internal/dnssrv/snapshot.go` 实现：

1. 显式 `service_ips.<组>` 配置
2. `akamai_cdn_ip`（仅 Akamai 别名组生效）
3. zh-CN 缺省：**XboxGlobal 的 .com hosts → 本机 IP**（443–455 行——简体中文且未显式配置时，流量走本机 80 端口 302 跳 .cn，这是主加速路径）
4. 留空 → 透传上游

其余细节：
- Redirects 域名在 HTTP 服务启用且无显式 IP 时 → 本机 IP（否则跳转永不触发）
- Host.json 精确匹配的应答记录**打乱后上限 16 条**（原 1074 行 `OrderBy(Random).Take(16)`）
- 通配符 `*example.com` / `*.example.com` 走后缀匹配，最长后缀优先

## HTTP 302 跳转表

来源：`TcpConnectionListener.cs` HttpThread（449–531 行）。xboost 在 `internal/redir/table.go`：

```
xvcf1/assets1/d1.xboxlive.com      → assets1.xboxlive.cn     （仅 region=zh-CN）
xvcf2/assets2/d2.xboxlive.com      → assets2.xboxlive.cn
dlassets.xboxlive.com              → dlassets.xboxlive.cn    （仅 zh-CN）
dlassets2.xboxlive.com             → dlassets2.xboxlive.cn
5.xb.delivery.microsoft.com        → assets2.xboxlive.cn     （仅 zh-CN）
assets1.xboxlive.com.edgesuite.net → assets2.xboxlive.cn     （仅 zh-CN）
cl-glcb907925.gcdn.co              → assets2.xboxlive.cn     （仅 zh-CN）
fg.microsoft.map.fastly.net        → assets2.xboxlive.cn     （仅 zh-CN）
```

- 其余 host 返回 404（指**到达本机 80 端口的请求**：原 592–598 行，`File not found.`；未拦截域名的 DNS 解析照常透传上游，不会经过本机 80。HTTP 层无法把请求"转回"真实服务器——那需要 MITM/代理能力，v1 排除）
- 原版"仅简体中文才跳转"靠系统 locale 判断；xboost 改为配置项 `region: zh-CN`（默认按 LANG 检测）
- 原版另有"显示游戏下载链接"模式分支（assets1→assets2 等），v1 未实现
- XboxApp 域名无 302 规则——PC 商店流量走 DNS IP 覆盖直连，不经本机 80
- 战网 5 条重定向（→ blzddist1-a.akamaihd.net）属 Battle 组，v1 排除

## DNS 查询管线

来源：`DnsConnectionListener.cs` 684–780 行。xboost 在 `internal/dnssrv/server.go`：

1. 仅处理标准查询（QR=0, Opcode=0, 单 question, Class INET）
2. A/AAAA：服务映射 → Host.json 精确 → 通配符后缀；AAAA 额外支持空应答过滤（`ipv6_domain_filter`，默认关）
3. SRV：4 个域名返回 NOERROR **空应答**（760–766 行），原版无条件屏蔽；xboost 加了配置开关 `srv_block`（默认 true，`false` 则透传上游）：
   - assets-srvs.xboxlive.com
   - assets-srvs-net.trafficmanager.net
   - assets-srvs-apac.delivery.microsoft.com
   - assets-srvs-na.delivery.microsoft.net
4. 未命中：DoH（JSON API，`?name=&type=` + `Accept: application/dns-json`）或**原始字节 UDP 转发**上游，3s 超时
5. 上游选择：配置 `upstream_dns` → 可用的系统 nameserver（过滤回环/链路本地）→ systemd-resolved 存根 127.0.0.53 → zh-CN 用 114.114.114.114 / 否则 8.8.8.8（原 407 行）
6. 畸形包日志节流（每秒最多 1 条）

## 测速

来源：`SpeedTestService.cs` + `Models/SpeedTest/SpeedTestDataBuilder.cs`：

- IP 库：`IP.*.txt`，格式 `IP\t(位置)`，**v4/v6 混排**。镜像下载地址（原 `UpdateService.cs:883,900`）：
  - `https://raw.githubusercontent.com/skydevil88/XboxDownload/refs/heads/master/IP/<name>`
  - `https://testingcf.jsdelivr.net/gh/skydevil88/XboxDownload@master/IP/<name>`
- 测速原语：连接固定 IP（DialContext）+ URL 真实域名做 Host 头 + `Range: bytes=…` 分段下载，速度 = 字节数 / 秒（MiB/s）
- 地区过滤关键词（SpeedTestDataBuilder 8–19 行）：电信/電信/Telecom、联通/聯通/Unicom、移动/移動/Mobile、香港/HK,/Hong Kong、台湾/台灣/TW,/Taiwan、日本/JP,/Japan、韩国/韓國/KR,/South Korea、新加坡/SG,/Singapore
- "最快 Akamai IP"赛马（SpeedTestService）：并发 ICMP ping 取前 10 响应者 → 30MB 文件按 `rangeFrom=i*10MB` 分段并发下载 → 先完成者胜；无完成者取字节数最多者
- 测试文件（35–59 行）：XboxCn1 用 `assets1.xboxlive.cn/Z/routing/extraextralarge.txt` + 3 个真实游戏包；XboxCn2 用 dlassets 老游戏包 4 个；XboxApp 的测试文件是 `guid|格式|产品ID` 标识符，需运行时调作者 API（`https://xbox.skydevil.xyz`）换真实 URL——**xboost v1 未实现该 API 调用**，XboxApp 测速用的固定 URL

## Host.json 兼容格式

来源：`Models/Host/HostMappingEntry.cs`。字段 `IsEnabled` / `HostName` / `Ip` / `Note`；`Ip` 逗号分隔，**半角 `,` 和全角 `，` 都合法**；`HostName` 支持 `example.com` / `*example.com` / `*.example.com`；TTL 固定 100。
