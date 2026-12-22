package main

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/crypto/scrypt"
)

const (
	backupMagicV1   = "SBBAK\x01"
	backupMagic     = "SBBAK\x02"
	backupChunkSize = 64 << 10
	backupKDFRounds = 600_000
)

var errBackupInvalid = errors.New("Nieprawidłowe hasło albo uszkodzona kopia SignalBerry.")

// Each archive has a fresh salt and key. The chunk number is the nonce, and
// the encoded length is authenticated. A final empty chunk detects truncation.
type backupCipher struct {
	aead cipher.AEAD
	next uint64
}

func newBackupCipher(version, password string, salt []byte) (backupCipher, error) {
	var key []byte
	var err error
	switch version {
	case backupMagic:
		key, err = pbkdf2.Key(sha256.New, password, salt, backupKDFRounds, 32)
	case backupMagicV1:
		key, err = scrypt.Key([]byte(password), salt, 1<<15, 8, 1, 32)
	default:
		return backupCipher{}, errBackupInvalid
	}
	if err != nil {
		return backupCipher{}, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return backupCipher{}, err
	}
	aead, err := cipher.NewGCM(block)
	return backupCipher{aead: aead}, err
}

func (c *backupCipher) nonce() [12]byte {
	var nonce [12]byte
	binary.BigEndian.PutUint64(nonce[4:], c.next)
	c.next++
	return nonce
}

type backupChunkWriter struct {
	backupCipher
	dst io.Writer
}

func newBackupWriter(dst io.Writer, password string) (*bufio.Writer, *backupChunkWriter, error) {
	header := make([]byte, len(backupMagic)+16)
	copy(header, backupMagic)
	if _, err := rand.Read(header[len(backupMagic):]); err != nil {
		return nil, nil, err
	}
	key, err := newBackupCipher(backupMagic, password, header[len(backupMagic):])
	if err != nil {
		return nil, nil, err
	}
	if _, err = dst.Write(header); err != nil {
		return nil, nil, err
	}
	chunks := &backupChunkWriter{backupCipher: key, dst: dst}
	return bufio.NewWriterSize(chunks, backupChunkSize), chunks, nil
}

func (w *backupChunkWriter) Write(data []byte) (int, error) {
	written := 0
	for len(data) > 0 {
		n := min(len(data), backupChunkSize)
		if err := w.chunk(data[:n]); err != nil {
			return written, err
		}
		data = data[n:]
		written += n
	}
	return written, nil
}

func (w *backupChunkWriter) chunk(data []byte) error {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(data)))
	nonce := w.nonce()
	if _, err := w.dst.Write(length[:]); err != nil {
		return err
	}
	_, err := w.dst.Write(w.aead.Seal(nil, nonce[:], data, length[:]))
	return err
}

type backupChunkReader struct {
	backupCipher
	src io.Reader
	buf []byte
	end bool
}

func newBackupReader(src io.Reader, password string) (*backupChunkReader, error) {
	header := make([]byte, len(backupMagic)+16)
	if _, err := io.ReadFull(src, header); err != nil {
		return nil, errBackupInvalid
	}
	key, err := newBackupCipher(string(header[:len(backupMagic)]), password, header[len(backupMagic):])
	if err != nil {
		return nil, err
	}
	return &backupChunkReader{backupCipher: key, src: src}, nil
}

func (r *backupChunkReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.end {
		return 0, io.EOF
	}
	if len(r.buf) == 0 {
		var length [4]byte
		if _, err := io.ReadFull(r.src, length[:]); err != nil {
			return 0, errBackupInvalid
		}
		size := binary.BigEndian.Uint32(length[:])
		if size > backupChunkSize {
			return 0, errBackupInvalid
		}
		chunk := make([]byte, int(size)+r.aead.Overhead())
		if _, err := io.ReadFull(r.src, chunk); err != nil {
			return 0, errBackupInvalid
		}
		nonce := r.nonce()
		plain, err := r.aead.Open(chunk[:0], nonce[:], chunk, length[:])
		if err != nil {
			return 0, errBackupInvalid
		}
		if size == 0 {
			var extra [1]byte
			if _, err := io.ReadFull(r.src, extra[:]); err != io.EOF {
				return 0, errBackupInvalid
			}
			r.end = true
			return 0, io.EOF
		}
		r.buf = plain
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}
