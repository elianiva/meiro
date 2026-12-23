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
- Tests are property-based with `pgregory.net/rapid`: draw the input from a
  generator and check an invariant computed independently of the code under
  test, not another example. A test that builds an app per case collects its
  cleanups per check (`mcpRapidTB`, `rootUIRapidTB`, ...) and clears
  `m3.active` and `m3.springs` through the test-only linkname in
  `accountview_test.go`, or the many cases keep a window each. The root package
  is slow at the default 100 checks; pass `-rapid.checks=15` while iterating.
- Fix the order of background work in a test instead of repeating it to look
  for flakes: 280 repeats in an orb missed a race that CI caught. Hold a worker
  on a channel until the call that starts it returns, wait with a deadline for
  the last effect the test checks (the redraw, not the loaded bitmap), and wait
  for background writers before the test ends.
