package backup

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"elka-desktop/backend/internal/crypto"
	"elka-desktop/backend/internal/services/blob"
	"elka-desktop/backend/internal/services/updater"
)

const (
	archiveFormatVersion = 1
	archiveKind          = "elka-hosts-backup"

	archivePrefix    = "elka-backup-"
	archiveSuffix    = ".elka-backup"
	automaticMarker  = "-pre-restore-"
	remoteBackupDir  = ".elka-backups"
	maxRemoteBackups = 10
	archiveSaltLen   = 16
)

// backupSnapshot is the portable content of a backup: hosts, groups and, when secrets are allowed,
// keys and saved credentials. Settings are intentionally not part of a backup.
type backupSnapshot struct {
	Hosts       []blob.Host            `json:"hosts"`
	Groups      []blob.HostGroup       `json:"groups,omitempty"`
	Keys        []blob.SavedKey        `json:"keys,omitempty"`
	Credentials []blob.SavedCredential `json:"credentials,omitempty"`
}

type archiveCounts struct {
	Hosts       int `json:"hosts"`
	Groups      int `json:"groups"`
	Keys        int `json:"keys"`
	Credentials int `json:"credentials"`
}

type archiveEnvelope struct {
	FormatVersion int           `json:"formatVersion"`
	Kind          string        `json:"kind"`
	CreatedAt     string        `json:"createdAt"`
	AppVersion    string        `json:"appVersion,omitempty"`
	Encrypted     bool          `json:"encrypted"`
	HasSecrets    bool          `json:"hasSecrets"`
	Salt          string        `json:"salt,omitempty"`
	Hash          string        `json:"hash"`
	Counts        archiveCounts `json:"counts"`
	Payload       string        `json:"payload"`
}

type BackupFileInfo struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ModifiedAt  int64  `json:"modifiedAt"`
	CreatedAt   string `json:"createdAt"`
	Encrypted   bool   `json:"encrypted"`
	HasSecrets  bool   `json:"hasSecrets"`
	Hosts       int    `json:"hosts"`
	Groups      int    `json:"groups"`
	Keys        int    `json:"keys"`
	Credentials int    `json:"credentials"`
	Hash        string `json:"hash"`
	Automatic   bool   `json:"automatic"`
}

type BackupComparison struct {
	File            BackupFileInfo `json:"file"`
	LocalHash       string         `json:"localHash"`
	LocalUpdatedAt  string         `json:"localUpdatedAt"`
	RemoteHash      string         `json:"remoteHash"`
	RemoteCreatedAt string         `json:"remoteCreatedAt"`
	Equal           bool           `json:"equal"`
}

type RestoreResult struct {
	RestoredFrom     BackupFileInfo `json:"restoredFrom"`
	PreRestoreBackup BackupFileInfo `json:"preRestoreBackup"`
}

func normalizeSnapshot(snapshot *backupSnapshot) {
	if snapshot.Hosts == nil {
		snapshot.Hosts = []blob.Host{}
	}
	sort.Slice(snapshot.Hosts, func(i, j int) bool { return snapshot.Hosts[i].ID < snapshot.Hosts[j].ID })
	sort.Slice(snapshot.Groups, func(i, j int) bool { return snapshot.Groups[i].ID < snapshot.Groups[j].ID })
	sort.Slice(snapshot.Keys, func(i, j int) bool { return snapshot.Keys[i].ID < snapshot.Keys[j].ID })
	sort.Slice(snapshot.Credentials, func(i, j int) bool { return snapshot.Credentials[i].ID < snapshot.Credentials[j].ID })
}

// redactSnapshot strips every secret and reference to a secret, so a backup without secrets can be
// restored on another PC without dangling IDs to keys or credentials that were never included.
func redactSnapshot(snapshot *backupSnapshot) {
	for index := range snapshot.Hosts {
		host := &snapshot.Hosts[index]
		host.Password = ""
		host.Passphrase = ""
		host.KeyID = ""
		host.PasswordCredentialID = ""
		host.PassphraseCredentialID = ""
		host.PrivateKeyCredentialID = ""
		host.CredentialID = ""
		host.UsePasswordAsPassphrase = false
		for hopIndex := range host.JumpHops {
			host.JumpHops[hopIndex].CredentialID = ""
		}
	}
	for index := range snapshot.Groups {
		snapshot.Groups[index].CredentialID = ""
	}
	snapshot.Keys = nil
	snapshot.Credentials = nil
}

// canonicalSnapshot returns the exact bytes the integrity hash is calculated over. Sorting by ID
// makes the hash independent of database iteration order, so the same hosts hash identically on
// two different PCs.
func canonicalSnapshot(snapshot *backupSnapshot) ([]byte, string, error) {
	normalizeSnapshot(snapshot)
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(payload)
	return payload, hex.EncodeToString(sum[:]), nil
}

func buildArchive(snapshot *backupSnapshot, includeSecrets, encrypt bool, password string) (archiveEnvelope, []byte, error) {
	if includeSecrets && !encrypt {
		return archiveEnvelope{}, nil, fmt.Errorf("secrets must be stored in an encrypted backup")
	}
	if encrypt && password == "" {
		return archiveEnvelope{}, nil, fmt.Errorf("backup password is required when encryption is enabled")
	}
	payloadJSON, hash, err := canonicalSnapshot(snapshot)
	if err != nil {
		return archiveEnvelope{}, nil, err
	}
	envelope := archiveEnvelope{
		FormatVersion: archiveFormatVersion,
		Kind:          archiveKind,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		AppVersion:    updater.AppVersion(),
		Encrypted:     encrypt,
		HasSecrets:    includeSecrets,
		Hash:          hash,
		Counts: archiveCounts{
			Hosts:       len(snapshot.Hosts),
			Groups:      len(snapshot.Groups),
			Keys:        len(snapshot.Keys),
			Credentials: len(snapshot.Credentials),
		},
	}

	if encrypt {
		saltBytes := make([]byte, archiveSaltLen)
		if _, err = rand.Read(saltBytes); err != nil {
			return archiveEnvelope{}, nil, fmt.Errorf("generate backup salt: %w", err)
		}
		envelope.Salt = base64.StdEncoding.EncodeToString(saltBytes)
		key, deriveErr := crypto.DeriveKEK(password, envelope.Salt)
		if deriveErr != nil {
			return archiveEnvelope{}, nil, fmt.Errorf("derive backup key: %w", deriveErr)
		}
		packed, encryptErr := crypto.EncryptAndPack(payloadJSON, key)
		if encryptErr != nil {
			return archiveEnvelope{}, nil, fmt.Errorf("encrypt backup: %w", encryptErr)
		}
		envelope.Payload = packed
	} else {
		envelope.Payload = base64.StdEncoding.EncodeToString(payloadJSON)
	}

	data, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return archiveEnvelope{}, nil, err
	}
	return envelope, data, nil
}

func decodeArchive(envelope archiveEnvelope, password string) (backupSnapshot, error) {
	if err := validateEnvelope(envelope); err != nil {
		return backupSnapshot{}, err
	}
	var payloadJSON []byte
	var err error
	if envelope.Encrypted {
		if password == "" {
			return backupSnapshot{}, fmt.Errorf("backup password is required")
		}
		key, deriveErr := crypto.DeriveKEK(password, envelope.Salt)
		if deriveErr != nil {
			return backupSnapshot{}, fmt.Errorf("derive backup key: %w", deriveErr)
		}
		payloadJSON, err = crypto.UnpackAndDecrypt(envelope.Payload, key)
		if err != nil {
			return backupSnapshot{}, fmt.Errorf("decrypt backup: %w", err)
		}
	} else {
		payloadJSON, err = base64.StdEncoding.DecodeString(envelope.Payload)
		if err != nil {
			return backupSnapshot{}, fmt.Errorf("decode backup payload: %w", err)
		}
	}

	var snapshot backupSnapshot
	if err = json.Unmarshal(payloadJSON, &snapshot); err != nil {
		return backupSnapshot{}, fmt.Errorf("read backup payload: %w", err)
	}
	_, hash, err := canonicalSnapshot(&snapshot)
	if err != nil {
		return backupSnapshot{}, err
	}
	if envelope.Hash != "" && hash != envelope.Hash {
		return backupSnapshot{}, fmt.Errorf("backup integrity check failed")
	}
	return snapshot, nil
}

func validateEnvelope(envelope archiveEnvelope) error {
	if envelope.FormatVersion != archiveFormatVersion {
		return fmt.Errorf("unsupported backup format version %d", envelope.FormatVersion)
	}
	if envelope.Kind != archiveKind {
		return fmt.Errorf("the file is not an Elka backup")
	}
	if envelope.Payload == "" {
		return fmt.Errorf("backup payload is empty")
	}
	if envelope.Encrypted && envelope.Salt == "" {
		return fmt.Errorf("encrypted backup has no salt")
	}
	if envelope.HasSecrets && !envelope.Encrypted {
		return fmt.Errorf("backup contains unencrypted secrets")
	}
	return nil
}

func newBackupFilename(now time.Time, automatic bool) (string, error) {
	random := make([]byte, 3)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	stamp := now.UTC().Format("2006-01-02T15-04-05Z")
	marker := ""
	if automatic {
		marker = automaticMarker
	}
	return fmt.Sprintf("%s%s%s%s%s", archivePrefix, stamp, marker, hex.EncodeToString(random), archiveSuffix), nil
}

func isBackupFilename(name string) bool {
	return strings.HasPrefix(name, archivePrefix) && strings.HasSuffix(name, archiveSuffix)
}

func isAutomaticBackup(name string) bool {
	return strings.Contains(name, automaticMarker)
}

func fileInfoFromEnvelope(name string, size int64, modifiedAt time.Time, envelope archiveEnvelope) BackupFileInfo {
	return BackupFileInfo{
		Name:        name,
		Size:        size,
		ModifiedAt:  modifiedAt.Unix(),
		CreatedAt:   envelope.CreatedAt,
		Encrypted:   envelope.Encrypted,
		HasSecrets:  envelope.HasSecrets,
		Hosts:       envelope.Counts.Hosts,
		Groups:      envelope.Counts.Groups,
		Keys:        envelope.Counts.Keys,
		Credentials: envelope.Counts.Credentials,
		Hash:        envelope.Hash,
		Automatic:   isAutomaticBackup(name),
	}
}
