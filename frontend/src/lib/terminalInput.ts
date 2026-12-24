import { terminalInputTargets } from "@/store/sessionStore";

/**
 * Terminals register here the one function that writes directly into their SSH session.
 *
 * xterm only ever sees the key events that land on its own hidden textarea, and that element does not
 * hold the focus in every layout: a split pane, a tab group or the pane header can all leave the focus
 * somewhere else, and then the shortcut never reaches the terminal. Going through this registry lets a
 * shortcut find the session on its own, so it behaves the same in a lone tab, inside a group and in
 * every pane of a split workspace.
 */
type SendInput = (data: string) => void;

const senders = new Map<string, SendInput>();

export function registerTerminalInput(sessionID: string, send: SendInput): () => void {
    senders.set(sessionID, send);

    return () => {
        // A reconnect remounts the instance, so the late cleanup of the old one must not drop the
        // sender the new one has already put in place.
        if (senders.get(sessionID) === send) senders.delete(sessionID);
    };
}

export function hasTerminalInput(sessionID: string): boolean {
    return senders.has(sessionID);
}

/**
 * Sends input to its session, and to every pane of the split workspace when input broadcast is on.
 *
 * The senders are direct SSH writers, not this function: delivering the same chunk to each target
 * must not make a target broadcast it again and multiply the input. The source pane is one of the
 * targets, so it behaves exactly like every other pane; whichever pane received the input dispatches
 * it to the rest, and no pane has to be chosen as the master.
 *
 * `broadcast` is false for data xterm generated on its own in response to server output — cursor
 * position reports, device attributes, focus reports. Those still belong to their own session, but
 * sending them to every peer turns each terminal's answer into input for the others and can spin an
 * endless output/input loop that grows memory until the window is closed.
 */
export function sendTerminalInput(sessionID: string, data: string, broadcast = true): void {
    const targets = broadcast ? terminalInputTargets(sessionID) : [sessionID];
    for (const targetID of targets) {
        senders.get(targetID)?.(data);
    }
}