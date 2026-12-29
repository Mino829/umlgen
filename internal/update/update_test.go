package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Ship a copy of this test executable in a release so version validation and
// replacement run against a native executable on every supported platform.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println("umlgen version 1.10.0")
		return
	}
	os.Exit(m.Run())
}

func TestManagedInstallations(t *testing.T) {
	for _, tc := range []struct{ platform, path, want string }{
		{"darwin", "/opt/homebrew/Cellar/umlgen/1.0.0/bin/umlgen", "brew upgrade mino829/umlgen/umlgen"},
		{"windows", "D:/Scoop/Apps/umlgen/current/umlgen-windows-amd64.exe", "powershell.exe -NoProfile -NonInteractive -Command scoop update umlgen"},
		{"darwin", "/Users/me/.local/bin/umlgen", ""},
		{"windows", "C:/Local/Programs/umlgen/umlgen.exe", ""},
		{"windows", "C:/apps/umlgen/umlgen.exe", ""},
	} {
		if got := strings.Join(managerCommand(tc.path, tc.platform), " "); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.path, got, tc.want)
		}
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestCheckAndNoDowngrade(t *testing.T) {
	for _, tc := range []struct{ current, latest, want string }{
		{"1.9.2", "v1.10.0", "Update available"},
		{"1.10.0-rc.1", "v1.10.0", "Update available"},
		{"1.10.0+one", "v1.10.0+two", "No update"},
		{"2.0.0", "v1.10.0", "No update"},
		{"1.0.0", "v1.0.0", "No update"},
		{"1.0.0", "v1.0.1-beta", ""},
		{"1.0.0", "v2.0.0/other", ""},
	} {
		client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() != latestURL {
				t.Fatalf("unexpected download: %s", req.URL)
			}
			json := fmt.Sprintf(`{"tag_name":%q}`, tc.latest)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(json))}, nil
		})}
		var out bytes.Buffer
		target := ""
		if tc.want == "No update" {
			target = "must-not-be-touched"
		}
		err := updateRelease(client, tc.current, target, &out, io.Discard)
		if (err != nil) != (tc.want == "") || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%s -> %s: output=%q err=%v", tc.current, tc.latest, out.String(), err)
		}
	}
}

func releaseArchive(t *testing.T, member string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if strings.HasSuffix(member, ".exe") {
		w := zip.NewWriter(&buf)
		f, err := w.CreateHeader(&zip.FileHeader{Name: member, Method: zip.Store})
		must(err)
		_, err = f.Write(data)
		must(err)
		must(w.Close())
	} else {
		gz, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		must(err)
		w := tar.NewWriter(gz)
		must(w.WriteHeader(&tar.Header{Name: member, Size: int64(len(data))}))
		_, err = w.Write(data)
		must(err)
		must(w.Close())
		must(gz.Close())
	}
	return buf.Bytes()
}

func TestRejectUnexpectedArchiveMembers(t *testing.T) {
	for _, name := range []string{"umlgen-windows-amd64.exe", "umlgen-linux-amd64"} {
		for _, bad := range []string{"../" + name, "other-" + name} {
			data := releaseArchive(t, bad, []byte("wrong file"))
			var out bytes.Buffer
			if err := unpack(bytes.NewReader(data), int64(len(data)), name, &out); err == nil || out.Len() != 0 {
				t.Errorf("unexpected archive member %q extracted", bad)
			}
		}
	}
}

func TestVerifiedReplacement(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	member := "umlgen-" + runtime.GOOS + "-" + runtime.GOARCH
	archive, name := member+".tar.gz", "umlgen"
	if runtime.GOOS == "windows" {
		archive, name = member+".zip", "umlgen.exe"
		member += ".exe"
	}
	payload := releaseArchive(t, member, data)
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(payload))
	for _, tc := range []struct{ tag, digest, wantErr string }{
		{"v1.10.0", "", "SHA-256"},
		{"v1.10.0", "sha256:" + strings.Repeat("0", 64), "SHA-256"},
		{"v1.11.0", digest, "does not report version"},
		{"v1.10.0", digest, ""},
	} {
		client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
			var body io.Reader
			switch req.URL.String() {
			case latestURL:
				body = strings.NewReader(fmt.Sprintf(`{"tag_name":%q,"assets":[{"name":%q,"digest":%q}]}`, tc.tag, archive, tc.digest))
			case "https://github.com/Mino829/umlgen/releases/download/" + tc.tag + "/" + archive:
				body = bytes.NewReader(payload)
			default:
				t.Fatalf("unexpected URL: %s", req.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
		})}
		dir := t.TempDir()
		target := filepath.Join(dir, name)
		if err := os.WriteFile(target, []byte("original"), 0o755); err != nil {
			t.Fatal(err)
		}
		err := updateRelease(client, "1.9.0", target, io.Discard, io.Discard)
		if tc.wantErr == "" {
			if err != nil {
				t.Fatal(err)
			}
			output, err := exec.Command(target, "version").Output()
			if err != nil || strings.TrimSpace(string(output)) != "umlgen version 1.10.0" {
				t.Fatalf("installed version: %q, %v", output, err)
			}
		} else {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want %q, got %v", tc.wantErr, err)
			}
			if got, err := os.ReadFile(target); err != nil || string(got) != "original" {
				t.Fatalf("original executable not preserved: %v", err)
			}
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
			t.Fatalf("staging files left after update: %v, %v", entries, err)
		}
	}
}
