package backup

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"elka-desktop/backend/internal/dbgen"
	"elka-desktop/backend/internal/migration"
	"elka-desktop/backend/internal/services/blob"
	"elka-desktop/backend/internal/vault"

	_ "github.com/mattn/go-sqlite3"
)

func TestSnapshotHashIsIndependentOfOrder(t *testing.T) {
	first := backupSnapshot{
		Hosts: []blob.Host{
			{ID: "a", Name: "A", Host: "a.local"},
			{ID: "b", Name: "B", Host: "b.local"},
		},
	}
	second := backupSnapshot{
		Hosts: []blob.Host{
			{ID: "b", Name: "B", Host: "b.local"},
			{ID: "a", Name: "A", Host: "a.local"},
		},
	}

	_, firstHash, err := canonicalSnapshot(&first)
	if err != nil {
		t.Fatal(err)
	}
	_, secondHash, err := canonicalSnapshot(&second)
	if err != nil {
		t.Fatal(err)
	}
	if firstHash != secondHash {
		t.Fatalf("hash depends on item order: %s != %s", firstHash, secondHash)
	}
}

func TestRedactSnapshotRemovesSecretsAndReferences(t *testing.T) {
	snapshot := backupSnapshot{
		Hosts: []blob.Host{{
			ID:                      "host",
			Name:                    "Host",
			Password:                "secret",
			Passphrase:              "key-secret",
			KeyID:                   "key",
			PasswordCredentialID:    "credential",
			PassphraseCredentialID:  "credential",
			PrivateKeyCredentialID:  "credential",
			CredentialID:            "credential",
			UsePasswordAsPassphrase: true,
			JumpHops:                []blob.JumpHostHop{{Mode: blob.JumpHopSavedHost, HostID: "jump", CredentialID: "credential"}},
		}},
		Groups:      []blob.HostGroup{{ID: "group", Name: "Group", CredentialID: "credential"}},
		Keys:        []blob.SavedKey{{ID: "key", Name: "Key", PrivateKey: "private"}},
		Credentials: []blob.SavedCredential{{ID: "credential", Name: "Credential", Password: "password"}},
	}

	redactSnapshot(&snapshot)
	if snapshot.Hosts[0].Password != "" || snapshot.Hosts[0].Passphrase != "" || snapshot.Hosts[0].KeyID != "" ||
		snapshot.Hosts[0].CredentialID != "" || snapshot.Hosts[0].PasswordCredentialID != "" ||
		snapshot.Hosts[0].PassphraseCredentialID != "" || snapshot.Hosts[0].PrivateKeyCredentialID != "" ||
		snapshot.Hosts[0].UsePasswordAsPassphrase {
		t.Fatalf("host secrets were not stripped: %#v", snapshot.Hosts[0])
	}
	if snapshot.Hosts[0].JumpHops[0].CredentialID != "" || snapshot.Groups[0].CredentialID != "" {
		t.Fatalf("secret references were not stripped: %#v %#v", snapshot.Hosts[0].JumpHops[0], snapshot.Groups[0])
	}
	if len(snapshot.Keys) != 0 || len(snapshot.Credentials) != 0 {
		t.Fatalf("keys and credentials were not removed: %#v %#v", snapshot.Keys, snapshot.Credentials)
	}
}

func TestArchiveRoundTripAndEncryption(t *testing.T) {
	snapshot := backupSnapshot{
		Hosts: []blob.Host{{ID: "host", Type: blob.TypeHost, Name: "Host", Host: "host.local", Port: 22, Username: "user", Password: "secret"}},
		Keys:  []blob.SavedKey{{ID: "key", Type: blob.TypeKey, Name: "Key", PrivateKey: "private"}},
	}

	encryptedEnvelope, _, err := buildArchive(&snapshot, true, true, "backup-password")
	if err != nil {
		t.Fatal(err)
	}
	if !encryptedEnvelope.Encrypted || !encryptedEnvelope.HasSecrets || encryptedEnvelope.Salt == "" {
		t.Fatalf("encrypted archive header = %#v", encryptedEnvelope)
	}
	if _, err = decodeArchive(encryptedEnvelope, "wrong-password"); err == nil {
		t.Fatal("archive opened with the wrong password")
	}
	decoded, err := decodeArchive(encryptedEnvelope, "backup-password")
	if err != nil {
		t.Fatalf("decode encrypted archive: %v", err)
	}
	if len(decoded.Hosts) != 1 || decoded.Hosts[0].Password != "secret" || len(decoded.Keys) != 1 {
		t.Fatalf("decoded snapshot lost secrets: %#v", decoded)
	}

	tampered := encryptedEnvelope
	tampered.Hash = strings.Repeat("0", 64)
	if _, err = decodeArchive(tampered, "backup-password"); err == nil {
		t.Fatal("archive with a mismatched hash was accepted")
	}

	plainEnvelope, _, err := buildArchive(&snapshot, false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if plainEnvelope.Encrypted || plainEnvelope.HasSecrets {
		t.Fatalf("plain archive header = %#v", plainEnvelope)
	}
	if _, err = decodeArchive(plainEnvelope, ""); err != nil {
		t.Fatalf("decode plain archive: %v", err)
	}

	redacted := snapshot
	redactSnapshot(&redacted)
	encryptedWithoutSecrets, _, err := buildArchive(&redacted, false, true, "backup-password")
	if err != nil {
		t.Fatal(err)
	}
	if !encryptedWithoutSecrets.Encrypted || encryptedWithoutSecrets.HasSecrets {
		t.Fatalf("encrypted archive without secrets header = %#v", encryptedWithoutSecrets)
	}
	if _, err = decodeArchive(encryptedWithoutSecrets, ""); err == nil {
		t.Fatal("encrypted archive opened without a password")
	}
	if _, err = decodeArchive(encryptedWithoutSecrets, "backup-password"); err != nil {
		t.Fatalf("decode encrypted archive without secrets: %v", err)
	}
	if _, _, err = buildArchive(&snapshot, true, false, ""); err == nil {
		t.Fatal("secrets were allowed in an unencrypted archive")
	}
}

func TestBackupFilenameValidationRejectsTraversal(t *testing.T) {
	for _, name := range []string{"", "../elka-backup-2026-01-01.elka-backup", "sub/file.elka-backup", "other.txt"} {
		if err := validateFilename(name); err == nil {
			t.Fatalf("unsafe backup filename accepted: %q", name)
		}
	}
	if err := validateFilename("elka-backup-2026-01-01T00-00-00Z-abcdef.elka-backup"); err != nil {
		t.Fatalf("valid backup filename rejected: %v", err)
	}
}

func TestBackupFilenameContainsDateAndUniqueSuffix(t *testing.T) {
	now := time.Date(2026, 12, 28, 14, 30, 5, 0, time.UTC)
	first, err := newBackupFilename(now, false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := newBackupFilename(now, false)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatalf("two backups in the same second got the same name: %s", first)
	}
	if !strings.Contains(first, "2026-12-28T14-30-05Z") || !isBackupFilename(first) {
		t.Fatalf("unexpected backup filename: %s", first)
	}
	automatic, err := newBackupFilename(now, true)
	if err != nil {
		t.Fatal(err)
	}
	if !isAutomaticBackup(automatic) {
		t.Fatalf("automatic backup is not marked: %s", automatic)
	}
}

func TestApplySnapshotReplacesHostsAndKeepsSecretsWhenExcluded(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "vault.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = migration.RunMigrations(db); err != nil {
		t.Fatal(err)
	}
	queries := dbgen.New(db)
	v := vault.New()
	v.Unlock(bytes.Repeat([]byte{7}, 32), make([]byte, 32))
	ctx := context.Background()

	hosts := blob.NewHostService(queries, v)
	keys := blob.NewKeyService(queries, v)
	credentials := blob.NewCredentialService(queries, v)
	if _, err = hosts.Save(ctx, blob.Host{ID: "old-host", Name: "Old", Host: "old.local", Port: 22}); err != nil {
		t.Fatal(err)
	}
	if _, err = keys.Save(ctx, blob.SavedKey{ID: "local-key", Name: "Local key", PrivateKey: "private"}); err != nil {
		t.Fatal(err)
	}
	if _, err = credentials.Save(ctx, blob.SavedCredential{ID: "local-credential", Name: "Local credential", Password: "password"}); err != nil {
		t.Fatal(err)
	}

	service := NewBackupService(queries, db, v)
	restoredWithoutSecrets := backupSnapshot{
		Hosts: []blob.Host{{ID: "new-host", Name: "New", Host: "new.local", Port: 22, Username: "user"}},
	}
	if err = service.applySnapshot(restoredWithoutSecrets, false); err != nil {
		t.Fatal(err)
	}
	gotHosts, err := hosts.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotHosts) != 1 || gotHosts[0].ID != "new-host" {
		t.Fatalf("hosts after restore = %#v", gotHosts)
	}
	gotKeys, err := keys.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gotCredentials, err := credentials.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotKeys) != 1 || len(gotCredentials) != 1 {
		t.Fatalf("local secrets were removed by a no-secrets restore: keys=%#v credentials=%#v", gotKeys, gotCredentials)
	}

	restoredWithSecrets := backupSnapshot{
		Hosts:       []blob.Host{{ID: "secret-host", Name: "Secret", Host: "secret.local", Port: 22, Password: "new-password"}},
		Keys:        []blob.SavedKey{{ID: "remote-key", Name: "Remote key", PrivateKey: "remote-private"}},
		Credentials: []blob.SavedCredential{{ID: "remote-credential", Name: "Remote credential", Password: "remote-password"}},
	}
	if err = service.applySnapshot(restoredWithSecrets, true); err != nil {
		t.Fatal(err)
	}
	gotHosts, err = hosts.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotHosts) != 1 || gotHosts[0].ID != "secret-host" || gotHosts[0].Password != "new-password" {
		t.Fatalf("hosts after secret restore = %#v", gotHosts)
	}
	gotKeys, err = keys.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gotCredentials, err = credentials.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotKeys) != 1 || gotKeys[0].ID != "remote-key" || len(gotCredentials) != 1 || gotCredentials[0].ID != "remote-credential" {
		t.Fatalf("secrets after secret restore: keys=%#v credentials=%#v", gotKeys, gotCredentials)
	}
}
