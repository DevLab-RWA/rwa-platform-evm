# Contributing

Install dependencies with `make bootstrap`. Before opening a pull request, run `make format`
and then `make ci`. Run `make e2e` as well when a change touches the contracts, the API or the
signing flow.

Do not change EIP-712 type strings or files in `shared/vectors/` as part of an unrelated change.

## Release tags

The repository holds two Go modules in subdirectories, so a release needs up to three tags:

| Tag | What it versions |
| --- | --- |
| `vX.Y.Z` | the platform release |
| `signer/vX.Y.Z` | the `signer` Go module |
| `server/vX.Y.Z` | the `server` Go module |

`go install ...@latest` reads only the tags with the directory prefix. Keep the module tags below
`v2`: from `v2` on, Go requires the major version in the module path.
