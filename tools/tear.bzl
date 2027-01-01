"""Downloads the Tear CLI that the Go tests run on (see internal/tear).

The release is an npm package for each platform. The checksums are the
`dist.integrity` that `npm view @anomaly/tear-cli-linux-x64@0.4.0` prints; the
version and they change together. scripts/install-tear.sh reads both from here.
"""

load(":host_platform.bzl", "host_platform")

_VERSION = "0.4.0"

_INTEGRITY = {
    "darwin-arm64": "sha512-afTnNvhKzwRfjMdGED6o/WlMFkjJWbCUjI2z8Fju3iuMxwHzJ5kUZ/qH3PFoTTx0gP17sviMFfU4YloMh3MtJQ==",
    "darwin-x64": "sha512-1ImBNiKexankpSis554/4bqFHM4+TOtZDKgJsilOxNhbVOf4oNUFlpODFcLdJDvTEBAM5VQhcx6vXsoNu4rkJA==",
    "linux-arm64": "sha512-VoxLmAoLTRtqoL8J67mP92dgcYrD79axQQ6jNC4xIEcoN25MaJ/NdTlDb3SKLl9mi6SgWUWKYqxknT2hbBLLEQ==",
    "linux-x64": "sha512-jzBTpsc1masrV6J4p5IB332vko6vZV2qgKeuHoR91gZh939i0VCqMh2EEHF9YRncbYrs4GyJRfkA0qeFC/d+6Q==",
    "win32-x64": "sha512-ExrnJG9L6pA61yYS+SocnKrBKomrvvsI4KileYFf2sP+K2HwxOA8dLk4bqGfJSfygc0ZKvp8wRWv0xPM5KVoUw==",
}

def _tear_impl(rctx):
    platform = host_platform(rctx).replace("windows", "win32").replace("amd64", "x64")
    if platform not in _INTEGRITY:
        fail("tear: no release for " + platform)
    rctx.download_and_extract(
        url = "https://registry.npmjs.org/@anomaly/tear-cli-{p}/-/tear-cli-{p}-{v}.tgz".format(
            p = platform,
            v = _VERSION,
        ),
        integrity = _INTEGRITY[platform],
        stripPrefix = "package",
    )
    rctx.file("BUILD.bazel", """
filegroup(
    name = "cli",
    srcs = ["bin/tear{extension}"],
    visibility = ["//visibility:public"],
)
""".format(extension = ".exe" if platform.startswith("win32") else ""))

tear = repository_rule(
    implementation = _tear_impl,
    doc = "The pinned Tear CLI for the machine running Bazel.",
)
