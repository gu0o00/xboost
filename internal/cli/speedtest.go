package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"xboost/internal/ipdata"
	"xboost/internal/rules"
	"xboost/internal/speedtest"
)

// testFiles are the v1 CDN test URLs, ported from SpeedTestDataBuilder.cs
// (Xbox-related only; plain URLs, no store-API identifiers).
var testFiles = map[string]string{
	"XboxCn1": "http://assets1.xboxlive.cn/Z/routing/extraextralarge.txt",
	"XboxCn2": "http://dlassets.xboxlive.cn/public/content/0044aef3-bd7e-4478-8782-6191546dcd9a/f6585e19-765c-49c3-ba77-326c3766e05a/1.0.4.0.60281fce-b9c0-49f6-a2b6-027abad22637/ACBF_1.0.4.0_x64__b6krnev7r9sf8",
	"XboxApp": "http://dl.delivery.mp.microsoft.com/filestreamingservice/files/efaef2c2-4a7e-4b53-a812-9ce63a755387?P1=1735689600&P2=404&P3=2&P4=xXXXXX",
	"Akamai":  "http://xvcf1.xboxlive.com/Z/routing/extraextralarge.txt",
}

func newSpeedtestCmd() *cobra.Command {
	var (
		service      string
		region       string
		location     string
		top          int
		concurrency  int
		timeout      time.Duration
		asJSON       bool
		apply        bool
		applyService string
	)
	cmd := &cobra.Command{
		Use:   "speedtest",
		Short: "Measure candidate CDN IPs (ping + ranged download) from the bundled lists",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}
			if service == "" {
				service = "XboxCn1"
			}
			if service == "all" {
				return fmt.Errorf("use per-service runs: XboxCn1, XboxCn2, XboxApp (own IP lists); Akamai + --apply-service XboxGlobal (Akamai anycast)")
			}
			url, ok := testFiles[service]
			if !ok {
				return fmt.Errorf("unknown --service %q (XboxCn1|XboxCn2|XboxApp|Akamai)", service)
			}
			listName := service
			if service == "Akamai" {
				listName = "AkamaiV2"
			}
			list, err := ipdata.Load(cfg.DataDir, listName)
			if err != nil {
				return err
			}
			if region != "" {
				list = list.FilterByRegion(splitCSV(region)...)
			}
			if location != "" {
				list = list.FilterByLocation(location)
			}
			if len(list.Entries) == 0 {
				return fmt.Errorf("no candidate IPs after filtering")
			}
			fmt.Fprintf(os.Stderr, "testing %d IPs from %s against %s\n", len(list.Entries), listName, url)

			runner := &speedtest.Runner{
				Entries:     list.Entries,
				URL:         url,
				Concurrency: concurrency,
				Timeout:     timeout,
			}
			results := runner.Run(context.Background())

			if top > 0 && len(results) > top {
				results = results[:top]
			}
			if asJSON {
				if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
					return err
				}
			} else {
				printResults(results)
			}
			if apply {
				if len(results) == 0 || results[0].Err != nil {
					return fmt.Errorf("no successful result to apply")
				}
				target := service
				if applyService != "" {
					target = applyService
				}
				return applyIP(cfg, cfgPathFlag, target, results[0].IP.String())
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&service, "service", "XboxCn1", "XboxCn1|XboxCn2|XboxApp|Akamai (XboxCn1/Cn2/App use own IP lists; Akamai tests anycast IPs, pair with --apply-service XboxGlobal)")
	cmd.Flags().StringVar(&region, "region", "", "comma region filter: telecom,unicom,mobile,hk,tw,jp,kr,sg")
	cmd.Flags().StringVar(&location, "location", "", "free-text location filter")
	cmd.Flags().IntVar(&top, "top", 20, "show top N results")
	cmd.Flags().IntVar(&concurrency, "concurrency", 16, "parallel tests")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Second, "per-test timeout")
	cmd.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	cmd.Flags().BoolVar(&apply, "apply", false, "write the best IP into the config and reload the running daemon")
	cmd.Flags().StringVar(&applyService, "apply-service", "", "service key to write when --apply (default: the tested service)")
	return cmd
}

func printResults(rs []speedtest.Result) {
	fmt.Printf("%-40s %6s %8s %12s %s\n", "IP", "TTL", "RTT", "MiB/s", "Location")
	for _, r := range rs {
		errStr := ""
		if r.Err != nil {
			errStr = " [" + r.Err.Error() + "]"
		}
		rtt := "-"
		if r.RTT > 0 {
			rtt = r.RTT.Round(time.Millisecond).String()
		}
		ttl := "-"
		if r.TTL > 0 {
			ttl = strconv.Itoa(r.TTL)
		}
		fmt.Printf("%-40s %6s %8s %12.2f %s%s\n",
			r.IP.String(), ttl, rtt,
			r.SpeedMiBPS, r.Location, errStr)
	}
}

func splitCSV(s string) []string {
	var out []string
	cur := ""
	for _, c := range s {
		if c == ',' {
			out = append(out, trimSpace(cur))
			cur = ""
		} else {
			cur += string(c)
		}
	}
	out = append(out, trimSpace(cur))
	return out
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}

var _ = sort.Ints
var _ = rules.Keys
