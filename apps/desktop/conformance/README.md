# Conformance: the Electron tests, run against the Go port

`npm run test:conformance` (in `apps/desktop`) runs the old `*.test.ts`
files **unchanged** against the Go code that replaces each TS module.
`npm run test:conformance -- <name>` runs only the entries matching `<name>`.

How it works: `hooks.mjs` is a module resolve hook. It sends every import
of a ported module (`src/<dir>/<module>.ts`) to its adapter
(`adapters/<dir>/<module>.ts`), except imports made from inside
`conformance/`. The adapter forwards each call to
`daemon/cmd/pangeacore-conformance` (one JSON request per line, see
`goBridge.ts`), which calls the real Go code.

## Porting a module

1. **Read the TS module and its test first.** The test is the spec. Port the
   module line by line into Go, keeping its comments where they explain a
   *why*. Port from the TS, not from `daemon/mobile`, whose typed ports
   differ on untrusted input.
2. **Where the Go goes:**
   - `src/shared/*`: `daemon/internal/clientkit/...`
   - `src/renderer/*` helpers: `daemon/internal/clientkit/view`
   - `src/main/*`: `daemon/desktopcore/...`

   Exported Go names are the TS names in Go style (`normalizeMtu` becomes
   `NormalizeMTU`). Prefix unexported helpers with the module's name if a
   name is likely to collide with another module's.
3. **Inputs typed `unknown` in TS take `any`** holding what encoding/json
   produces (nil, bool, float64, string, []any, map[string]any) or
   `clientkit.Undefined`. Use the helpers in `clientkit/js.go` (`JSTrim`,
   `JSNumber`, `IsJSInteger`, `JSSplitRun`, `IsJSWhitespace`) wherever the TS
   relies on JavaScript semantics: `Number()`, `trim()`, `\s`,
   `parseInt`, truthiness, `String()` of numbers. Add a helper there when a
   new semantic is needed, with a test.
4. **Register it** in `daemon/cmd/pangeacore-conformance/m_<dir>_<module>.go`:
   - Pure, synchronous functions use `registerPure("<dir>/<module>.<export>", func(a []any) (any, error) {...})`
     and are called from the adapter with `goPure("<dir>/<module>.<export>", ...args)`.
     Return `nil` for a TS `null`, and `clientkit.Undefined` for `undefined`.
   - Stateful or async APIs (classes, I/O, timers) use
     `registerOp("<dir>/<module>", func(ctx, s *Session, raw json.RawMessage) (any, error) {...})`
     and are called with `goCall(op, args, signal)`. Keep per-instance Go
     state with `s.Object(key, make)`.
   - Errors: return `&ErrorReply{Kind: "...", Fields: ...}` so the adapter can
     rethrow the TS error class the test checks with `instanceof` or a
     regex. Error messages must match the TS text.
5. **Write the adapter** at `adapters/<dir>/<module>.ts` with the TS module's
   exact export names and signatures. Re-export anything not ported from the
   original module (`export * from "../../../src/<dir>/<module>.ts"`). When
   the original exports a class whose methods are only partly ported,
   subclass it, as `adapters/main/daemonClient.ts` does. Constants come from
   Go (see `adapters/shared/mtu.ts`). Adapters use only erasable TS syntax:
   no enums, no parameter properties, no namespaces.
6. **Add `ported/<dir>-<module>.json`** (module, adapter, go, goMethods, tests).
7. **Run** `npm run test:conformance -- <module>` until every test in the old
   file passes, then once more with no filter. **Never edit an old test.** If
   one truly cannot apply to Go (it tests Electron itself), leave it alone
   and say so in the commit message.
8. **Prove the run is not vacuous:** break the Go port on purpose, watch the
   old test fail, then put it back.
9. `gofmt`, `go vet` and `go test` for the touched packages, then commit the
   module alone: `feat(clientkit): port <module> to Go`, with the *why* in
   the body. No AI attribution trailers.

## Running it

It needs Go on `PATH` (`C:\Users\hello\sdk\go1.26.11\go\bin` on the dev
machine, with `GOTOOLCHAIN=local`) and the repo's `node_modules`. A git
worktree has none: link it with
`cmd //c mklink /J node_modules <main checkout>\node_modules`.
