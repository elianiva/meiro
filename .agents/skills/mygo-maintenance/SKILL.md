---
name: mygo-maintenance
description: Maintain Go applications using github.com/egoist/mygo, including UI changes, crash fixes, and dependency upgrades. Apply MyGo-specific lifetime, identity, threading, and testing practices.
---

# MyGo app maintenance

Check the app's pinned MyGo version and existing conventions before changing APIs. Locate its source with `go list -m -f '{{.Dir}}' github.com/egoist/mygo`; read `ui/doc.go` and relevant implementation comments rather than assuming the latest API.

The native UI rules below apply where the app uses package `ui`; preserve a web app's frontend and typed Go/TypeScript bindings.

## UI lifetime and identity

- `ui.Context` and `ui.Element` are temporary build-pass objects. Keep them out of app state and background work; a single frame can rebuild several times. Store semantic keys, widget state and pending focus requests instead.
- For lists, tables and outlines, prefer `ListState.Focused(c)`, `FocusWithin(c)`, `Focus(c)` and `Shortcut(c, mods, key)` when available in the pinned version. Query inside row builders or after building the list; hidden lists report absence. Clear a pending focus request only when `Focus(c)` returns true.
- With older versions, reset optional element references every build and query only after construction. Hidden, empty, loading, error and alternate views must leave absent references nil. `ui.List` builds rows before returning its element; use a current-pass parent scope for row focus styling, never a previous list pointer.
- Preserve identity when siblings change: give containers stable, unique `.Key(...)` values immediately after creation, before building children. Widgets that process input during construction cannot be keyed directly; key their surrounding container. Use stable item keys in `ListState.Key`.
- A non-nil pointer can refer to cleared or reused storage. Check lifetime ownership before adding nil guards or panic recovery; nil-analysis tools do not establish frame validity.

## State, work, and rendering

- Views may rebuild several times for one event. Trigger external side effects through handled actions or explicit guarded jobs, not unconditional rendering code.
- Keep slow I/O and expensive computation off the UI thread. Publish results through `Window.Update`; it is asynchronous. `Invalidate` requests redraws without synchronizing model writes. Cancel obsolete jobs or reject stale results after source changes or window closure.
- Keep drawing callbacks limited to painting; they can run repeatedly. Prefer MyGo widgets/base widgets to preserve keyboard, focus, disabled, and accessibility behavior. Follow the app's theme and sizing conventions.

## Tester reference

Look up the pinned API with `go doc` instead of searching the module source: `go doc github.com/egoist/mygo/ui.Tester` lists every method, and `go doc github.com/egoist/mygo/ui.Tester.Click` explains one. The implementation is in `ui/tester*.go`.

- Create it in Meiro's tests with `newTester(t, a.view, 1000, 700)` from `harness_test.go`. It wraps `ui.NewTester` and also fails the test on untracked reads, effects that read no signal, and signal writes during a build.
- Act with `Click`, `RightClick`, `Hover` and `Focus`, which take visible text or a label and return an error when nothing matches; check that error. `Type` and `Key` go to the focused element. `ClickAt`, `MoveTo`, `Scroll` and `Drag` take points; get one from the box `Find` returns.
- Read with `HasText` (substring), `HasExactText` (whole text), `Texts` (everything shown, useful in failure messages), `Focused`, `Checked` and `AccessByRole`. `Image` renders the last frame.
- `Frame` runs posted work and moves the tester's clock 16 ms. `Advance(d)` moves that clock through timers and animations. Neither waits for a goroutine: for those, use `waitFor`, `pollUntil`, `answerSearch` or `answerSuggestions` from the test files.

## Verification

- Reproduce UI failures with `ui.NewTester`. Exercise extra frames while elements disappear and return, plus relevant focus, typing, and shortcut behavior. `Advance` moves the tester's clock but builds a frame only when one is due, so a colour animated with `AnimateColor` stays where it started and a screenshot shows the old colour; verify such a change by its target value, or in the native window.
- Run targeted regression tests, then `go test ./...`. Use race checks when changing shared state, and inspect rendered output or the native app when changing layout/platform behavior.
- For upgrades, verify affected API/lifecycle assumptions against the new pinned source and rerun relevant UI tests. Report remaining platform-specific verification limits.
