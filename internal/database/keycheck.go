package database

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"mahiru/internal/model"
)

const keyCheckKey = "secret.key_check"

// ErrWrongKey: the panel was started with a key that cannot read the
// database's secrets.
var ErrWrongKey = errors.New("the secret key does not match the one this database's secrets were encrypted with; " +
	"restore the original secret.key in the data directory (or MAHIRU_SECRET_KEY). " +
	"A new key cannot read the stored passwords, private keys and certificates, so the panel will not start with it")

// KeyCheck makes sure the database is opened with the key its secrets were
// encrypted with, so a lost secret.key that was recreated (or a wrong
// MAHIRU_SECRET_KEY) stops the panel at once instead of breaking every
// configuration that needs a secret. The database keeps a fingerprint of the
// key (a hash, not the key). A database without one is checked by reading a
// stored secret, then gets the fingerprint.
func KeyCheck(db *gorm.DB, key []byte) error {
	h := sha256.Sum256(append([]byte("mahiru key check\x00"), key...))
	fp := hex.EncodeToString(h[:8])
	var cur model.SystemSetting
	err := db.Where("key = ?", keyCheckKey).Take(&cur).Error
	switch {
	case err == nil:
		if s, _ := cur.Value.V.(string); s != fp {
			return ErrWrongKey
		}
		return nil
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return err
	}
	if err := readsSecrets(db); err != nil {
		return err
	}
	return db.Create(&model.SystemSetting{Key: keyCheckKey, Value: model.J[any](fp), UpdatedAt: time.Now().UTC()}).Error
}

// readsSecrets decrypts one stored secret of each kind that has one.
func readsSecrets(db *gorm.DB) error {
	var ib model.Inbound
	if err := db.Select("id", "reality_private_key").Where("reality_private_key IS NOT NULL AND reality_private_key <> ''").Take(&ib).Error; err != nil &&
		!errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("%w (%v)", ErrWrongKey, err)
	}
	var crt model.Certificate
	if err := db.Select("id", "key_pem").Where("key_pem IS NOT NULL AND key_pem <> ''").Take(&crt).Error; err != nil &&
		!errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("%w (%v)", ErrWrongKey, err)
	}
	return nil
}
