package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/appcatalog"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/appCatalogParse.ts -> daemon/desktopcore/appcatalog
//
// Everything is pure except two seams the TS test drives from JavaScript:
// deriveWinRule's probe (a fake filesystem) and settleWithin's promise.
// deriveWinRule is replayed: Go runs it against the answers the adapter has
// collected so far and, at the first question it has no answer for, stops
// and asks; the adapter puts the question to the test's probe and calls
// again. settleWithin's promise becomes the request's AbortSignal.

const acp = "main/appCatalogParse."

func init() {
	pureStr := func(name string, fn func(a []any) any) {
		registerPure(acp+name, func(a []any) (any, error) { return fn(a), nil })
	}
	orNull := func(s string, ok bool) any {
		if !ok {
			return nil
		}
		return s
	}
	getenvOf := func(v any) func(string) string {
		m, _ := v.(map[string]any)
		return func(key string) string {
			s, _ := m[key].(string)
			return s
		}
	}

	registerPure(acp+"toAppEntry", func(a []any) (any, error) {
		var c appcatalog.CatalogCandidate
		if err := decodeInto(a, 0, &c); err != nil {
			return nil, err
		}
		return appcatalog.ToAppEntry(c), nil
	})
	pureStr("isLocalAbsolutePath", func(a []any) any { return appcatalog.IsLocalAbsolutePath(str(a, 0), str(a, 1)) })
	pureStr("ruleKind", func(a []any) any { return appcatalog.RuleKind(str(a, 0), str(a, 1)) })
	pureStr("ruleMatchesPath", func(a []any) any { return appcatalog.RuleMatchesPath(str(a, 0), str(a, 1), str(a, 2)) })
	pureStr("displayNameForRule", func(a []any) any { return appcatalog.DisplayNameForRule(str(a, 0), str(a, 1)) })
	pureStr("warningFor", func(a []any) any {
		if w := appcatalog.WarningFor(str(a, 0), str(a, 1)); w != "" {
			return w
		}
		return clientkit.Undefined
	})
	// The two filters answer with indices, so the adapter hands back the
	// caller's own objects as the TS filters do.
	registerPure(acp+"dedupeCandidates", func(a []any) (any, error) {
		var cs []appcatalog.CatalogCandidate
		if err := decodeInto(a, 0, &cs); err != nil {
			return nil, err
		}
		return appcatalog.DedupeIndices(cs, str(a, 1)), nil
	})
	registerPure(acp+"dropCoveredByDirs", func(a []any) (any, error) {
		var cs []appcatalog.CatalogCandidate
		var dirs []string
		if err := decodeInto(a, 0, &cs); err != nil {
			return nil, err
		}
		if err := decodeInto(a, 1, &dirs); err != nil {
			return nil, err
		}
		return appcatalog.DropCoveredIndices(cs, dirs, str(a, 2)), nil
	})

	pureStr("winNormalize", func(a []any) any { return appcatalog.WinNormalize(str(a, 0)) })
	pureStr("winDirname", func(a []any) any { return appcatalog.WinDirname(str(a, 0)) })
	pureStr("winBasename", func(a []any) any { return appcatalog.WinBasename(str(a, 0)) })
	pureStr("winEnvFrom", func(a []any) any { return appcatalog.WinEnvFrom(getenvOf(arg(a, 0))) })
	withEnv := func(name string, fn func(string, appcatalog.WinEnv) bool) {
		registerPure(acp+name, func(a []any) (any, error) {
			var env appcatalog.WinEnv
			if err := decodeInto(a, 1, &env); err != nil {
				return nil, err
			}
			return fn(str(a, 0), env), nil
		})
	}
	withEnv("isWinProtectedDir", appcatalog.IsWinProtectedDir)
	withEnv("isWinSharedDir", appcatalog.IsWinSharedDir)
	pureStr("splitWinArgs", func(a []any) any { return appcatalog.SplitWinArgs(str(a, 0)) })
	pureStr("squirrelProcessStart", func(a []any) any { return orNull(appcatalog.SquirrelProcessStart(str(a, 0))) })
	registerPure(acp+"squirrelAppDirs", func(a []any) (any, error) {
		var names []string
		if err := decodeInto(a, 0, &names); err != nil {
			return nil, err
		}
		return appcatalog.SquirrelAppDirs(names), nil
	})
	registerOp(acp+"deriveWinRule", func(_ context.Context, _ *Session, raw json.RawMessage) (any, error) {
		var args struct {
			Target  string            `json:"target"`
			Args    string            `json:"args"`
			Env     appcatalog.WinEnv `json:"env"`
			Answers []probeAnswer     `json:"answers"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, err
		}
		probe := &replayProbe{answers: args.Answers}
		derived, err := appcatalog.DeriveWinRule(args.Target, args.Args, args.Env, probe)
		var need *probeQuestion
		if errors.As(err, &need) {
			return map[string]any{"need": need}, nil
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"done": derived}, nil
	})
	registerPure(acp+"winShortcutSkipReason", func(a []any) (any, error) {
		var shortcut appcatalog.WinShortcut
		var env appcatalog.WinEnv
		var self []string
		for i, out := range []any{&shortcut, &env, &self} {
			if err := decodeInto(a, i, out); err != nil {
				return nil, err
			}
		}
		if reason := appcatalog.WinShortcutSkipReason(shortcut, env, self); reason != "" {
			return reason, nil
		}
		return nil, nil
	})
	registerPure(acp+"winCandidate", func(a []any) (any, error) {
		var derived appcatalog.DerivedRule
		if err := decodeInto(a, 1, &derived); err != nil {
			return nil, err
		}
		return appcatalog.WinCandidate(str(a, 0), derived, str(a, 2)), nil
	})

	pureStr("parseVdf", func(a []any) any { return appcatalog.ParseVdf(str(a, 0)) })
	pureStr("steamLibraryPaths", func(a []any) any { return appcatalog.SteamLibraryPaths(str(a, 0), str(a, 1)) })
	pureStr("parseAppManifest", func(a []any) any { return appcatalog.ParseAppManifest(str(a, 0)) })
	registerPure(acp+"steamGameCandidate", func(a []any) (any, error) {
		var manifest appcatalog.SteamManifest
		if err := decodeInto(a, 1, &manifest); err != nil {
			return nil, err
		}
		return appcatalog.SteamGameCandidate(str(a, 0), manifest, str(a, 2)), nil
	})
	pureStr("parseInternetShortcut", func(a []any) any { return appcatalog.ParseInternetShortcut(str(a, 0)) })
	pureStr("steamAppIdFromUrl", func(a []any) any { return orNull(appcatalog.SteamAppIDFromURL(str(a, 0))) })
	pureStr("steamRootFromIconFile", func(a []any) any { return orNull(appcatalog.SteamRootFromIconFile(str(a, 0))) })
	pureStr("parseRegSteamPath", func(a []any) any { return orNull(appcatalog.ParseRegSteamPath(str(a, 0))) })
	registerPure(acp+"epicGameCandidate", func(a []any) (any, error) {
		var env appcatalog.WinEnv
		if err := decodeInto(a, 1, &env); err != nil {
			return nil, err
		}
		return appcatalog.EpicGameCandidate(str(a, 0), env), nil
	})

	pureStr("macAppDirs", func(a []any) any { return appcatalog.MacAppDirs(str(a, 0)) })
	registerPure(acp+"macBundleCandidate", func(a []any) (any, error) {
		var own []string
		if err := decodeInto(a, 1, &own); err != nil {
			return nil, err
		}
		return appcatalog.MacBundleCandidate(str(a, 0), own), nil
	})
	pureStr("macBundleRoot", func(a []any) any { return orNull(appcatalog.MacBundleRoot(str(a, 0))) })

	pureStr("parseDesktopEntry", func(a []any) any { return appcatalog.ParseDesktopEntry(str(a, 0)) })
	pureStr("desktopFileId", func(a []any) any { return appcatalog.DesktopFileID(str(a, 0), str(a, 1)) })
	registerPure(acp+"isDesktopEntryShown", func(a []any) (any, error) {
		var keys appcatalog.DesktopEntry
		var current []string
		if err := decodeInto(a, 0, &keys); err != nil {
			return nil, err
		}
		if err := decodeInto(a, 1, &current); err != nil {
			return nil, err
		}
		return appcatalog.IsDesktopEntryShown(&keys, current), nil
	})
	// Indices again, so each item comes back as the caller's own object.
	registerPure(acp+"selectDesktopEntries", func(a []any) (any, error) {
		var found []desktopItem
		var current []string
		if err := decodeInto(a, 0, &found); err != nil {
			return nil, err
		}
		if err := decodeInto(a, 1, &current); err != nil {
			return nil, err
		}
		for i := range found {
			found[i].Index = i
		}
		shown := appcatalog.SelectDesktopEntries(found,
			func(it desktopItem) string { return it.ID },
			func(it desktopItem) *appcatalog.DesktopEntry { return it.Keys },
			current)
		indices := []int{}
		for _, it := range shown {
			indices = append(indices, it.Index)
		}
		return indices, nil
	})
	pureStr("tokenizeExec", func(a []any) any {
		tokens, ok := appcatalog.TokenizeExec(str(a, 0))
		if !ok {
			return nil
		}
		return tokens
	})
	registerPure(acp+"stripEnvPrefix", func(a []any) (any, error) {
		var argv []string
		if err := decodeInto(a, 0, &argv); err != nil {
			return nil, err
		}
		return appcatalog.StripEnvPrefix(argv), nil
	})
	pureStr("isLinuxInterpreter", func(a []any) any { return appcatalog.IsLinuxInterpreter(str(a, 0)) })
	registerPure(acp+"classifyExecutableHead", func(a []any) (any, error) {
		var head []int
		if err := decodeInto(a, 0, &head); err != nil {
			return nil, err
		}
		b := make([]byte, len(head))
		for i, v := range head {
			b[i] = byte(v)
		}
		return appcatalog.ClassifyExecutableHead(b), nil
	})
	pureStr("scriptRuleDir", func(a []any) any { return orNull(appcatalog.ScriptRuleDir(str(a, 0), str(a, 1))) })
	pureStr("linuxPackagedDir", func(a []any) any { return orNull(appcatalog.LinuxPackagedDir(str(a, 0))) })
	registerPure(acp+"classifyLinuxApp", func(a []any) (any, error) {
		var f struct {
			Keys        appcatalog.DesktopEntry `json:"keys"`
			DesktopFile string                  `json:"desktopFile"`
			Home        string                  `json:"home"`
			Argv        []string                `json:"argv"`
			Resolved    *string                 `json:"resolved"`
			Real        *string                 `json:"real"`
			Head        *string                 `json:"head"`
		}
		if err := decodeInto(a, 0, &f); err != nil {
			return nil, err
		}
		facts := appcatalog.LinuxAppFacts{Keys: &f.Keys, DesktopFile: f.DesktopFile, Home: f.Home, Argv: f.Argv, Resolved: f.Resolved, Real: f.Real}
		if f.Head != nil {
			facts.Head = *f.Head
		}
		return appcatalog.ClassifyLinuxApp(facts), nil
	})
	registerPure(acp+"linuxCandidate", func(a []any) (any, error) {
		var keys appcatalog.DesktopEntry
		if err := decodeInto(a, 1, &keys); err != nil {
			return nil, err
		}
		result := linuxClassificationOf(arg(a, 2))
		candidate, err := appcatalog.LinuxCandidate(str(a, 0), &keys, result)
		if errors.Is(err, appcatalog.ErrNoName) {
			return nil, &ErrorReply{Kind: "type_error", Message: err.Error()}
		}
		return candidate, err
	})
	pureStr("linuxDesktopDirs", func(a []any) any { return appcatalog.LinuxDesktopDirs(getenvOf(arg(a, 0)), str(a, 1)) })
	pureStr("linuxIconCandidates", func(a []any) any {
		return appcatalog.LinuxIconCandidates(str(a, 0), getenvOf(arg(a, 1)), str(a, 2))
	})
	registerOp(acp+"settleWithin", func(ctx context.Context, _ *Session, raw json.RawMessage) (any, error) {
		var args struct {
			Ms float64 `json:"ms"`
		}
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, err
		}
		// setTimeout's coercion: anything but 1..2^31-1 ms waits 1 ms.
		ms := args.Ms
		if !(ms >= 1 && ms <= 2147483647) {
			ms = 1
		}
		appcatalog.SettleWithin(ctx.Done(), time.Duration(ms*float64(time.Millisecond)))
		return nil, nil
	})
}

type desktopItem struct {
	Index int                      `json:"-"`
	ID    string                   `json:"id"`
	Keys  *appcatalog.DesktopEntry `json:"keys"`
}

// linuxClassificationOf reads the TS union by which keys it has.
func linuxClassificationOf(v any) appcatalog.LinuxClassification {
	m, _ := v.(map[string]any)
	var c appcatalog.LinuxClassification
	strField := func(key string) (*string, bool) {
		raw, ok := m[key]
		if !ok || raw == clientkit.Undefined {
			return nil, false
		}
		s, _ := raw.(string)
		return &s, true
	}
	if s, ok := strField("skip"); ok {
		c.Skip = s
	}
	if s, ok := strField("rule"); ok {
		c.Rule = s
	}
	if s, ok := strField("unsupported"); ok {
		c.Unsupported = s
	}
	c.Kind, _ = m["kind"].(string)
	c.Exe, _ = m["exe"].(string)
	return c
}

type probeAnswer struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

// probeQuestion is the next call deriveWinRule makes that has no answer yet.
type probeQuestion struct {
	Op   string `json:"op"`
	Path string `json:"path"`
}

func (q *probeQuestion) Error() string { return fmt.Sprintf("probe.%s(%q) unanswered", q.Op, q.Path) }

// replayProbe answers deriveWinRule's calls, in order, from the adapter's
// earlier answers.
type replayProbe struct {
	answers []probeAnswer
	next    int
}

func (p *replayProbe) answer(op, path string, out any) error {
	if p.next >= len(p.answers) {
		return &probeQuestion{Op: op, Path: path}
	}
	a := p.answers[p.next]
	p.next++
	if a.Op != op || a.Path != path {
		return fmt.Errorf("probe replay diverged: got %s(%q), recorded %s(%q)", op, path, a.Op, a.Path)
	}
	return json.Unmarshal(a.Value, out)
}

func (p *replayProbe) Exists(path string) (bool, error) {
	var ok bool
	err := p.answer("exists", path, &ok)
	return ok, err
}

func (p *replayProbe) List(dir string) ([]string, error) {
	var names []string
	err := p.answer("list", dir, &names)
	return names, err
}
