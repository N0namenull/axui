// Package microgeo loads bounded, immutable routing inputs for the Micro daemon.
package microgeo

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ordo-systems/keen-proxy/internal/model"
)

// ErrSnapshot identifies a rejected Geo input, including a missing revision.
var ErrSnapshot = errors.New("Geo snapshot rejected")

// Cap persistent uploads without evicting any applied or rollback revision.
const maxSnapshotsPerKind = 8

func snapshotDir(configPath, kind string) string { return filepath.Join(configPath+".geo", kind) }

// Stage streams an upload into a private, content-addressed file. The caller
// serializes staging per store; no routing state or YAML is changed here.
func Stage(ctx context.Context, configPath, kind string, src io.Reader) (string, error) {
	if configPath == "" || (kind != "site" && kind != "ip") {
		return "", fmt.Errorf("%w: unavailable store or unknown kind", ErrSnapshot)
	}
	dir := snapshotDir(configPath, kind)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("%w: could not create store", ErrSnapshot)
	}
	f, err := os.CreateTemp(dir, ".upload-")
	if err != nil {
		return "", fmt.Errorf("%w: could not stage upload", ErrSnapshot)
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	defer f.Close()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(src, model.MicroGeoMaxSnapshotBytes+1))
	if copyErr != nil {
		return "", fmt.Errorf("%w: %w", ErrSnapshot, copyErr)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if n == 0 || n > model.MicroGeoMaxSnapshotBytes {
		return "", fmt.Errorf("%w: expected 1 byte to 8 MiB", ErrSnapshot)
	}
	digest := fmt.Sprintf("%x", h.Sum(nil))
	final := filepath.Join(dir, digest)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("%w: could not inspect store", ErrSnapshot)
	}
	count := 0
	for _, entry := range entries {
		if entry.Name() == digest && entry.Type().IsRegular() {
			return digest, nil
		}
		if !entry.IsDir() && model.ValidMicroGeoDigest(entry.Name()) {
			count++
		}
	}
	if count >= maxSnapshotsPerKind {
		return "", fmt.Errorf("%w: store already contains %d %s revisions; remove unused revisions from the router", ErrSnapshot, count, kind)
	}
	if err := f.Sync(); err != nil {
		return "", fmt.Errorf("%w: could not sync staged upload", ErrSnapshot)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("%w: could not close staged upload", ErrSnapshot)
	}
	if err := os.Rename(f.Name(), final); err != nil {
		return "", fmt.Errorf("%w: could not publish upload", ErrSnapshot)
	}
	return digest, nil
}

// open verifies the requested revision before any parser or mmap sees it.
func open(configPath, kind, digest string) (*os.File, int64, error) {
	invalid := func() (*os.File, int64, error) {
		return nil, 0, fmt.Errorf("%w: micro_geo.%s: missing, oversized or damaged revision", ErrSnapshot, kind)
	}
	if configPath == "" || !model.ValidMicroGeoDigest(digest) {
		return invalid()
	}
	path := filepath.Join(snapshotDir(configPath, kind), digest)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > model.MicroGeoMaxSnapshotBytes {
		return invalid()
	}
	f, err := os.Open(path)
	if err != nil {
		return invalid()
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, model.MicroGeoMaxSnapshotBytes+1))
	if err != nil || n != info.Size() || fmt.Sprintf("%x", h.Sum(nil)) != digest {
		f.Close()
		return invalid()
	}
	return f, n, nil
}
