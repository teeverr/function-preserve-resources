# Changelog

All notable changes to this project are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/).

## Unreleased

### Added

- Input API `preserveresources.fn.crossplane.io/v1alpha1` `PreserveResources`: modes `All`, `Annotated` and
  `Intended`, `excludeResources`, `strip.annotations`, `strip.labels`, and `intendedResources` read from the
  pipeline context.
- `strip.annotationRegexps` and `strip.labelRegexps`: strip annotation and label keys that match RE2 regexps.
- Defaulting and validation of the input in code, reporting all problems at once.
- Global strip lists for copied annotations and labels: `--strip-annotation`/`STRIP_ANNOTATIONS` and
  `--strip-label`/`STRIP_LABELS`, merged with a built-in list and the step input. `preserveresources.fn.crossplane.io/preserve`
  and `crossplane.io/external-name` cannot be stripped.
- Prometheus metrics `function_preserve_resources_decisions_total` and
  `function_preserve_resources_fatal_results_total`, served on `--metrics-address`/`METRICS_ADDRESS` (default `:8080`).
- Nothing is preserved while the composite is being deleted, and a composed resource that is being deleted is not
  copied back (decision `deleting`). Needed for function-controlled deletion (alpha, Crossplane v2.5).
