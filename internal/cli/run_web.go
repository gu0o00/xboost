package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"unicode"

	"xboost/internal/config"
)

func prepareWeb(w config.Web, cfgPath string) (listenAddr, authority string, err error) {
	if strings.TrimSpace(w.Password) == "" || strings.ContainsFunc(w.Password, unicode.IsControl) {
		return "", "", errors.New("web.password must be nonempty and contain no control characters")
	}
	if err := config.CheckPrivateConfigFile(cfgPath); err != nil {
		return "", "", err
	}
	if w.Port < 1024 || w.Port > 65535 {
		return "", "", errors.New("web.port must be between 1024 and 65535")
	}
	host := w.Host
	switch w.Bind {
	case "127.0.0.1":
		if host != "" && host != w.Bind {
			return "", "", errors.New("web.host must be empty or 127.0.0.1 for loopback")
		}
		host = w.Bind
	case "0.0.0.0":
		if !validWebHost(host) {
			return "", "", errors.New("web.host must be a LAN IPv4 address or lowercase DNS name")
		}
	default:
		return "", "", errors.New("web.bind must be 127.0.0.1 or 0.0.0.0")
	}
	port := strconv.Itoa(w.Port)
	return net.JoinHostPort(w.Bind, port), net.JoinHostPort(host, port), nil
}

func validWebHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Is4() && ip.IsGlobalUnicast()
	}
	if len(host) > 253 || host == "" {
		return false
	}
	hasLetter := false
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			switch {
			case c >= 'a' && c <= 'z':
				hasLetter = true
			case c >= '0' && c <= '9', c == '-':
			default:
				return false
			}
		}
	}
	return hasLetter
}

func warnWebExposure(ctx context.Context, logger *slog.Logger, output io.Writer) {
	const warning = "WebUI uses plaintext HTTP; credentials can be intercepted on the LAN"
	if logger.Enabled(ctx, slog.LevelWarn) {
		logger.WarnContext(ctx, warning)
		return
	}
	slog.New(slog.NewTextHandler(output, nil)).WarnContext(ctx, warning)
}

func runWithWeb(ctx context.Context, runApp, runWeb func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- runApp(ctx) }()
	go func() { done <- runWeb(ctx) }()
	first := <-done
	cancel()
	return errors.Join(first, <-done)
}
