import { useEffect, useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { CloudDownload, HardDriveDownload, LoaderCircle, RefreshCw, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ConfirmModal } from "@/components/ui/confirm-modal";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PasswordInput } from "@/components/ui/password-input";
import { SearchableSelect } from "@/components/ui/searchable-select";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { SettingsCard } from "@/components/ui/settings-card";
import { useCredentials } from "@/hooks/useCredentials";
import { useGroups } from "@/hooks/useGroups";
import { useHosts } from "@/hooks/useHosts";
import { useKeys } from "@/hooks/useKeys";
import { CREDENTIALS_QUERY_KEY } from "@/hooks/useCredentials";
import { GROUPS_QUERY_KEY } from "@/hooks/useGroups";
import { HOSTS_QUERY_KEY } from "@/hooks/useHosts";
import { KEYS_QUERY_KEY } from "@/hooks/useKeys";
import { credentialParts } from "@/lib/credentials";
import { resolveHostAuthentication, resolveJumpHosts } from "@/lib/sshConnection";
import { BackupComparison, BackupFileInfo, BackupService, RestoreResult } from "../../../bindings/elka-desktop/backend/internal/services/backup";
import { SSHConnectionConfig } from "../../../bindings/elka-desktop/backend/internal/services/ssh";

const HOST_CREDENTIAL = "host";
const NO_CREDENTIAL = "none";

function describeError(error: unknown): string {
    if (typeof error === "string") return error;
    const message = (error as {message?: string} | null)?.message;
    return message || String(error);
}

function formatBytes(bytes: number): string {
    if (bytes <= 0) return "";
    const megabytes = bytes / (1024 * 1024);
    return megabytes >= 1024
        ? `${(megabytes / 1024).toFixed(2)} GB`
        : `${Math.max(1, Math.round(megabytes))} MB`;
}

function formatDate(value: string, locale: string): string {
    if (!value) return "—";
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? value : date.toLocaleString(locale);
}

export function BackupSettingsCard() {
    const {t, i18n} = useTranslation(["settings", "common", "credentials", "hosts"]);
    const queryClient = useQueryClient();
    const {data: hosts} = useHosts();
    const {data: credentials} = useCredentials();
    const {data: groups} = useGroups();
    const {data: keys} = useKeys();

    const [serverMode, setServerMode] = useState<"saved" | "manual">("saved");
    const [savedHostId, setSavedHostId] = useState("");
    const [savedCredentialId, setSavedCredentialId] = useState(HOST_CREDENTIAL);
    const [manualHost, setManualHost] = useState("");
    const [manualPort, setManualPort] = useState(22);
    const [manualUsername, setManualUsername] = useState("");
    const [manualCredentialId, setManualCredentialId] = useState("");

    const [includeSecrets, setIncludeSecrets] = useState(false);
    const [encryptBackup, setEncryptBackup] = useState(false);
    const [backupPassword, setBackupPassword] = useState("");
    const [backupPasswordConfirm, setBackupPasswordConfirm] = useState("");
    const [creating, setCreating] = useState(false);
    const [createStatus, setCreateStatus] = useState<string | null>(null);
    const [createError, setCreateError] = useState<string | null>(null);

    const [backups, setBackups] = useState<BackupFileInfo[]>([]);
    const [listLoading, setListLoading] = useState(false);
    const [selectedBackup, setSelectedBackup] = useState("");
    const [restorePassword, setRestorePassword] = useState("");
    const [checkingPlan, setCheckingPlan] = useState(false);
    const [comparison, setComparison] = useState<BackupComparison | null>(null);
    const [confirmOpen, setConfirmOpen] = useState(false);
    const [restoring, setRestoring] = useState(false);
    const [restoreStatus, setRestoreStatus] = useState<string | null>(null);
    const [restoreError, setRestoreError] = useState<string | null>(null);
    const [deleteTarget, setDeleteTarget] = useState<BackupFileInfo | null>(null);
    const [deleting, setDeleting] = useState(false);
    const [deleteStatus, setDeleteStatus] = useState<string | null>(null);
    const [deleteError, setDeleteError] = useState<string | null>(null);

    const savedHosts = hosts || [];
    const allCredentials = credentials || [];
    const allGroups = groups || [];
    const allKeys = keys || [];
    const selectedBackupInfo = backups.find((item) => item.name === selectedBackup);

    const connectionKey = useMemo(() => [
        serverMode,
        savedHostId,
        savedCredentialId,
        manualHost,
        manualPort,
        manualUsername,
        manualCredentialId,
    ].join("|"), [serverMode, savedHostId, savedCredentialId, manualHost, manualPort, manualUsername, manualCredentialId]);

    useEffect(() => {
        setBackups([]);
        setSelectedBackup("");
        setRestorePassword("");
        setComparison(null);
        setConfirmOpen(false);
        setRestoreStatus(null);
        setRestoreError(null);
        setDeleteTarget(null);
        setDeleteStatus(null);
        setDeleteError(null);
    }, [connectionKey]);

    const buildConnection = (): SSHConnectionConfig | null => {
        if (serverMode === "saved") {
            const host = savedHosts.find((item) => item.id === savedHostId);
            if (!host) return null;
            const hostAuth = resolveHostAuthentication(host, allKeys, allCredentials, allGroups);
            let auth = hostAuth;
            if (savedCredentialId !== HOST_CREDENTIAL) {
                const credential = allCredentials.find((item) => item.id === savedCredentialId);
                if (!credential) return null;
                const parts = credentialParts(credential);
                auth = {
                    username: hostAuth.username || credential.username || "",
                    password: parts.password || hostAuth.password,
                    privateKey: parts.privateKey || hostAuth.privateKey,
                    privateKeyPassphrase: parts.passphrase || hostAuth.privateKeyPassphrase,
                };
            }
            if (!host.host || !auth.username || (!auth.password && !auth.privateKey)) return null;
            return new SSHConnectionConfig({
                host: host.host,
                port: host.port || 22,
                username: auth.username,
                password: auth.password,
                privateKey: auth.privateKey,
                privateKeyPassphrase: auth.privateKeyPassphrase,
                jumpHosts: resolveJumpHosts(host, savedHosts, allKeys, allCredentials, allGroups),
            });
        }

        const port = Number(manualPort);
        if (!manualHost.trim() || !Number.isInteger(port) || port < 1 || port > 65535) return null;
        const credential = allCredentials.find((item) => item.id === manualCredentialId);
        if (!credential) return null;
        const parts = credentialParts(credential);
        const username = manualUsername.trim() || credential.username || "";
        if (!username || (!parts.password && !parts.privateKey)) return null;
        return new SSHConnectionConfig({
            host: manualHost.trim(),
            port,
            username,
            password: parts.password,
            privateKey: parts.privateKey,
            privateKeyPassphrase: parts.passphrase,
        });
    };

    const connection = buildConnection();
    const shouldEncrypt = includeSecrets || encryptBackup;
    const passwordsValid = backupPassword.length > 0 && backupPassword === backupPasswordConfirm;
    const canCreate = !!connection && !creating && (!shouldEncrypt || passwordsValid);

    const refreshBackups = async (activeConnection: SSHConnectionConfig, quiet = false) => {
        if (!quiet) {
            setListLoading(true);
            setRestoreError(null);
        }
        try {
            const list = await BackupService.ListBackups(activeConnection);
            setBackups(list);
            setSelectedBackup((current) => list.some((item) => item.name === current) ? current : (list[0]?.name || ""));
            return list;
        } catch (listError) {
            if (!quiet) setRestoreError(describeError(listError));
            return null;
        } finally {
            if (!quiet) setListLoading(false);
        }
    };

    const createBackup = async () => {
        const activeConnection = buildConnection();
        if (!activeConnection) return;
        setCreating(true);
        setCreateError(null);
        setCreateStatus(null);
        try {
            const info = await BackupService.CreateBackup(activeConnection, includeSecrets, shouldEncrypt, shouldEncrypt ? backupPassword : "");
            setCreateStatus(t("settings:backup_created", {name: info.name}));
            setBackupPassword("");
            setBackupPasswordConfirm("");
            await refreshBackups(activeConnection, true);
        } catch (createBackupError) {
            setCreateError(describeError(createBackupError));
        } finally {
            setCreating(false);
        }
    };

    const loadBackups = async () => {
        const activeConnection = buildConnection();
        if (!activeConnection) return;
        setRestoreStatus(null);
        await refreshBackups(activeConnection);
    };

    const checkRestore = async () => {
        const activeConnection = buildConnection();
        if (!activeConnection || !selectedBackup) return;
        if (selectedBackupInfo?.hasSecrets && !restorePassword) return;
        setCheckingPlan(true);
        setRestoreError(null);
        setRestoreStatus(null);
        try {
            const plan = await BackupService.CompareBackup(activeConnection, selectedBackup);
            if (plan.equal) {
                setRestoreStatus(t("settings:backup_already_equal", {
                    date: formatDate(plan.remoteCreatedAt, i18n.language),
                }));
                return;
            }
            setComparison(plan);
            setConfirmOpen(true);
        } catch (compareError) {
            setRestoreError(describeError(compareError));
        } finally {
            setCheckingPlan(false);
        }
    };

    const performDelete = async () => {
        if (!deleteTarget) return;
        const activeConnection = buildConnection();
        if (!activeConnection) return;
        setDeleting(true);
        setDeleteError(null);
        setDeleteStatus(null);
        try {
            await BackupService.DeleteBackup(activeConnection, deleteTarget.name);
            const remaining = backups.filter((item) => item.name !== deleteTarget.name);
            setBackups(remaining);
            if (selectedBackup === deleteTarget.name) {
                setSelectedBackup(remaining[0]?.name || "");
                setRestorePassword("");
                setComparison(null);
                setRestoreStatus(null);
                setRestoreError(null);
            }
            setDeleteStatus(t("settings:backup_deleted", {name: deleteTarget.name}));
            setDeleteTarget(null);
        } catch (deleteBackupError) {
            setDeleteError(describeError(deleteBackupError));
            setDeleteTarget(null);
        } finally {
            setDeleting(false);
        }
    };

    const performRestore = async () => {
        const activeConnection = buildConnection();
        if (!activeConnection || !selectedBackup || !comparison) return;
        setRestoring(true);
        setRestoreError(null);
        try {
            const result: RestoreResult = await BackupService.RestoreBackup(
                activeConnection,
                selectedBackup,
                comparison.file.encrypted ? restorePassword : "",
            );
            await Promise.all([
                queryClient.invalidateQueries({queryKey: HOSTS_QUERY_KEY}),
                queryClient.invalidateQueries({queryKey: GROUPS_QUERY_KEY}),
                queryClient.invalidateQueries({queryKey: KEYS_QUERY_KEY}),
                queryClient.invalidateQueries({queryKey: CREDENTIALS_QUERY_KEY}),
            ]);
            setConfirmOpen(false);
            setComparison(null);
            setRestorePassword("");
            setRestoreStatus(t("settings:backup_restored", {
                name: result.restoredFrom.name,
                pre: result.preRestoreBackup.name,
            }));
            await refreshBackups(activeConnection, true);
        } catch (restoreBackupError) {
            setConfirmOpen(false);
            setRestoreError(describeError(restoreBackupError));
        } finally {
            setRestoring(false);
        }
    };

    return (
        <SettingsCard title={t("settings:backup_title")} description={t("settings:backup_desc")}>
            <div className="flex flex-col gap-3">
                <span className="text-sm font-semibold text-foreground">{t("settings:backup_server_title")}</span>
                <div className="flex flex-wrap gap-2">
                    <Button
                        type="button"
                        size="sm"
                        variant={serverMode === "saved" ? "default" : "outline"}
                        onClick={() => setServerMode("saved")}
                    >
                        {t("settings:backup_server_saved")}
                    </Button>
                    <Button
                        type="button"
                        size="sm"
                        variant={serverMode === "manual" ? "default" : "outline"}
                        onClick={() => setServerMode("manual")}
                    >
                        {t("settings:backup_server_manual")}
                    </Button>
                </div>

                {serverMode === "saved" ? (
                    <div className="grid gap-3 sm:grid-cols-2">
                        <div className="grid gap-2">
                            <Label>{t("settings:backup_server_host_label")}</Label>
                            <SearchableSelect
                                value={savedHostId}
                                onValueChange={(value) => {
                                    setSavedHostId(value);
                                    setSavedCredentialId(HOST_CREDENTIAL);
                                }}
                                options={savedHosts.map((host) => ({
                                    value: host.id,
                                    label: host.name || `${host.username}@${host.host}:${host.port}`,
                                    searchTerms: [host.name, host.host, host.username, host.group || ""],
                                }))}
                                placeholder={t("settings:backup_server_host_placeholder")}
                                searchPlaceholder={t("search_jump_host", {ns: "hosts"})}
                                emptyLabel={t("no_jump_hosts_found", {ns: "hosts"})}
                            />
                        </div>
                        <div className="grid gap-2">
                            <Label>{t("settings:backup_server_credentials_label")}</Label>
                            <Select value={savedCredentialId} onValueChange={setSavedCredentialId}>
                                <SelectTrigger><SelectValue/></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value={HOST_CREDENTIAL}>{t("settings:backup_server_credentials_host")}</SelectItem>
                                    {allCredentials.map((credential) => (
                                        <SelectItem key={credential.id} value={credential.id}>{credential.name}</SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                        </div>
                    </div>
                ) : (
                    <div className="grid gap-3 sm:grid-cols-2">
                        <div className="grid gap-2">
                            <Label htmlFor="backup-manual-host">{t("settings:backup_server_host_field")}</Label>
                            <Input
                                id="backup-manual-host"
                                value={manualHost}
                                autoComplete="off"
                                spellCheck={false}
                                onChange={(event) => setManualHost(event.target.value)}
                            />
                        </div>
                        <div className="grid gap-2">
                            <Label htmlFor="backup-manual-port">{t("settings:backup_server_port_field")}</Label>
                            <Input
                                id="backup-manual-port"
                                type="number"
                                min={1}
                                max={65535}
                                value={manualPort}
                                onChange={(event) => setManualPort(Number(event.target.value))}
                            />
                        </div>
                        <div className="grid gap-2">
                            <Label htmlFor="backup-manual-username">{t("settings:backup_server_username_field")}</Label>
                            <Input
                                id="backup-manual-username"
                                value={manualUsername}
                                autoComplete="username"
                                onChange={(event) => setManualUsername(event.target.value)}
                            />
                        </div>
                        <div className="grid gap-2">
                            <Label>{t("settings:backup_server_credentials_label")}</Label>
                            <Select
                                value={manualCredentialId}
                                onValueChange={(value) => {
                                    setManualCredentialId(value);
                                    const credential = allCredentials.find((item) => item.id === value);
                                    if (!manualUsername && credential?.username) setManualUsername(credential.username);
                                }}
                            >
                                <SelectTrigger><SelectValue/></SelectTrigger>
                                <SelectContent>
                                    {allCredentials.map((credential) => (
                                        <SelectItem key={credential.id} value={credential.id}>{credential.name}</SelectItem>
                                    ))}
                                    {allCredentials.length === 0 && (
                                        <SelectItem value={NO_CREDENTIAL} disabled>
                                            {t("settings:backup_no_credentials")}
                                        </SelectItem>
                                    )}
                                </SelectContent>
                            </Select>
                        </div>
                    </div>
                )}

                <div className="grid gap-1 rounded-lg border border-border bg-muted/40 p-3 text-xs">
                    <span className="font-medium text-foreground">{t("settings:backup_path_title")}</span>
                    <span className="break-all font-mono text-foreground">
                        {connection
                            ? `${connection.username}@${connection.host}:~/.elka-backups`
                            : "~/.elka-backups"}
                    </span>
                    <span className="text-muted-foreground">{t("settings:backup_path_desc")}</span>
                </div>
            </div>

            <div className="my-2 h-px w-full bg-border"/>

            <div className="flex flex-col gap-3">
                <span className="text-sm font-semibold text-foreground">{t("settings:backup_create_title")}</span>
                <p className="text-xs text-muted-foreground">{t("settings:backup_create_desc")}</p>
                <label htmlFor="backup-include-secrets" className="flex cursor-pointer items-start gap-2">
                    <input
                        id="backup-include-secrets"
                        type="checkbox"
                        checked={includeSecrets}
                        onChange={(event) => {
                            const checked = event.target.checked;
                            setIncludeSecrets(checked);
                            if (checked) setEncryptBackup(true);
                        }}
                        className="mt-0.5 size-4 accent-primary"
                    />
                    <span className="flex flex-col">
                        <span className="text-sm text-foreground">{t("settings:backup_include_secrets")}</span>
                        <span className="text-xs text-muted-foreground">{t("settings:backup_include_secrets_desc")}</span>
                    </span>
                </label>
                <label htmlFor="backup-encrypt" className={`flex items-start gap-2 ${includeSecrets ? "cursor-default" : "cursor-pointer"}`}>
                    <input
                        id="backup-encrypt"
                        type="checkbox"
                        checked={shouldEncrypt}
                        disabled={includeSecrets}
                        onChange={(event) => setEncryptBackup(event.target.checked)}
                        className="mt-0.5 size-4 accent-primary"
                    />
                    <span className="flex flex-col">
                        <span className="text-sm text-foreground">{t("settings:backup_encrypt")}</span>
                        <span className="text-xs text-muted-foreground">
                            {includeSecrets
                                ? t("settings:backup_encrypt_forced_desc")
                                : t("settings:backup_encrypt_desc")}
                        </span>
                    </span>
                </label>
                {shouldEncrypt && (
                    <div className="grid gap-3 sm:grid-cols-2">
                        <div className="grid gap-2">
                            <Label htmlFor="backup-password">{t("settings:backup_password_label")}</Label>
                            <PasswordInput
                                id="backup-password"
                                autoComplete="new-password"
                                value={backupPassword}
                                onChange={(event) => setBackupPassword(event.target.value)}
                            />
                        </div>
                        <div className="grid gap-2">
                            <Label htmlFor="backup-password-confirm">{t("settings:backup_password_confirm_label")}</Label>
                            <PasswordInput
                                id="backup-password-confirm"
                                autoComplete="new-password"
                                value={backupPasswordConfirm}
                                onChange={(event) => setBackupPasswordConfirm(event.target.value)}
                            />
                        </div>
                        {backupPasswordConfirm.length > 0 && backupPassword !== backupPasswordConfirm && (
                            <p className="text-xs text-destructive sm:col-span-2">{t("settings:backup_password_mismatch")}</p>
                        )}
                    </div>
                )}
                <div className="flex flex-wrap items-center gap-3">
                    <Button type="button" disabled={!canCreate} onClick={() => void createBackup()}>
                        {creating ? <LoaderCircle className="mr-2 size-4 animate-spin"/> : <HardDriveDownload className="mr-2 size-4"/>}
                        {creating ? t("settings:backup_creating") : t("settings:backup_create_button")}
                    </Button>
                </div>
                {createStatus && <p role="status" className="text-sm text-success">{createStatus}</p>}
                {createError && <p role="alert" className="text-sm text-destructive">{createError}</p>}
            </div>

            <div className="my-2 h-px w-full bg-border"/>

            <div className="flex flex-col gap-3">
                <span className="text-sm font-semibold text-foreground">{t("settings:backup_restore_title")}</span>
                <p className="text-xs text-muted-foreground">{t("settings:backup_restore_desc")}</p>
                <div className="flex flex-wrap items-center gap-3">
                    <Button type="button" variant="outline" disabled={!connection || listLoading} onClick={() => void loadBackups()}>
                        {listLoading
                            ? <LoaderCircle className="mr-2 size-4 animate-spin"/>
                            : <RefreshCw className="mr-2 size-4"/>}
                        {listLoading ? t("settings:backup_list_loading") : t("settings:backup_list_button")}
                    </Button>
                    <span className="text-xs text-muted-foreground">{t("settings:backup_retention_note")}</span>
                </div>

                {backups.length > 0 && (
                    <div className="flex max-h-64 flex-col gap-2 overflow-y-auto">
                        {backups.map((file) => (
                            <div
                                key={file.name}
                                className={`flex items-start gap-3 rounded-lg border p-3 ${selectedBackup === file.name ? "border-primary bg-primary/5" : "border-border"}`}
                            >
                                <label className="flex min-w-0 flex-1 cursor-pointer items-start gap-3">
                                    <input
                                        type="radio"
                                        name="backup-file"
                                        checked={selectedBackup === file.name}
                                        onChange={() => {
                                            setSelectedBackup(file.name);
                                            setRestorePassword("");
                                            setRestoreError(null);
                                            setRestoreStatus(null);
                                        }}
                                        className="mt-1 accent-primary"
                                    />
                                    <span className="flex min-w-0 flex-1 flex-col">
                                        <span className="truncate text-sm font-medium text-foreground">{file.name}</span>
                                        <span className="text-xs text-muted-foreground">
                                            {formatDate(file.createdAt, i18n.language)}
                                            {" · "}
                                            {t("settings:backup_counts", {hosts: file.hosts, groups: file.groups})}
                                            {" · "}
                                            {file.hasSecrets ? t("settings:backup_with_secrets") : t("settings:backup_without_secrets")}
                                            {file.encrypted && ` · ${t("settings:backup_encrypted")}`}
                                            {file.automatic && ` · ${t("settings:backup_automatic")}`}
                                        </span>
                                        {file.hasSecrets && (
                                            <span className="text-xs text-muted-foreground">
                                                {t("settings:backup_counts_secrets", {keys: file.keys, credentials: file.credentials})}
                                            </span>
                                        )}
                                    </span>
                                </label>
                                <div className="flex shrink-0 items-center gap-1">
                                    <span className="text-xs text-muted-foreground">{formatBytes(file.size)}</span>
                                    <Button
                                        type="button"
                                        variant="ghost"
                                        size="icon-sm"
                                        title={t("settings:backup_delete_button")}
                                        aria-label={t("settings:backup_delete_button")}
                                        disabled={restoring || deleting}
                                        onClick={() => {
                                            setDeleteError(null);
                                            setDeleteStatus(null);
                                            setDeleteTarget(file);
                                        }}
                                    >
                                        <Trash2/>
                                    </Button>
                                </div>
                            </div>
                        ))}
                    </div>
                )}
                {deleteStatus && <p role="status" className="text-sm text-success">{deleteStatus}</p>}
                {deleteError && <p role="alert" className="text-sm text-destructive">{deleteError}</p>}

                {!listLoading && backups.length === 0 && restoreStatus === null && restoreError === null && (
                    <p className="text-xs text-muted-foreground">{t("settings:backup_list_empty")}</p>
                )}

                {selectedBackupInfo?.encrypted && (
                    <div className="grid max-w-sm gap-2">
                        <Label htmlFor="backup-restore-password">{t("settings:backup_restore_password_label")}</Label>
                        <PasswordInput
                            id="backup-restore-password"
                            autoComplete="current-password"
                            value={restorePassword}
                            onChange={(event) => setRestorePassword(event.target.value)}
                        />
                    </div>
                )}

                <div className="flex flex-wrap items-center gap-3">
                    <Button
                        type="button"
                        disabled={!connection || !selectedBackup || checkingPlan || restoring || (selectedBackupInfo?.encrypted === true && !restorePassword)}
                        onClick={() => void checkRestore()}
                    >
                        {checkingPlan
                            ? <LoaderCircle className="mr-2 size-4 animate-spin"/>
                            : <CloudDownload className="mr-2 size-4"/>}
                        {checkingPlan ? t("settings:backup_checking") : t("settings:backup_restore_button")}
                    </Button>
                </div>
                {restoreStatus && <p role="status" className="text-sm text-success">{restoreStatus}</p>}
                {restoreError && <p role="alert" className="text-sm text-destructive">{restoreError}</p>}
            </div>

            <ConfirmModal
                isOpen={!!deleteTarget}
                onClose={() => {
                    if (!deleting) setDeleteTarget(null);
                }}
                onConfirm={() => void performDelete()}
                title={t("settings:backup_delete_title")}
                description={t("settings:backup_delete_desc", {name: deleteTarget?.name || ""})}
                confirmText={deleting ? t("settings:backup_deleting") : t("settings:backup_delete_confirm")}
                confirmDisabled={deleting}
            />

            <ConfirmModal
                isOpen={confirmOpen}
                onClose={() => {
                    if (!restoring) {
                        setConfirmOpen(false);
                        setComparison(null);
                    }
                }}
                onConfirm={() => void performRestore()}
                title={t("settings:backup_confirm_title")}
                description={t("settings:backup_confirm_desc")}
                confirmText={restoring ? t("settings:backup_restoring") : t("common:continue")}
                confirmDisabled={restoring}
            >
                {comparison && (
                    <div className="grid gap-1 rounded-md border border-border bg-muted/40 p-3 text-xs text-muted-foreground">
                        <span>{t("settings:backup_confirm_remote", {
                            date: formatDate(comparison.remoteCreatedAt, i18n.language),
                        })}</span>
                        <span>{t("settings:backup_confirm_local", {
                            date: comparison.localUpdatedAt
                                ? formatDate(comparison.localUpdatedAt, i18n.language)
                                : t("settings:backup_confirm_no_local_date"),
                        })}</span>
                        <span className="truncate font-mono" title={comparison.remoteHash}>
                            {t("settings:backup_confirm_hash", {hash: comparison.remoteHash.slice(0, 16)})
                        }</span>
                    </div>
                )}
            </ConfirmModal>
        </SettingsCard>
    );
}
