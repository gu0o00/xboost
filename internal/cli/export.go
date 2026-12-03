package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"xboost/internal/rules"
)

func newExportCmd() *cobra.Command {
	var (
		service string
		ip      string
		format  string
	)
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export dnsmasq/hosts entries for routers (like the original's export)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if service == "" || ip == "" {
				return fmt.Errorf("--service and --ip are required")
			}
			if rules.ByKey(service) == nil && service != "Akamai" {
				return fmt.Errorf("unknown service %q (use one of %v or Akamai)", service, rules.Keys())
			}
			var f rules.ExportFormat
			switch format {
			case "dnsmasq":
				f = rules.FormatDnsmasq
			case "hosts":
				f = rules.FormatHosts
			default:
				return fmt.Errorf("--format must be dnsmasq or hosts")
			}
			fmt.Print(rules.Export(service, ip, f))
			return nil
		},
	}
	cmd.Flags().StringVar(&service, "service", "", "service key or Akamai")
	cmd.Flags().StringVar(&ip, "ip", "", "IP to map hosts to")
	cmd.Flags().StringVar(&format, "format", "dnsmasq", "dnsmasq|hosts")
	return cmd
}
