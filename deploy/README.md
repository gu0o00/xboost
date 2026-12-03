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

## Xbox 主机设置

Xbox 设置 → 常规 → 网络设置 → 高级设置 → DNS 设置 → 手动，主 DNS 填运行 xboost 的机器 IP。
或路由器侧：`xboost export --service XboxGlobal --ip <本机IP> --format hosts` 输出写入路由器 hosts/dnsmasq。

## 热重载

改配置或 Host.json 后：`sudo kill -HUP $(cat /run/xboost.pid)`（或 `systemctl kill -s HUP xboost`）。
`xboost speedtest --apply` 会自动写配置并通知守护进程重载。
