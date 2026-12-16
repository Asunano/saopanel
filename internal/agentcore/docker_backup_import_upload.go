package agentcore

// Chunk and complete halves of the import session, plus the claim/finish pair
// the restore uses. A chunk is written at its own offset, so the browser's
// retry of one chunk cannot duplicate bytes; ordering is still enforced,
// because a gap would make the offset meaningless.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"saopanel/internal/dockerbackup"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// AppendChunk writes one ordered slice at its declared offset.
func (m *backupImportManager) AppendChunk(id string, index int,
	body io.Reader) (agentapi.UploadChunkResult, error) {
	session, unlock, err := m.lockSession(id)
	if err != nil {
		return agentapi.UploadChunkResult{}, err
	}
	defer unlock()
	if session.State != protocol.DockerBackupImportOpen {
		return agentapi.UploadChunkResult{}, errBackupImportClosed
	}
	total := chunkCount(session.Size, backupImportChunkSize)
	if index < 0 || index >= total {
		return agentapi.UploadChunkResult{}, errBackupImportIndex
	}
	offset := int64(index) * backupImportChunkSize
	if offset != session.Received {
		return agentapi.UploadChunkResult{}, errBackupImportOrder
	}
	want := int64(backupImportChunkSize)
	if index == total-1 {
		want = session.Size - offset
	}
	written, err := writeChunkAt(session.PartPath, offset, want, body)
	if err != nil {
		return agentapi.UploadChunkResult{}, err
	}
	session.Received = offset + written
	return agentapi.UploadChunkResult{
		UploadID: session.ID, Index: index, ReceivedBytes: session.Received,
		ChunksReceived: receivedChunks(session.Received, session.Size, backupImportChunkSize),
		Chunks:         total, Complete: session.Received == session.Size,
	}, nil
}

func writeChunkAt(path string, offset, want int64, body io.Reader) (int64, error) {
	file, err := os.OpenFile(path, os.O_WRONLY, 0o600)
	if err != nil {
		return 0, codedDocker(err, "打开导入暂存文件失败")
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		_ = file.Close()
		return 0, codedDocker(err, "定位导入暂存文件失败")
	}
	written, copyErr := io.Copy(file, io.LimitReader(body, want+1))
	closeErr := file.Close()
	if copyErr != nil {
		return 0, codedDocker(copyErr, "写入导入分片失败")
	}
	if closeErr != nil {
		return 0, codedDocker(closeErr, "写入导入分片失败")
	}
	if written != want {
		return 0, errors.New("chunk length does not match its index")
	}
	return written, nil
}

// Complete verifies the declared size and hash, then validates the bundle. An
// invalid archive never becomes "ready": the session records the reason and
// its bytes are removed.
func (m *backupImportManager) Complete(ctx context.Context, id,
	password string) (protocol.DockerBackupImportStatus, error) {
	session, unlock, err := m.lockSession(id)
	if err != nil {
		return protocol.DockerBackupImportStatus{}, err
	}
	defer unlock()
	if session.State != protocol.DockerBackupImportOpen {
		if session.State == protocol.DockerBackupImportReady ||
			session.State == protocol.DockerBackupImportDone {
			return backupImportStatus(session), nil
		}
		return protocol.DockerBackupImportStatus{}, errBackupImportClosed
	}
	if session.Received != session.Size {
		return protocol.DockerBackupImportStatus{}, errBackupImportShort
	}
	digest, err := hashImportFile(session.PartPath)
	if err != nil {
		return protocol.DockerBackupImportStatus{}, err
	}
	if session.SHA256 != "" && digest != session.SHA256 {
		m.failLocked(session, errBackupImportHash.Error())
		return protocol.DockerBackupImportStatus{}, errBackupImportHash
	}
	session.SHA256 = digest
	extractDir := filepath.Join(m.dir, session.ID)
	bundle, err := m.verify(ctx, session.PartPath, extractDir, password)
	if err != nil {
		// A password problem keeps the staged bytes: the reader removed its
		// extraction tree, and the browser may retry complete with the right
		// password instead of uploading the whole archive again.
		if dockerctl.CodeOf(err) == protocol.CodeDockerBackupEncrypted {
			_ = os.RemoveAll(extractDir)
			session.Error = err.Error()
			return backupImportStatus(session), err
		}
		m.failLocked(session, err.Error())
		return protocol.DockerBackupImportStatus{}, err
	}
	archive := filepath.Join(m.dir, session.ID+".tar.gz")
	if err := os.Rename(session.PartPath, archive); err != nil {
		m.failLocked(session, "归档发布失败")
		return protocol.DockerBackupImportStatus{}, codedDocker(err, "归档发布失败")
	}
	session.Archive, session.ExtractDir, session.Bundle = archive, extractDir, &bundle
	session.Manifest = &bundle.Manifest
	session.Encrypted = bundle.Encrypted
	session.State = protocol.DockerBackupImportReady
	return backupImportStatus(session), nil
}

func hashImportFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", codedDocker(err, "读取导入暂存文件失败")
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", codedDocker(err, "读取导入暂存文件失败")
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// failLocked records the failure and removes the bytes; the status stays
// readable so the page can show the reason.
func (m *backupImportManager) failLocked(session *backupImportSession, reason string) {
	removeBackupImportFiles(session)
	session.State = protocol.DockerBackupImportFailed
	session.Error = reason
}

// Claim takes a ready session for the one restore attempt.
func (m *backupImportManager) Claim(id string) (dockerbackup.Bundle, error) {
	session, unlock, err := m.lockSession(id)
	if err != nil {
		return dockerbackup.Bundle{}, dockerctl.Coded(protocol.CodeDockerBackupNotFound,
			"导入任务不存在或已过期")
	}
	defer unlock()
	if session.State != protocol.DockerBackupImportReady || session.Bundle == nil {
		if session.State == protocol.DockerBackupImportFailed {
			return dockerbackup.Bundle{}, dockerctl.Coded(protocol.CodeDockerBackupInvalid,
				"导入校验失败，不能恢复："+session.Error)
		}
		return dockerbackup.Bundle{}, dockerctl.Coded(protocol.CodeDockerConflict,
			"导入任务不在可恢复状态")
	}
	session.State = protocol.DockerBackupImportRestoring
	return *session.Bundle, nil
}

// Finish records the restore outcome on the session.
func (m *backupImportManager) Finish(id string, result protocol.DockerBackupRestoreResult,
	cause error) {
	session, unlock, err := m.lockSession(id)
	if err != nil {
		return
	}
	defer unlock()
	result.ImportID = id
	session.Result = &result
	session.Conflicts = result.Conflicts
	if cause != nil {
		session.State = protocol.DockerBackupImportFailed
		session.Error = cause.Error()
		return
	}
	session.State = protocol.DockerBackupImportDone
	session.Error = ""
}
