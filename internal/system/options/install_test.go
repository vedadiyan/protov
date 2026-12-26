package options

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
)

// transport answers every request without a network.
type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

func TestInstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	var archive bytes.Buffer
	if err := zip.NewWriter(&archive).Close(); err != nil {
		t.Fatal(err)
	}
	status, content := 200, archive.String()
	previous := http.DefaultClient.Transport
	defer func() { http.DefaultClient.Transport = previous }()
	http.DefaultClient.Transport = transport(func(r *http.Request) (*http.Response, error) {
		body, code := `{"assets": [{"browser_download_url": "https://example.com/options.zip"}]}`, 200
		if strings.HasSuffix(r.URL.Path, ".zip") {
			body, code = content, status
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)), Request: r}, nil
	})

	progress := make(chan int, 10)
	if err := Install(progress); err != nil {
		t.Fatal(err)
	}
	if got := <-progress; got != 100 {
		t.Errorf("progress = %d", got)
	}
	content = "text"
	if err := Install(nil); err == nil {
		t.Error("expected an error for a file that is not a zip file")
	}
	status = 404
	if err := Install(nil); err == nil {
		t.Error("expected an error if the download fails")
	}
}
