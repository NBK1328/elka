package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"sync"
	"time"

	"elka-desktop/backend/internal/crypto"
	"elka-desktop/backend/internal/dbgen"
	"elka-desktop/backend/internal/services/blob"
	sshsrv "elka-desktop/backend/internal/services/ssh"
	"elka-desktop/backend/internal/vault"

	"github.com/pkg/sftp"
)

const maxBackupFileSize = 64 << 20

type BackupService struct {
	q  *dbgen.Queries
	db *sql.DB
	v  *vault.Vault
	mu sync.Mutex
}

func NewBackupService(q *dbgen.Queries, db *sql.DB, v *vault.Vault) *BackupService {
	return &BackupService{q: q, db: db, v: v}
}

// CreateBackup snapshots the current hosts and uploads a new timestamped archive to the server in
// the remote user's home directory. Older archives beyond the retention limit are removed only
// after the new one has been written and renamed into place.
func (s *BackupService) CreateBackup(connection *sshsrv.SSHConnectionConfig, includeSecrets, encrypt bool, password string) (BackupFileInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if connection == nil {
		return BackupFileInfo{}, fmt.Errorf("backup server connection is required")
	}
	if includeSecrets && !encrypt {
		return BackupFileInfo{}, fmt.Errorf("secrets must be stored in an encrypted backup")
	}
	if encrypt && password == "" {
		return BackupFileInfo{}, fmt.Errorf("backup password is required when encryption is enabled")
	}

	snapshot, err := s.localSnapshot(includeSecrets)
	if err != nil {
		return BackupFileInfo{}, err
	}
	envelope, data, err := buildArchive(&snapshot, includeSecrets, encrypt, password)
	if err != nil {
		return BackupFileInfo{}, err
	}

	client, cleanup, err := openSFTP(connection)
	if err != nil {
		return BackupFileInfo{}, err
	}
	defer cleanup()

	directory, err := remoteBackupDirectory(client)
	if err != nil {
		return BackupFileInfo{}, err
	}
	if err = ensureRemoteDirectory(client, directory); err != nil {
		return BackupFileInfo{}, err
	}

	now := time.Now().UTC()
	name, err := newBackupFilename(now, false)
	if err != nil {
		return BackupFileInfo{}, fmt.Errorf("generate backup filename: %w", err)
	}
	if err = uploadArchive(client, directory, name, data); err != nil {
		return BackupFileInfo{}, err
	}
	pruneRemoteBackups(client, directory, maxRemoteBackups)

	return BackupFileInfo{
		Name:        name,
		Size:        int64(len(data)),
		ModifiedAt:  now.Unix(),
		CreatedAt:   envelope.CreatedAt,
		Encrypted:   encrypt,
		HasSecrets:  includeSecrets,
		Hosts:       len(snapshot.Hosts),
		Groups:      len(snapshot.Groups),
		Keys:        len(snapshot.Keys),
		Credentials: len(snapshot.Credentials),
		Hash:        envelope.Hash,
		Automatic:   false,
	}, nil
}

// ListBackups returns the backup files in the remote user's home directory, newest first.
func (s *BackupService) ListBackups(connection *sshsrv.SSHConnectionConfig) ([]BackupFileInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if connection == nil {
		return nil, fmt.Errorf("backup server connection is required")
	}
	client, cleanup, err := openSFTP(connection)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	directory, err := remoteBackupDirectory(client)
	if err != nil {
		return nil, err
	}
	entries, err := client.ReadDir(directory)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
			return []BackupFileInfo{}, nil
		}
		return nil, fmt.Errorf("read backup directory %s: %w", directory, err)
	}

	backups := make([]BackupFileInfo, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !isBackupFilename(entry.Name()) {
			continue
		}
		_, info, readErr := readRemoteEnvelope(client, directory, entry.Name())
		if readErr != nil {
			continue
		}
		backups = append(backups, info)
	}
	sort.Slice(backups, func(i, j int) bool { return backups[i].Name > backups[j].Name })
	return backups, nil
}

// DeleteBackup removes one remote archive from the user's backup directory.
func (s *BackupService) DeleteBackup(connection *sshsrv.SSHConnectionConfig, filename string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if connection == nil {
		return fmt.Errorf("backup server connection is required")
	}
	if err := validateFilename(filename); err != nil {
		return err
	}
	client, cleanup, err := openSFTP(connection)
	if err != nil {
		return err
	}
	defer cleanup()

	directory, err := remoteBackupDirectory(client)
	if err != nil {
		return err
	}
	if err = client.Remove(path.Join(directory, filename)); err != nil {
		return fmt.Errorf("delete remote backup %s: %w", filename, err)
	}
	return nil
}

// CompareBackup calculates the local fingerprint using the same secret policy as the remote archive
// and reports whether the two versions match, along with both dates for the confirmation dialog.
func (s *BackupService) CompareBackup(connection *sshsrv.SSHConnectionConfig, filename string) (BackupComparison, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if connection == nil {
		return BackupComparison{}, fmt.Errorf("backup server connection is required")
	}
	if err := validateFilename(filename); err != nil {
		return BackupComparison{}, err
	}
	client, cleanup, err := openSFTP(connection)
	if err != nil {
		return BackupComparison{}, err
	}
	defer cleanup()

	directory, err := remoteBackupDirectory(client)
	if err != nil {
		return BackupComparison{}, err
	}
	envelope, info, err := readRemoteEnvelope(client, directory, filename)
	if err != nil {
		return BackupComparison{}, err
	}
	localSnapshot, err := s.localSnapshot(envelope.HasSecrets)
	if err != nil {
		return BackupComparison{}, err
	}
	_, localHash, err := canonicalSnapshot(&localSnapshot)
	if err != nil {
		return BackupComparison{}, err
	}
	localUpdatedAt, err := s.localUpdatedAt()
	if err != nil {
		return BackupComparison{}, err
	}

	return BackupComparison{
		File:            info,
		LocalHash:       localHash,
		LocalUpdatedAt:  localUpdatedAt,
		RemoteHash:      envelope.Hash,
		RemoteCreatedAt: envelope.CreatedAt,
		Equal:           localHash == envelope.Hash,
	}, nil
}

// RestoreBackup first uploads a mandatory safety backup of the current PC's data, then replaces the
// local hosts with the selected archive. The safety backup uses the same secret policy and, when
// secrets are present, the same backup password as the archive being restored.
func (s *BackupService) RestoreBackup(connection *sshsrv.SSHConnectionConfig, filename, password string) (RestoreResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if connection == nil {
		return RestoreResult{}, fmt.Errorf("backup server connection is required")
	}
	if err := validateFilename(filename); err != nil {
		return RestoreResult{}, err
	}
	client, cleanup, err := openSFTP(connection)
	if err != nil {
		return RestoreResult{}, err
	}
	defer cleanup()

	directory, err := remoteBackupDirectory(client)
	if err != nil {
		return RestoreResult{}, err
	}
	if err = ensureRemoteDirectory(client, directory); err != nil {
		return RestoreResult{}, err
	}
	envelope, info, err := readRemoteEnvelope(client, directory, filename)
	if err != nil {
		return RestoreResult{}, err
	}
	snapshot, err := decodeArchive(envelope, password)
	if err != nil {
		return RestoreResult{}, err
	}

	// Mandatory safety copy before touching local data. It is uploaded before the local transaction
	// starts, so a failure to back up aborts the restore while the local vault is still untouched.
	localSnapshot, err := s.localSnapshot(envelope.HasSecrets)
	if err != nil {
		return RestoreResult{}, err
	}
	preEnvelope, preData, err := buildArchive(&localSnapshot, envelope.HasSecrets, envelope.Encrypted, password)
	if err != nil {
		return RestoreResult{}, err
	}
	now := time.Now().UTC()
	preName, err := newBackupFilename(now, true)
	if err != nil {
		return RestoreResult{}, fmt.Errorf("generate safety backup filename: %w", err)
	}
	if err = uploadArchive(client, directory, preName, preData); err != nil {
		return RestoreResult{}, fmt.Errorf("create safety backup before restore: %w", err)
	}
	pruneRemoteBackups(client, directory, maxRemoteBackups)

	if err = s.applySnapshot(snapshot, envelope.HasSecrets); err != nil {
		return RestoreResult{}, err
	}

	return RestoreResult{
		RestoredFrom: info,
		PreRestoreBackup: BackupFileInfo{
			Name:        preName,
			Size:        int64(len(preData)),
			ModifiedAt:  now.Unix(),
			CreatedAt:   preEnvelope.CreatedAt,
			Encrypted:   envelope.Encrypted,
			HasSecrets:  envelope.HasSecrets,
			Hosts:       len(localSnapshot.Hosts),
			Groups:      len(localSnapshot.Groups),
			Keys:        len(localSnapshot.Keys),
			Credentials: len(localSnapshot.Credentials),
			Hash:        preEnvelope.Hash,
			Automatic:   true,
		},
	}, nil
}

func (s *BackupService) localSnapshot(includeSecrets bool) (backupSnapshot, error) {
	ctx := context.Background()
	hosts, err := blob.NewHostService(s.q, s.v).GetAll(ctx)
	if err != nil {
		return backupSnapshot{}, fmt.Errorf("read hosts: %w", err)
	}
	groups, err := blob.NewGroupService(s.q, s.v).GetAll(ctx)
	if err != nil {
		return backupSnapshot{}, fmt.Errorf("read groups: %w", err)
	}
	snapshot := backupSnapshot{Hosts: hosts, Groups: groups}
	if includeSecrets {
		keys, keyErr := blob.NewKeyService(s.q, s.v).GetAll(ctx)
		if keyErr != nil {
			return backupSnapshot{}, fmt.Errorf("read keys: %w", keyErr)
		}
		credentials, credentialErr := blob.NewCredentialService(s.q, s.v).GetAll(ctx)
		if credentialErr != nil {
			return backupSnapshot{}, fmt.Errorf("read credentials: %w", credentialErr)
		}
		snapshot.Keys = keys
		snapshot.Credentials = credentials
	} else {
		redactSnapshot(&snapshot)
	}
	normalizeSnapshot(&snapshot)
	return snapshot, nil
}

func (s *BackupService) localUpdatedAt() (string, error) {
	blobs, err := s.q.GetActiveBlobs(context.Background())
	if err != nil {
		return "", fmt.Errorf("read local version date: %w", err)
	}
	var latest time.Time
	for _, item := range blobs {
		updated, parseErr := time.Parse(time.RFC3339Nano, item.UpdatedAt)
		if parseErr != nil {
			continue
		}
		if updated.After(latest) {
			latest = updated
		}
	}
	if latest.IsZero() {
		return "", nil
	}
	return latest.UTC().Format(time.RFC3339), nil
}

func (s *BackupService) applySnapshot(snapshot backupSnapshot, includeSecrets bool) error {
	if s.db == nil {
		return fmt.Errorf("database is unavailable")
	}
	masterKey, err := s.v.GetMasterKey()
	if err != nil {
		return err
	}
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin restore transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	qtx := s.q.WithTx(tx)

	replaceTypes := map[blob.ItemType]bool{
		blob.TypeHost:  true,
		blob.TypeGroup: true,
	}
	if includeSecrets {
		replaceTypes[blob.TypeKey] = true
		replaceTypes[blob.TypeCredential] = true
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	existing, err := qtx.GetActiveBlobs(ctx)
	if err != nil {
		return fmt.Errorf("read existing vault items: %w", err)
	}
	for _, item := range existing {
		plain, decryptErr := crypto.UnpackAndDecrypt(item.Blob, masterKey)
		if decryptErr != nil {
			return fmt.Errorf("read existing vault item %s: %w", item.ID, decryptErr)
		}
		var header blob.VaultItemHeader
		if unmarshalErr := json.Unmarshal(plain, &header); unmarshalErr != nil {
			continue
		}
		if !replaceTypes[header.Type] {
			continue
		}
		if err = qtx.SoftDeleteBlob(ctx, dbgen.SoftDeleteBlobParams{UpdatedAt: now, ID: item.ID}); err != nil {
			return fmt.Errorf("remove existing vault item %s: %w", item.ID, err)
		}
	}

	seenIDs := make(map[string]bool)
	upsert := func(id string, item any) error {
		if id == "" {
			return fmt.Errorf("restored vault item has no id")
		}
		if seenIDs[id] {
			return fmt.Errorf("restored backup contains duplicate id %s", id)
		}
		seenIDs[id] = true
		plain, marshalErr := json.Marshal(item)
		if marshalErr != nil {
			return marshalErr
		}
		packed, encryptErr := crypto.EncryptAndPack(plain, masterKey)
		if encryptErr != nil {
			return encryptErr
		}
		return qtx.UpsertBlob(ctx, dbgen.UpsertBlobParams{
			ID:        id,
			Blob:      packed,
			UpdatedAt: now,
			IsDeleted: false,
		})
	}

	for index := range snapshot.Hosts {
		if snapshot.Hosts[index].Type == "" {
			snapshot.Hosts[index].Type = blob.TypeHost
		}
		if err = upsert(snapshot.Hosts[index].ID, snapshot.Hosts[index]); err != nil {
			return fmt.Errorf("restore host %q: %w", snapshot.Hosts[index].Name, err)
		}
	}
	for index := range snapshot.Groups {
		if snapshot.Groups[index].Type == "" {
			snapshot.Groups[index].Type = blob.TypeGroup
		}
		if err = upsert(snapshot.Groups[index].ID, snapshot.Groups[index]); err != nil {
			return fmt.Errorf("restore group %q: %w", snapshot.Groups[index].Name, err)
		}
	}
	if includeSecrets {
		for index := range snapshot.Keys {
			if snapshot.Keys[index].Type == "" {
				snapshot.Keys[index].Type = blob.TypeKey
			}
			if err = upsert(snapshot.Keys[index].ID, snapshot.Keys[index]); err != nil {
				return fmt.Errorf("restore key %q: %w", snapshot.Keys[index].Name, err)
			}
		}
		for index := range snapshot.Credentials {
			if snapshot.Credentials[index].Type == "" {
				snapshot.Credentials[index].Type = blob.TypeCredential
			}
			if err = upsert(snapshot.Credentials[index].ID, snapshot.Credentials[index]); err != nil {
				return fmt.Errorf("restore credential %q: %w", snapshot.Credentials[index].Name, err)
			}
		}
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit restore transaction: %w", err)
	}
	return nil
}

func validateFilename(filename string) error {
	if filename == "" || path.Base(filename) != filename || !isBackupFilename(filename) {
		return fmt.Errorf("invalid backup filename")
	}
	return nil
}

func openSFTP(connection *sshsrv.SSHConnectionConfig) (*sftp.Client, func(), error) {
	client, jumps, err := sshsrv.OpenClient(connection)
	if err != nil {
		return nil, nil, err
	}
	cleanupConnections := func() {
		for index := len(jumps) - 1; index >= 0; index-- {
			_ = jumps[index].Close()
		}
		_ = client.Close()
	}
	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		cleanupConnections()
		return nil, nil, fmt.Errorf("open SFTP subsystem: %w", err)
	}
	cleanup := func() {
		_ = sftpClient.Close()
		cleanupConnections()
	}
	return sftpClient, cleanup, nil
}

func remoteBackupDirectory(client *sftp.Client) (string, error) {
	home, err := client.Getwd()
	if err != nil || home == "" {
		home, err = client.RealPath(".")
		if err != nil {
			return "", fmt.Errorf("resolve remote home directory: %w", err)
		}
	}
	return path.Join(home, remoteBackupDir), nil
}

func ensureRemoteDirectory(client *sftp.Client, directory string) error {
	if err := client.MkdirAll(directory); err != nil {
		return fmt.Errorf("create remote backup directory %s: %w", directory, err)
	}
	return nil
}

func readRemoteEnvelope(client *sftp.Client, directory, filename string) (archiveEnvelope, BackupFileInfo, error) {
	if err := validateFilename(filename); err != nil {
		return archiveEnvelope{}, BackupFileInfo{}, err
	}
	remotePath := path.Join(directory, filename)
	file, err := client.Open(remotePath)
	if err != nil {
		return archiveEnvelope{}, BackupFileInfo{}, fmt.Errorf("open remote backup %s: %w", filename, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return archiveEnvelope{}, BackupFileInfo{}, fmt.Errorf("stat remote backup %s: %w", filename, err)
	}
	if info.Size() > maxBackupFileSize {
		return archiveEnvelope{}, BackupFileInfo{}, fmt.Errorf("backup file %s is too large", filename)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBackupFileSize+1))
	if err != nil {
		return archiveEnvelope{}, BackupFileInfo{}, fmt.Errorf("read remote backup %s: %w", filename, err)
	}
	if len(data) > maxBackupFileSize {
		return archiveEnvelope{}, BackupFileInfo{}, fmt.Errorf("backup file %s is too large", filename)
	}
	var envelope archiveEnvelope
	if err = json.Unmarshal(data, &envelope); err != nil {
		return archiveEnvelope{}, BackupFileInfo{}, fmt.Errorf("parse remote backup %s: %w", filename, err)
	}
	if err = validateEnvelope(envelope); err != nil {
		return archiveEnvelope{}, BackupFileInfo{}, fmt.Errorf("backup file %s: %w", filename, err)
	}
	return envelope, fileInfoFromEnvelope(filename, int64(len(data)), info.ModTime(), envelope), nil
}

func uploadArchive(client *sftp.Client, directory, filename string, data []byte) error {
	remotePath := path.Join(directory, filename)
	tempPath := path.Join(directory, "."+filename+".part")
	file, err := client.Create(tempPath)
	if err != nil {
		return fmt.Errorf("create remote backup file: %w", err)
	}
	if _, err = file.Write(data); err != nil {
		_ = file.Close()
		_ = client.Remove(tempPath)
		return fmt.Errorf("write remote backup file: %w", err)
	}
	if err = file.Close(); err != nil {
		_ = client.Remove(tempPath)
		return fmt.Errorf("close remote backup file: %w", err)
	}
	_ = client.Chmod(tempPath, 0600)
	if err = client.PosixRename(tempPath, remotePath); err != nil {
		if renameErr := client.Rename(tempPath, remotePath); renameErr != nil {
			_ = client.Remove(tempPath)
			return fmt.Errorf("publish remote backup file: %w", renameErr)
		}
	}
	return nil
}

func pruneRemoteBackups(client *sftp.Client, directory string, keep int) {
	entries, err := client.ReadDir(directory)
	if err != nil {
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && isBackupFilename(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for index := keep; index < len(names); index++ {
		_ = client.Remove(path.Join(directory, names[index]))
	}
}
