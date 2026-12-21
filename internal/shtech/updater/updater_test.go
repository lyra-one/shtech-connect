package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsNewer(t *testing.T) {
	cases := []struct {
		cur, lat string
		want     bool
		wantErr  error
	}{
		{"v0.1.9", "v0.1.10", true, nil},
		{"v0.1.9", "v0.1.9", false, nil},
		{"v0.2.0", "v0.1.10", false, nil},
		{"dev", "v0.1.10", false, ErrDevVersion},
		{"dev-abc123", "v0.1.10", false, ErrDevVersion},
	}
	for _, tc := range cases {
		got, err := IsNewer(tc.cur, tc.lat)
		if tc.wantErr != nil {
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("IsNewer(%q,%q) err=%v want %v", tc.cur, tc.lat, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("IsNewer(%q,%q) = (%v, %v), want (%v, nil)", tc.cur, tc.lat, got, err, tc.want)
		}
	}
}

func makeTarGz(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content))})
	_, _ = tw.Write(content)
	_ = tw.Close()
	_ = gw.Close()
	return buf.Bytes()
}

func makeZip(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(name)
	_, _ = w.Write(content)
	_ = zw.Close()
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestCheckLatestAndApplyTarGz(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho v0.1.10\n")
	archive := makeTarGz(t, "shtech-connect", newBin)
	sums := fmt.Sprintf("%s  shtech-connect-darwin-arm64.tar.gz\n", sha256Hex(archive))

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/lyra-one/shtech-connect/releases/latest":
			_, _ = fmt.Fprintf(w, `{"tag_name":"v0.1.10","html_url":"%s/rel","assets":[{"name":"shtech-connect-darwin-arm64.tar.gz","size":%d,"browser_download_url":"%s/dl.tar.gz"},{"name":"SHA256SUMS.txt","size":%d,"browser_download_url":"%s/sums"}]}`,
				srv.URL, len(archive), srv.URL, len(sums), srv.URL)
		case "/dl.tar.gz":
			_, _ = w.Write(archive)
		case "/sums":
			_, _ = w.Write([]byte(sums))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := &Client{APIBase: srv.URL, GOOS: "darwin", GOARCH: "arm64", AllowInsecureLocal: true}
	info, err := cli.CheckLatest(context.Background(), "v0.1.9")
	if err != nil || !info.HasUpdate || info.LatestVersion != "v0.1.10" {
		t.Fatalf("CheckLatest() = (%+v, %v)", info, err)
	}

	exePath := filepath.Join(t.TempDir(), "shtech-connect")
	if err := os.WriteFile(exePath, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cli.Apply(context.Background(), info, exePath); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	got, _ := os.ReadFile(exePath)
	if !bytes.Equal(got, newBin) {
		t.Fatalf("updated binary = %q, want %q", got, newBin)
	}
}

func TestApplyZipWindowsStyleReplaceAndChecksumMismatch(t *testing.T) {
	newBin := []byte("MZ-new-exe")
	archive := makeZip(t, "shtech-connect.exe", newBin)
	goodSums := fmt.Sprintf("%s  shtech-connect-windows-amd64.zip\n", sha256Hex(archive))
	badSums := strings.Repeat("0", 64) + "  shtech-connect-windows-amd64.zip\n"
	sums := badSums

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dl.zip":
			_, _ = w.Write(archive)
		case "/sums":
			_, _ = w.Write([]byte(sums))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := &Client{GOOS: "windows", GOARCH: "amd64", AllowInsecureLocal: true}
	exePath := filepath.Join(t.TempDir(), "shtech-connect.exe")
	if err := os.WriteFile(exePath, []byte("MZ-old-exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	info := Info{
		LatestVersion: "v0.1.10",
		AssetName:     "shtech-connect-windows-amd64.zip",
		AssetURL:      srv.URL + "/dl.zip",
		ChecksumURL:   srv.URL + "/sums",
		HasUpdate:     true,
	}
	if err := cli.Apply(context.Background(), info, exePath); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch, got %v", err)
	}
	if orig, _ := os.ReadFile(exePath); string(orig) != "MZ-old-exe" {
		t.Fatalf("old binary modified on checksum failure: %q", orig)
	}

	sums = goodSums
	if err := cli.Apply(context.Background(), info, exePath); err != nil {
		t.Fatalf("Apply() zip error = %v", err)
	}
	if got, _ := os.ReadFile(exePath); !bytes.Equal(got, newBin) {
		t.Fatalf("updated exe = %q, want %q", got, newBin)
	}
	if _, err := os.Stat(exePath + ".old"); err != nil {
		t.Fatalf("expected .old backup on windows replace: %v", err)
	}
	CleanupOld(exePath)
	if _, err := os.Stat(exePath + ".old"); !os.IsNotExist(err) {
		t.Fatalf("CleanupOld did not remove .old file: %v", err)
	}
}

func TestCheckLatestExposesHTTPErrorAndRejectsInsecureURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	cli := &Client{APIBase: srv.URL, AllowInsecureLocal: true}
	_, err := cli.CheckLatest(context.Background(), "v0.1.9")
	if err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("expected exposed HTTP 502 error, got %v", err)
	}

	strict := &Client{APIBase: srv.URL, AllowInsecureLocal: false}
	if _, err := strict.CheckLatest(context.Background(), "v0.1.9"); !errors.Is(err, ErrInsecureURL) {
		t.Fatalf("expected ErrInsecureURL, got %v", err)
	}
}

func TestCheckLatestFallsBackToWebRedirectOnRateLimit(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/lyra-one/shtech-connect/releases/latest":
			w.WriteHeader(http.StatusForbidden)
		case "/lyra-one/shtech-connect/releases/latest":
			w.Header().Set("Location", srv.URL+"/lyra-one/shtech-connect/releases/tag/v0.1.12")
			w.WriteHeader(http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := &Client{APIBase: srv.URL, WebBase: srv.URL, GOOS: "windows", GOARCH: "amd64", AllowInsecureLocal: true}
	info, err := cli.CheckLatest(context.Background(), "v0.1.9")
	if err != nil {
		t.Fatalf("expected web redirect fallback to succeed, got %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "v0.1.12" {
		t.Fatalf("unexpected info: %+v", info)
	}
	if !strings.HasSuffix(info.AssetURL, "/releases/download/v0.1.12/shtech-connect-windows-amd64.zip") {
		t.Fatalf("unexpected asset URL: %q", info.AssetURL)
	}
	if !strings.HasSuffix(info.ChecksumURL, "/releases/download/v0.1.12/SHA256SUMS.txt") {
		t.Fatalf("unexpected checksum URL: %q", info.ChecksumURL)
	}
}
