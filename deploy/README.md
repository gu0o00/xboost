# 部署说明

## 方式一：root + systemd（推荐）

```bash
# 1. 安装二进制
sudo install -m 755 xboost /usr/local/bin/xboost

# 2. 生成配置
sudo xboost gen-config --config /etc/xboost/config.yaml

# 3. 创建数据目录（可选，用于 Host.json / 刷新 IP 库）
sudo mkdir -p /var/lib/xboost

# 4. 安装 systemd 服务
sudo install -m 644 deploy/xboost.service /etc/systemd/system/xboost.service
sudo systemctl daemon-reload
sudo systemctl enable --now xboost
sudo xboost status
```

## 方式二：非 root + setcap（53/80 是特权端口）

```bash
sudo setcap cap_net_bind_service,cap_net_raw+ep /usr/local/bin/xboost
# 数据目录放用户家目录，配置相应调整：
xboost gen-config --config ~/.config/xboost/config.yaml
# 编辑 config.yaml: host_file / data_dir 指向用户目录
xboost run --config ~/.config/xboost/config.yaml
```

ICMP ping（测速）需要 CAP_NET_RAW；raw socket 失败时测速仍可用（仅下载速率）。

## 方式三：高端口（无任何特权）

编辑 config.yaml 的 `dns_port: 5353` / `http_port: 8080`，再用 iptables REDIRECT 把 53/80 转过来（路由器/NAS 场景）：

```bash
iptables -t nat -A PREROUTING -p udp --dport 53 -j REDIRECT --to-ports 5353
iptables -t nat -A PREROUTING -p tcp --dport 80 -j REDIRECT --to-ports 8080
```

## listening_ip 与本机 53 端口

**建议把 `listening_ip` 填成本机的局域网 IP（如 `192.168.1.10`），不要留空或写 `0.0.0.0`。**

留空 / `0.0.0.0` = 绑定所有地址（含回环），而 Linux 上 53 端口通常已被本机解析器占用：

- `systemd-resolved` 存根监听 `127.0.0.53:53`
- `dnsmasq` 等本地缓存常监听 `127.0.0.1:53`

此时 xboost 通配绑定会直接失败（`bind: address already in use`）。绑具体局域网 IP 则互不冲突：xboost 只应答发往该 IP 的查询，本机 `127.0.0.1` / `127.0.0.53` 的解析照旧走系统解析器；Xbox 侧把 DNS 指向该局域网 IP 即可。

### 在 127.0.0.1:53 上监听（让本机流量也走 xboost）

1. 配置 `listening_ip: 127.0.0.1`。`127.0.0.1` 与 `127.0.0.53` 是不同地址，可与 systemd-resolved 存根并存；但若 `127.0.0.1:53` 已被占用（dnsmasq 等），需先停掉该服务或让它改绑其他地址/端口。
2. 若想同时服务本机回环和局域网，`listening_ip` 只能留空（通配），此时必须释放**所有** 53 监听：
   - systemd-resolved：`/etc/systemd/resolved.conf` 设 `DNSStubListener=no`，`systemctl restart systemd-resolved`，并自行接管 `/etc/resolv.conf`（不再指向 `127.0.0.53`）
   - dnsmasq 等：停用或改绑其他地址/端口
3. 53 是特权端口，仍需 root 或 `setcap`（见上文）。

影响：

- 本机应用的解析也会经过 xboost：测速 IP 覆盖、com→cn 302、SRV/AAAA 屏蔽同样作用于本机流量
- 上游自动探测会跳过回环 nameserver（不会自己查自己）；但 `/etc/resolv.conf` 若只剩 `127.0.0.1`，自动上游会落到 `127.0.0.53` 存根（若仍在运行）或 `114.114.114.114` / `8.8.8.8` 兜底——建议显式配置 `upstream_dns`
- 可用性绑定：xboost 停止则本机 DNS 一起断（resolv.conf 无其他 nameserver 兜底时）。systemd unit 已带 `Restart=on-failure`

## Web 管理台

默认不启动。把 `web.password` 添加到 `config.yaml` 并将文件权限设置为 `0600`，再用 `xboost run --web` 启用。密码明文写入文件，不要提交配置或将其放入公开备份。对于本机或 SSH 转发，使用：

```yaml
web:
  bind: "127.0.0.1"
  port: 29880
  password: "替换为自己的密码"
```

浏览器打开 `http://127.0.0.1:29880/`。远程访问这一路径时可在管理机器运行 `ssh -L 29880:127.0.0.1:29880 xboost-host`，再打开同一个地址。可信局域网直连示例（将 IP 改为服务器的实际 LAN 地址）：

```yaml
web:
  bind: "0.0.0.0"
  host: "192.168.1.10"
  port: 29880
  password: "替换为自己的密码"
```

从允许的设备用 `http://192.168.1.10:29880/` 访问。`web.host` 必须匹配访问地址，不含端口；`web.bind` 独立于 DNS/302 的 `listening_ip`。局域网 HTTP 不加密，能监听流量的一方可以重用凭据；防火墙只允许可信管理网段访问此端口，不要公网转发。

### systemd 启用与写权限

默认 unit 保持不变。需启用时，用 `sudo systemctl edit xboost` 添加下列 drop-in：

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/xboost run --config /etc/xboost/config.yaml --web
```

确认文件仍为 `0600` 且服务账户能读取，再重启服务。保持 `ProtectSystem=strict` 时默认可登录、查看状态和日志，但 `/etc/xboost` 不可写。若确定需要从网页保存，在同一 `[Service]` 下显式添加 `ReadWritePaths=/etc/xboost`，并确认这个专用目录及文件由服务账户控制。原子保存需要在同一目录创建临时文件并替换原文件，因此不能只放开单个文件。避免同时通过 WebUI 与外部工具编辑同一配置文件。

网页保存可热更新服务 IP（含 Akamai）、SRV 屏蔽和 AAAA 过滤。监听、上游、日志级别、Web 端口和密码仍需编辑 YAML 后重启。Web 日志每秒读取最近记录，仅保存当前进程的日志；如需 DNS 查询明细，请设置 `log_level: debug` 后重启。

### 网页测速

「测速」测量的是 **xboost 所在服务器到 CDN** 的下载速率，而非浏览器或 Xbox 的吞吐量。运营商与地区取交集，对筛选后去重的所有公网 IPv4 测速，优先使用 `xboost refresh` 更新的 IP 库。每个 IP 最多读取 2 MiB 响应体，开始前会显示本轮候选数量与预计读取上限。并发可设 1–4（默认 2）；线路容易跑满时调到 1，减少候选争用带宽。单 IP 超时可设 1–30 秒（默认 6 秒），排队不计时，某条超时不会停止后续测速。

页面每秒更新进行中的 IP 和已测结果。整轮没有固定时间上限，可以取消；已完成的记录会保留，但取消后不能应用该轮结果。只保留进程内最近一轮。没有 `CAP_NET_RAW` 时仍可测下载速率，延迟和 TTL 显示为 `—`。

测速完成后选一条成功结果，核对目标服务、旧 IP 和新 IP 再确认；只写该服务的 `service_ips`，不改共享 `akamai_cdn_ip`。`XboxGlobal` 使用 Akamai 候选。`XboxApp` 在验证可用的微软官方测速文件前只提供域名说明和手动配置。保存仍要求配置目录可写；如果配置已被其他标签修改，先重新核对，不会自动覆盖。

## Xbox 主机设置

Xbox 设置 → 常规 → 网络设置 → 高级设置 → DNS 设置 → 手动，主 DNS 填运行 xboost 的机器 IP。
或路由器侧：`xboost export --service XboxGlobal --ip <本机IP> --format hosts` 输出写入路由器 hosts/dnsmasq。

## 热重载

改配置或 Host.json 后：`sudo kill -HUP $(cat /run/xboost.pid)`（或 `systemctl kill -s HUP xboost`）。
`xboost speedtest --apply` 会自动写配置并通知守护进程重载。
