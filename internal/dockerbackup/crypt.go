package dockerbackup

// The optional encrypted bundle container (P12 §15.1).
//
// Layout, version 1 (all integers big-endian):
//
//	magic      19 bytes  "SAOPANEL-BACKUP-ENC"
//	version     1 byte   0x01
//	chunk size  4 bytes  4096..67108864, the plaintext size of one frame
//	salt       16 bytes  Argon2id salt
//	frames      n times: 4-byte ciphertext length | 12-byte nonce | ciphertext
//
// The key is Argon2id(password, salt, time=3, memory=64 MiB, threads=4,
// keyLen=32); each frame is AES-256-GCM over one slice of the inner gzip
// stream, with the version byte and the frame index (uint64) as additional
// authenticated data. A wrong password fails the first frame's tag; a
// reordered or dropped frame fails the index binding. Truncation at a frame
// boundary is caught by the gzip CRC of the inner stream.
//
// The magic is checked before the gzip magic, so a plain archive can never be
// mistaken for an encrypted one. Encryption is optional: a bundle without the
// header is read exactly as before.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"io"

	"golang.org/x/crypto/argon2"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// bundleMagic is the reserved first bytes of an encrypted bundle. A plain
// bundle starts with the gzip magic and can never collide with it.
var bundleMagic = []byte("SAOPANEL-BACKUP-ENC")

const (
	encVersion      = 1
	encHeaderLen    = 19 + 1 + 4 + 16
	encDefaultChunk = 4 << 20
	encMaxChunk     = 64 << 20
	encMinChunk     = 4096
	encNonceLen     = 12
	encTagLen       = 16
)

const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 4
	argonKeyLen  = 32
)

// EncryptArchive wraps plainTarGz in the version-1 container. chunkSize 0
// selects 4 MiB. It exists so the format has a tested producer; the export
// route does not offer a password yet.
func EncryptArchive(plainTarGz io.Reader, dst io.Writer, password string,
	chunkSize int) error {
	password = trimPassword(password)
	if password == "" {
		return invalid("加密归档需要非空密码")
	}
	if chunkSize == 0 {
		chunkSize = encDefaultChunk
	}
	if chunkSize < encMinChunk || chunkSize > encMaxChunk {
		return invalid("加密分块大小无效")
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return coded(err, "生成加密盐失败")
	}
	header := make([]byte, 0, encHeaderLen)
	header = append(header, bundleMagic...)
	header = append(header, encVersion)
	header = binary.BigEndian.AppendUint32(header, uint32(chunkSize))
	header = append(header, salt...)
	if _, err := dst.Write(header); err != nil {
		return coded(err, "写入加密归档头失败")
	}
	aead, err := newBundleAEAD(password, salt)
	if err != nil {
		return err
	}
	return sealChunks(plainTarGz, dst, aead, chunkSize)
}

func sealChunks(src io.Reader, dst io.Writer, aead cipher.AEAD, chunkSize int) error {
	plain := make([]byte, chunkSize)
	nonce := make([]byte, encNonceLen)
	for index := uint64(0); ; index++ {
		n, err := io.ReadFull(src, plain)
		if err == io.EOF {
			return nil
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			return coded(err, "读取待加密数据失败")
		}
		if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
			return coded(err, "生成加密随机数失败")
		}
		sealed := aead.Seal(nil, nonce, plain[:n], frameAAD(index))
		frame := make([]byte, 0, 4+encNonceLen+len(sealed))
		frame = binary.BigEndian.AppendUint32(frame, uint32(encNonceLen+len(sealed)))
		frame = append(frame, nonce...)
		frame = append(frame, sealed...)
		if _, err := dst.Write(frame); err != nil {
			return coded(err, "写入加密归档失败")
		}
		if err == io.ErrUnexpectedEOF {
			return nil
		}
	}
}

// openEncryptedStream validates the header and wraps src in a decrypting
// reader. A missing password is a distinct failure from a wrong one.
func openEncryptedStream(src io.Reader, password string) (io.Reader, error) {
	password = trimPassword(password)
	if password == "" {
		return nil, dockerctl.Coded(protocol.CodeDockerBackupEncrypted,
			"备份归档已加密，需要密码")
	}
	header := make([]byte, encHeaderLen)
	if _, err := io.ReadFull(src, header); err != nil {
		return nil, invalid("加密归档头不完整")
	}
	if string(header[:len(bundleMagic)]) != string(bundleMagic) {
		return nil, invalid("加密归档头无效")
	}
	rest := header[len(bundleMagic):]
	if rest[0] != encVersion {
		return nil, invalid("不支持的加密归档版本")
	}
	chunkSize := int(binary.BigEndian.Uint32(rest[1:5]))
	if chunkSize < encMinChunk || chunkSize > encMaxChunk {
		return nil, invalid("加密归档的分块大小无效")
	}
	aead, err := newBundleAEAD(password, rest[5:21])
	if err != nil {
		return nil, err
	}
	reader := &decryptReader{src: src, aead: aead, chunkSize: chunkSize}
	// The first frame is decrypted here: it proves the password and rejects a
	// header-only archive instead of yielding an empty stream.
	if err := reader.nextFrame(); err != nil {
		return nil, err
	}
	if reader.done {
		return nil, invalid("加密归档没有数据帧")
	}
	return reader, nil
}

func newBundleAEAD(password string, salt []byte) (cipher.AEAD, error) {
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, coded(err, "初始化加密算法失败")
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, coded(err, "初始化加密算法失败")
	}
	return aead, nil
}

func frameAAD(index uint64) []byte {
	out := make([]byte, 9)
	out[0] = encVersion
	binary.BigEndian.PutUint64(out[1:], index)
	return out
}

// decryptReader yields the plaintext stream frame by frame.
type decryptReader struct {
	src       io.Reader
	aead      cipher.AEAD
	chunkSize int

	plain []byte
	pos   int
	index uint64
	done  bool
}

func (d *decryptReader) Read(p []byte) (int, error) {
	for d.pos >= len(d.plain) {
		if d.done {
			return 0, io.EOF
		}
		if err := d.nextFrame(); err != nil {
			return 0, err
		}
	}
	n := copy(p, d.plain[d.pos:])
	d.pos += n
	return n, nil
}

func (d *decryptReader) nextFrame() error {
	var length [4]byte
	if _, err := io.ReadFull(d.src, length[:]); err != nil {
		if err == io.EOF {
			d.done = true
			return nil
		}
		return invalid("加密归档在帧边界处被截断")
	}
	size := int(binary.BigEndian.Uint32(length[:]))
	if size < encNonceLen+encTagLen || size > d.chunkSize+encNonceLen+encTagLen {
		return invalid("加密归档帧长度无效")
	}
	frame := make([]byte, size)
	if _, err := io.ReadFull(d.src, frame); err != nil {
		return invalid("加密归档在帧内被截断")
	}
	nonce := frame[:encNonceLen]
	plain, err := d.aead.Open(nil, nonce, frame[encNonceLen:], frameAAD(d.index))
	if err != nil {
		return dockerctl.Coded(protocol.CodeDockerBackupEncrypted,
			"密码错误或加密归档已损坏")
	}
	d.plain, d.pos = plain, 0
	d.index++
	return nil
}

func trimPassword(password string) string {
	return string([]rune(password))
}
