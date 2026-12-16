// Package update finds out whether a newer Treehouse release is out and
// installs it in place of the running binary.
//
// A release is what .goreleaser.yaml publishes for a v* tag:
// treehouse_<version>_<os>_<arch>.tar.gz holding th, and checksums.txt with
// each archive's SHA-256. Install downloads the archive for this machine,
// checks it against checksums.txt, and renames the new binary over the old
// one, so a failure at any step leaves the installed th untouched.
package update

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Repo is where releases are published.
const Repo = "jmartinez5120/treehouse"

// Module is what go install builds.
const Module = "github.com/jmartinez5120/treehouse/cmd/th"

// API is the GitHub API base for Repo (a variable so tests can point it at a
// local server).
var API = "https://api.github.com/repos/" + Repo

var client = &http.Client{Timeout: 60 * time.Second}

// Release is a published release.
type Release struct {
	Tag       string    `json:"tag_name"` // v0.1.2
	URL       string    `json:"html_url"` // the release page
	Notes     string    `json:"body"`
	Published time.Time `json:"published_at"`
	Assets    []Asset   `json:"assets"`
}

type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

// Version is the tag without its v.
func (r Release) Version() string { return strings.TrimPrefix(r.Tag, "v") }

// Latest asks GitHub for the newest release (drafts and pre-releases are
// never "latest").
func Latest(ctx context.Context) (Release, error) {
	var r Release
	req, err := http.NewRequestWithContext(ctx, "GET", API+"/releases/latest", nil)
	if err != nil {
		return r, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "treehouse-update-check")
	resp, err := client.Do(req)
	if err != nil {
		return r, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return r, fmt.Errorf("release check: %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return r, fmt.Errorf("release check: %w", err)
	}
	if _, ok := parse(r.Version()); !ok {
		return r, fmt.Errorf("release check: tag %q is not a version", r.Tag)
	}
	return r, nil
}

// parse reads MAJOR.MINOR.PATCH (a -suffix or +suffix is ignored).
func parse(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// Valid says whether v is a release version; a dev build is not, and never
// checks for updates.
func Valid(v string) bool {
	_, ok := parse(v)
	return ok
}

// Newer reports whether latest is a newer version than current.
func Newer(current, latest string) bool {
	c, ok1 := parse(current)
	l, ok2 := parse(latest)
	if !ok1 || !ok2 {
		return false
	}
	for i := range c {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// Executable is the running binary's real path.
func Executable() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}

// GoInstalled says whether exe sits where go install puts binaries; such a
// th is updated with go install, not by replacing it with a release build.
func GoInstalled(exe string) bool {
	dir := filepath.Clean(filepath.Dir(exe))
	var bins []string
	if b := os.Getenv("GOBIN"); b != "" {
		bins = append(bins, b)
	}
	if gp := os.Getenv("GOPATH"); gp != "" {
		for _, p := range filepath.SplitList(gp) {
			bins = append(bins, filepath.Join(p, "bin"))
		}
	} else if h, err := os.UserHomeDir(); err == nil {
		bins = append(bins, filepath.Join(h, "go", "bin"))
	}
	for _, b := range bins {
		if r, err := filepath.EvalSymlinks(b); err == nil {
			b = r
		}
		if filepath.Clean(b) == dir {
			return true
		}
	}
	return false
}

// Command is what to run in a terminal to install the update.
func Command(exe string) string {
	if GoInstalled(exe) {
		return "go install " + Module + "@latest"
	}
	return "th update"
}

// ArchiveName is the release archive for this machine.
func ArchiveName(version string) string {
	return fmt.Sprintf("treehouse_%s_%s_%s.tar.gz", version, runtime.GOOS, runtime.GOARCH)
}

// Install puts release r in place of the binary at exe. A go-installed th is
// updated with go install; any other is replaced by the release build.
func Install(ctx context.Context, r Release, exe string) error {
	if GoInstalled(exe) {
		out, err := exec.CommandContext(ctx, "go", "install", Module+"@"+r.Tag).CombinedOutput()
		if err != nil {
			return fmt.Errorf("go install: %v %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	name := ArchiveName(r.Version())
	var archURL, sumURL string
	for _, a := range r.Assets {
		switch a.Name {
		case name:
			archURL = a.URL
		case "checksums.txt":
			sumURL = a.URL
		}
	}
	if archURL == "" {
		return fmt.Errorf("%s has no build for %s/%s", r.Tag, runtime.GOOS, runtime.GOARCH)
	}
	if sumURL == "" {
		return fmt.Errorf("%s has no checksums.txt", r.Tag)
	}
	sums, err := fetch(ctx, sumURL, 1<<20)
	if err != nil {
		return err
	}
	want := ""
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && f[1] == name {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return fmt.Errorf("checksums.txt does not list %s", name)
	}
	arch, err := fetch(ctx, archURL, 200<<20)
	if err != nil {
		return err
	}
	got := sha256.Sum256(arch)
	if hex.EncodeToString(got[:]) != want {
		return fmt.Errorf("%s does not match its checksum: not installed", name)
	}
	bin, err := extract(arch, "th")
	if err != nil {
		return err
	}
	return replace(exe, bin)
}

func fetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "treehouse-update")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", filepath.Base(url), resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("download %s: too large", filepath.Base(url))
	}
	return b, nil
}

// extract returns the file called name at the top of a .tar.gz.
func extract(archive []byte, name string) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("the archive has no %s", name)
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && filepath.Clean(h.Name) == name {
			return io.ReadAll(io.LimitReader(tr, 200<<20))
		}
	}
}

// replace writes bin next to exe and renames it over exe: the swap is atomic,
// and the running process keeps its old file until it exits.
func replace(exe string, bin []byte) error {
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".th-update-*")
	if err != nil {
		return fmt.Errorf("cannot write to %s: %w", dir, err)
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if _, err := tmp.Write(bin); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), exe); err != nil {
		return fmt.Errorf("cannot replace %s: %w", exe, err)
	}
	return nil
}
