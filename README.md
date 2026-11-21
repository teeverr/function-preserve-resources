# function-preserve-resources

[![CI](https://github.com/teeverr/function-preserve-resources/actions/workflows/ci.yml/badge.svg)](https://github.com/teeverr/function-preserve-resources/actions/workflows/ci.yml)

This [composition function][functions] keeps composed resources that already exist when an earlier pipeline step
stops rendering them, so that Crossplane doesn't delete them.

Features:

- Preserves every existing resource by default. Opt resources out by annotation or by name.
- Only adds missing resources; what earlier steps render is never changed.
- `mode: Intended` keeps resources that are temporarily not rendered, and still lets removed ones be deleted, e.g. after
  scaling down.
- Invalid configuration fails the step instead of deleting anything.
- Prometheus metrics show what is preserved and why.

> **Status: alpha.** The `v1alpha1` input may still change. Design decisions are recorded in [design.md](design.md).

## The problem

Crossplane treats the desired state as authoritative: a composed resource missing from it gets deleted. That collides
with a common pattern, rendering a resource only once its dependencies are ready:

```gotemplate
{{- if and $vpc.status.atProvider.id $subnet.status.atProvider.id }}
---
apiVersion: eks.aws.upbound.io/v1beta1
kind: Cluster
...
{{- end }}
```

If a dependency briefly stops reporting ready, the `if` goes false, the Cluster drops out of the desired state, and
Crossplane deletes it.

The usual workaround is a final templating step that copies observed resources back into desired: ~20 lines of Go
template per composition, kept in sync by hand, and silently missing any resource someone forgot to list.

## Quick start

Install the function:

```yaml
apiVersion: pkg.crossplane.io/v1
kind: Function
metadata:
  name: function-preserve-resources
spec:
  package: ghcr.io/teeverr/function-preserve-resources:v0.0.0
```

Add it after every step that renders resources, and before `function-auto-ready`:

```yaml
- step: preserve-resources
  functionRef:
    name: function-preserve-resources
  input:
    apiVersion: preserveresources.fn.crossplane.io/v1alpha1
    kind: PreserveResources

- step: automatically-detect-ready-composed-resources
  functionRef:
    name: function-auto-ready
```

That's it: every composed resource that exists is kept, even when the steps before stop rendering it.

### Which mode?

| You want to…                                                   | Use                                             |
|----------------------------------------------------------------|-------------------------------------------------|
| Keep everything, opt out a few resources                       | `mode: All` (default), [opt out](#opting-a-resource-out) or [exclude](#excluding-by-name) |
| Keep only a few resources                                      | [`mode: Annotated`](#inverting-the-logic)       |
| Keep gated resources but delete removed ones (scale-down)      | [`mode: Intended`](#preserving-only-intended-resources) |

### Safety guarantees

- Only *adds* resources to the desired state. A resource an earlier step rendered is never modified, so appending this
  step cannot change existing behaviour.
- Nothing is preserved while the XR is being deleted, and a resource that is already being deleted is never brought
  back.
- Invalid input, an invalid `preserve` annotation or a missing intended list fails the step. Crossplane then changes
  nothing, rather than deleting.

## Configuration

### Opting a resource out

Annotate it where it is rendered. The annotation is written to the real object, so it comes back in observed state on
later reconciles:

```yaml
metadata:
  annotations:
    gotemplating.fn.crossplane.io/composition-resource-name: transient-config
    preserveresources.fn.crossplane.io/preserve: "false"
```

### Excluding by name

For resources you cannot or do not want to annotate:

```yaml
input:
  apiVersion: preserveresources.fn.crossplane.io/v1alpha1
  kind: PreserveResources
  excludeResources:
    - transient-config
    - some-other-resource
```

### Stripping annotations or labels

A preserved resource keeps its labels and annotations, except keys that other controllers write and remove on their
own. A built-in list covers the known ones (e.g. a provider's `crossplane.io/external-create-*` annotations). Add more
keys if needed; this cannot remove built-in entries:

```yaml
input:
  apiVersion: preserveresources.fn.crossplane.io/v1alpha1
  kind: PreserveResources
  strip:
    annotations:
      - example.com/written-by-another-controller
    labels: []
```

To strip keys by pattern, use `annotationRegexps` and `labelRegexps`. They take [RE2](https://github.com/google/re2/wiki/Syntax)
regular expressions, and each must match the whole key:

```yaml
  strip:
    annotationRegexps:
      - example\.com/.*        # every annotation with this prefix, but not other.example.com/...
    labelRegexps:
      - .*\.internal/.*
```

These lists only change what is copied into a preserved resource. They do not affect which resources are preserved.

To strip keys in every composition that uses this function, set them on the function's deployment with a
`DeploymentRuntimeConfig`. Use the `STRIP_ANNOTATIONS` and `STRIP_LABELS` environment variables (comma-separated), or
the `--strip-annotation` and `--strip-label` flags:

```yaml
apiVersion: pkg.crossplane.io/v1beta1
kind: DeploymentRuntimeConfig
metadata:
  name: function-preserve-resources
spec:
  deploymentTemplate:
    spec:
      selector: {}
      template:
        spec:
          containers:
            - name: package-runtime
              env:
                - name: STRIP_ANNOTATIONS
                  value: example.com/written-by-another-controller,example.com/another
---
apiVersion: pkg.crossplane.io/v1
kind: Function
metadata:
  name: function-preserve-resources
spec:
  package: ghcr.io/teeverr/function-preserve-resources:v0.0.0
  runtimeConfigRef:
    name: function-preserve-resources
```

The built-in list, the global list and the step input's list are merged. Each can only add keys.

`preserveresources.fn.crossplane.io/preserve` and `crossplane.io/external-name` are always copied. Listing either in
`strip.annotations`, or a regexp that matches either in `strip.annotationRegexps`, fails the step. Listing either in
the global list stops the function at startup.

### Inverting the logic

`mode: Annotated` preserves nothing unless a resource explicitly opts in with
`preserveresources.fn.crossplane.io/preserve: "true"`. Useful when migrating an existing composition gradually, or when
preservation is the exception.

```yaml
input:
  apiVersion: preserveresources.fn.crossplane.io/v1alpha1
  kind: PreserveResources
  mode: Annotated
```

### Preserving only intended resources

`All` and `Annotated` cannot tell a resource that is *temporarily* not rendered (gated on a dependency becoming
Ready) from one that was removed *on purpose* (e.g. an instance count scaled down from 3 to 2). Both are simply missing
from the desired state.

`mode: Intended` resolves this: an earlier step publishes the names of the resources that should exist for the current
composite resource, and only those are preserved. Everything else that is missing from the desired state is left for
Crossplane to delete. The `preserve` annotation is ignored in this mode.

Publish the list from an earlier step, for example with function-go-templating:

```yaml
{{- $intended := list "cluster" }}
{{- range $i := until (int $numInstances) }}
  {{- $intended = append $intended (printf "cluster-instance-%02d" (add $i 1)) }}
{{- end }}
---
apiVersion: meta.gotemplating.fn.crossplane.io/v1alpha1
kind: Context
data:
  "preserveresources.fn.crossplane.io/intended-resources": {{ $intended | toJson }}
```

Then point the function at it. With the default key, `mode: Intended` is enough:

```yaml
input:
  apiVersion: preserveresources.fn.crossplane.io/v1alpha1
  kind: PreserveResources
  mode: Intended
```

The fully spelled-out equivalent:

```yaml
input:
  apiVersion: preserveresources.fn.crossplane.io/v1alpha1
  kind: PreserveResources
  mode: Intended
  intendedResources:
    source: Context                                                # default
    context:
      key: preserveresources.fn.crossplane.io/intended-resources  # default
```

`intendedResources` follows the `source` + matching sub-block pattern (like function-go-templating's `source: Inline`
+ `inline:`). Only the block that matches `source` may be set.

If the context key is missing, the function fails instead of preserving nothing, so a typo cannot delete gated
resources.

[`example/intended/`](example/intended/) shows the whole setup: instances gated on the cluster being Ready, scaled down
from 3 to 2.

### Input reference

| Field                             | Type                               | Default                                                  | Description                                                        |
|-----------------------------------|------------------------------------|----------------------------------------------------------|--------------------------------------------------------------------|
| `mode`                            | `All` \| `Annotated` \| `Intended` | `All`                                                    | Which observed resources are candidates for preservation.          |
| `excludeResources`                | `[]string`                         | `[]`                                                     | Composition resource names never preserved, regardless of mode.    |
| `strip`                           | object                             | —                                                        | Metadata keys not copied into preserved resources. Does not affect which resources are preserved. |
| `strip.annotations`               | `[]string`                         | `[]`                                                     | Annotation keys not copied, in addition to the built-in and global lists. Must not contain `preserveresources.fn.crossplane.io/preserve` or `crossplane.io/external-name`. |
| `strip.labels`                    | `[]string`                         | `[]`                                                     | Label keys not copied, in addition to the built-in and global lists. |
| `strip.annotationRegexps`         | `[]string`                         | `[]`                                                     | RE2 regexps; annotation keys matching any of them, as a whole key, are not copied. Must not match `preserveresources.fn.crossplane.io/preserve` or `crossplane.io/external-name`. |
| `strip.labelRegexps`              | `[]string`                         | `[]`                                                     | RE2 regexps; label keys matching any of them, as a whole key, are not copied. |
| `intendedResources`               | object                             | —                                                        | Only allowed with `mode: Intended`; optional, all fields defaulted. |
| `intendedResources.source`        | `Context`                          | `Context`                                                | Where the list of intended names comes from.                       |
| `intendedResources.context`       | object                             | —                                                        | Options for `source: Context`. Forbidden for other sources.        |
| `intendedResources.context.key`   | string                             | `preserveresources.fn.crossplane.io/intended-resources` | Pipeline context key holding a list of composition resource names. |

### Annotation reference

| Annotation                                     | Values               | Effect                                                                                  |
|------------------------------------------------|----------------------|-----------------------------------------------------------------------------------------|
| `preserveresources.fn.crossplane.io/preserve` | `"true"` / `"false"` | In `All`, `"false"` opts out. In `Annotated`, `"true"` opts in. Ignored in `Intended`. |

Any other value (`"yes"`, `"True"`, `"1"`, `""`) fails the function step, so a typo never leads to a deletion.

### Function flags

Set them as container args or environment variables through a `DeploymentRuntimeConfig` referenced by the
`Function`'s `spec.runtimeConfigRef` (see [Stripping annotations or labels](#stripping-annotations-or-labels)).

| Flag                      | Environment variable    | Default | Description                                                                     |
|---------------------------|-------------------------|---------|---------------------------------------------------------------------------------|
| `-d`, `--debug`           | —                       | `false` | Emit debug logs.                                                                |
| `--network`               | —                       | `tcp`   | Network to listen on for gRPC.                                                  |
| `--address`               | —                       | `:9443` | Address to listen on for gRPC.                                                  |
| `--tls-certs-dir`         | `TLS_SERVER_CERTS_DIR`  | —       | Server certs and CA for mTLS. Set by Crossplane.                                |
| `--insecure`              | —                       | `false` | Run without mTLS; `--tls-certs-dir` is ignored. For local development only.     |
| `--max-recv-message-size` | `MAX_RECV_MESSAGE_SIZE` | `4`     | Maximum size of received messages, in MB.                                       |
| `--metrics-address`       | `METRICS_ADDRESS`       | `:8080` | Address to serve Prometheus metrics on `/metrics`. Empty disables the metrics server. |
| `--strip-annotation`      | `STRIP_ANNOTATIONS`     | —       | Annotation keys never copied, added to the built-in list. Repeatable or comma-separated. Must not contain protected keys; the function refuses to start. |
| `--strip-label`           | `STRIP_LABELS`          | —       | Label keys never copied, added to the built-in list. Repeatable or comma-separated. |

### Metrics

The function serves Prometheus metrics on `--metrics-address` (default `:8080`) at `/metrics`. Next to the SDK's gRPC
metrics (`grpc_server_*`), it exports two counters:

| Metric                                              | Labels                                                    | Description |
|-----------------------------------------------------|-----------------------------------------------------------|-------------|
| `function_preserve_resources_decisions_total`      | `composite_kind`, `composed_kind`, `mode`, `decision`     | One per observed composed resource per run. `decision` is `preserved`, `desired`, `deleting`, `excluded`, `opted_out`, `not_opted_in` or `not_intended`. |
| `function_preserve_resources_fatal_results_total`  | `composite_kind`, `reason`                                | Runs that returned a fatal result. `reason` is `invalid_input`, `intended_resources`, `invalid_annotation` or `internal`. A fatal result is a successful gRPC call, so the gRPC metrics do not show it. |

Kinds are `Kind.group` (e.g. `Bucket.s3.aws.upbound.io`), or `unknown`. Every reconcile counts each resource again, so
the rate of `decision="preserved"` is proportional to how many resources are preserved right now. For example:

```yaml
- alert: ResourcesPreserved
  expr: sum by (composite_kind, composed_kind) (rate(function_preserve_resources_decisions_total{decision="preserved"}[10m])) > 0
  for: 30m
- alert: PreservingFunctionFatal
  expr: sum by (composite_kind, reason) (rate(function_preserve_resources_fatal_results_total[5m])) > 0
  for: 10m
```

There is no per-XR metric (see [design.md](design.md), decision 9). The function emits no events or conditions either.
Find the affected XRs with `--debug` logs, which name every decision.

Crossplane does not expose port 8080 by default. Scrape it with a `PodMonitor`, selecting the function pods and port
`8080`, or add a container port through a `DeploymentRuntimeConfig`.

### Validating inputs before deploying

Crossplane installs the input CRD in `package/input/` with the function, but never validates pipeline inputs against
it, so the function validates its input at runtime. The CRD mirrors the same checks as enums, limits and CEL rules, so
`crossplane beta validate` can catch mistakes in CI:

```shell
crossplane beta validate package/input/ path/to/composition.yaml
```

## What gets preserved

A preserved resource is rebuilt from the observed one rather than deep-copied, because observed objects carry
server-populated state that must not be echoed back as desired state.

Kept:

- `apiVersion`, `kind`
- every other top-level field except `metadata` and `status`: `spec` for most kinds, but also e.g. `data` of a
  ConfigMap or Secret, `rules` of a Role
- `metadata.name`, `metadata.namespace`
- `metadata.labels` and `metadata.annotations`, except keys on the strip lists: built-in, global (function flags) and
  step input (`strip.labels`, `strip.annotations`), and keys matching `strip.labelRegexps` or `strip.annotationRegexps`

The built-in annotation strip list is `crossplane.io/external-create-pending`, `crossplane.io/external-create-succeeded`,
`crossplane.io/external-create-failed` and `kubectl.kubernetes.io/last-applied-configuration`. There are no built-in
labels. `preserveresources.fn.crossplane.io/preserve` and `crossplane.io/external-name` are always copied.

Dropped: `status`, and the rest of `metadata`: `uid`, `resourceVersion`, `generation`, `creationTimestamp`,
`managedFields`, `ownerReferences`, and so on.

Labels and annotations are kept because Crossplane applies the desired state with server-side apply: a label or
annotation the composition rendered and this function left out would be removed from the real object.

Readiness is left `Unspecified`, so it is decided like for any other desired resource.

## Related functions

- [function-sequencer](https://github.com/crossplane-contrib/function-sequencer) gates creation on readiness and keeps
  resources that already exist. It is enough when your templates always render; this function covers templates that
  don't, e.g. because they read observed state that is gone during an outage.
- [function-deletion-protection](https://github.com/crossplane-contrib/function-deletion-protection) and `Usage`
  resources block explicit deletes of resources that are still desired. They don't keep a resource that a step stopped
  rendering. Both combine with this function.

See [design.md](design.md#10-a-separate-function) for the alternatives considered.

## Developing

See [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

```shell
make help              # list targets
make generate          # regenerate deepcopy + input CRD after editing input.go
make test
make lint
make reviewable        # every check CI runs: tidy, generated files, lint, tests

# Terminal 1
make run               # go run . --insecure --debug --address=:9443
# Terminal 2
make render                      # render example/basic/ against the local process
make render EXAMPLE=intended     # or example/annotated/, example/intended/

make image             # build the runtime image (PLATFORM, DOCKER_BUILD_ARGS)
make xpkg              # build the Crossplane package
make push              # push it to XPKG:VERSION
```

To override Makefile variables for your machine, such as a private registry or base image mirrors, put them in a gitignored `local.mk`.

Each example has an `observed.yaml` with what Crossplane already created, and lists the expected outcome at the top:

| Example                                     | Mode        | Shows                                                               |
|---------------------------------------------|-------------|---------------------------------------------------------------------|
| [`basic`](example/basic/)                   | `All`       | A resource gated on readiness is preserved; an opted-out one is not. |
| [`annotated`](example/annotated/)           | `Annotated` | Only the resource annotated `preserve: "true"` is preserved.        |
| [`intended`](example/intended/)             | `Intended`  | Gated instances are preserved; an instance removed by scaling down is not. |

`crossplane render` pulls the function-go-templating and function-auto-ready images.

[functions]: https://docs.crossplane.io/latest/concepts/compositions/#use-composition-functions
