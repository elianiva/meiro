# Working on Meiro

For MyGo (UI lifetime, element identity, threading, `ui.NewTester`), read
`.agents/skills/mygo-maintenance/SKILL.md` first. To prove a user-visible
change works, use `.agents/skills/verify-meiro/`.

## Checks

```sh
bazel test //...                 # every test
bazel test --config=race //...   # the same tests under the race detector, as CI runs them
bazel run //:lint
go tool mygo vet                 # go vet plus the native UI checks (CI runs it too)
bazel run //:format-check        # bazel run //:format writes it
bazel run //:gazelle             # after adding, moving or deleting a Go file
```

A git `pre-push` hook (`.githooks/pre-push`) runs the format check and the
linters and blocks the push if either fails. Enable it once per clone with
`git config core.hooksPath .githooks`. Do not bypass it with `--no-verify`.

## Changelog

A change a user can see adds an entry under `## [Unreleased]` in
`CHANGELOG.md`, in the matching group (`Added`, `Changed`, `Fixed`,
`Removed`). Write what the user gets, not how the code works. Refactors,
tests and CI changes need no entry.

## Rules the linters cannot check

- The main thread owns `app`. Do not start goroutines outside `app.every`,
  `app.run` and the task helpers; hand results back with `startTask`,
  `spawn` or `a.run`.
- Tests drive the app like a user (`newTestApp()`, `ui.NewTester`) and never
  touch the network.
- Tests run on [Tear](https://github.com/anomalyco/tear) through
  `internal/tear`: draw the input in `tear.Check`, or offer a user's actions to
  `T.Model`, and check an invariant computed independently of the code under
  test, not another example. A model keeps state of its own only when the
  invariant needs it. A test that builds an app per trial passes the trial's
  `t` to `newTestApp`, so that its cleanups end with the trial, and clears
  `m3.active` and `m3.springs` through the test-only linkname in
  `accountview_test.go`, or the many trials keep a window each. The root
  package is slow at the default 100 trials; pass `-tear.runs=15` while
  iterating.
- `simulation_test.go` runs the whole app on a fake clock. Tear picks which
  goroutine goes on, which reply comes, and when the network drops, a stream
  breaks or the system kills Meiro. Use it for a bug that needs time, a fault or
  a restart, and add what the user can do to `actions`. To search for longer:
  `go test . -run TestSimulationRecovers -tear.runs=1000000 -tear.time=5m -timeout 10m`.
- A simulation repeats only if it controls every source of chance. Background
  work goes through `a.run`, waits through `a.sleep`, shuffles through `dice`.
  When `TestSimulationRepeats` fails, find the goroutine, map order or random
  number that the simulation does not control.
- `go test` needs the Tear CLI: `scripts/install-tear.sh` installs the version
  that Bazel uses. A failure prints the command that replays it.
- `t.KnownBug` masks a bug that is known and not fixed, so that the other
  trials go on. When you fix the bug, delete its call. To see what the masks
  hide, pass `-tear.args='--masks run'`.
- Fix the order of background work in a test instead of repeating it to look
  for flakes: 280 repeats in an orb missed a race that CI caught. Hold a worker
  on a channel until the call that starts it returns, wait with a deadline for
  the last effect the test checks (the redraw, not the loaded bitmap), and wait
  for background writers before the test ends.
