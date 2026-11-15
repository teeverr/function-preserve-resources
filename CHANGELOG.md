# Changelog

All notable changes to this project are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/).

## Unreleased

### Added

- Input API `preserveresources.fn.crossplane.io/v1beta1` `PreserveResources`: modes `All`, `Annotated` and
  `Intended`, `exclude`, and `intendedResources` read from the pipeline context.
- Defaulting and validation of the input in code, reporting all problems at once.
