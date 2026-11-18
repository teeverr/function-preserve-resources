# Changelog

All notable changes to this project are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/).

## Unreleased

### Added

- Input API `preserveresources.fn.crossplane.io/v1alpha1` `PreserveResources`: modes `All`, `Annotated` and
  `Intended`, `excludeResources`, `excludeAnnotations`, `excludeLabels`, and `intendedResources` read from the
  pipeline context.
- Defaulting and validation of the input in code, reporting all problems at once.
- Global deny-lists for copied annotations and labels: `--exclude-annotation`/`EXCLUDE_ANNOTATIONS` and
  `--exclude-label`/`EXCLUDE_LABELS`, merged with a built-in list and the step input. `preserveresources.fn.crossplane.io/preserve` and
  `crossplane.io/external-name` cannot be excluded.
