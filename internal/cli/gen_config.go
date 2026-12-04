package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"xboost/internal/config"
)

const sampleConfig = `# xboost 配置（YAML）
# 原理：DNS 拦截把 Xbox 下载域名指向测速选出的 CDN IP（或本机 80 端口做 302 跳转 com→cn）。
# 用法：先把 Xbox（或路由器）的 DNS 指向本机，然后运行 xboost run。

listening_ip: ""          # 监听 IP；建议填本机局域网 IP，勿留空/0.0.0.0（会与 127.0.0.1:53 等本机解析器冲突，见 deploy/README.md）
dns_enabled: true         # DNS 拦截服务（UDP 53）
http_enabled: true        # HTTP 302 跳转服务（TCP 80）
dns_port: 53              # 测试可改高端口
http_port: 80
upstream_dns: ""          # 上游 DNS；空 = 自动（resolv.conf）
doh:
  enabled: false          # 未命中域名改用 DoH（JSON API）解析
  url: "https://1.1.1.1/dns-query"
ipv6_domain_filter: false # AAAA 查询返回空应答，屏蔽 IPv6 下载路径
srv_block: true           # 屏蔽 4 个 SRV 域名（assets-srvs.* 等），返回空应答防主机自选 CDN（默认开）
region: "zh-CN"           # zh-CN 时启用 com→cn 302 跳转（原版行为）
service_ips:              # 各服务固定 IP（测速后 xboost speedtest --apply 写入）
  XboxGlobal: ""          # assets1/2,xvcf1/2,d1/d2,dlassets/2.xboxlive.com
  XboxCn1: ""             # assets1/2,d1/d2.xboxlive.cn
  XboxCn2: ""             # dlassets/2.xboxlive.cn
  XboxApp: ""             # dl.delivery.mp.microsoft.com（PC 微软商店应用）
akamai_cdn_ip: ""         # 一键最优 Akamai IP（覆盖所有 Akamai 别名组）
host_file: /var/lib/xboost/Host.json  # 自定义域名映射（兼容原版格式，可留空不存在）
log_level: info           # debug|info|warn|error
log_file: ""              # 空 = stderr
data_dir: /var/lib/xboost # IP 库下载目录

# WebUI 默认关闭；填写密码并 chmod 600 后，用 xboost run --web 启用。
# web:
#   bind: "127.0.0.1"      # 0.0.0.0 仅用于可信局域网（HTTP 明文）
#   port: 29880
#   host: ""               # 绑定 0.0.0.0 时填写访问用的局域网 IP 或主机名
#   password: ""           # 唯一登录凭据，不设用户名
`

func newGenConfigCmd() *cobra.Command {
	var stdout bool
	cmd := &cobra.Command{
		Use:   "gen-config",
		Short: "Write a commented sample config",
		RunE: func(cmd *cobra.Command, args []string) error {
			if stdout {
				fmt.Print(sampleConfig)
				return nil
			}
			cfg := config.Default()
			_ = cfg
			path := cfgPathFlag
			if err := writeFileIfAbsent(path, sampleConfig); err != nil {
				return err
			}
			fmt.Printf("wrote %s\n", path)
			return nil
		},
	}
	cmd.Flags().BoolVar(&stdout, "stdout", false, "print to stdout instead of writing the file")
	return cmd
}
