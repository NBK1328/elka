import { SyntheticEvent, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { HostGroup, ItemType } from "../../../bindings/elka-desktop/backend/internal/services/blob";
import { useCredentials } from "@/hooks/useCredentials";
import { useHosts } from "@/hooks/useHosts";
import { SearchableSelect } from "@/components/ui/searchable-select";
import {
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} from "@/components/ui/select";

const NO_JUMP_HOST = "none";

interface GroupModalProps {
    isOpen: boolean;
    onClose: () => void;
    onSave: (group: HostGroup) => void;
    initialData?: HostGroup | null;
    isSaving: boolean;
}

export function GroupModal({isOpen, onClose, onSave, initialData, isSaving}: GroupModalProps) {
    const {t} = useTranslation(["groups", "common", "hosts"]);
    const [name, setName] = useState("");
    const [credentialId, setCredentialId] = useState("");
    const [jumpHostId, setJumpHostId] = useState("");
    const {data: credentials} = useCredentials();
    const {data: hosts} = useHosts();

    useEffect(() => {
        if (isOpen) {
            setName(initialData?.name || "");
            setCredentialId(initialData?.credentialId || "");
            setJumpHostId(initialData?.jumpHostId || "");
        }
    }, [isOpen, initialData]);

    const handleSubmit = (event: SyntheticEvent<HTMLFormElement>) => {
        event.preventDefault();
        onSave(new HostGroup({
            id: initialData?.id || "",
            type: ItemType.TypeGroup,
            name: name.trim(),
            credentialId: credentialId || undefined,
            jumpHostId: jumpHostId || undefined,
        }));
    };

    return (
        <Dialog open={isOpen} onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-md">
                <DialogHeader>
                    <DialogTitle>{initialData ? t("edit_title") : t("new_title")}</DialogTitle>
                </DialogHeader>
                <form onSubmit={handleSubmit} className="grid gap-4 py-4">
                    <div className="grid gap-2">
                        <Label htmlFor="group-name">{t("name_label")}</Label>
                        <Input
                            id="group-name"
                            autoFocus
                            required
                            value={name}
                            onChange={(event) => setName(event.target.value)}
                        />
                    </div>
                    <div className="grid gap-2">
                        <Label>{t("group_credential_label")}</Label>
                        <Select value={credentialId || "none"} onValueChange={(value) => setCredentialId(value === "none" ? "" : value)}>
                            <SelectTrigger><SelectValue placeholder={t("select_group_credential")}/></SelectTrigger>
                            <SelectContent>
                                <SelectItem value="none">{t("no_group_credential")}</SelectItem>
                                {credentials?.map((credential) => (
                                    <SelectItem key={credential.id} value={credential.id}>{credential.name}</SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        <p className="text-xs text-muted-foreground">{t("group_credential_help")}</p>
                    </div>
                    <div className="grid gap-2">
                        <Label>{t("group_jump_host_label")}</Label>
                        <SearchableSelect
                            value={jumpHostId || NO_JUMP_HOST}
                            onValueChange={(value) => setJumpHostId(value === NO_JUMP_HOST ? "" : value)}
                            options={[
                                {value: NO_JUMP_HOST, label: t("no_group_jump_host")},
                                ...(hosts || []).map((host) => ({
                                    value: host.id,
                                    label: host.name || `${host.username}@${host.host}:${host.port}`,
                                    searchTerms: [
                                        host.name,
                                        host.host,
                                        `${host.host}:${host.port}`,
                                        host.username,
                                        host.group || "",
                                    ],
                                })),
                            ]}
                            placeholder={t("select_group_jump_host")}
                            searchPlaceholder={t("search_jump_host", {ns: "hosts"})}
                            emptyLabel={t("no_jump_hosts_found", {ns: "hosts"})}
                        />
                        <p className="text-xs text-muted-foreground">{t("group_jump_host_help")}</p>
                    </div>
                    <div className="flex justify-end gap-2">
                        <Button type="button" variant="outline" onClick={onClose} disabled={isSaving}>
                            {t("cancel", {ns: "common"})}
                        </Button>
                        <Button type="submit" disabled={isSaving || !name.trim()}>
                            {isSaving ? t("saving", {ns: "common"}) : t("save")}
                        </Button>
                    </div>
                </form>
            </DialogContent>
        </Dialog>
    );
}
