/**
 * Where the broadcast input switch was left when its safety protection is disabled.
 *
 * The value never reaches the session snapshot: tab layouts are restored without any runtime safety
 * switch. It is only kept while the user explicitly turns the protection off, so turning the
 * protection back on removes it immediately.
 */
const INPUT_BROADCAST_STORAGE_KEY = "elka.inputBroadcastWorkspace";

export function readInputBroadcastWorkspaceID(): string | null {
    try {
        return localStorage.getItem(INPUT_BROADCAST_STORAGE_KEY) || null;
    } catch (error) {
        console.warn("could not read the input broadcast workspace", error);
        return null;
    }
}

export function writeInputBroadcastWorkspaceID(workspaceID: string | null): void {
    try {
        if (workspaceID) {
            localStorage.setItem(INPUT_BROADCAST_STORAGE_KEY, workspaceID);
        } else {
            localStorage.removeItem(INPUT_BROADCAST_STORAGE_KEY);
        }
    } catch (error) {
        console.warn("could not save the input broadcast workspace", error);
    }
}
