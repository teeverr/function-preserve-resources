# function-preserve-resources

A Crossplane composition function that copies observed composed resources back into the desired state when an earlier
pipeline step did not render them. It works with any pipeline: it makes no assumptions about which functions run before
or after it, only about the desired and observed state it receives.

This document records design decisions and their reasons. For usage, see [README.md](README.md).

## Problem

Compositions often render a resource only once its dependencies are Ready (for example, database instances only after
the cluster is Ready). On a later reconcile, if a dependency is temporarily not Ready, the resource is not rendered.
Crossplane then treats it as removed from the desired state and deletes it.

There are two reasons a composed resource can be missing from the desired state:

| Case        | Example                                               | Expected outcome |
|-------------|-------------------------------------------------------|------------------|
| **Gated**   | Cluster became not Ready, so instances are not rendered | Preserve         |
| **Retired** | `numInstances` changed from 3 to 2                       | Let Crossplane delete it |

Only the composition knows which case applies.

## Decisions

### 1. The function only adds to the desired state

The function only adds keys to the desired composed resources. It never modifies or removes a key that an earlier step
set.

**Why:** earlier steps always win, so appending this step to any pipeline cannot change existing behaviour. This is the
function's main safety guarantee and is pinned by `fn_test.go` (`DoesNotOverrideDesired`).

### 2. Preserved resources are rebuilt from an allow-list

A preserved resource is rebuilt from the observed one, keeping only:

- `apiVersion`, `kind`
- `metadata.name`, `metadata.namespace`
- `metadata.annotations["crossplane.io/external-name"]`
- `spec`

Everything else (status, uid, resourceVersion, managedFields, ownerReferences, other labels and annotations) is dropped.
Readiness is left unspecified; it is decided the same way as for any other desired resource (by a later step, or by
Crossplane).

**Why:** observed objects carry server-populated state that must not be echoed back as desired state. An allow-list
stays safe when Kubernetes or providers add new metadata fields; a deny-list does not. Losing external-name can make a
provider create a duplicate external resource.

`PreserveConnectionDetails` was dropped: the SDK's `resource.DesiredComposed` only carries `Resource` and `Ready`.

### 3. Modes: `All`, `Annotated`, `Intended`

`mode` answers one question: where do the candidates for preservation come from?

| Mode                  | Candidates                                                                    |
|-----------------------|-------------------------------------------------------------------------------|
| `All` (default)       | Every observed resource, unless opted out by annotation                       |
| `Annotated`           | Only observed resources annotated `preserveresources.fn.crossplane.io/preserve: "true"` |
| `Intended`            | Only resources an earlier step listed as intended                             |

Precedence in `shouldPreserve` (first match wins):

1. Already desired: not preserved.
2. In `exclude`: not preserved. Applies in every mode.
3. `Intended` mode: preserved only if the resource is in the intended list. The annotation is ignored.
4. Annotation present: its value decides.
5. Otherwise: preserved in `All`, not preserved in `Annotated`.

**Why a third mode instead of an extra field:** with `intendedResources` as a separate field, the combinations with
`All` and `Annotated` were unclear (`All` plus a list is really just the list). A mode states the intent explicitly.

**Why only `Intended` handles retired resources:** `All` and `Annotated` cannot tell a gated resource from a retired one.
Both are just missing from the desired state. Only something that recomputes the expected names from the current XR
(e.g. instances `1..numInstances`) can tell them apart, so `Intended` lets any earlier step publish that list.

### 4. The preserve annotation lives on the composed resource and is read from observed state

The annotation is written by the step that renders the resource and read back from observed state.

**Why:** it keeps the opt-in/opt-out next to the resource definition, instead of in an XR-level list.

**Consequence:** the annotation is sticky. A retired resource keeps `preserve: "true"` in observed state forever, so in
`Intended` mode the annotation is ignored in both directions. The intended list is the single source of truth there.

### 5. `intendedResources` is a discriminated union

```yaml
mode: Intended
intendedResources:
  source: Context                                                # default
  context:                                                       # optional
    key: preserveresources.fn.crossplane.io/intended-resources  # default
```

`source` selects where the list comes from; only the sub-block matching `source` may be set. Only `Context` is
supported today. A future source (e.g. `Inline`) adds an enum value, a sub-block and one entry in `sourceBlocks`.

**Why:** a flat `contextKey` field only makes sense for one source and would need cross-field rules for every new
source. This follows the Kubernetes union pattern and function-go-templating's `source: Inline` + `inline:`.

The default context key is namespaced (`preserveresources.fn.crossplane.io/...`), following the
`apiextensions.crossplane.io/environment` convention, to avoid clashing with composition-specific keys.

`intendedResources` is optional with `mode: Intended` (all its fields have defaults) and forbidden with any other mode.

### 6. A missing context key is a fatal error

If `mode: Intended` and the context key is absent, the function fails. An empty list is valid and preserves nothing.

**Why:** treating a missing key as "nothing intended" would let Crossplane delete every gated resource, which is the
failure this function exists to prevent. A typo in the key must fail loudly.

### 7. Input is defaulted and validated in code

`PreserveResources.Default()` and `Validate()` (in `input/v1beta1/validation.go`) enforce what the input CRD declares.

**Why:** Crossplane never installs the input CRD. The Composition CRD stores `pipeline[].input` without a schema, and
`request.GetInput` only unmarshals JSON. CRD defaults, enums and CEL rules never apply at runtime; the CRD in
`package/input/` is documentation only.

`Validate` reports all independent problems at once as a flat list (`[a, b, c]`) using the SDK's `errors.Join`.
Checks that only follow from an already reported problem are skipped (for example, the mode/intendedResources check
when the mode is unknown).

**Why aggregate:** every attempt to fix the input costs a full apply-and-reconcile cycle, so reporting everything at
once saves real time.

## Open questions

- Unparseable annotation values (`"yes"`, `""`): fatal error, warning, or ignore?
- Resources without `spec` (ConfigMap `data`, Secret `stringData`): copy other top-level fields?
- Emitting `response.Normalf` on every reconcile may be noisy. Emit only when something was preserved?
- Missing external-name annotation on an observed resource: preserve silently or fail?

## Changes

| Date       | Author         | Change |
|------------|----------------|--------|
| 2026-11-14 | Kirill Sushkov | Initial design: add-only invariant, allow-list rebuild, modes `All` and `Annotated`, `exclude`, annotation read from observed state. |
| 2026-11-14 | Kirill Sushkov | Added `mode: Intended` with `intendedResources` read from the pipeline context, to distinguish gated from retired resources (e.g. scaling `numInstances` down). The annotation is ignored in this mode. |
| 2026-11-15 | Kirill Sushkov | Replaced `intendedResources.contextKey` with the `source` + `context.key` union. Made `intendedResources` optional with `mode: Intended`. Moved defaulting and validation into `input/v1beta1` with aggregated errors. |
