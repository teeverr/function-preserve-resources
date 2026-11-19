# function-preserve-resources

A [Crossplane composition function][functions] that copies already-created composed resources from the **observed**
state back into the **desired** state, so that conditional rendering in earlier pipeline steps cannot accidentally
delete them.

> **Status: alpha, not released.** The `v1alpha1` input may still change. See [Implementation
> status](#implementation-status).

Design decisions and their reasons are recorded in [design.md](design.md).

## The problem

Crossplane treats the desired state as authoritative. A composed resource that disappears from the desired state gets
deleted.

That collides with a very common pipeline pattern: render a resource only once its dependencies are ready.

```gotemplate
{{- if and $vpc.status.atProvider.id $subnet.status.atProvider.id }}
---
apiVersion: eks.aws.upbound.io/v1beta1
kind: Cluster
...
{{- end }}
```

If any dependency briefly stops reporting ready — a transient provider error, a status blip, an upgrade — the `if` goes
false, the Cluster vanishes from the desired state, and Crossplane deletes a production resource.

The established workaround is a final templating step that copies observed resources back into desired. It works, but
every composition carries its own copy of ~20 lines of fiddly Go template:

```gotemplate
{{- range $_, $resourceName := $resourcesToPreserve }}
{{- if not (get $.desired.resources $resourceName) }}
{{- $existingResource := getComposedResource $ ($resourceName | toString) }}
{{- if $existingResource }}
{{- $desiredMetadata := dict "name" (get $existingResource.metadata "name") ... }}
...
```

…which has to be kept in sync by hand across dozens of compositions, and which silently misses any resource whose name
someone forgot to add to the list.

## The solution

Append one step. No list to maintain, no template to copy.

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

That preserves **everything** by default. Placement matters: after all steps that render resources, and before
`function-auto-ready`.

### Safety guarantee

The function only ever *adds* keys to the desired resource map. A resource already present in the desired state is never
modified, so earlier pipeline steps always win and appending this step cannot change existing behaviour.

Nothing is preserved while the XR is being deleted, and a composed resource that is already being deleted is never
brought back.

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
`strip.annotations` fails the step, and listing either in the global list stops the function at startup.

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

### Input reference

| Field                             | Type                               | Default                                                  | Description                                                        |
|-----------------------------------|------------------------------------|----------------------------------------------------------|--------------------------------------------------------------------|
| `mode`                            | `All` \| `Annotated` \| `Intended` | `All`                                                    | Which observed resources are candidates for preservation.          |
| `excludeResources`                | `[]string`                         | `[]`                                                     | Composition resource names never preserved, regardless of mode.    |
| `strip`                           | object                             | —                                                        | Metadata keys not copied into preserved resources. Does not affect which resources are preserved. |
| `strip.annotations`               | `[]string`                         | `[]`                                                     | Annotation keys not copied, in addition to the built-in and global lists. Must not contain `preserveresources.fn.crossplane.io/preserve` or `crossplane.io/external-name`. |
| `strip.labels`                    | `[]string`                         | `[]`                                                     | Label keys not copied, in addition to the built-in and global lists. |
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
  step input (`strip.labels`, `strip.annotations`)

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

## Implementation status

| Component                                        | State                                   |
|--------------------------------------------------|-----------------------------------------|
| `main.go` — CLI, gRPC serving, mTLS              | done                                    |
| `input/v1alpha1` — input type, CRD codegen       | done                                    |
| `fn.go` — request/response handling, loop        | done                                    |
| `fn.go` — input validation                       | done                                    |
| `preserve.go` — `decide`                         | done                                    |
| `preserve.go` — `excluded`, `preserveAnnotation` | done                                    |
| `preserve.go` — `intendedResources`              | done                                    |
| `preserve.go` — `buildPreservedResource`         | done                                    |
| `main.go` — global strip flags, wiring           | done                                    |
| `preserve.go` — `union` (strip list merge)       | done                                    |
| `preserve_test.go`                               | done                                    |
| `fn_test.go`                                     | done                                    |
| `metrics.go` — aggregate Prometheus counters     | done                                    |
| README — related functions                       | TODO                                    |
| Dockerfile, package, CI, Makefile                | done                                    |

The remaining `TODO(kirill)` comments are open decisions, each with notes. Grep for them:

```shell
grep -rn "TODO(kirill)" .
```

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
make render            # crossplane render against the local process
make render-isolated   # same, but without pulling any other function images

make image             # build the runtime image
make xpkg              # build the Crossplane package
```

`make render` uses `example/basic/`, which is set up to demonstrate exactly the failure mode above:
`spec.dependenciesReady: false` means the template does not render the `policy` resource, but `observed.yaml` says it
exists. Once the logic is implemented, `policy` should appear in the rendered output; `transient-config`
should not.

`make render-isolated` uses `example/preserve-only/`, whose pipeline contains only this function. `crossplane render`
starts *every* function listed in the file it is given, so the basic example needs to pull the go-templating image; the
isolated one needs no network at all. Expected outcome once implemented:

| Observed resource  | Preserved? | Why                                   |
|--------------------|------------|---------------------------------------|
| `bucket`           | yes        | nothing excludes it                   |
| `policy`           | yes        | nothing excludes it                   |
| `transient-config` | no         | listed in the composition's `excludeResources` |
| `opted-out`        | no         | annotated `preserve: "false"`         |

[functions]: https://docs.crossplane.io/latest/concepts/compositions/#use-composition-functions
