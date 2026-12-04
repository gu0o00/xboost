# xboost

xboost 是用 Go 编写的 Linux 下载加速工具，目的是让用户在 Linux 等非 Windows 主机上部署 [XboxDownload](https://github.com/skydevil88/XboxDownload) 的核心下载加速功能，无需准备一台 Windows 主机。

**功能范围：只实现了 Xbox 主机游戏下载域名重定向这一核心功能，不是 XboxDownload 的完整移植。** PlayStation（PS）、Nintendo Switch（NS）、EA App、Battle.net 等其他平台的相关功能均未实现。

单二进制，支持 CLI、YAML 配置与可选的 Web 管理台。

## 原理

Xbox 主机按 IP 分配下载域名：国内 IP 用 `assets1.xboxlive.cn`（有国内 CDN），国外 IP（含开了代理/加速器的用户）用 `assets1.xboxlive.com`（回源国外，慢）。xboost 通过以下方式处理下载域名：

1. **DNS 拦截**（UDP 53）：把 Xbox / PC 商店下载域名解析到**测速选出的最快 CDN IP**（或本机）
2. **HTTP 302 跳转**（TCP 80）：解析到本机的域名（`assets1.xboxlive.com` 等）302 跳到 `assets1.xboxlive.cn`，锁定国内 CDN 下载
3. 可选屏蔽 `assets-srvs.*` SRV 记录，防止主机自选 CDN 绕过

核心服务组：`XboxGlobal`、`XboxCn1`、`XboxCn2`。另外，`XboxApp` 仅提供有限的 PC 微软商店应用下载域名映射（`dl.delivery.mp.microsoft.com` 相关），不代表支持其他游戏平台。

## 安装

```bash
go build -o xboost ./cmd/xboost
sudo install -m 755 xboost /usr/local/bin/xboost
sudo xboost gen-config --config /etc/xboost/config.yaml
```

详细部署（systemd / setcap / 高端口 + iptables / listening_ip 与 53 端口冲突）见 [deploy/README.md](deploy/README.md)。

## 使用

```bash
# 1. 测速选 IP（内置 IP 库，支持地区过滤）
xboost speedtest --service XboxCn1 --region telecom --top 10

# 2. 一键应用最快 IP 并让运行中的守护进程热重载
xboost speedtest --service XboxCn1 --apply

# 3. 补全所有 service_ips（各组用各自的 IP 库测）
xboost speedtest --service XboxCn1 --region telecom --apply
xboost speedtest --service XboxCn2 --region telecom --apply
xboost speedtest --service XboxApp --apply
xboost speedtest --service Akamai --apply-service XboxGlobal   # Akamai anycast IP → XboxGlobal

# 3. 前台运行服务（或用 systemd，见 deploy/）
xboost run

# 4. 状态查看
xboost status

# 5. 更新内置 IP 库（从 GitHub / jsDelivr 镜像）
xboost refresh

# 6. 路由器场景：导出 dnsmasq/hosts 条目
xboost export --service XboxGlobal --ip 192.168.1.10 --format dnsmasq
```

将 Xbox 的 DNS 指向运行 xboost 的主机后，即可在 Xbox 上打开下载队列查看游戏安装进度和即时下载速度。下图是通过 Xbox 主机下载游戏的示例，与 EA App 平台无关；瞬时速率不代表固定的加速效果。

![Xbox 主机的游戏安装队列与即时下载速度](docs/images/xbox_downloading.png)

自定义域名映射放在 `/var/lib/xboost/Host.json`，格式与用法详见 [docs/HOST-JSON.md](docs/HOST-JSON.md)。

## Web 管理台

WebUI 默认关闭。将下列配置加入 `config.yaml`，换成自己的密码，并用 `chmod 600 config.yaml` 限制访问（密码以明文保存在文件中）。

```yaml
web:
  bind: "127.0.0.1"
  port: 29880
  password: "替换为自己的密码"
```

运行 `xboost run --config config.yaml --web`，打开 `http://127.0.0.1:29880/`，只输入密码即可登录。总览每 2 秒更新，日志每 1 秒读取（DNS 查询日志需要 `debug`），服务 IP、SRV 和 AAAA 设置保存后立即生效。日志和趋势不会持久保存。

### 运行总览

可查看 DNS 和 HTTP 跳转服务状态、本次运行的应答与跳转计数，以及最近 15 分钟的速率趋势。这里的「次/秒」是服务事件速率，不是游戏下载速度。

![Web 管理台总览：服务状态、累计计数和近期趋势](docs/images/webui_xboost.png)

### CDN 测速

在「配置」可展开各服务组的完整内置域名，区分下载映射和跳转别名。在「测速」分别选择运营商和地区，xboost 所在服务器会测完符合条件的去重公网 IPv4，不抽测。开始前可设置并发（1–4，默认 2）和单 IP 超时（1–30 秒，默认 6 秒），并查看候选数和流量上限。结果边测边显示，可随时取消；整轮正常结束后可应用任一成功结果，只更新该服务组的 IP，不改共享 Akamai IP。缺少 ICMP 权限仅影响延迟和 TTL；XboxApp 暂只提供域名说明和手动配置。

测速页的「更新 IP 列表」与 `xboost refresh` 使用同一套镜像。页面显示当前处理的文件、进度及成功／失败数量，失败时保留旧列表；完成后刷新筛选结果，不会自动开始测速。下图展示 IP 列表更新完成后的状态，以及一轮 CDN 测速的结果。测速数据来自运行 xboost 的服务器，不是 Xbox 主机的实际下载速度。

![CDN 测速页：IP 列表更新进度、筛选条件、逐项结果和应用按钮](docs/images/webtui_speedtest.png)

### 局域网访问

在可信局域网访问时可将 `web.bind` 设为 `"0.0.0.0"`，并将 `web.host` 设为浏览器使用的 LAN IP 或主机名（不含端口）。WebUI 仅使用 HTTP，凭据可被网络监听者截获；**不要直接暴露到公网**。局域网防火墙和 systemd 配置见[部署说明](deploy/README.md#web-管理台)。

## 命令一览

| 命令 | 作用 |
|---|---|
| `run` | 前台运行 DNS + HTTP 跳转服务（SIGHUP 热重载）；`--web` 启用管理台 |
| `speedtest` | IP 测速（ICMP ping + Range 下载），`--apply` 写回配置 |
| `status` | 运行状态/计数器 |
| `refresh` | 从镜像刷新 IP 库 |
| `export` | 导出 dnsmasq/hosts 配置（路由器用） |
| `gen-config` | 生成带注释的配置样例 |

## 开发

```bash
go test ./...        # 单测 + 集成测试（高端口）
go vet ./...
```

架构：`internal/rules`（域名规则表）→ `internal/dnssrv`（DNS 拦截 + 不可变快照热重载）+ `internal/redir`（302 跳转）+ `internal/speedtest`（测速引擎）+ `internal/app`（编排，Web UI 接缝）。原版行为对照见 [docs/BEHAVIOR-NOTES.md](docs/BEHAVIOR-NOTES.md)。
