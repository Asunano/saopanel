package dockerbackup

// The final tar.gz writer. Everything is streamed: compose files from memory
// (they are bounded), image and volume tars from staging files, binds directly
// from their source tree. The archive is written to a temp file and only then
// linked under its final name, so a failed export never publishes a half file.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path"

	"saopanel/pkg/protocol"
)

type composeFile struct {
	Name    string
	Content []byte
}

type stagedImage struct {
	Entry protocol.DockerBackupImage
	Path  string
}

type stagedVolume struct {
	Entry protocol.DockerBackupVolume
	Path  string
}

type stagedBind struct {
	Entry protocol.DockerBackupBind
	Nodes []archiveNode
}

func writeArchive(ctx context.Context, target string, manifest []byte, compose []composeFile,
	images []stagedImage, volumes []stagedVolume, binds []stagedBind) error {
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = file.Close()
			_ = os.Remove(target)
		}
	}()
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	if err := writeArchiveBody(ctx, tw, manifest, compose, images, volumes, binds); err != nil {
		return closeArchive(tw, gz, file, err)
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		_ = file.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}

func writeArchiveBody(ctx context.Context, tw *tar.Writer, manifest []byte,
	compose []composeFile, images []stagedImage, volumes []stagedVolume,
	binds []stagedBind) error {
	if err := writeTarBytes(tw, "manifest.json", manifest); err != nil {
		return err
	}
	for _, item := range compose {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writeTarBytes(tw, "compose/"+item.Name, item.Content); err != nil {
			return err
		}
	}
	for _, item := range images {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writeTarFile(tw, item.Entry.Archive, item.Path, item.Entry.Bytes); err != nil {
			return err
		}
	}
	for _, item := range volumes {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writeTarFile(tw, item.Entry.Archive, item.Path, item.Entry.Bytes); err != nil {
			return err
		}
	}
	for _, item := range binds {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writeBindNodes(tw, item.Nodes); err != nil {
			return err
		}
	}
	return nil
}

func closeArchive(tw *tar.Writer, gz *gzip.Writer, file *os.File, cause error) error {
	_ = tw.Close()
	_ = gz.Close()
	_ = file.Close()
	return cause
}

func writeTarBytes(tw *tar.Writer, name string, body []byte) error {
	safe, err := safeArchiveName(name)
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{
		Name: safe, Mode: 0o600, Size: int64(len(body)),
		Typeflag: tar.TypeReg, Format: tar.FormatPAX,
	}); err != nil {
		return err
	}
	_, err = tw.Write(body)
	return err
}

func writeTarFile(tw *tar.Writer, name, source string, size int64) error {
	safe, err := safeArchiveName(name)
	if err != nil {
		return err
	}
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{
		Name: safe, Mode: int64(info.Mode().Perm()), Size: size,
		Typeflag: tar.TypeReg, ModTime: info.ModTime(), Format: tar.FormatPAX,
	}); err != nil {
		return err
	}
	_, err = io.CopyN(tw, file, size)
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// archivePrefix is the directory part of an entry name, used to keep a generated
// name inside images/, volumes/ or binds/.
func archivePrefix(name string) string {
	dir := path.Dir(name)
	if dir == "." {
		return ""
	}
	return dir
}
