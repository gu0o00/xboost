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

## Xbox 主机设置

Xbox 设置 → 常规 → 网络设置 → 高级设置 → DNS 设置 → 手动，主 DNS 填运行 xboost 的机器 IP。
或路由器侧：`xboost export --service XboxGlobal --ip <本机IP> --format hosts` 输出写入路由器 hosts/dnsmasq。

## 热重载

改配置或 Host.json 后：`sudo kill -HUP $(cat /run/xboost.pid)`（或 `systemctl kill -s HUP xboost`）。
`xboost speedtest --apply` 会自动写配置并通知守护进程重载。
