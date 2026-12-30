package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const archiveName = "lazy-finder-v0.10.0-linux-amd64.tar.gz"

func archive(t *testing.T, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	for name, body := range map[string]string{"LICENSE": "MIT", "lazy-finder": content} {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// setup serves a signed v0.10.0 release and returns an updater for an executable that contains "old".
func setup(t *testing.T, version string, tamper func(files map[string][]byte)) *Updater {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	tgz := archive(t, "new")
	sums := fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(tgz), archiveName)
	files := map[string][]byte{
		"/latest/download/checksums.txt":     sums,
		"/latest/download/checksums.txt.sig": ed25519.Sign(priv, sums),
		"/download/v0.10.0/" + archiveName:   tgz,
	}
	if tamper != nil {
		tamper(files)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	exe := filepath.Join(t.TempDir(), "lazy-finder")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Updater{Version: version, OS: "linux", Arch: "amd64", Executable: exe,
		BaseURL: srv.URL, PublicKey: pub, Client: srv.Client()}
}

func TestRun(t *testing.T) {
	flip := func(path string) func(map[string][]byte) {
		return func(f map[string][]byte) {
			f[path] = bytes.Clone(f[path])
			f[path][0] ^= 1
		}
	}
	tests := []struct {
		name, version string
		tamper        func(map[string][]byte)
		want, content string
		errPart       string
	}{
		{name: "older version is replaced", version: "v0.9.0", want: "v0.10.0", content: "new"},
		{name: "same version stays", version: "v0.10.0", want: "v0.10.0", content: "old"},
		{name: "newer version stays", version: "v1.0.0", want: "v1.0.0", content: "old"},
		{name: "development build is refused", version: "", content: "old", errPart: "development build"},
		{name: "changed checksums are refused", version: "v0.9.0", tamper: flip("/latest/download/checksums.txt"), content: "old", errPart: "signature"},
		{name: "changed signature is refused", version: "v0.9.0", tamper: flip("/latest/download/checksums.txt.sig"), content: "old", errPart: "signature"},
		{name: "changed archive is refused", version: "v0.9.0", tamper: flip("/download/v0.10.0/" + archiveName), content: "old", errPart: "checksum"},
		{name: "missing archive is reported", version: "v0.9.0", tamper: func(f map[string][]byte) { delete(f, "/download/v0.10.0/"+archiveName) }, content: "old", errPart: "404"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := setup(t, tt.version, tt.tamper)
			got, err := u.Run()
			if tt.errPart == "" && err != nil {
				t.Fatal(err)
			}
			if tt.errPart != "" && (err == nil || !strings.Contains(err.Error(), tt.errPart)) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.errPart)
			}
			if tt.errPart == "" && got != tt.want {
				t.Errorf("version = %q, want %q", got, tt.want)
			}
			content, err := os.ReadFile(u.Executable)
			if err != nil {
				t.Fatal(err)
			}
			if string(content) != tt.content {
				t.Errorf("executable = %q, want %q", content, tt.content)
			}
			if entries, _ := os.ReadDir(filepath.Dir(u.Executable)); len(entries) != 1 {
				t.Errorf("temporary files are left: %v", entries)
			}
		})
	}
}

func TestRunWithoutArchiveForPlatform(t *testing.T) {
	u := setup(t, "v0.9.0", nil)
	u.OS = "plan9"
	if _, err := u.Run(); err == nil || !strings.Contains(err.Error(), "plan9/amd64") {
		t.Errorf("err = %v, want it to name the platform", err)
	}
}
