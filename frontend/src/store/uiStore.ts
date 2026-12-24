import { create } from "zustand";
import { getInitialAppearance, resolveAppFontFamily } from "@/lib/appearance";
import type { AppearanceSettings } from "@/lib/appearance";
import { resolveTerminalFontFamily } from "@/lib/terminalFont";
import { isSessionRestoreEnabled, setSessionRestoreEnabled } from "@/lib/sessionSnapshot";
import { readInputBroadcastWorkspaceID, writeInputBroadcastWorkspaceID } from "@/lib/inputBroadcast";
import type { SplitPlacement } from "@/store/sessionStore";

export enum ViewType {
    Hosts = "hosts",
    Keys = "keys",
    Credentials = "credentials",
    Groups = "groups",
    Settings = "settings",
    Terminal = "terminal",
}

export type HostViewMode = "cards" | "list" | "tree";

/**
 * Where a session dragged out of the top tab bar would land in the split workspace. TitleBar writes
 * it while the pointer moves and TerminalStack renders it, and the two live in different branches of
 * the tree, so the store is the only thing they share.
 */
export interface PaneDropPreview {
    sessionID: string;
    paneID: string;
    placement: SplitPlacement;
}

interface UIState {
    activeView: ViewType;
    isSidebarVisible: boolean;
    showHostGroups: boolean;
    showSidebarToggle: boolean;
    serverMetrics: boolean;
    /**
     * Сбрасывать ли дублирование ввода при перезапуске и уходе с разделённого экрана.
     *
     * Значение по умолчанию включено: забытый режим не должен отправить команду на чужой сервер.
     * Выключение оставляет выбранное состояние на время переключений и перезапуска.
     */
    inputBroadcastProtection: boolean;
    /**
     * Поднимать ли вкладки прошлого запуска.
     *
     * Флаг живёт рядом со снимком, который он охраняет: включение без снимка и снимок без флага —
     * одно и то же поле, и держать их в разных местах значило бы получить вкладки, о которых
     * пользователь не просил, или настройку, которая ничего не делает.
     */
    restoreSessions: boolean;
    selectedHostGroup: string | null;
    hostViewMode: HostViewMode;
    groupViewMode: HostViewMode;
    appearance: AppearanceSettings;
    paneDropPreview: PaneDropPreview | null;
    /**
     * Разделённый экран, в котором включено дублирование ввода во все панели.
     *
     * Это runtime-настройка и в снимок вкладок она не попадает. При включённой защите сбрасывается
     * при перезапуске и уходе с разделённого экрана; при выключенной — переживает переключения и
     * хранится отдельно, пока пользователь сам не выключит дублирование или защиту.
     */
    inputBroadcastWorkspaceID: string | null;
    setActiveView: (view: ViewType) => void;
    setShowHostGroups: (show: boolean) => void;
    setShowSidebarToggle: (show: boolean) => void;
    setServerMetrics: (enabled: boolean) => void;
    setRestoreSessions: (enabled: boolean) => void;
    setSelectedHostGroup: (group: string | null) => void;
    setHostViewMode: (mode: HostViewMode) => void;
    setGroupViewMode: (mode: HostViewMode) => void;
    setAppearance: (appearance: AppearanceSettings) => void;
    /** Accepts an updater so a drag can skip the update while the placement stays the same. */
    setPaneDropPreview: (preview: PaneDropPreview | null | ((current: PaneDropPreview | null) => PaneDropPreview | null)) => void;
    setInputBroadcastProtection: (enabled: boolean) => void;
    toggleInputBroadcast: (workspaceID: string) => void;
    clearInputBroadcast: () => void;
    toggleSidebar: () => void;
}

export const useUIStore = create<UIState>((set, get) => ({
    activeView: ViewType.Hosts,
    isSidebarVisible: true,
    showHostGroups: true,
    showSidebarToggle: true,
    serverMetrics: true,
    inputBroadcastProtection: true,
    restoreSessions: isSessionRestoreEnabled(),
    selectedHostGroup: null,
    hostViewMode: "cards",
    groupViewMode: "tree",
    appearance: getInitialAppearance(),
    paneDropPreview: null,
    inputBroadcastWorkspaceID: null,
    setActiveView: (view) => {
        set({activeView: view});
        if (view !== ViewType.Terminal && get().inputBroadcastProtection) get().clearInputBroadcast();
    },
    setShowHostGroups: (show) => set({showHostGroups: show}),
    // Without the toggle button the sidebar has to stay visible, otherwise there is no way to bring it back.
    setServerMetrics: (enabled) => set({serverMetrics: enabled}),
    setRestoreSessions: (enabled) => {
        setSessionRestoreEnabled(enabled);
        set({restoreSessions: enabled});
    },
    setShowSidebarToggle: (show) => set((state) => ({
        showSidebarToggle: show,
        isSidebarVisible: show ? state.isSidebarVisible : true,
    })),
    setSelectedHostGroup: (group) => set({selectedHostGroup: group}),
    setHostViewMode: (mode) => set({hostViewMode: mode}),
    setGroupViewMode: (mode) => set({groupViewMode: mode}),
    setAppearance: (appearance) => set({
        appearance: {
            ...appearance,
            // A font saved by an older build, or one that has since been dropped from the list, would
            // leave the settings dropdown blank. The terminal case matters twice over, because a grid
            // that cannot match its glyphs is unreadable.
            appFontFamily: resolveAppFontFamily(appearance.appFontFamily),
            terminalFontFamily: resolveTerminalFontFamily(appearance.terminalFontFamily),
        },
    }),
    setPaneDropPreview: (paneDropPreview) => set((state) => ({
        paneDropPreview: typeof paneDropPreview === "function" ? paneDropPreview(state.paneDropPreview) : paneDropPreview,
    })),
    setInputBroadcastProtection: (enabled) => {
        if (enabled) {
            set({inputBroadcastProtection: true});
            get().clearInputBroadcast();
            return;
        }
        const current = get().inputBroadcastWorkspaceID;
        set({inputBroadcastProtection: false});
        if (current) {
            writeInputBroadcastWorkspaceID(current);
            return;
        }
        const stored = readInputBroadcastWorkspaceID();
        if (stored) set({inputBroadcastWorkspaceID: stored});
    },
    toggleInputBroadcast: (workspaceID) => set((state) => {
        const nextWorkspaceID = state.inputBroadcastWorkspaceID === workspaceID ? null : workspaceID;
        if (!state.inputBroadcastProtection) writeInputBroadcastWorkspaceID(nextWorkspaceID);
        return {inputBroadcastWorkspaceID: nextWorkspaceID};
    }),
    clearInputBroadcast: () => {
        if (get().inputBroadcastWorkspaceID !== null) set({inputBroadcastWorkspaceID: null});
        writeInputBroadcastWorkspaceID(null);
    },
    toggleSidebar: () => set((state) => ({isSidebarVisible: !state.isSidebarVisible})),
}));
