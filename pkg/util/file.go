package util

import (
	"math/rand"
	"os"
	"path/filepath"
	"rapid-bridge/constants"
	"time"

	"github.com/oklog/ulid/v2"
)

func FileExists(path string) bool {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false
	}
	return !info.IsDir()
}

func GetRSAPrivateKeyPath(applicationSlug, newUlid string) string {
	rsaPrivateKeyPath := filepath.Join(constants.RapidBridgeData, constants.Application, applicationSlug, newUlid, constants.RSAPrivateKeyFile)
	return rsaPrivateKeyPath
}

func GetRSAPublicKeyPath(applicationSlug, newUlid string) string {
	rsaPublicKeyPath := filepath.Join(constants.RapidBridgeData, constants.Application, applicationSlug, newUlid, constants.RSAPublicKeyFile)
	return rsaPublicKeyPath
}

func GetEd25519PrivateKeyPath(applicationSlug, newUlid string) string {
	ed25519PrivateKeyPath := filepath.Join(constants.RapidBridgeData, constants.Application, applicationSlug, newUlid, constants.Ed25519PrivateKeyFile)
	return ed25519PrivateKeyPath
}

func GetEd25519PublicKeyPath(applicationSlug, newUlid string) string {
	ed25519PublicKeyPath := filepath.Join(constants.RapidBridgeData, constants.Application, applicationSlug, newUlid, constants.Ed25519PublicKeyFile)
	return ed25519PublicKeyPath
}

func GetBankRSAPublicKeyPath(bankSlug string) string {
	return filepath.Join(constants.RapidBridgeData, constants.Bank, bankSlug, constants.RSAPublicKeyFile)

}

func GetBankEd25519PublicKeyPath(bankSlug string) string {
	return filepath.Join(constants.RapidBridgeData, constants.Bank, bankSlug, constants.Ed25519PublicKeyFile)
}

func GenerateULID() ulid.ULID {
	t := time.Now()
	entropy := ulid.Monotonic(rand.New(rand.NewSource(t.UnixNano())), 0)

	return ulid.MustNew(ulid.Timestamp(t), entropy)
}

// CompareULIDs returns the oldest ULID (minimum) based on their embedded timestamp
func CompareULIDs(ulids ...ulid.ULID) ulid.ULID {
	if len(ulids) == 0 {
		return ulid.ULID{}
	}

	min := ulids[0]
	for _, u := range ulids[1:] {
		if u.Compare(min) < 0 {
			min = u
		}
	}
	return min
}

func ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

// WriteFileAtomic writes data to a temporary file next to path and renames it
// over path, so a reader (such as the running server) never sees a half
// written file.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, perm); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
