package report

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const (
	zipName       = "evidence.zip"
	zipSHA256Name = "evidence.zip.sha256"
)

// packageZip writes every file in outDir (except the zip and its checksum
// sidecar) into a deterministic evidence.zip and a sha256sum-compatible
// sidecar. Packaging is refused if any file still contains a credential-like
// value.
func packageZip(outDir string, generatedAt time.Time) (string, error) {
	type entry struct {
		name string
		data []byte
	}
	var entries []entry
	err := filepath.WalkDir(outDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(outDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == zipName || rel == zipSHA256Name {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if ContainsSecret(string(data)) {
			return fmt.Errorf("refusing to package %s: credential-like value detected", rel)
		}
		entries = append(entries, entry{name: rel, data: data})
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: generatedAt.UTC()}
		hdr.SetMode(0o644)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return "", err
		}
		if _, err := w.Write(e.data); err != nil {
			return "", err
		}
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	zipPath := filepath.Join(outDir, zipName)
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	sum := sha256.Sum256(buf.Bytes())
	hash := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(outDir, zipSHA256Name), []byte(hash+"  "+zipName+"\n"), 0o644); err != nil {
		return "", err
	}
	return hash, nil
}
