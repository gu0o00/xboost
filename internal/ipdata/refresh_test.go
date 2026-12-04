package ipdata

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRefreshListsReportsProgressAndKeepsFailedFile(t *testing.T) {
	const valid = "XboxCn1\n192.0.2.10\t(电信)\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/first/IP.XboxCn1.txt":
			fmt.Fprint(w, "not an IP list")
		case "/second/IP.XboxCn1.txt":
			fmt.Fprint(w, valid)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	ipDir := filepath.Join(dir, "IP")
	if err := os.Mkdir(ipDir, 0755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(ipDir, "IP.XboxCn2.txt")
	if err := os.WriteFile(old, []byte("old list"), 0644); err != nil {
		t.Fatal(err)
	}
	var events []RefreshEvent
	err := refreshLists(context.Background(), dir, []string{"XboxCn1", "XboxCn2"}, []string{srv.URL + "/first/", srv.URL + "/second/"}, func(event RefreshEvent) {
		events = append(events, event)
		if !event.Done && event.File == "IP.XboxCn1.txt" {
			if _, err := os.Stat(filepath.Join(ipDir, event.File)); !os.IsNotExist(err) {
				t.Fatalf("progress should precede file replacement: %v", err)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []RefreshEvent{{File: "IP.XboxCn1.txt", Total: 2}, {File: "IP.XboxCn1.txt", Total: 2, Done: true, Updated: true}, {File: "IP.XboxCn2.txt", Total: 2}, {File: "IP.XboxCn2.txt", Total: 2, Done: true}}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %+v, want %+v", events, want)
	}
	for name, want := range map[string]string{"IP.XboxCn1.txt": valid, "IP.XboxCn2.txt": "old list"} {
		data, err := os.ReadFile(filepath.Join(ipDir, name))
		if err != nil || string(data) != want {
			t.Fatalf("%s: %q, %v", name, data, err)
		}
	}
	files, err := os.ReadDir(ipDir)
	if err != nil || len(files) != 2 {
		t.Fatalf("unexpected temp files: %v, %v", files, err)
	}
}
