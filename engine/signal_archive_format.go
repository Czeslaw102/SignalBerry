package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go.mau.fi/mautrix-signal/pkg/libsignalgo"
	"go.mau.fi/mautrix-signal/pkg/signalmeow/protobuf/backuppb"
	"google.golang.org/protobuf/encoding/protodelim"
	"google.golang.org/protobuf/encoding/protowire"
)

const signalArchiveDirectory = "SignalBackups"
const signalSnapshotPrefix = "signal-backup-"

type signalArchiveKeys struct {
	id     libsignalgo.BackupID
	cipher [32]byte
	mac    [32]byte
}

func signalRecoveryKey(text string) libsignalgo.AccountEntropyPool {
	key := strings.Join(strings.Fields(strings.ToLower(text)), "")
	if len(key) != 64 || strings.Trim(key, "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
		return ""
	}
	return libsignalgo.AccountEntropyPool(key)
}

func signalKeys(key libsignalgo.AccountEntropyPool, owner libsignalgo.ServiceID) (signalArchiveKeys, *libsignalgo.BackupKey, error) {
	var out signalArchiveKeys
	raw, err := key.DeriveBackupKey()
	if err != nil {
		return out, nil, errBackupInvalid
	}
	defer clear(raw)
	backup := libsignalgo.BytesToBackupKey(raw)
	if backup == nil {
		return out, nil, errBackupInvalid
	}
	id, err := backup.DeriveBackupID(owner)
	if err != nil {
		return out, nil, err
	}
	messageKey, err := libsignalgo.MessageBackupKeyFromBackupKeyAndID(backup, id)
	if err != nil {
		return out, nil, err
	}
	defer messageKey.Destroy()
	out.id = *id
	out.cipher, err = messageKey.GetAESKey()
	if err == nil {
		out.mac, err = messageKey.GetHMACKey()
	}
	return out, backup, err
}

func validateSignalExport(ctx context.Context, path string, recovery libsignalgo.AccountEntropyPool, owner libsignalgo.ServiceID) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	key, err := libsignalgo.MessageBackupKeyFromAccountEntropyPool(recovery, owner)
	if err != nil {
		return err
	}
	defer key.Destroy()
	if err = key.ValidateLocalBackupFile(path, info.Size()); err != nil {
		return err
	}
	return ctx.Err()
}

// LocalBackup.proto. Verify that the decrypted backup ID belongs to the
// linked account before accepting the authenticated snapshot.
func signalMetadataID(data []byte, key *libsignalgo.BackupKey) ([]byte, error) {
	var metadataVersion uint64
	var enc, iv, id []byte
	for len(data) > 0 {
		number, kind, consumed := protowire.ConsumeTag(data)
		if consumed < 0 {
			return nil, errBackupInvalid
		}
		data = data[consumed:]
		switch {
		case number == 1 && kind == protowire.VarintType:
			metadataVersion, consumed = protowire.ConsumeVarint(data)
		case number == 2 && kind == protowire.BytesType:
			enc, consumed = protowire.ConsumeBytes(data)
		default:
			consumed = protowire.ConsumeFieldValue(number, kind, data)
		}
		if consumed < 0 {
			return nil, errBackupInvalid
		}
		data = data[consumed:]
	}
	if metadataVersion != 1 {
		return nil, errBackupInvalid
	}
	for len(enc) > 0 {
		number, kind, consumed := protowire.ConsumeTag(enc)
		if consumed < 0 {
			return nil, errBackupInvalid
		}
		enc = enc[consumed:]
		switch {
		case number == 1 && kind == protowire.BytesType:
			iv, consumed = protowire.ConsumeBytes(enc)
		case number == 2 && kind == protowire.BytesType:
			id, consumed = protowire.ConsumeBytes(enc)
		default:
			consumed = protowire.ConsumeFieldValue(number, kind, enc)
		}
		if consumed < 0 {
			return nil, errBackupInvalid
		}
		enc = enc[consumed:]
	}
	if len(iv) != 12 || len(id) != 16 {
		return nil, errBackupInvalid
	}
	return signalMetadataCTR(key, iv, id)
}

func signalMetadataCTR(key *libsignalgo.BackupKey, iv, input []byte) ([]byte, error) {
	metaKey, err := key.DeriveLocalBackupMetadataKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(metaKey[:])
	if err != nil {
		return nil, err
	}
	var counter [16]byte
	copy(counter[:], iv)
	out := make([]byte, len(input))
	cipher.NewCTR(block, counter[:]).XORKeyStream(out, input)
	return out, nil
}

func makeSignalMetadata(key *libsignalgo.BackupKey, id libsignalgo.BackupID) ([]byte, error) {
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	ciphertext, err := signalMetadataCTR(key, iv, id[:])
	if err != nil {
		return nil, err
	}
	bytesField := func(dst []byte, number protowire.Number, value []byte) []byte {
		return protowire.AppendBytes(protowire.AppendTag(dst, number, protowire.BytesType), value)
	}
	version := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 1)
	return bytesField(version, 2, bytesField(bytesField(nil, 1, iv), 2, ciphertext)), nil
}

// Stream the official IV, AES-CBC ciphertext and HMAC envelope. The caller
// supplies the number of zero-padding bytes inside the encrypted envelope.
func sealSignalArchive(ctx context.Context, dst io.Writer, src io.Reader, size, zeros int64, aesKey, macKey []byte) error {
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return err
	}
	iv := make([]byte, aes.BlockSize)
	if _, err = rand.Read(iv); err != nil {
		return err
	}
	encrypt := cipher.NewCBCEncrypter(block, iv)
	mac := hmac.New(sha256.New, macKey)
	sink := io.MultiWriter(dst, mac)
	if _, err = sink.Write(iv); err != nil {
		return err
	}
	padding := aes.BlockSize - (size+zeros)%aes.BlockSize
	input := io.MultiReader(io.LimitReader(src, size), io.LimitReader(attachmentZeros{}, zeros),
		bytes.NewReader(bytes.Repeat([]byte{byte(padding)}, int(padding))))
	buf := make([]byte, 64<<10)
	for remaining := size + zeros + padding; remaining > 0; {
		p := buf[:min(remaining, int64(len(buf)))]
		if _, err = io.ReadFull(backupReader{ctx, input}, p); err != nil {
			return err
		}
		encrypt.CryptBlocks(p, p)
		if _, err = sink.Write(p); err != nil {
			return err
		}
		remaining -= int64(len(p))
	}
	_, err = dst.Write(mac.Sum(nil))
	return err
}

// Writes to a private staging file. Callers only parse or publish the file
// after this returns successfully and authenticates the bytes just consumed.
func openSignalEnvelope(ctx context.Context, dst io.Writer, src importSourceFile, limit int64, aesKey, macKey []byte) error {
	info, err := src.Stat()
	if err != nil {
		return err
	}
	total := info.Size()
	body := total - aes.BlockSize - sha256.Size
	if !info.Mode().IsRegular() || total > limit || body < aes.BlockSize || body%aes.BlockSize != 0 {
		return errBackupInvalid
	}
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return err
	}
	mac := hmac.New(sha256.New, macKey)
	input := io.TeeReader(io.LimitReader(backupReader{ctx, src}, total-sha256.Size), mac)
	var iv [aes.BlockSize]byte
	if _, err = io.ReadFull(input, iv[:]); err != nil {
		return err
	}
	decrypt := cipher.NewCBCDecrypter(block, iv[:])
	buf := make([]byte, 64<<10)
	for body > 0 {
		p := buf[:min(body, int64(len(buf)))]
		if _, err = io.ReadFull(input, p); err != nil {
			return err
		}
		decrypt.CryptBlocks(p, p)
		body -= int64(len(p))
		if body == 0 {
			padding := int(p[len(p)-1])
			var expected [sha256.Size]byte
			if _, err = io.ReadFull(src, expected[:]); err != nil {
				return err
			}
			if !hmac.Equal(expected[:], mac.Sum(nil)) || padding < 1 || padding > aes.BlockSize {
				return errBackupInvalid
			}
			for _, b := range p[len(p)-padding:] {
				if int(b) != padding {
					return errBackupInvalid
				}
			}
			p = p[:len(p)-padding]
		}
		if _, err = dst.Write(p); err != nil {
			return err
		}
	}
	return nil
}

func readSignalFrames(r io.Reader, apply func(*backuppb.Frame) error) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return errBackupInvalid
	}
	defer gz.Close()
	gz.Multistream(false)
	reader := bufio.NewReader(gz)
	options := protodelim.UnmarshalOptions{MaxSize: maxBackupRecord}
	var info backuppb.BackupInfo
	if err = options.UnmarshalFrom(reader, &info); err != nil || info.Version != 1 {
		return errBackupInvalid
	}
	for {
		frame := &backuppb.Frame{}
		err = options.UnmarshalFrom(reader, frame)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.Join(errBackupInvalid, err)
		}
		if err = apply(frame); err != nil {
			return err
		}
	}
}

func signalLocalMediaName(hash, key []byte) string {
	h := sha256.New()
	_, _ = h.Write(hash)
	_, _ = h.Write(key)
	return hex.EncodeToString(h.Sum(nil))
}

func signalLocalMediaPath(name string) string {
	return filepath.Join("files", name[:2], name)
}
