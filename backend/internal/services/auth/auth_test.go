package auth

import (
	"bytes"
	"context"
	"database/sql"
	"testing"

	"elka-desktop/backend/internal/crypto"
	"elka-desktop/backend/internal/dbgen"
	"elka-desktop/backend/internal/migration"
	"elka-desktop/backend/internal/vault"

	_ "github.com/mattn/go-sqlite3"
)

func newTestAuthService(t *testing.T) (*AuthService, *vault.Vault) {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err = migration.RunMigrations(db); err != nil {
		t.Fatal(err)
	}
	v := vault.New()
	t.Cleanup(v.Lock)
	return NewAuthService(dbgen.New(db), v), v
}

func TestChangeDisableAndSetPasswordKeepMasterKey(t *testing.T) {
	service, v := newTestAuthService(t)
	ctx := context.Background()

	if err := service.RegisterLocal(ctx, "alice", "old-password"); err != nil {
		t.Fatal(err)
	}
	masterKey, err := v.GetMasterKey()
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := crypto.EncryptAndPack([]byte("vault data"), masterKey)
	if err != nil {
		t.Fatal(err)
	}

	if err = service.ChangePassword(ctx, "wrong-password", "new-password"); err == nil {
		t.Fatal("changing the password with the wrong current password should fail")
	}
	if err = service.ChangePassword(ctx, "old-password", "new-password"); err != nil {
		t.Fatal(err)
	}
	if hasPassword, err := service.HasPassword(ctx); err != nil || !hasPassword {
		t.Fatalf("password should still be enabled: has=%v err=%v", hasPassword, err)
	}

	v.Lock()
	if err = service.Login(ctx, "old-password"); err == nil {
		t.Fatal("old password should stop working after a change")
	}
	if err = service.Login(ctx, "new-password"); err != nil {
		t.Fatal(err)
	}
	afterChange, err := v.GetMasterKey()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(masterKey, afterChange) {
		t.Fatal("password change must keep the same master key")
	}
	if data, err := crypto.UnpackAndDecrypt(encrypted, afterChange); err != nil || string(data) != "vault data" {
		t.Fatalf("vault data did not survive a password change: data=%q err=%v", data, err)
	}

	if err = service.DisablePassword(ctx, "new-password"); err != nil {
		t.Fatal(err)
	}
	if hasPassword, err := service.HasPassword(ctx); err != nil || hasPassword {
		t.Fatalf("password should be disabled: has=%v err=%v", hasPassword, err)
	}
	v.Lock()
	if err = service.Login(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if data, err := crypto.UnpackAndDecrypt(encrypted, mustMasterKey(t, v)); err != nil || string(data) != "vault data" {
		t.Fatalf("vault data did not survive disabling the password: data=%q err=%v", data, err)
	}

	if err = service.SetPassword(ctx, "third-password"); err != nil {
		t.Fatal(err)
	}
	if hasPassword, err := service.HasPassword(ctx); err != nil || !hasPassword {
		t.Fatalf("password should be enabled again: has=%v err=%v", hasPassword, err)
	}
	v.Lock()
	if err = service.Login(ctx, "new-password"); err == nil {
		t.Fatal("old password should not unlock after setting a new one")
	}
	if err = service.Login(ctx, "third-password"); err != nil {
		t.Fatal(err)
	}
	if data, err := crypto.UnpackAndDecrypt(encrypted, mustMasterKey(t, v)); err != nil || string(data) != "vault data" {
		t.Fatalf("vault data did not survive setting a password: data=%q err=%v", data, err)
	}
}

func mustMasterKey(t *testing.T, v *vault.Vault) []byte {
	t.Helper()
	masterKey, err := v.GetMasterKey()
	if err != nil {
		t.Fatal(err)
	}
	return masterKey
}
