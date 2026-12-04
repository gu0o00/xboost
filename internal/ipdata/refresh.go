package ipdata

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

var refreshMirrors = []string{
	"https://raw.githubusercontent.com/skydevil88/XboxDownload/refs/heads/master/IP/",
	"https://testingcf.jsdelivr.net/gh/skydevil88/XboxDownload@master/IP/",
}

const refreshLimit = 8 << 20

type RefreshEvent struct {
	File    string
	Total   int
	Done    bool
	Updated bool
}

func Refresh(ctx context.Context, dataDir string, report func(RefreshEvent)) error {
	return refreshLists(ctx, dataDir, Available(), refreshMirrors, report)
}

func refreshLists(ctx context.Context, dataDir string, names, mirrors []string, report func(RefreshEvent)) error {
	dir := filepath.Join(dataDir, "IP")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	client := &http.Client{Timeout: 20 * time.Second}
	updated := 0
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		file := "IP." + name + ".txt"
		event := RefreshEvent{File: file, Total: len(names)}
		report(event)
		for _, mirror := range mirrors {
			data, err := fetchList(ctx, client, mirror+file, name)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				continue
			}
			event.Updated = replaceList(dir, file, data) == nil
			break
		}
		if event.Updated {
			updated++
		}
		event.Done = true
		report(event)
	}
	if updated == 0 {
		return fmt.Errorf("no lists refreshed (%d failed)", len(names))
	}
	return nil
}

func fetchList(ctx context.Context, client *http.Client, url, name string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d for %s", resp.StatusCode, url)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, refreshLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > refreshLimit {
		return nil, fmt.Errorf("%s exceeds the download limit", name)
	}
	list, err := Parse(name, data)
	if err != nil {
		return nil, err
	}
	if len(list.Entries) == 0 {
		return nil, fmt.Errorf("%s contains no valid IPs", name)
	}
	return data, nil
}

func replaceList(dir, file string, data []byte) error {
	tmp, err := os.CreateTemp(dir, "."+file+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, file))
}
