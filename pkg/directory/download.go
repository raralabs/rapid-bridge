package directory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Download saves the Rapid client's file in dir and returns its path (see
// Save). Only a supported kind is downloaded; others get ErrUnsupported.
// An installer has been checked against the directory only: its signature is
// for the caller to check.
func Download(ctx context.Context, client *http.Client, rc RapidClient, dir string) (string, error) {
	if rc.Kind == "" {
		rc.Kind = KindFile
	}
	if err := rc.Check(); err != nil {
		return "", err
	}
	if !rc.Supported() {
		return "", ErrUnsupported
	}
	a := rc.Download
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the server answered %s", resp.Status)
	}
	return Save(resp.Body, a, dir)
}

// Save writes what r holds into dir as f.FileName and returns its path. It
// is written under a temporary name and renamed only once its size and
// SHA-256 match f's. An existing file is never replaced: the name gets
// " (2)" and so on. f.URL is not used.
func Save(r io.Reader, f File, dir string) (string, error) {
	name := filepath.Base(f.FileName)
	if name != f.FileName || name == "." || name == ".." {
		return "", fmt.Errorf("bad file name %q", f.FileName)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".download-*.part")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, f.Size+1))
	if err != nil {
		return "", err
	}
	if n != f.Size {
		return "", fmt.Errorf("the file has %d bytes, not the %d the directory lists", n, f.Size)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, f.SHA256) {
		return "", errors.New("the file's SHA-256 doesn't match the directory's; it was not saved")
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	for i := 1; i < 100; i++ {
		path := filepath.Join(dir, numbered(name, i))
		// Link fails when the name is taken, so an existing file is never
		// replaced; rename would replace it.
		err := os.Link(tmpName, path)
		if err == nil {
			os.Remove(tmpName)
			keep = true
			return path, nil
		}
		if errors.Is(err, os.ErrExist) {
			continue
		}
		// Some drives (FAT, some network shares) have no links: rename
		// when the name is free.
		if _, serr := os.Lstat(path); !errors.Is(serr, os.ErrNotExist) {
			continue
		}
		if err := os.Rename(tmpName, path); err != nil {
			return "", err
		}
		keep = true
		return path, nil
	}
	return "", fmt.Errorf("%s already exists in %s", name, dir)
}

// FreeName is the path Save would use for fileName in dir now: the first of
// "name", "name (2)" and so on that doesn't exist.
func FreeName(dir, fileName string) string {
	for i := 1; i < 100; i++ {
		path := filepath.Join(dir, numbered(fileName, i))
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return path
		}
	}
	return filepath.Join(dir, fileName)
}

func numbered(name string, i int) string {
	if i < 2 {
		return name
	}
	ext := filepath.Ext(name)
	return fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext)
}
