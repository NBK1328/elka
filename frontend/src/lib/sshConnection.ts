import { CredentialKind, Host, HostGroup, JumpHopMode, JumpHostHop, SavedCredential, SavedKey } from "../../bindings/elka-desktop/backend/internal/services/blob";
import { SSHJumpHostConfig, SSHPortForward } from "../../bindings/elka-desktop/backend/internal/services/ssh";
import { credentialParts } from "@/lib/credentials";

export function resolveHostAuthentication(
    host: Host,
    keys: SavedKey[] = [],
    credentials: SavedCredential[] = [],
    groups: HostGroup[] = [],
) {
    const localCombined = credentials.find((credential) => credential.id === host.credentialId);
    const group = groups.find((item) => item.name.trim().toLocaleLowerCase() === host.group?.trim().toLocaleLowerCase());
    const inheritedCredential = credentials.find((credential) => credential.id === group?.credentialId);
    const combined = host.credentialId ? localCombined : inheritedCredential;
    const passwordCredential = credentials.find((credential) => credential.id === host.passwordCredentialId);
    const passphraseCredential = credentials.find((credential) => credential.id === host.passphraseCredentialId);
    const privateKeyCredential = credentials.find((credential) => credential.id === host.privateKeyCredentialId);
    const key = keys.find((savedKey) => savedKey.id === host.keyId);

    const password = host.password ||
        passwordCredential?.password ||
        (passwordCredential?.kind === CredentialKind.CredentialKindPassword ? passwordCredential.secret : "") ||
        combined?.password ||
        (combined?.kind === CredentialKind.CredentialKindPassword ? combined.secret : "") || "";

    const privateKeyPassphrase = host.usePasswordAsPassphrase
        ? password
        : host.passphrase ||
            passphraseCredential?.passphrase ||
            (passphraseCredential?.kind === CredentialKind.CredentialKindPassphrase ? passphraseCredential.secret : "") ||
            combined?.passphrase ||
            (combined?.kind === CredentialKind.CredentialKindPassphrase ? combined.secret : "") || "";

    const privateKey = privateKeyCredential?.privateKey ||
        (privateKeyCredential?.kind === CredentialKind.CredentialKindPrivateKey ? privateKeyCredential.secret : "") ||
        key?.privateKey ||
        combined?.privateKey ||
        (combined?.kind === CredentialKind.CredentialKindPrivateKey ? combined.secret : "") ||
        "";

    return {
        username: host.username || passwordCredential?.username || combined?.username || "",
        password,
        privateKey,
        privateKeyPassphrase,
    };
}

interface HostAuthentication {
    username: string;
    password: string;
    privateKey: string;
    privateKeyPassphrase: string;
}

/** A saved credential on its own, without a host record around it: the credentials a jump hop picks. */
function resolveCredentialAuthentication(credential: SavedCredential): HostAuthentication {
    const parts = credentialParts(credential);
    return {
        username: credential.username || "",
        password: parts.password || "",
        privateKey: parts.privateKey || "",
        privateKeyPassphrase: parts.passphrase || "",
    };
}

/** The part of the authentication the server actually checks. */
function authenticationSecret(auth: HostAuthentication) {
    return auth.password || auth.privateKey;
}

/**
 * Credentials chosen for one hop win over the ones the hop would have used on its own, and they
 * fill in a blank login but never overwrite the one already spelled out on the host.
 */
function withCredential(auth: HostAuthentication, credential: SavedCredential | undefined): HostAuthentication {
    if (!credential) return auth;
    const selected = resolveCredentialAuthentication(credential);
    return {
        username: auth.username || selected.username,
        password: selected.password || auth.password,
        privateKey: selected.privateKey || auth.privateKey,
        privateKeyPassphrase: selected.privateKeyPassphrase || auth.privateKeyPassphrase,
    };
}

/**
 * Only an explicitly manual hop is an address typed by hand.
 */
function isManualHop(hop: JumpHostHop) {
    return hop.mode === JumpHopMode.JumpHopManual;
}

/**
 * Хосты, в цепочках которых стоит этот хост шагом.
 *
 * Нужен перед удалением: без него цепочка молча укорачивается, и вкладка начинает идти напрямую к
 * цели — то есть в обход джампа, или падает, если маршрута нет.
 */
export function jumpHostDependents(hostID: string, hosts: Host[] = [], groups: HostGroup[] = []): Host[] {
    if (!hostID) return [];
    const groupNames = new Set(groups
        .filter((group) => group.jumpHostId === hostID)
        .map((group) => group.name.trim().toLocaleLowerCase()));
    return hosts.filter((host) => host.id !== hostID && (
        host.jumpHostId === hostID ||
        (host.jumpHops || []).some((hop) => !isManualHop(hop) && hop.hostId === hostID) ||
        (
            !host.jumpHostId &&
            !(host.jumpHops || []).length &&
            !!host.group &&
            groupNames.has(host.group.trim().toLocaleLowerCase())
        )
    ));
}

/**
 * Direct chain declared on a host, or inherited from its group as a single saved hop.
 * Saved hops are expanded by resolveJumpHosts below, not here.
 */
function hostJumpHops(host: Host, groups: HostGroup[]): JumpHostHop[] {
    if (host.jumpHops?.length) return host.jumpHops;
    if (host.jumpHostId) {
        return [new JumpHostHop({mode: JumpHopMode.JumpHopSavedHost, hostId: host.jumpHostId})];
    }
    const groupName = host.group?.trim().toLocaleLowerCase();
    const group = groupName
        ? groups.find((item) => item.name.trim().toLocaleLowerCase() === groupName)
        : undefined;
    // A host that is itself the group's jump host must not dial through itself.
    if (group?.jumpHostId && group.jumpHostId !== host.id) {
        return [new JumpHostHop({mode: JumpHopMode.JumpHopSavedHost, hostId: group.jumpHostId})];
    }
    return [];
}

function resolveJumpHostsFor(
    host: Host,
    hosts: Host[],
    keys: SavedKey[],
    credentials: SavedCredential[],
    groups: HostGroup[],
    visited: Set<string>,
    inheritedFallback?: HostAuthentication,
): SSHJumpHostConfig[] {
    const currentHostAuth = resolveHostAuthentication(host, keys, credentials, groups);
    // A jump host with no credentials of its own falls back to the host whose chain is being built.
    // When a chain is inherited from another saved host, that host's own credentials are the
    // fallback; if it has none either, the outermost connecting host fills the gap.
    const fallbackAuth = !inheritedFallback || authenticationSecret(currentHostAuth)
        ? currentHostAuth
        : inheritedFallback;

    const resolveHop = (jumpHost: Host | undefined, hop: JumpHostHop) => {
        const selectedCredential = credentials.find((credential) => credential.id === hop.credentialId);
        const own = jumpHost
            ? resolveHostAuthentication(jumpHost, keys, credentials, groups)
            : currentHostAuth;
        const resolved = withCredential(own, selectedCredential);
        const auth = authenticationSecret(resolved)
            ? resolved
            : withCredential(fallbackAuth, selectedCredential);

        return new SSHJumpHostConfig({
            host: jumpHost?.host || hop.host,
            port: jumpHost?.port || hop.port,
            // An empty login never authenticates, so the fallback login fills the gap.
            username: auth.username || fallbackAuth.username,
            password: auth.password,
            privateKey: auth.privateKey,
            privateKeyPassphrase: auth.privateKeyPassphrase,
        });
    };

    const result: SSHJumpHostConfig[] = [];
    for (const hop of hostJumpHops(host, groups)) {
        if (isManualHop(hop)) {
            result.push(resolveHop(undefined, hop));
            continue;
        }

        const jumpHost = hosts.find((item) => item.id === hop.hostId);
        if (!jumpHost) {
            throw new Error(`Saved jump host ${hop.hostId || ""} was not found`);
        }
        if (visited.has(jumpHost.id)) {
            throw new Error(`Jump host chain contains a loop at ${jumpHost.name || jumpHost.host || jumpHost.id}`);
        }

        // A saved hop may itself be a host with its own chain. Expand that chain before the host
        // itself, the same way the backend walks the configs: local → its hops → it → target.
        const ownHops = hostJumpHops(jumpHost, groups);
        if (ownHops.length > 0) {
            const nextVisited = new Set(visited);
            nextVisited.add(jumpHost.id);
            result.push(...resolveJumpHostsFor(
                jumpHost,
                hosts,
                keys,
                credentials,
                groups,
                nextVisited,
                fallbackAuth,
            ));
        }
        result.push(resolveHop(jumpHost, hop));
    }
    return result;
}

export function resolveJumpHosts(
    host: Host,
    hosts: Host[] = [],
    keys: SavedKey[] = [],
    credentials: SavedCredential[] = [],
    groups: HostGroup[] = [],
): SSHJumpHostConfig[] {
    return resolveJumpHostsFor(host, hosts, keys, credentials, groups, new Set(host.id ? [host.id] : []));
}

export function resolvePortForwards(host: Host): SSHPortForward[] {
    return (host.portForwards || []).map((forward) => new SSHPortForward({...forward}));
}
