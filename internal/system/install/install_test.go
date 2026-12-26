package install

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vedadiyan/protov/internal/system/common"
)

// transport answers every request without a network.
type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

func TestInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("would change the registry")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)

	// The go command would install goimports from the network.
	tools := t.TempDir()
	if err := os.WriteFile(filepath.Join(tools, "go"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", tools)

	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	if _, err := writer.Create("readme.txt"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	name, err := combineOSandArch(common.GetOS(), common.GetArch())
	if err != nil {
		t.Skip(err)
	}
	status, assets := 200, `{"assets": [{"browser_download_url": "https://example.com/protoc-`+name+`.zip"}]}`
	previous := http.DefaultClient.Transport
	defer func() { http.DefaultClient.Transport = previous }()
	http.DefaultClient.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body, code := assets, 200
		if strings.HasSuffix(r.URL.Path, ".zip") {
			body, code = archive.String(), status
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Request: r}, nil
	})

	var progress strings.Builder
	if err := Install(func(s string) { progress.WriteString(s) }); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(progress.String(), "100%") {
		t.Errorf("progress = %q", progress.String())
	}
	if _, err := os.Stat(filepath.Join(home, "protov", filepath.Base(os.Args[0]))); err != nil {
		t.Error(err)
	}
	profile, err := os.ReadFile(filepath.Join(home, ".bashrc"))
	if err != nil || !strings.Contains(string(profile), filepath.Join(home, "protov")) {
		t.Errorf("profile = %q, %v", profile, err)
	}
	t.Setenv("PATH", filepath.Join(home, "protov"))
	if err := exportEnv(filepath.Join(home, "protov")); err != nil {
		t.Error(err)
	}

	status = 404
	if err := Install(nil); err == nil {
		t.Error("expected an error if the download fails")
	}
	assets = `{"assets": []}`
	if err := Install(nil); err == nil {
		t.Error("expected an error without a file for this system")
	}
	assets = "text"
	if err := Install(nil); err == nil {
		t.Error("expected an error for an invalid response")
	}
}

func TestSystems(t *testing.T) {
	for _, tt := range []struct {
		os   common.OS
		arch common.ARCH
		want bool
	}{
		{common.OS_WINDOWS, common.ARCH_AMD64, true}, {common.OS_WINDOWS, common.ARCH_ARM, false},
		{common.OS_DARWIN, common.ARCH_AMD64, true}, {common.OS_DARWIN, common.ARCH_ARM64, true},
		{common.OS_LINUX, common.ARCH_AMD64, true}, {common.OS_LINUX, common.ARCH_ARM64, true},
		{common.OS_OTHER, common.ARCH_OTHER, false},
	} {
		if name, err := combineOSandArch(tt.os, tt.arch); (err == nil) != tt.want || (name != "") != tt.want {
			t.Errorf("%s-%s: got %q, %v", tt.os, tt.arch, name, err)
		}
	}
	if _, err := getReleaseFor(nil, common.OS_OTHER, common.ARCH_OTHER); err == nil {
		t.Error("expected an error for an unknown system")
	}
}
