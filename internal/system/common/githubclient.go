package common

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// REPO is the address of the latest release of a repository.
const REPO = "https://api.github.com/repos/%s/%s/releases/latest"

// Assets lists the files of a release.
type Assets []Asset

// Release is the address of a file of a release.
type Release string

// GithubReposResponse is the part of a release that is used here.
type GithubReposResponse struct {
	// Assets lists the files of the release.
	Assets Assets `json:"assets"`
}

// Asset is a file of a release.
type Asset struct {
	// BrowserDownloadURL is the address of the file.
	BrowserDownloadURL Release `json:"browser_download_url"`
}

// Download starts a download. It returns the size of the file and its content,
// which must be closed.
func (r Release) Download() (int64, io.ReadCloser, error) {
	req, err := http.NewRequest(http.MethodGet, string(r), http.NoBody)
	if err != nil {
		return 0, nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	if res.StatusCode/100 != 2 {
		return 0, nil, fmt.Errorf("download failed with status code %d", res.StatusCode)
	}
	return res.ContentLength, res.Body, nil
}

// LatestTag returns the latest release of a repository.
func LatestTag(owner string, repo string) (*GithubReposResponse, error) {
	ctx, cancel := context.WithTimeout(context.TODO(), time.Second*30)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(REPO, owner, repo), http.NoBody)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}

	bytes, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}

	var repoResponse GithubReposResponse
	if err := json.Unmarshal(bytes, &repoResponse); err != nil {
		return nil, err
	}

	return &repoResponse, nil
}
