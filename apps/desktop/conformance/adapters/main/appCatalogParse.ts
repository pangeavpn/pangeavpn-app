// Go-backed stand-in for src/main/appCatalogParse.ts (daemon/desktopcore/appcatalog).
// Two seams stay in JavaScript because the test drives them from here:
// deriveWinRule's probe (the adapter answers each question Go asks and lets
// Go replay the derivation) and settleWithin's promise (it aborts the Go wait).
import type { SplitTunnelAppEntry } from "../../../src/shared/splitTunnel.ts";
import type {
  CatalogCandidate,
  DerivedRule,
  ExecutableHead,
  LinuxAppFacts,
  LinuxClassification,
  SteamManifest,
  VdfObject,
  WinEnv,
  WinProbe,
  WinShortcut
} from "../../../src/main/appCatalogParse.ts";
import { GoCallError, goCall, goPure } from "../../goBridge.ts";

export type * from "../../../src/main/appCatalogParse.ts";

const P = "main/appCatalogParse.";

function pure<T>(name: string, ...args: unknown[]): T {
  try {
    return goPure<T>(P + name, ...args);
  } catch (error) {
    if (error instanceof GoCallError && error.goError.kind === "type_error") throw new TypeError(error.goError.message);
    throw error;
  }
}

/** The TS module builds these records with Object.create(null). */
function nullProto<T>(value: unknown): T {
  if (value === null || typeof value !== "object" || Array.isArray(value)) return value as T;
  const out = Object.create(null) as Record<string, unknown>;
  for (const [key, entry] of Object.entries(value)) out[key] = nullProto(entry);
  return out as T;
}

export function toAppEntry(candidate: CatalogCandidate): SplitTunnelAppEntry {
  return pure("toAppEntry", candidate);
}

export function isLocalAbsolutePath(p: string, platform: string): boolean {
  return pure("isLocalAbsolutePath", p, platform);
}

export function ruleKind(rule: string, platform: string): SplitTunnelAppEntry["kind"] {
  return pure("ruleKind", rule, platform);
}

export function ruleMatchesPath(rule: string, path: string, platform: string): boolean {
  return pure("ruleMatchesPath", rule, path, platform);
}

export function displayNameForRule(rule: string, platform: string): string {
  return pure("displayNameForRule", rule, platform);
}

export function warningFor(path: string, platform: string): "inherits" | "mayNotWork" | undefined {
  return pure("warningFor", path, platform);
}

export function dedupeCandidates(candidates: readonly CatalogCandidate[], platform: string): CatalogCandidate[] {
  return pure<number[]>("dedupeCandidates", candidates, platform).map((i) => candidates[i]);
}

export function dropCoveredByDirs(
  candidates: readonly CatalogCandidate[],
  dirRules: readonly string[],
  platform: string
): CatalogCandidate[] {
  return pure<number[]>("dropCoveredByDirs", candidates, dirRules, platform).map((i) => candidates[i]);
}

export function winNormalize(path: string): string {
  return pure("winNormalize", path);
}

export function winDirname(path: string): string {
  return pure("winDirname", path);
}

export function winBasename(path: string): string {
  return pure("winBasename", path);
}

export function winEnvFrom(env: Record<string, string | undefined>): WinEnv {
  return pure("winEnvFrom", { ...env });
}

export function isWinProtectedDir(dir: string, env: WinEnv): boolean {
  return pure("isWinProtectedDir", dir, env);
}

export function isWinSharedDir(dir: string, env: WinEnv): boolean {
  return pure("isWinSharedDir", dir, env);
}

export function splitWinArgs(args: string): string[] {
  return pure("splitWinArgs", args);
}

export function squirrelProcessStart(args: string): string | null {
  return pure("squirrelProcessStart", args);
}

export function squirrelAppDirs(names: readonly string[]): string[] {
  return pure("squirrelAppDirs", names);
}

type ProbeAnswer = { op: "exists" | "list"; path: string; value: unknown };

export async function deriveWinRule(target: string, args: string, env: WinEnv, probe: WinProbe): Promise<DerivedRule> {
  const answers: ProbeAnswer[] = [];
  for (;;) {
    const reply = await goCall<{ done?: DerivedRule; need?: { op: "exists" | "list"; path: string } }>(
      `${P}deriveWinRule`,
      { target, args, env, answers }
    );
    if (reply.done) return reply.done;
    const need = reply.need!;
    const value = need.op === "exists" ? Boolean(await probe.exists(need.path)) : await probe.list(need.path);
    answers.push({ op: need.op, path: need.path, value });
  }
}

export function winShortcutSkipReason(shortcut: WinShortcut, env: WinEnv, selfPaths: readonly string[]): string | null {
  return pure("winShortcutSkipReason", shortcut, env, selfPaths);
}

export function winCandidate(name: string, derived: DerivedRule, args: string): CatalogCandidate {
  return pure("winCandidate", name, derived, args);
}

export function parseVdf(text: string): VdfObject {
  return nullProto(pure("parseVdf", text));
}

export function steamLibraryPaths(libraryFoldersVdf: string, steamRoot: string): string[] {
  return pure("steamLibraryPaths", libraryFoldersVdf, steamRoot);
}

export function parseAppManifest(text: string): SteamManifest | null {
  return pure("parseAppManifest", text);
}

export function steamGameCandidate(library: string, manifest: SteamManifest, iconFile?: string): CatalogCandidate | null {
  return pure("steamGameCandidate", library, manifest, iconFile);
}

export function parseInternetShortcut(text: string): { url: string; iconFile: string } {
  return pure("parseInternetShortcut", text);
}

export function steamAppIdFromUrl(url: string): string | null {
  return pure("steamAppIdFromUrl", url);
}

export function steamRootFromIconFile(iconFile: string): string | null {
  return pure("steamRootFromIconFile", iconFile);
}

export function parseRegSteamPath(stdout: string): string | null {
  return pure("parseRegSteamPath", stdout);
}

export function epicGameCandidate(text: string, env: WinEnv): CatalogCandidate | null {
  return pure("epicGameCandidate", text, env);
}

export function macAppDirs(home: string): string[] {
  return pure("macAppDirs", home);
}

export function macBundleCandidate(bundlePath: string, ownRules: readonly string[]): CatalogCandidate | null {
  return pure("macBundleCandidate", bundlePath, ownRules);
}

export function macBundleRoot(path: string): string | null {
  return pure("macBundleRoot", path);
}

export function parseDesktopEntry(text: string): Record<string, string> | null {
  return nullProto(pure("parseDesktopEntry", text));
}

export function desktopFileId(baseDir: string, file: string): string {
  return pure("desktopFileId", baseDir, file);
}

export function isDesktopEntryShown(keys: Record<string, string>, currentDesktops: readonly string[]): boolean {
  return pure("isDesktopEntryShown", { ...keys }, currentDesktops);
}

export function selectDesktopEntries<T extends { id: string; keys: Record<string, string> | null }>(
  found: Iterable<T>,
  currentDesktops: readonly string[]
): T[] {
  const items = [...found];
  const wire = items.map((item) => ({ id: item.id, keys: item.keys ? { ...item.keys } : null }));
  return pure<number[]>("selectDesktopEntries", wire, currentDesktops).map((i) => items[i]);
}

export function tokenizeExec(exec: string): string[] | null {
  return pure("tokenizeExec", exec);
}

export function stripEnvPrefix(argv: readonly string[]): string[] {
  return pure("stripEnvPrefix", argv);
}

export function isLinuxInterpreter(path: string): boolean {
  return pure("isLinuxInterpreter", path);
}

export function classifyExecutableHead(head: Uint8Array): ExecutableHead {
  return pure("classifyExecutableHead", Array.from(head));
}

export function scriptRuleDir(scriptPath: string, home: string): string | null {
  return pure("scriptRuleDir", scriptPath, home);
}

export function linuxPackagedDir(path: string): string | null {
  return pure("linuxPackagedDir", path);
}

export function classifyLinuxApp(facts: LinuxAppFacts): LinuxClassification {
  return pure("classifyLinuxApp", { ...facts, keys: { ...facts.keys } });
}

export function linuxCandidate(
  desktopId: string,
  keys: Record<string, string>,
  result: LinuxClassification
): CatalogCandidate | null {
  return pure("linuxCandidate", desktopId, { ...keys }, result);
}

export function linuxDesktopDirs(env: Record<string, string | undefined>, home: string): string[] {
  return pure("linuxDesktopDirs", { ...env }, home);
}

export function linuxIconCandidates(icon: string, env: Record<string, string | undefined>, home: string): string[] {
  return pure("linuxIconCandidates", icon, { ...env }, home);
}

export function settleWithin(pending: Promise<unknown>, ms: number): Promise<void> {
  const settled = new AbortController();
  const done = () => settled.abort();
  pending.then(done, done);
  return goCall<null>(`${P}settleWithin`, { ms }, settled.signal).then(
    () => undefined,
    () => undefined
  );
}
