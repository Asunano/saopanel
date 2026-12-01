package backup

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"time"
)

func writeDatabaseDumps(ctx context.Context, tw *tar.Writer, sources []DatabaseSource, dumps []DatabaseDump) error {
	if len(sources) != len(dumps) {
		return fmt.Errorf("backup: database source/manifest count mismatch")
	}
	for i := range sources {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writeDatabaseDump(ctx, tw, sources[i], dumps[i]); err != nil {
			return fmt.Errorf("write database dump %s/%s: %w",
				sources[i].ServerID, sources[i].Database, err)
		}
	}
	return nil
}

func writeDatabaseDump(ctx context.Context, tw *tar.Writer, source DatabaseSource, dump DatabaseDump) error {
	f, err := os.Open(source.SourcePath)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("source is not a regular file")
	}
	if info.Size() != dump.SizeBytes {
		return fmt.Errorf("source size %d does not match manifest %d", info.Size(), dump.SizeBytes)
	}
	modTime := dump.CreatedAt
	if modTime.IsZero() {
		modTime = time.Now().UTC()
	}
	header := &tar.Header{
		Name: dump.Entry, Mode: 0o600, Size: dump.SizeBytes,
		Typeflag: tar.TypeReg, ModTime: modTime.UTC(), Format: tar.FormatPAX,
	}
	if err := tw.WriteHeader(header); err != nil {
		return err
	}
	digest := sha256.New()
	written, err := io.Copy(io.MultiWriter(tw, digest), io.LimitReader(f, dump.SizeBytes+1))
	if err != nil {
		return err
	}
	if written != dump.SizeBytes {
		return fmt.Errorf("source changed while archiving")
	}
	if hex.EncodeToString(digest.Sum(nil)) != dump.SHA256 {
		return fmt.Errorf("source digest does not match the manifest")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}
