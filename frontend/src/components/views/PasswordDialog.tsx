import { useEffect, useState, type SyntheticEvent } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { PasswordInput } from "@/components/ui/password-input";
import { handleAppError } from "@/lib/error";
import { AuthService } from "../../../bindings/elka-desktop/backend/internal/services/auth";

interface PasswordDialogProps {
    open: boolean;
    mode: "change" | "set";
    onClose: () => void;
    onChanged: () => void;
}

export function PasswordDialog({open, mode, onClose, onChanged}: PasswordDialogProps) {
    const {t} = useTranslation(["settings", "common"]);
    const [currentPassword, setCurrentPassword] = useState("");
    const [newPassword, setNewPassword] = useState("");
    const [confirmPassword, setConfirmPassword] = useState("");
    const [error, setError] = useState<string | null>(null);
    const [isSaving, setIsSaving] = useState(false);

    useEffect(() => {
        if (!open) return;
        setCurrentPassword("");
        setNewPassword("");
        setConfirmPassword("");
        setError(null);
    }, [open, mode]);

    const handleSubmit = async (event: SyntheticEvent<HTMLFormElement>) => {
        event.preventDefault();
        if (newPassword !== confirmPassword) {
            setError(t("password_mismatch"));
            return;
        }
        setError(null);
        setIsSaving(true);
        try {
            if (mode === "change") {
                await AuthService.ChangePassword(currentPassword, newPassword);
                toast.success(t("password_changed"));
            } else {
                await AuthService.SetPassword(newPassword);
                toast.success(t("password_set_success"));
            }
            onChanged();
            onClose();
        } catch (submitError) {
            handleAppError(submitError);
        } finally {
            setIsSaving(false);
        }
    };

    return (
        <Dialog open={open} onOpenChange={(isOpen) => !isOpen && onClose()}>
            <DialogContent className="sm:max-w-sm">
                <DialogHeader>
                    <DialogTitle>
                        {mode === "change" ? t("password_change_title") : t("password_set_title")}
                    </DialogTitle>
                </DialogHeader>
                <form onSubmit={handleSubmit} className="space-y-4">
                    {mode === "change" && (
                        <div className="grid gap-2">
                            <Label htmlFor="password-current">{t("password_current_label")}</Label>
                            <PasswordInput
                                id="password-current"
                                autoFocus
                                autoComplete="current-password"
                                value={currentPassword}
                                onChange={(event) => setCurrentPassword(event.target.value)}
                                required
                            />
                        </div>
                    )}
                    <div className="grid gap-2">
                        <Label htmlFor="password-new">{t("password_new_label")}</Label>
                        <PasswordInput
                            id="password-new"
                            autoFocus={mode === "set"}
                            autoComplete="new-password"
                            value={newPassword}
                            onChange={(event) => setNewPassword(event.target.value)}
                            required
                        />
                    </div>
                    <div className="grid gap-2">
                        <Label htmlFor="password-confirm">{t("password_confirm_label")}</Label>
                        <PasswordInput
                            id="password-confirm"
                            autoComplete="new-password"
                            value={confirmPassword}
                            onChange={(event) => setConfirmPassword(event.target.value)}
                            required
                        />
                    </div>
                    {error && <p className="text-xs text-destructive">{error}</p>}
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose} disabled={isSaving}>
                            {t("cancel", {ns: "common"})}
                        </Button>
                        <Button
                            type="submit"
                            disabled={
                                isSaving ||
                                !newPassword ||
                                !confirmPassword ||
                                (mode === "change" && !currentPassword)
                            }
                        >
                            {isSaving ? t("saving", {ns: "common"}) : t("save", {ns: "common"})}
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
