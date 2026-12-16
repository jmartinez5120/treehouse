package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		cur, latest string
		want        bool
	}{
		{"0.1.1", "0.1.2", true},
		{"0.1.1", "v0.2.0", true},
		{"0.9.9", "1.0.0", true},
		{"0.1.10", "0.1.9", false},
		{"0.1.2", "0.1.2", false},
		{"dev", "0.1.2", false}, // a dev build never nags
		{"0.1.1", "garbage", false},
		{"0.1.1-rc1", "0.1.1", false},
	} {
		if got := Newer(c.cur, c.latest); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.cur, c.latest, got)
		}
	}
}

func tgz(t *testing.T, name string, body []byte) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, f := range []struct {
		n string
		b []byte
	}{{"README.md", []byte("readme")}, {name, body}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.n, Mode: 0o755, Size: int64(len(f.b)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write(f.b)
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

// A fake GitHub: the latest-release API, the archive for this machine and
// checksums.txt (whose sum can be made wrong).
func fakeGitHub(t *testing.T, version string, bin []byte, badSum bool) *httptest.Server {
	arch := tgz(t, "th", bin)
	sum := sha256.Sum256(arch)
	hexSum := hex.EncodeToString(sum[:])
	if badSum {
		hexSum = strings.Repeat("0", 64)
	}
	name := ArchiveName(version)
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(Release{Tag: "v" + version, URL: srv.URL + "/page", Notes: "fixes",
			Assets: []Asset{{Name: name, URL: srv.URL + "/dl/" + name}, {Name: "checksums.txt", URL: srv.URL + "/dl/checksums.txt"}}})
	})
	mux.HandleFunc("/dl/"+name, func(w http.ResponseWriter, r *http.Request) { w.Write(arch) })
	mux.HandleFunc("/dl/checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s  %s\n%s  other.tar.gz\n", hexSum, name, strings.Repeat("1", 64))
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	old := API
	API = srv.URL
	t.Cleanup(func() { API = old })
	return srv
}

func installedTh(t *testing.T) string {
	t.Setenv("GOBIN", "")
	t.Setenv("GOPATH", t.TempDir()) // so the temp dir is never a go bin dir
	exe := filepath.Join(t.TempDir(), "th")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestInstallReplacesTheBinary(t *testing.T) {
	fakeGitHub(t, "9.9.9", []byte("new build"), false)
	exe := installedTh(t)
	r, err := Latest(context.Background())
	if err != nil || r.Version() != "9.9.9" {
		t.Fatalf("Latest = %+v, %v", r, err)
	}
	if err := Install(context.Background(), r, exe); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(exe)
	if string(b) != "new build" {
		t.Fatalf("binary = %q", b)
	}
	if st, _ := os.Stat(exe); st.Mode().Perm()&0o100 == 0 {
		t.Error("new binary is not executable")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".th-update-*")); len(left) > 0 {
		t.Errorf("temp files left behind: %v", left)
	}
}

func TestInstallRefusesABadChecksum(t *testing.T) {
	fakeGitHub(t, "9.9.9", []byte("tampered"), true)
	exe := installedTh(t)
	r, err := Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := Install(context.Background(), r, exe); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Fatalf("binary changed to %q", b)
	}
}

func TestCommandForGoInstalls(t *testing.T) {
	gp := t.TempDir()
	t.Setenv("GOBIN", "")
	t.Setenv("GOPATH", gp)
	if c := Command(filepath.Join(gp, "bin", "th")); !strings.HasPrefix(c, "go install ") || !strings.HasSuffix(c, "@latest") {
		t.Errorf("go-installed: %q", c)
	}
	if c := Command(filepath.Join(t.TempDir(), "th")); c != "th update" {
		t.Errorf("binary install: %q", c)
	}
}
