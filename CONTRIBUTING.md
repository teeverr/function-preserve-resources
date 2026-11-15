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

- After changing types in `input/v1beta1/`, run `make generate` and commit the regenerated files.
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

## Reporting security issues

Do not open a public issue. See [SECURITY.md](SECURITY.md).

## Code of conduct

This project follows the [CNCF Code of Conduct](CODE_OF_CONDUCT.md).
