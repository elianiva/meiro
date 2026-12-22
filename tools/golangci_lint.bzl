"""Downloads the golangci-lint that `bazel run //:lint` runs.

The version is pinned here the same way .golangci.yml pins the linters, and it
is fetched as a release archive rather than compiled, so the lint reports what
CI reports and costs nothing to start. The checksums are the ones in the
release's golangci-lint-<version>-checksums.txt.
"""

load(":host_platform.bzl", "host_platform")

_VERSION = "2.16.0"

_SHA256 = {
    "darwin-amd64": "7710ab59de86192b35ec8426689c2f872a76ee4bd9bb32d1b5250a46bcdbe073",
    "darwin-arm64": "8f3104e0d219eab74e020263cc3b7a19f5b8868bbf4778ccce2eaaa86bfe5bcf",
    "linux-amd64": "9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758",
    "linux-arm64": "528fd13315d32c624407cbd1f8e0193cbb469c3911ff5c998fbc5a40091e1066",
    "windows-amd64": "56481aba18cd0c47d93598c85e369090375e83c0ee1da0b4e08f381d6cec8219",
}

def _golangci_lint_impl(rctx):
    platform = host_platform(rctx)
    if platform not in _SHA256:
        fail("golangci-lint: no release for " + platform)

    base = "golangci-lint-{v}-{p}".format(v = _VERSION, p = platform)
    extension = "zip" if platform.startswith("windows") else "tar.gz"
    url = "https://github.com/golangci/golangci-lint/releases/download/v{v}/{b}.{e}".format(
        v = _VERSION,
        b = base,
        e = extension,
    )
    binary = "golangci-lint.exe" if platform.startswith("windows") else "golangci-lint"
    rctx.download_and_extract(
        url = url,
        sha256 = _SHA256[platform],
        stripPrefix = base,
    )
    rctx.file("BUILD.bazel", """
# `bin` rather than the binary's own name: a filegroup named after the file it
# holds in the same package is a cycle.
filegroup(
    name = "bin",
    srcs = ["{binary}"],
    visibility = ["//visibility:public"],
)
""".format(binary = binary))

golangci_lint = repository_rule(
    implementation = _golangci_lint_impl,
    doc = "The pinned golangci-lint for the machine running Bazel.",
)
