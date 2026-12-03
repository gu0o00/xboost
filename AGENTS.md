# AGENTS.md — xboost 开发规范

面向在本仓库工作的 AI 编码代理（Claude Code 等）与人类开发者。开始任何任务前先读完本文。

## 项目定位

**xboost** 是 [XboxDownload](https://github.com/skydevil88/XboxDownload)（C#/.NET/Avalonia，Windows 桌面应用）的 Linux 重写版：Xbox 下载加速器。

加速原理（三步）：
1. **DNS 拦截**（UDP 53）：把 Xbox / PC 微软商店下载域名解析到测速选出的最快 CDN IP，或解析到本机（配合 302 跳转）
2. **HTTP 302 跳转**（TCP 80）：`*.xboxlive.com` → `*.xboxlive.cn`（仅 region=zh-CN 时启用，对应原版"简体中文才跳转"的行为）
3. **SRV 记录屏蔽**：对 `assets-srvs.*` 等 4 个域名返回空应答，防止 Xbox 自选 CDN 绕过加速

### v1 功能范围（已定，勿随意扩大）

- ✅ DNS 拦截服务（服务组规则表 + Host.json 自定义映射 + DoH 上游 + 原始字节 UDP 转发）
- ✅ HTTP 302 跳转服务
- ✅ CDN IP 测速（ICMP ping + 固定 IP Range 下载），`--apply` 一键写配置并热重载
- ✅ IP 库（go:embed 内置 + `refresh` 多镜像更新）
- ✅ dnsmasq/hosts 导出（路由器场景）
- ✅ SIGHUP 热重载、status 心跳
- ❌ 明确排除（v1 不做，用户已确认）：HTTPS MITM/自签证书、本地上传、商店链接获取、EA/PS/NS 域名组、Windows 专属功能
- 🔜 规划中（M7，接口已预留）：Web UI——挂在 `internal/app` 的 `Status()`/`ApplyServiceIP()` 等导出方法上，**不得改动服务内核来迁就 UI**

域名服务组（v1）：`XboxGlobal`、`XboxCn1`、`XboxCn2`、`XboxApp`（即 `dl.delivery.mp.microsoft.com` 相关，PC 商店应用下载）。规则表在 `internal/rules/rules.go`，数据结构与原版 `DnsMappingGenerator.HostRules` 对齐，未来加组（Ps/Ns/Ea/Battle）只需追加表项。

## 技术栈与依赖

- **Go 1.23+**（开发机当前用 `~/.local/go-tar/go/bin/go`，1.27.4；本机无 root 装不了 /usr/local，跑 `go` 前先 `export PATH="$HOME/.local/go-tar/go/bin:$PATH"`）
- 依赖（刻意保持最少，加依赖需说明理由）：
  - `github.com/miekg/dns` — DNS 线格式编解码与上游客户端
  - `github.com/spf13/cobra` — CLI 子命令
  - `gopkg.in/yaml.v3` — 配置（`KnownFields(true)` 严格模式，未知字段报错）
  - `golang.org/x/net` — ICMP ping
- 其余全部标准库：`net/http`（302 服务 + 固定 IP 测速拨号）、`log/slog`（日志）、`go:embed`（IP 库）
- 无 cgo，交叉编译友好（`GOOS=linux GOARCH=amd64/arm64`，路由器/NAS 部署场景）

## 目录结构

```
cmd/xboost/          入口 main
internal/
  app/               编排层：持有服务器+映射快照、SIGHUP、status 心跳（Web UI 的唯一接缝）
  cli/               cobra 子命令：run/speedtest/status/export/refresh/gen-config
  config/            YAML 配置加载/校验/保存
  rules/             域名规则表（从原版 DnsMappingGenerator.cs 移植）
  dnssrv/            DNS 服务器：server(UDP监听) + resolver(查询管线) + snapshot(原子热更新) + doh + hostfile(Host.json)
  redir/             HTTP 302 服务器 + 跳转表
  speedtest/         测速引擎：runner + fastest(赛马) + transport(固定IP拨号) + ping
  ipdata/            IP 库解析/地区过滤/多镜像下载；data/ 内置 IP.*.txt
internal/ipdata/data/  IP 库文件（从上游 XboxDownload 仓库同步，勿手改内容格式）
deploy/              systemd unit + 部署文档
docs/BEHAVIOR-NOTES.md  原版行为对照档案（源码行号引用，改行为前先查）
docs/HOST-JSON.md      Host.json 自定义域名映射格式说明
test/                本机运行配置（非自动化测试）
```

## 关键设计约定

1. **不可变快照 + 原子替换**：DNS 映射走 `dnssrv.Snapshot`（`app` 持有 `atomic.Pointer`），热重载=重建+替换，失败保留旧快照继续服务。改映射逻辑时保持这个模式（镜像原版 `Volatile.Read` 语义）。
2. **优先级顺序**（勿颠倒）：显式 `service_ips` 配置 > `akamai_cdn_ip` > zh-CN 缺省本机 IP（XboxGlobal 的 .com hosts）> 留空透传上游。
3. **规则表与行为分离**：域名增删改 `internal/rules/rules.go` 的表；查询管线逻辑在 `internal/dnssrv/`。原版行为有疑问时查 `docs/BEHAVIOR-NOTES.md` 的源码行号引用。
4. **配置兼容**：`Host.json` 保持与原版 XboxDownload 完全兼容（字段名 `IsEnabled/HostName/Ip/Note`、全角逗号 `，` 分隔、`*`/`*.example.com` 通配符）。格式详解见 `docs/HOST-JSON.md`。
5. **端口/权限**：默认 53/80 需 root 或 `setcap cap_net_bind_service`；测试一律用高端口（如 25353/28080）+ `--advertise-ip 127.0.0.x`。
6. **日志**：`slog`，DNS 查询类事件用 `debug` 级（`event=dns A|dns relay|dns SRV blocked|dns AAAA blocked|dns doh`），HTTP 302 用 `info`。`log_file` 配置写文件，空则 stderr。

## 常用命令

```bash
export PATH="$HOME/.local/go-tar/go/bin:$PATH"   # 本机开发环境
go build ./...                # 编译检查
go vet ./...                  # 静态检查（要求零告警）
go test ./...                 # 全部测试（含高端口集成测试）
go build -o xboost ./cmd/xboost   # 出二进制
go run ./cmd/xboost run -c config.yaml   # 前台运行（开发调试）
```

手工冒烟（需要真实网络）：
```bash
dig @127.0.0.1 -p 25353 assets1.xboxlive.cn +short        # 服务 IP 覆盖
dig @127.0.0.1 -p 25353 assets-srvs.xboxlive.com SRV +short  # 空应答=屏蔽
curl -sH 'Host: xvcf1.xboxlive.com' http://127.0.0.1:28080/x -o /dev/null -w '%{http_code}\n'  # 302
```

## Git 提交规范

**提交信息一律使用中文**，格式：

```
<类型>: <一句话摘要（中文）>

<可选正文，说明动机/行为变化，中文>
```

类型固定用这几个（对应 conventional commits，但摘要写中文）：
- `feat:` 新功能
- `fix:` 缺陷修复
- `refactor:` 重构（不改行为）
- `docs:` 文档
- `test:` 测试
- `chore:` 构建/依赖/杂项

示例：
```
feat: 新增 refresh 子命令，多镜像下载 IP 库
fix: log_file 配置实际写入日志文件（此前仅输出到 stderr）
```

其它约定：
- 提交前必须 `go vet ./...` + `go test ./...` 全绿
- 一个提交做一件事；混合改动拆开提交
- 不提交编译产物（`/xboost` 已在 .gitignore）、不提交个人本机配置（`config.yaml` 含局域网 IP，**建议加入 .gitignore**）

## 验证要求（完成任何改动后）

1. `go vet ./...` 零输出
2. `go test ./...` 全部 ok
3. 涉及 DNS/HTTP 行为的改动：跑 `internal/app` 的端到端集成测试，必要时用上面的冒烟命令实测
4. 行为对照原版有疑问：查 `docs/BEHAVIOR-NOTES.md`（含原 C# 源码文件与行号）
