package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"elka-desktop/backend/internal/apperror"
	"elka-desktop/backend/internal/crypto"
	"elka-desktop/backend/internal/dbgen"
	"elka-desktop/backend/internal/vault"
	"encoding/base64"
	"errors"
	"runtime/debug"
	"strings"

	"github.com/google/uuid"
)

type AuthService struct {
	q     *dbgen.Queries
	vault *vault.Vault
}

type UserInfo struct {
	Username string `json:"username"`
}

const (
	saltLength = 16
	keyLength  = 32
	// plainMasterKeyPrefix marks a vault whose password is disabled. The master key is stored
	// unencrypted in that case because there is no password to derive a wrapping key from.
	plainMasterKeyPrefix = "plain:"
)

func NewAuthService(
	q *dbgen.Queries,
	vault *vault.Vault) *AuthService {
	return &AuthService{
		q:     q,
		vault: vault,
	}
}

// generateSalt returns a new random 16-byte salt, base64 encoded
func generateSalt() (string, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(salt), nil
}

func userHasPassword(user dbgen.User) bool {
	return strings.TrimSpace(user.KeySalt) != ""
}

func encodePlainMasterKey(masterKey []byte) string {
	return plainMasterKeyPrefix + base64.StdEncoding.EncodeToString(masterKey)
}

func decodePlainMasterKey(value string) ([]byte, error) {
	if !strings.HasPrefix(value, plainMasterKeyPrefix) {
		return nil, apperror.DecryptionFailed(errors.New("stored master key is not passwordless"))
	}
	masterKey, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, plainMasterKeyPrefix))
	if err != nil || len(masterKey) != keyLength {
		return nil, apperror.DecryptionFailed(errors.New("passwordless master key is corrupted"))
	}
	return masterKey, nil
}

func decryptMasterKey(user dbgen.User, password string) ([]byte, error) {
	if !userHasPassword(user) {
		return decodePlainMasterKey(user.EncryptedMasterKey)
	}
	kek, err := crypto.DeriveKEK(password, user.KeySalt)
	if err != nil {
		return nil, err
	}
	return crypto.UnpackAndDecrypt(user.EncryptedMasterKey, kek)
}

func passwordCredentials(masterKey []byte, password string) (keySalt, authSalt, encryptedMasterKey string, loginKey []byte, err error) {
	if keySalt, err = generateSalt(); err != nil {
		return "", "", "", nil, err
	}
	if authSalt, err = generateSalt(); err != nil {
		return "", "", "", nil, err
	}
	kek, err := crypto.DeriveKEK(password, keySalt)
	if err != nil {
		return "", "", "", nil, err
	}
	if loginKey, err = crypto.DeriveLoginKey(password, authSalt); err != nil {
		return "", "", "", nil, err
	}
	if encryptedMasterKey, err = crypto.EncryptAndPack(masterKey, kek); err != nil {
		return "", "", "", nil, err
	}
	return keySalt, authSalt, encryptedMasterKey, loginKey, nil
}

func (s *AuthService) HasPassword(ctx context.Context) (bool, error) {
	user, err := s.q.GetUser(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return userHasPassword(user), nil
}

func (s *AuthService) ChangePassword(ctx context.Context, currentPassword, newPassword string) error {
	if newPassword == "" {
		return apperror.Validation("new password is required")
	}
	user, err := s.q.GetUser(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return apperror.NotFound("User not found", err)
		}
		return err
	}
	if !userHasPassword(user) {
		return apperror.Validation("password is not set")
	}
	masterKey, err := decryptMasterKey(user, currentPassword)
	if err != nil {
		return err
	}
	keySalt, authSalt, encryptedMasterKey, loginKey, err := passwordCredentials(masterKey, newPassword)
	if err != nil {
		return err
	}
	if err = s.q.UpdateUserAuth(ctx, dbgen.UpdateUserAuthParams{
		ID:                 user.ID,
		KeySalt:            keySalt,
		AuthSalt:           sql.NullString{String: authSalt, Valid: true},
		EncryptedMasterKey: encryptedMasterKey,
	}); err != nil {
		return err
	}
	s.vault.Unlock(masterKey, loginKey)
	return nil
}

func (s *AuthService) SetPassword(ctx context.Context, password string) error {
	if password == "" {
		return apperror.Validation("password is required")
	}
	user, err := s.q.GetUser(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return apperror.NotFound("User not found", err)
		}
		return err
	}
	if userHasPassword(user) {
		return apperror.Validation("password is already set")
	}
	masterKey, err := s.vault.GetMasterKey()
	if err != nil {
		return err
	}
	keySalt, authSalt, encryptedMasterKey, loginKey, err := passwordCredentials(masterKey, password)
	if err != nil {
		return err
	}
	if err = s.q.UpdateUserAuth(ctx, dbgen.UpdateUserAuthParams{
		ID:                 user.ID,
		KeySalt:            keySalt,
		AuthSalt:           sql.NullString{String: authSalt, Valid: true},
		EncryptedMasterKey: encryptedMasterKey,
	}); err != nil {
		return err
	}
	s.vault.Unlock(append([]byte(nil), masterKey...), loginKey)
	return nil
}

func (s *AuthService) DisablePassword(ctx context.Context, currentPassword string) error {
	user, err := s.q.GetUser(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return apperror.NotFound("User not found", err)
		}
		return err
	}
	if !userHasPassword(user) {
		return apperror.Validation("password is not set")
	}
	masterKey, err := decryptMasterKey(user, currentPassword)
	if err != nil {
		return err
	}
	if err = s.q.UpdateUserAuth(ctx, dbgen.UpdateUserAuthParams{
		ID:                 user.ID,
		KeySalt:            "",
		AuthSalt:           sql.NullString{Valid: false},
		EncryptedMasterKey: encodePlainMasterKey(masterKey),
	}); err != nil {
		return err
	}
	s.vault.Unlock(masterKey, make([]byte, keyLength))
	return nil
}

func (s *AuthService) HasUser(ctx context.Context) (bool, error) {
	count, err := s.q.HasUser(ctx)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *AuthService) RegisterLocal(ctx context.Context, username, password string) error {
	masterKey := make([]byte, keyLength)
	if _, err := rand.Read(masterKey); err != nil {
		return err
	}

	keySalt, err := generateSalt()
	if err != nil {
		return err
	}

	authSalt, err := generateSalt()
	if err != nil {
		return err
	}

	kek, err := crypto.DeriveKEK(password, keySalt)
	if err != nil {
		return err
	}

	loginKey, err := crypto.DeriveLoginKey(password, authSalt)
	if err != nil {
		return err
	}

	encryptedMasterKey, err := crypto.EncryptAndPack(masterKey, kek)
	if err != nil {
		return err
	}

	err = s.q.CreateUser(ctx, dbgen.CreateUserParams{
		ID:                 uuid.New().String(),
		Username:           username,
		KeySalt:            keySalt,
		AuthSalt:           sql.NullString{String: authSalt, Valid: true},
		EncryptedMasterKey: encryptedMasterKey,
		ServerUrl:          sql.NullString{Valid: false},
		LastSyncTime:       sql.NullString{Valid: false},
	})
	if err != nil {
		return err
	}

	s.vault.Unlock(masterKey, loginKey)
	return nil
}

// Login - "unlock vault"
func (s *AuthService) Login(ctx context.Context, password string) error {
	dbUser, err := s.q.GetUser(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return apperror.NotFound("User not found", err)
		}
		return err
	}

	if !userHasPassword(dbUser) {
		masterKey, err := decodePlainMasterKey(dbUser.EncryptedMasterKey)
		if err != nil {
			return err
		}
		s.vault.Unlock(masterKey, make([]byte, keyLength))
		go func() {
			debug.FreeOSMemory()
		}()
		return nil
	}

	kek, err := crypto.DeriveKEK(password, dbUser.KeySalt)
	if err != nil {
		return err
	}

	loginKey := make([]byte, keyLength)
	if dbUser.AuthSalt.Valid {
		loginKey, err = crypto.DeriveLoginKey(password, dbUser.AuthSalt.String)
		if err != nil {
			return err
		}
	}

	masterKey, err := crypto.UnpackAndDecrypt(dbUser.EncryptedMasterKey, kek)
	if err != nil {
		return err
	}

	s.vault.Unlock(masterKey, loginKey)

	go func() {
		debug.FreeOSMemory()
	}()

	return nil
}

func (s *AuthService) WipeData(ctx context.Context) error {
	if err := s.q.WipeBlobs(ctx); err != nil {
		return err
	}
	if err := s.q.WipeUsers(ctx); err != nil {
		return err
	}

	s.vault.Lock()

	return nil
}

func (s *AuthService) LockVault() {
	s.vault.Lock()
}

func (s *AuthService) GetCurrentUser(ctx context.Context) (*UserInfo, error) {
	user, err := s.q.GetUser(ctx)
	if err != nil {
		return nil, err
	}

	return &UserInfo{
		Username: user.Username,
	}, nil
}
