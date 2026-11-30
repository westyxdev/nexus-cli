package selfupdate_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/westyxdev/nexus-cli/internal/selfupdate"
)

// makeTarGz builds an in-memory tar.gz with a single entry at entryName.
func makeTarGz(t *testing.T, entryName string, entryData []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: entryName, Mode: 0755, Size: int64(len(entryData))})
	tw.Write(entryData) //nolint:errcheck
	tw.Close()          //nolint:errcheck
	gz.Close()          //nolint:errcheck
	return buf.Bytes()
}

// makeZip builds an in-memory zip with a single entry at entryName.
func makeZip(t *testing.T, entryName string, entryData []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(entryName)
	w.Write(entryData) //nolint:errcheck
	zw.Close()         //nolint:errcheck
	return buf.Bytes()
}

func serveBytes(data []byte) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(data) //nolint:errcheck
	}))
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestDownloadVerify_ChecksumMismatch(t *testing.T) {
	archive := makeTarGz(t, "westyx", []byte("fake binary"))
	srv := serveBytes(archive)
	defer srv.Close()

	wrongChecksum := "0000000000000000000000000000000000000000000000000000000000000000"
	_, err := selfupdate.DownloadVerify(context.Background(), srv.Client(), srv.URL+"/archive.tar.gz", wrongChecksum, io.Discard)
	if err == nil {
		t.Fatal("expected error for checksum mismatch, got nil")
	}
}

func TestDownloadVerify_HappyPath(t *testing.T) {
	archive := makeTarGz(t, "westyx", []byte("fake binary"))
	srv := serveBytes(archive)
	defer srv.Close()

	got, err := selfupdate.DownloadVerify(context.Background(), srv.Client(), srv.URL+"/archive.tar.gz", sha256Hex(archive), io.Discard)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !bytes.Equal(got, archive) {
		t.Error("returned bytes do not match archive data")
	}
}

func TestExtractBinary_TarGz(t *testing.T) {
	wantData := []byte("this is the westyx binary")
	archive := makeTarGz(t, "westyx", wantData)

	got, err := selfupdate.ExtractBinary(archive, "westyx-linux-amd64.tar.gz")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !bytes.Equal(got, wantData) {
		t.Errorf("ExtractBinary returned %q, want %q", got, wantData)
	}
}

func TestExtractBinary_Zip(t *testing.T) {
	wantData := []byte("this is the westyx.exe binary")
	archive := makeZip(t, "westyx.exe", wantData)

	got, err := selfupdate.ExtractBinary(archive, "westyx-windows-amd64.zip")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !bytes.Equal(got, wantData) {
		t.Errorf("ExtractBinary returned %q, want %q", got, wantData)
	}
}

func TestExtractBinary_TarGz_MissingEntry(t *testing.T) {
	archive := makeTarGz(t, "README.txt", []byte("not a binary"))

	_, err := selfupdate.ExtractBinary(archive, "westyx-linux-amd64.tar.gz")
	if err == nil {
		t.Fatal("expected error when binary entry missing from tar.gz, got nil")
	}
}

func TestExtractBinary_Zip_MissingEntry(t *testing.T) {
	archive := makeZip(t, "README.txt", []byte("not a binary"))

	_, err := selfupdate.ExtractBinary(archive, "westyx-windows-amd64.zip")
	if err == nil {
		t.Fatal("expected error when binary entry missing from zip, got nil")
	}
}
