# function-preserve-resources

A [Crossplane composition function][functions] that copies already-created composed resources from the **observed**
state back into the **desired** state, so that conditional rendering in earlier pipeline steps cannot accidentally
delete them.

> **Status: skeleton.** The plumbing, packaging and CI are complete; the
> decision and conversion logic is still `TODO`. See [Implementation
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
    apiVersion: preserveresources.fn.crossplane.io/v1beta1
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
  apiVersion: preserveresources.fn.crossplane.io/v1beta1
  kind: PreserveResources
  exclude:
    - transient-config
    - some-other-resource
```

### Inverting the logic

`mode: Annotated` preserves nothing unless a resource explicitly opts in with
`preserveresources.fn.crossplane.io/preserve: "true"`. Useful when migrating an existing composition gradually, or when
preservation is the exception.

```yaml
input:
  apiVersion: preserveresources.fn.crossplane.io/v1beta1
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
  apiVersion: preserveresources.fn.crossplane.io/v1beta1
  kind: PreserveResources
  mode: Intended
```

The fully spelled-out equivalent:

```yaml
input:
  apiVersion: preserveresources.fn.crossplane.io/v1beta1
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
| `exclude`                         | `[]string`                         | `[]`                                                     | Composition resource names never preserved, regardless of mode.    |
| `intendedResources`               | object                             | —                                                        | Only allowed with `mode: Intended`; optional, all fields defaulted. |
| `intendedResources.source`        | `Context`                          | `Context`                                                | Where the list of intended names comes from.                       |
| `intendedResources.context`       | object                             | —                                                        | Options for `source: Context`. Forbidden for other sources.        |
| `intendedResources.context.key`   | string                             | `preserveresources.fn.crossplane.io/intended-resources` | Pipeline context key holding a list of composition resource names. |

### Annotation reference

| Annotation                                     | Values               | Effect                                                                                  |
|------------------------------------------------|----------------------|-----------------------------------------------------------------------------------------|
| `preserveresources.fn.crossplane.io/preserve` | `"true"` / `"false"` | In `All`, `"false"` opts out. In `Annotated`, `"true"` opts in. Ignored in `Intended`. |

## What gets preserved

A preserved resource is rebuilt from the observed one rather than deep-copied, because observed objects carry
server-populated state that must not be echoed back as desired state.

Kept:

- `apiVersion`, `kind`
- `metadata.name`, `metadata.namespace`
- `metadata.annotations["crossplane.io/external-name"]`
- `spec`

Dropped: `status`, `metadata.uid`, `resourceVersion`, `generation`,
`creationTimestamp`, `managedFields`, `ownerReferences`, and all other annotations and labels.

Readiness is left `Unspecified`, so `function-auto-ready` stays in charge.

## Implementation status

| Component                                        | State                           |
|--------------------------------------------------|---------------------------------|
| `main.go` — CLI, gRPC serving, mTLS              | done                            |
| `input/v1beta1` — input type, CRD codegen        | done                            |
| `fn.go` — request/response plumbing, loop        | done                            |
| `fn.go` — input validation                       | TODO                            |
| `preserve.go` — `shouldPreserve`                 | TODO                            |
| `preserve.go` — `buildPreservedResource`         | TODO                            |
| `preserve.go` — `excluded`, `preserveAnnotation` | TODO                            |
| `preserve.go` — `intendedResources`              | TODO                            |
| `fn_test.go`, `preserve_test.go`                 | one case written, rest outlined |
| Dockerfile, package, CI, Makefile                | done                            |

Every `TODO(kirill)` carries notes on the decisions involved. Grep for them:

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
| `transient-config` | no         | listed in the composition's `exclude` |
| `opted-out`        | no         | annotated `preserve: "false"`         |

[functions]: https://docs.crossplane.io/latest/concepts/compositions/#use-composition-functions
