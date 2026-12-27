package installer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"

	"filippo.io/age"
	"github.com/oberthci/oberth/internal/publicerr"
)

// PortableBytes bounds authenticated plaintext, which must be inspected in
// full before any destination write. The age header and chunk tags are extra.
const PortableBytes = 64 << 20
const portableWorkFactor = 18

// SavePortable publishes one password-encrypted logical export. It has no
// installation sidecar and can never participate in directory retention.
func SavePortable(ctx context.Context, path string, password, plain []byte) (string, error) {
	if len(plain) == 0 || len(plain) > PortableBytes || len(password) == 0 {
		return "", portableReadProblem()
	}
	if err := absent(path); err != nil {
		return "", err
	}
	if err := backupParent(path); err != nil {
		return "", err
	}
	c := BackupConfig{Path: path}
	archive, err := c.stageBackup(ctx, func(file *os.File) (Archive, error) {
		result := Archive{Path: path}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		digest, err := encryptPortable(ctx, file, password, plain)
		if err != nil {
			return result, err
		}
		result.SHA256 = digest
		if _, err = file.Seek(0, io.SeekStart); err != nil {
			return result, backupFailure("backup-staging", err, path)
		}
		read, _, err := readPortable(ctx, file, password)
		defer clear(read)
		if err != nil || !bytes.Equal(plain, read) {
			return result, portableReadProblem()
		}
		return result, ctx.Err()
	})
	return archive.SHA256, err
}

// OpenPortable accepts only a complete authenticated age stream. The caller
// checks the logical format and clears the returned buffer after use.
func OpenPortable(ctx context.Context, path string, password []byte, expected string) ([]byte, string, error) {
	file, err := openBackupArchive(path)
	if err != nil {
		return nil, "", portableReadProblem()
	}
	defer file.Close()
	raw, digest, err := readPortable(ctx, file, password)
	if err == nil && expected != "" && digest != expected {
		clear(raw)
		return nil, "", publicerr.New(publicerr.InvalidInput, "Portable backup digest mismatch.", "Use the independently saved SHA-256 for this exact archive.", nil)
	}
	return raw, digest, err
}

func readPortable(ctx context.Context, file *os.File, password []byte) ([]byte, string, error) {
	stat, err := file.Stat()
	if err != nil || stat.Size() > PortableBytes+(1<<20) {
		return nil, "", portableReadProblem()
	}
	identity, err := age.NewScryptIdentity(string(password))
	if err != nil {
		return nil, "", portableReadProblem()
	}
	identity.SetMaxWorkFactor(portableWorkFactor)
	digest := sha256.New()
	source := io.TeeReader(archiveReader{ctx: ctx, in: file}, digest)
	stream, err := age.Decrypt(source, identity)
	if err != nil {
		return nil, "", portableReadProblem()
	}
	raw, err := io.ReadAll(io.LimitReader(stream, PortableBytes+1))
	if err != nil || len(raw) > PortableBytes || len(raw) == 0 || ctx.Err() != nil {
		clear(raw)
		return nil, "", errors.Join(ctx.Err(), portableReadProblem())
	}
	return raw, hex.EncodeToString(digest.Sum(nil)), nil
}

func portableReadProblem() error {
	return publicerr.New(publicerr.InvalidInput, "Cannot verify portable backup.", "Check the password and choose a complete password-encrypted portable archive.", nil)
}

func encryptPortable(ctx context.Context, file *os.File, password, plain []byte) (string, error) {
	recipient, err := age.NewScryptRecipient(string(password))
	if err != nil {
		return "", portableReadProblem()
	}
	recipient.SetWorkFactor(portableWorkFactor)
	digest := sha256.New()
	writer, err := age.Encrypt(io.MultiWriter(file, digest), recipient)
	if err != nil {
		return "", backupFailure("backup-staging", err, file.Name())
	}
	_, err = io.Copy(writer, archiveReader{ctx: ctx, in: bytes.NewReader(plain)})
	if err = errors.Join(err, writer.Close(), file.Sync()); err != nil {
		return "", backupFailure("backup-staging", err, file.Name())
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
