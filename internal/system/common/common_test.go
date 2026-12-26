package common

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// transport answers every request without a network.
type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

func respond(t *testing.T, status int, body string, err error) {
	t.Helper()
	previous := http.DefaultClient.Transport
	t.Cleanup(func() { http.DefaultClient.Transport = previous })
	http.DefaultClient.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Request: r}, nil
	})
}

func TestLatestTag(t *testing.T) {
	respond(t, 200, `{"assets": [{"browser_download_url": "https://example.com/a.zip"}]}`, nil)
	out, err := LatestTag("owner", "repo")
	if err != nil || len(out.Assets) != 1 || out.Assets[0].BrowserDownloadURL != "https://example.com/a.zip" {
		t.Fatalf("got %+v, %v", out, err)
	}
	respond(t, 200, "text", nil)
	if _, err := LatestTag("owner", "repo"); err == nil {
		t.Error("expected an error for invalid JSON")
	}
	respond(t, 0, "", errors.New("no network"))
	if _, err := LatestTag("owner", "repo"); err == nil {
		t.Error("expected an error without a network")
	}
	if _, err := LatestTag("owner", "\n"); err == nil {
		t.Error("expected an error for an invalid address")
	}
}

func TestDownload(t *testing.T) {
	respond(t, 200, "content", nil)
	length, body, err := Release("https://example.com/a.zip").Download()
	if err != nil || length != 7 {
		t.Fatalf("got %d, %v", length, err)
	}
	defer body.Close()
	respond(t, 404, "", nil)
	if _, _, err := Release("https://example.com/a.zip").Download(); err == nil {
		t.Error("expected an error for status 404")
	}
	respond(t, 0, "", errors.New("no network"))
	if _, _, err := Release("https://example.com/a.zip").Download(); err == nil {
		t.Error("expected an error without a network")
	}
	if _, _, err := Release("\n").Download(); err == nil {
		t.Error("expected an error for an invalid address")
	}
}

func TestSystem(t *testing.T) {
	if GetOS() == "" || GetArch() == "" {
		t.Errorf("got %q, %q", GetOS(), GetArch())
	}
}

func TestUnZipDump(t *testing.T) {
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	for _, name := range []string{"bin/protoc", "readme.txt"} {
		file, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := UnZipDump(dir, bytes.NewReader(data.Bytes()), int64(data.Len())); err != nil {
		t.Fatal(err)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Errorf("files outside of the include directory were extracted: %v", files)
	}
	if err := UnZipDump(dir, strings.NewReader("text"), 4); err == nil {
		t.Error("expected an error for a file that is not a zip file")
	}
}
