# Contributing

Thanks for your interest in improving function-preserve-resources! Bug reports, feature requests and pull requests are
all welcome.

## Before you start

- For anything bigger than a small fix, open an issue first so we can agree on the approach before you invest time.
- Read [design.md](design.md). It records the decisions this function is built on and why. If your change alters one of
  them, update `design.md` in the same pull request.

## Development

See the [Developing](README.md#developing) section of the README for setting up, running and rendering the function
locally.

- After changing types in `input/v1alpha1/`, run `make generate` and commit the regenerated files.
- Add or update unit tests for every behaviour change.
- Before opening a pull request, run:

  ```shell
  make reviewable   # tidy, generated files, lint and tests: the same checks CI runs
  ```

## Commits

### Sign-off (DCO)

Every commit must be signed off, certifying the [Developer Certificate of Origin](https://developercertificate.org/):

```shell
git commit -s
```

This adds a `Signed-off-by:` trailer with your name and email. Only a human can sign off.

### AI-assisted contributions

AI tools are welcome. If one helped write a commit, add a `Co-authored-by:` trailer for it, using the identity the tool
recommends, for example:

```text
Fix exclude handling for namespaced resources

Signed-off-by: Jane Doe <jane@example.com>
Co-authored-by: Copilot <223556219+Copilot@users.noreply.github.com>
```

By signing off, you take responsibility for the whole change, including the AI-generated parts: you must understand
it, have reviewed it and have tested it.

## Pull requests

- Keep pull requests focused: one logical change per pull request.
- Fill in the pull request template.
- Update the docs your change makes outdated (`README.md`, `design.md`, examples).
- Add user-visible changes to the "Unreleased" section of [CHANGELOG.md](CHANGELOG.md).

## Releasing

Maintainers only. Versions are [SemVer](https://semver.org/) git tags `vX.Y.Z`; the package is pushed to
`ghcr.io/teeverr/function-preserve-resources:vX.Y.Z`.

| Branch        | Purpose                                                    |
|---------------|------------------------------------------------------------|
| `master`      | Development; pull requests target it                       |
| `release-X.Y` | Cut from `master` for each minor release; only fixes land  |

Every push to `master` or `release-*` also pushes a development package `v0.0.0-<date>-<sha>`.

### Minor release (`vX.Y.0`)

1. Pull request to `master`: in `CHANGELOG.md`, rename "Unreleased" to `vX.Y.0 - YYYY-MM-DD` and start a new empty
   "Unreleased" section.
2. Cut the branch: `git switch -c release-X.Y origin/master && git push origin release-X.Y`.
3. Run the **Tag** workflow (Actions → Tag, branch `release-X.Y`, version `vX.Y.0`). It creates the tag and starts CI
   on it, which pushes the package as `vX.Y.0`.
4. Create the GitHub release with the changelog section as notes:
   `gh release create vX.Y.0 --verify-tag --title vX.Y.0 --notes-file <section.md>`.

### Patch release (`vX.Y.Z`)

1. Merge the fix to `master` first.
2. Cherry-pick it onto `release-X.Y` in a pull request (`git cherry-pick -x -s <sha>`), including its changelog entry
   under `vX.Y.Z - YYYY-MM-DD`. Add the same section to `CHANGELOG.md` on `master`.
3. Run the **Tag** workflow on `release-X.Y` with version `vX.Y.Z`, then create the GitHub release as above.

## Reporting security issues

Do not open a public issue. See [SECURITY.md](SECURITY.md).

## Code of conduct

This project follows the [CNCF Code of Conduct](CODE_OF_CONDUCT.md).
