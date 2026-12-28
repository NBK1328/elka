import { Server, Key, KeyRound, FolderTree, Settings, Activity } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useUIStore, ViewType } from "@/store/uiStore";
import { cn } from "@/lib/utils";
import { useTranslation } from "react-i18next";
import { ServerMetricsPanel } from "@/components/layout/ServerMetricsPanel";
import type { ReactNode } from "react";
import { useState } from "react";
import { useSessionStore } from "@/store/sessionStore";
import { Service as MonitoringService } from "../../../bindings/elka-desktop/backend/internal/monitoring";
import { SettingsService } from "../../../bindings/elka-desktop/backend/internal/services/settings";
import { handleAppError } from "@/lib/error";
import { toast } from "sonner";

interface SidebarItemProps {
    title: string;
    active: boolean;
    onClick: () => void;
    children: ReactNode;
    indicatorClassName?: string;
}

function SidebarItem({title, active, onClick, children, indicatorClassName}: SidebarItemProps) {
    const [isHovered, setIsHovered] = useState(false);
    // A click selects the view the pointer is already over, and a label hanging over the view it
    // just opened reads worse than no label. The click hides the tooltip outright; the state lives
    // until the pointer returns, so walking to another item shows that item's label as usual.
    const [dismissed, setDismissed] = useState(false);

    const show = isHovered && !dismissed;

    return (
        <div
            className="sidebar-tooltip-parent group relative"
            // Every tooltip here is the span below; the native title tooltip has been left off the
            // button because it lingers over the view the click just opened. Hover alone drives the
            // span, and focus shows it only via keyboard (see main.css), so a click cannot clamp
            // the label over the content the click navigated to.
            onPointerEnter={() => {setDismissed(false); setIsHovered(true);}}
            onPointerLeave={() => setIsHovered(false)}
        >
            <Button
                variant={active ? "secondary" : "ghost"}
                size="icon"
                onClick={() => {setDismissed(true); onClick();}}
                className="wails-no-drag"
                aria-label={title}
            >
                {children}
                {indicatorClassName && (
                    <span className={cn("absolute right-1 top-1 size-2 rounded-full border border-sidebar", indicatorClassName)}/>
                )}
            </Button>
            <span
                role="tooltip"
                className="sidebar-tooltip pointer-events-none absolute left-full top-1/2 z-[100] ml-2 -translate-y-1/2 whitespace-nowrap rounded-md border border-border bg-popover px-2 py-1 text-xs text-popover-foreground shadow-md transition-opacity"
                style={{opacity: show ? 1 : 0}}
            >
                {title}
            </span>
        </div>
    );
}

export function Sidebar() {
    const {t} = useTranslation(["hosts", "keys", "credentials", "groups", "settings"]);
    const {activeView, setActiveView, isSidebarVisible, setSelectedHostGroup} = useUIStore();
    const {sessions, activeSessionId, workspaces, activeWorkspaceID} = useSessionStore();

    const openMonitoring = async () => {
        const workspace = activeWorkspaceID ? workspaces.find((item) => item.id === activeWorkspaceID) : null;
        const sessionID = workspace?.activeSessionId || activeSessionId || sessions[0]?.id;
        const session = sessions.find((item) => item.id === sessionID);
        if (!session) {
            toast.error(t("monitoring_no_session", {ns: "settings"}));
            return;
        }
        try {
            const settings = await SettingsService.GetSettings();
            await MonitoringService.Open(session.id, session.title || session.config.host, settings.monitorDebugLog === true);
        } catch (error) {
            handleAppError(error);
        }
    };

    return (
        // Only the width is animated: the content lives in an inner block of fixed width, so icons and
        // metrics never squeeze together with the panel, and tooltips can still stick out past its
        // edge while the panel is open. The content fades on the same duration as the panel and
        // slightly later, otherwise the icons vanish before the panel has finished collapsing.
        <aside
            className={cn(
                "wails-no-drag relative z-30 flex shrink-0 flex-col",
                "transition-[width] duration-200 ease-out motion-reduce:transition-none",
                isSidebarVisible ? "w-14" : "w-0 overflow-hidden border-r-0"
            )}
            aria-hidden={!isSidebarVisible}
        >
            <div className="pointer-events-none absolute inset-0 rounded-t-xl bg-sidebar" aria-hidden="true"/>

            {/* Bottom items keep the same offset from the bottom edge of the tab at any tab height: the value
                is derived from --tab-height in main.css. */}
            <div className={cn(
                "relative z-10 flex h-full w-14 shrink-0 flex-col items-center justify-between pb-[var(--sidebar-bottom)] pt-2",
                // Slides out to the left and fades on the same duration as the panel, with a delay on
                // the way out so the icons do not disappear before the panel has finished collapsing.
                "transition-[opacity,transform] duration-200 ease-out motion-reduce:transition-none",
                isSidebarVisible ? "opacity-100 delay-100" : "pointer-events-none -translate-x-full opacity-0 delay-0"
            )}>
            {/* Icons and metrics share one group, but their widths differ: the panel width must not
                    stretch the icon list, or the icons drift off centre. */}
                <div className="flex flex-col items-center gap-3">
                    <nav className="flex flex-col items-center gap-2">
                        <SidebarItem
                            title={t("page_title", {ns: "hosts"})}
                            active={activeView === ViewType.Hosts}
                            onClick={() => {
                                setSelectedHostGroup(null);
                                setActiveView(ViewType.Hosts);
                            }}
                        >
                            <Server className="size-5"/>
                        </SidebarItem>

                        <SidebarItem
                            title={t("page_title", {ns: "groups"})}
                            active={activeView === ViewType.Groups}
                            onClick={() => setActiveView(ViewType.Groups)}
                        >
                            <FolderTree className="size-5"/>
                        </SidebarItem>

                        <SidebarItem
                            title={t("page_title", {ns: "keys"})}
                            active={activeView === ViewType.Keys}
                            onClick={() => setActiveView(ViewType.Keys)}
                        >
                            <Key className="size-5"/>
                        </SidebarItem>

                        <SidebarItem
                            title={t("page_title", {ns: "credentials"})}
                            active={activeView === ViewType.Credentials}
                            onClick={() => setActiveView(ViewType.Credentials)}
                        >
                            <KeyRound className="size-5"/>
                        </SidebarItem>
                    </nav>

                    {/* Metrics sit under the last icon rather than at the bottom edge, so they stay next to the tab
                        they belong to. */}
                    <ServerMetricsPanel/>
                </div>

                <nav className="flex flex-col items-center gap-2">
                    <SidebarItem
                        title={t("monitoring_title", {ns: "settings"})}
                        active={false}
                        onClick={() => void openMonitoring()}
                    >
                        <Activity className="size-5"/>
                    </SidebarItem>

                    <SidebarItem
                        title={t("page_title", {ns: "settings"})}
                        active={activeView === ViewType.Settings}
                        onClick={() => setActiveView(ViewType.Settings)}
                    >
                        <Settings className="size-5"/>
                    </SidebarItem>
                </nav>
            </div>
        </aside>
    );
}
