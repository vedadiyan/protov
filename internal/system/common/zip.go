package common

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// UnZipDump extracts the include directory of a zip file to path.
func UnZipDump(path string, r io.ReaderAt, l int64) error {
	reader, err := zip.NewReader(r, l)
	if err != nil {
		return err
	}

	for _, file := range reader.File {
		destPath := filepath.Join(path, file.Name)
		if !strings.HasPrefix(destPath, fmt.Sprintf("%s\\include", path)) {
			continue
		}
		if file.FileInfo().IsDir() {
			os.MkdirAll(destPath, file.FileInfo().Mode())
			continue
		}
		os.MkdirAll(filepath.Dir(destPath), 0755)
		rc, err := file.Open()
		if err != nil {
			return err
		}
		outFile, err := os.Create(destPath)
		if err != nil {
			return err
		}
		if _, err := io.Copy(outFile, rc); err != nil {
			return err
		}
		if err := rc.Close(); err != nil {
			return err
		}
		if err := outFile.Close(); err != nil {
			return err
		}
	}
	return nil
}
