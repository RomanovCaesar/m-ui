package app

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"os"
)

// Encrypted backups: magic, 16-byte salt, 12-byte nonce, AES-256-GCM of the ZIP.
// The key is derived from the password with PBKDF2-SHA256.
const (
	encryptedBackupMagic      = "MUI-BAK1"
	encryptedBackupIterations = 600000
	backupPasswordMin         = 8
)

var (
	errBackupPasswordMissing = errors.New("备份已加密，请输入备份密码")
	errBackupPasswordWrong   = errors.New("备份密码错误，或备份文件已损坏")
)

func backupCipher(password string, salt []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(pbkdf2SHA256([]byte(password), salt, encryptedBackupIterations, 32))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func encryptBackup(data []byte, password string) ([]byte, error) {
	header := make([]byte, 16+12)
	if _, err := rand.Read(header); err != nil {
		return nil, err
	}
	aead, err := backupCipher(password, header[:16])
	if err != nil {
		return nil, err
	}
	result := append([]byte(encryptedBackupMagic), header...)
	return aead.Seal(result, header[16:], data, []byte(encryptedBackupMagic)), nil
}

func isEncryptedBackup(data []byte) bool { return bytes.HasPrefix(data, []byte(encryptedBackupMagic)) }

func decryptBackup(data []byte, password string) ([]byte, error) {
	if password == "" {
		return nil, errBackupPasswordMissing
	}
	data = data[len(encryptedBackupMagic):]
	if len(data) < 28 {
		return nil, errBackupPasswordWrong
	}
	aead, err := backupCipher(password, data[:16])
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, data[16:28], data[28:], []byte(encryptedBackupMagic))
	if err != nil {
		return nil, errBackupPasswordWrong
	}
	return plain, nil
}

// decryptBackupFile replaces an encrypted backup with the ZIP inside it.
func decryptBackupFile(path, password string) error {
	data, err := os.ReadFile(path)
	if err != nil || !isEncryptedBackup(data) {
		return err
	}
	if data, err = decryptBackup(data, password); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}
