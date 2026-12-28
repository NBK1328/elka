import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowDownToLine, LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from "@/components/ui/dialog";
import { Progress } from "@/components/ui/progress";
import { AppEvent } from "@/lib/events";
import { Events } from "@wailsio/runtime";
import { AppSettings, SettingsService } from "../../../bindings/elka-desktop/backend/internal/services/settings";
import { UpdateInfo, UpdaterService } from "../../../bindings/elka-desktop/backend/internal/services/updater";

type Stage = "available" | "downloading" | "installing";

// The startup check runs once per application launch. Both the promise and the "already handled"
// flag live outside React so a StrictMode remount or locking and unlocking the vault cannot trigger
// a second check or bring the dialog back.
let startupCheck: Promise<UpdateInfo | null> | null = null;
let startupPromptHandled = false;

function checkStartupUpdate(): Promise<UpdateInfo | null> {
    if (!startupCheck) {
        startupCheck = (async () => {
            const settings = await SettingsService.GetSettings();
            if (settings.showUpdateNotifications === false) return null;
            const latest = await UpdaterService.CheckForUpdates();
            return latest?.isAvailable ? latest : null;
        })();
    }
    return startupCheck;
}

function describeError(error: unknown): string {
    if (typeof error === "string") return error;
    const message = (error as {message?: string} | null)?.message;
    return message || String(error);
}

interface UpdateAvailableDialogProps {
    isUnlocked: boolean;
}

export function UpdateAvailableDialog({isUnlocked}: UpdateAvailableDialogProps) {
    const {t} = useTranslation(["update", "common"]);
    const [visible, setVisible] = useState(false);
    const [info, setInfo] = useState<UpdateInfo | null>(null);
    const [stage, setStage] = useState<Stage>("available");
    const [error, setError] = useState<string | null>(null);
    const [dismissing, setDismissing] = useState(false);
    const [neverShowAgain, setNeverShowAgain] = useState(false);
    const [progress, setProgress] = useState({downloaded: 0, total: 0, percent: 0});

    useEffect(() => {
        if (!isUnlocked) return;
        let active = true;
        checkStartupUpdate()
            .then((latest) => {
                if (!active || !latest || startupPromptHandled) return;
                startupPromptHandled = true;
                setInfo(latest);
                setStage("available");
                setError(null);
                setNeverShowAgain(false);
                setProgress({downloaded: 0, total: 0, percent: 0});
                setVisible(true);
            })
            .catch((checkError) => {
                if (active) console.warn("startup update check failed", checkError);
            });
        return () => {
            active = false;
        };
    }, [isUnlocked]);

    useEffect(() => {
        const unsubscribe = Events.On(AppEvent.UpdaterProgress, (event) => {
            setProgress(event.data);
        });
        return () => unsubscribe();
    }, []);

    const busy = stage !== "available";

    const downloadAndInstall = async () => {
        setStage("downloading");
        setError(null);
        setProgress({downloaded: 0, total: 0, percent: 0});
        try {
            await UpdaterService.DownloadUpdate();
            setStage("installing");
            await UpdaterService.ApplyAndRestart();
        } catch (updateError) {
            setStage("available");
            setError(describeError(updateError));
        }
    };

    const closeDialog = async () => {
        if (busy) return;
        if (!neverShowAgain) {
            setVisible(false);
            return;
        }
        setDismissing(true);
        setError(null);
        try {
            const current = await SettingsService.GetSettings();
            await SettingsService.SaveSettings(new AppSettings({...current, showUpdateNotifications: false}));
            setVisible(false);
        } catch (dismissError) {
            setError(describeError(dismissError));
        } finally {
            setDismissing(false);
        }
    };

    if (!info) return null;

    return (
        <Dialog open={visible}>
            <DialogContent
                showCloseButton={false}
                className="max-h-[85vh] overflow-y-auto sm:max-w-lg"
                onEscapeKeyDown={(event) => event.preventDefault()}
                onInteractOutside={(event) => event.preventDefault()}
            >
                <DialogHeader>
                    <DialogTitle>{t("update:notification_title", {version: info.latestVersion})}</DialogTitle>
                    <DialogDescription>
                        {t("update:notification_current", {version: info.currentVersion || "—"})}
                    </DialogDescription>
                </DialogHeader>

                {info.notes && (
                    <div className="flex flex-col gap-1.5">
                        <span className="text-xs font-medium text-foreground">{t("update:notification_whats_new")}</span>
                        <div className="max-h-64 overflow-y-auto rounded-lg border border-border bg-muted/40 p-3">
                            <p className="whitespace-pre-wrap text-xs text-muted-foreground">{info.notes}</p>
                        </div>
                    </div>
                )}

                {info.releaseUrl && (
                    <a
                        href={info.releaseUrl}
                        target="_blank"
                        rel="noreferrer"
                        className="text-xs text-primary underline-offset-4 hover:underline"
                    >
                        {t("update:release_notes_link")}
                    </a>
                )}

                {!info.assetUrl && (
                    <p className="text-xs text-destructive">{t("update:no_asset")}</p>
                )}

                {busy && (
                    <div className="flex flex-col gap-2">
                        <Progress value={stage === "installing" ? 100 : progress.percent}/>
                        <span className="text-xs text-muted-foreground">
                            {stage === "installing"
                                ? t("update:installing")
                                : t("update:downloading_progress", {percent: Math.round(progress.percent)})}
                        </span>
                    </div>
                )}

                {error && <p role="alert" className="text-sm text-destructive">{error}</p>}

                <label htmlFor="update-never-show-again" className="flex cursor-pointer items-center gap-2 text-sm text-muted-foreground">
                    <input
                        id="update-never-show-again"
                        type="checkbox"
                        checked={neverShowAgain}
                        disabled={busy || dismissing}
                        onChange={(event) => setNeverShowAgain(event.target.checked)}
                        className="size-4 accent-primary"
                    />
                    {t("update:notification_never_show")}
                </label>

                <DialogFooter>
                    <Button variant="outline" disabled={busy || dismissing} onClick={() => void closeDialog()}>
                        {t("close", {ns: "common"})}
                    </Button>
                    <Button disabled={busy || dismissing || !info.assetUrl} onClick={() => void downloadAndInstall()}>
                        {busy
                            ? <LoaderCircle className="mr-2 size-4 animate-spin"/>
                            : <ArrowDownToLine className="mr-2 size-4"/>}
                        {stage === "installing"
                            ? t("update:installing")
                            : stage === "downloading"
                                ? t("update:downloading")
                                : t("update:download_and_install")}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
