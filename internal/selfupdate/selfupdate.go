// Package selfupdate replaces the running executable with the latest release.
package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	releasesURL = "https://github.com/mosidas/lazy-finder/releases"
	// publicKey verifies checksums.txt. The private key exists only in the release workflow.
	publicKey = "fE7qdng31zfv75IC2Bcfy8/oIsS0inoaqtegkIkjIQg="
	// maxDownload bounds a response; a release archive is about 2 MB.
	maxDownload = 100 << 20
)

// Updater holds what an update depends on, so that tests can replace it.
type Updater struct {
	Version    string // running version (vX.Y.Z); empty for a development build
	OS, Arch   string
	Executable string // file to replace
	BaseURL    string
	PublicKey  ed25519.PublicKey
	Client     *http.Client
}

// New returns an Updater for the running executable.
func New(version, goos, goarch string) (*Updater, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	// Replace the file itself, not a symlink that points to it.
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil {
		return nil, err
	}
	return &Updater{Version: version, OS: goos, Arch: goarch, Executable: exe,
		BaseURL: releasesURL, PublicKey: key, Client: http.DefaultClient}, nil
}

// Run installs the latest release and returns its version. It returns the
// running version when that is already the latest. On any error the executable
// is left as it was.
func (u *Updater) Run() (string, error) {
	if u.Version == "" {
		return "", errors.New("this is a development build; install a release to use --update")
	}
	// checksums.txt is signed and its file names carry the version, so it also
	// tells which version is the latest.
	sums, err := u.get("/latest/download/checksums.txt")
	if err != nil {
		return "", err
	}
	sig, err := u.get("/latest/download/checksums.txt.sig")
	if err != nil {
		return "", err
	}
	if !ed25519.Verify(u.PublicKey, sums, sig) {
		return "", errors.New("the signature of checksums.txt is not valid")
	}
	name, latest, want, err := find(string(sums), u.OS, u.Arch)
	if err != nil {
		return "", err
	}
	newer, err := isNewer(latest, u.Version)
	if err != nil {
		return "", err
	}
	if !newer {
		return u.Version, nil
	}
	archive, err := u.get("/download/" + latest + "/" + name)
	if err != nil {
		return "", err
	}
	if got := sha256.Sum256(archive); hex.EncodeToString(got[:]) != want {
		return "", fmt.Errorf("the checksum of %s does not match", name)
	}
	binary, err := extract(archive)
	if err != nil {
		return "", err
	}
	return latest, replace(u.Executable, binary)
}

func (u *Updater) get(path string) ([]byte, error) {
	resp, err := u.Client.Get(u.BaseURL + path)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", u.BaseURL+path, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxDownload {
		return nil, fmt.Errorf("GET %s: larger than %d bytes", u.BaseURL+path, maxDownload)
	}
	return body, nil
}

// find returns the archive for the platform from the output of sha256sum.
func find(sums, goos, goarch string) (name, version, sum string, err error) {
	re := regexp.MustCompile(`(?m)^([0-9a-f]{64})  (lazy-finder-(v\d+\.\d+\.\d+)-` +
		regexp.QuoteMeta(goos+"-"+goarch) + `\.tar\.gz)$`)
	m := re.FindStringSubmatch(sums)
	if m == nil {
		return "", "", "", fmt.Errorf("the latest release has no archive for %s/%s", goos, goarch)
	}
	return m[2], m[3], m[1], nil
}

func isNewer(latest, current string) (bool, error) {
	a, err := parse(latest)
	if err != nil {
		return false, err
	}
	b, err := parse(current)
	if err != nil {
		return false, err
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i], nil
		}
	}
	return false, nil
}

func parse(version string) (v [3]int, err error) {
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) != len(v) {
		return v, fmt.Errorf("version %q is not in the form vX.Y.Z", version)
	}
	for i, p := range parts {
		if v[i], err = strconv.Atoi(p); err != nil {
			return v, fmt.Errorf("version %q is not in the form vX.Y.Z", version)
		}
	}
	return v, nil
}

func extract(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	for r := tar.NewReader(gz); ; {
		h, err := r.Next()
		if err == io.EOF {
			return nil, errors.New("the archive has no lazy-finder")
		}
		if err != nil {
			return nil, err
		}
		if h.Name == "lazy-finder" && h.Typeflag == tar.TypeReg {
			return io.ReadAll(r)
		}
	}
}

// replace writes next to path and renames, so path is always a whole executable.
func replace(path string, binary []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".lazy-finder-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(binary)
	if err = errors.Join(err, f.Chmod(0o755), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
