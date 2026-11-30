package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"

	minio "github.com/minio/selfupdate"
	"github.com/schollz/progressbar/v3"
)

// DownloadVerify downloads the archive at url into memory, verifies its SHA256
// against checksum (hex string from the manifest), and returns the raw archive
// bytes. progress receives download progress bytes; pass io.Discard when no
// visual output is desired.
func DownloadVerify(ctx context.Context, client *http.Client, url, checksum string, progress io.Writer) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d downloading archive", resp.StatusCode)
	}

	bar := progressbar.NewOptions64(
		resp.ContentLength,
		progressbar.OptionSetWriter(progress),
		progressbar.OptionShowBytes(true),
		progressbar.OptionSetDescription("Downloading"),
		progressbar.OptionClearOnFinish(),
	)

	var buf bytes.Buffer
	if _, err := io.Copy(&buf, io.TeeReader(resp.Body, bar)); err != nil {
		return nil, fmt.Errorf("download archive: %w", err)
	}

	data := buf.Bytes()
	got := sha256.Sum256(data)
	want, err := hex.DecodeString(checksum)
	if err != nil || got != [32]byte(want) {
		return nil, fmt.Errorf("archive checksum mismatch (want %s, got %s)", checksum, hex.EncodeToString(got[:]))
	}
	return data, nil
}

// ExtractBinary extracts the westyx/westyx.exe binary from archiveData. The
// format is inferred from the file extension in downloadURL (.tar.gz → tar+gzip,
// .zip → zip).
func ExtractBinary(archiveData []byte, downloadURL string) ([]byte, error) {
	lower := strings.ToLower(downloadURL)
	switch {
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		return extractTarGz(archiveData)
	case strings.HasSuffix(lower, ".zip"):
		return extractZip(archiveData)
	default:
		return nil, fmt.Errorf("unsupported archive format: %s", filepath.Ext(downloadURL))
	}
}

func extractTarGz(data []byte) ([]byte, error) {
	gr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	defer gr.Close() //nolint:errcheck

	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("tar: %w", err)
		}
		name := filepath.Base(hdr.Name)
		if name == "westyx" || name == "westyx.exe" {
			return io.ReadAll(tr)
		}
	}
	return nil, fmt.Errorf("westyx binary not found in tar.gz archive")
}

func extractZip(data []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("zip: %w", err)
	}
	for _, f := range zr.File {
		name := filepath.Base(f.Name)
		if name == "westyx" || name == "westyx.exe" {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close() //nolint:errcheck
			return io.ReadAll(rc)
		}
	}
	return nil, fmt.Errorf("westyx binary not found in zip archive")
}

// ApplyBinary atomically replaces targetPath with newBinary. On failure the
// original binary is left unchanged (minio/selfupdate guarantees this).
func ApplyBinary(newBinary []byte, targetPath string) error {
	return minio.Apply(bytes.NewReader(newBinary), minio.Options{
		TargetPath: targetPath,
	})
}

// DetectManaged reports whether the binary at execPath was installed by a
// package manager, using the real OS and a writable check via syscall.
func DetectManaged(execPath string) bool {
	return IsManaged(execPath, runtime.GOOS, isWritable(execPath))
}
