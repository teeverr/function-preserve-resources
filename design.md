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

### 2. Preserved resources are rebuilt: all user fields, metadata minus strip lists

A preserved resource is rebuilt from the observed one, keeping:

- `apiVersion`, `kind`
- every other top-level field except `metadata` and `status`
- `metadata.name`, `metadata.namespace`
- `metadata.labels` and `metadata.annotations`, except keys on a strip list

The rest of `metadata` (uid, resourceVersion, generation, creationTimestamp, managedFields, ownerReferences, ...) and
`status` are dropped. Readiness is left unspecified; it is decided the same way as for any other desired resource (by a
later step, or by Crossplane).

The label and annotation strip list is the union of three layers, each of which can only add keys:

1. a built-in list of keys that other controllers write and remove on their own, at least the provider's
   `crossplane.io/external-create-pending`, `-succeeded` and `-failed`, and
   `kubectl.kubernetes.io/last-applied-configuration`;
2. a global list, set on the function's deployment: the `--strip-annotation` and `--strip-label` flags or the
   `STRIP_ANNOTATIONS` and `STRIP_LABELS` environment variables, typically via a `DeploymentRuntimeConfig`;
3. `strip.annotations` and `strip.labels` in the step input.

The step input can also strip keys by pattern: `strip.annotationRegexps` and `strip.labelRegexps` take RE2
expressions, each matched against the whole key (`^(?:...)$`), so `example\.com/.*` doesn't also match
`other.example.com/...`. They are separate fields rather than regexps in the key lists, so that an exact key stays exact
(`.` in a key would otherwise match any character). A regexp that matches a protected annotation is an error, like
listing it. The CRD can't check that a regexp compiles or what it matches, so only `Validate` does. There are no
global regexp flags yet.

**Why all top-level fields:** in Kubernetes, every top-level field except `apiVersion`, `kind`, `metadata` and `status`
is user input, and many kinds have no `spec` (ConfigMap and Secret `data`, Role `rules`, RoleBinding `subjects` and
`roleRef`). Crossplane v2 can compose any of them.

**Why labels and annotations are kept:** Crossplane applies desired composed resources with server-side apply, as field
manager `apiextensions.crossplane.io/composed/<hash>`. A field that manager applied before and now omits is removed
from the object. Keeping only external-name would strip every label and annotation the composition rendered while the
resource is preserved, including the `preserve: "true"` annotation itself, after which `Annotated` mode would stop
preserving it. Verified on a cluster (Crossplane v2.1.8, provider-kubernetes v1.3.1, `test/e2e/`): stripped keys were
removed from the preserved Objects during an outage and came back on recovery; kept keys stayed.

**Why a strip list for them:** every copied key becomes co-owned by Crossplane. A key another controller manages could
then be re-applied after that controller removed it. For `external-create-pending` that can stall the provider with
"cannot determine creation result".

**Why layers only add:** a mistake in one composition must not be able to remove a safety entry.

**Overlap between layers is not an error.** The same key may appear in several layers; the merged list contains it
once. The layers are owned by different people, and a composition author usually cannot see or change the function's
global configuration, so adding a key globally must never break a composition that already lists it. Duplicates
*within* one step-input list are still an error, because they are within the author's control.

**Protected annotations:** `preserveresources.fn.crossplane.io/preserve` and `crossplane.io/external-name` cannot be
stripped. Without the first, server-side apply removes it and `Annotated` mode stops preserving the resource; without
the second, a provider can lose track of the external resource and create a duplicate. Stripping them is an error, in
the step input and in the global flags, rather than silently ignored.

`PreserveConnectionDetails` was dropped: the SDK's `resource.DesiredComposed` only carries `Resource` and `Ready`.

### 3. Modes: `All`, `Annotated`, `Intended`

`mode` answers one question: where do the candidates for preservation come from?

| Mode                  | Candidates                                                                    |
|-----------------------|-------------------------------------------------------------------------------|
| `All` (default)       | Every observed resource, unless opted out by annotation                       |
| `Annotated`           | Only observed resources annotated `preserveresources.fn.crossplane.io/preserve: "true"` |
| `Intended`            | Only resources an earlier step listed as intended                             |

Precedence in `decide` (first match wins). Each outcome is a `decision`, also used as a metric label (decision 9):

1. Already desired: `desired`.
2. The XR or the resource has a `deletionTimestamp`: `deleting`. See below.
3. In `excludeResources`: `excluded`. Applies in every mode.
4. `Intended` mode: `preserved` if the resource is in the intended list, otherwise `not_intended`. The annotation is
   ignored.
5. Annotation present: `"true"` is `preserved`, `"false"` is `opted_out`.
6. Otherwise: `preserved` in `All`, `not_opted_in` in `Annotated`.

**Why nothing is preserved while deleting:** with the alpha `EnableAlphaFunctionControlledDeletion` feature
(Crossplane v2.5), a composition can set `deletionPolicy: Pipeline`. Crossplane then runs the pipeline while the XR is
being deleted, until the pipeline stops desiring composed resources and they are gone. Preserving them would block
the deletion forever. A resource with its own `deletionTimestamp` is still observed in that mode, and copying it back
would only fight the deletion. Without the feature, Crossplane doesn't run the pipeline for a deleting XR, so the rule is a no-op.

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

`PreserveResources.Default()` and `Validate()` (in `input/v1alpha1/validation.go`) enforce what the input CRD declares.

**Why:** Crossplane installs the input CRD with the package, but never validates inputs against it. The Composition
CRD stores `pipeline[].input` without a schema, and `request.GetInput` only unmarshals JSON. CRD defaults, enums and
CEL rules never apply at runtime.

The CRD in `package/input/` still mirrors every check as an enum or CEL rule: `crossplane beta validate` evaluates both
on the inputs of Composition pipeline steps (verified with CLI v2.0.2), so CI can catch mistakes before deploying.
`Validate` and the CRD rules must be kept in sync.

Because the CRD is installed, the API server must accept it. It rejects CEL rules whose estimated cost exceeds the
budget, so a list checked by a rule needs `MaxItems` and an item `MaxLength`. `strip.annotations` and `strip.labels`
allow at most 64 keys of at most 317 characters (the longest valid key). `crossplane beta validate` does not estimate
the cost; `kubectl apply --dry-run=server -f package/input/` does.

`Validate` reports all independent problems at once as a flat list (`[a, b, c]`) using the SDK's `errors.Join`.
Checks that only follow from an already reported problem are skipped (for example, the mode/intendedResources check
when the mode is unknown).

**Why aggregate:** every attempt to fix the input costs a full apply-and-reconcile cycle, so reporting everything at
once saves real time.

### 8. An invalid preserve annotation value is a fatal error

Only the exact values `"true"` and `"false"` are accepted. Anything else (`"yes"`, `"True"`, `"1"`, `""`) fails the
function. In `Intended` mode the annotation is not read, so an invalid value there is not an error.

**Why:** guessing is unsafe. Treating a typo like `"flase"` as absent would let Crossplane delete the resource in
`Annotated` mode. A failed step makes Crossplane apply nothing from that reconcile, so nothing is deleted while the
annotation is fixed. Accepting only the documented values (rather than everything `strconv.ParseBool` accepts) keeps
users from depending on undocumented spellings. This follows decision 6: fail loudly rather than guess.

### 9. Observability through aggregate metrics, not events or conditions

The function exports two Prometheus counters: `decisions_total{composite_kind, composed_kind, mode, decision}` and
`fatal_results_total{composite_kind, reason}`. It returns no normal or warning results and sets no conditions.

**Why not events:** Crossplane turns every normal or warning result into an event, on every reconcile. An incident
that makes many managed resources unready triggers mass preserving across many XRs. Events would then add a write
per XR per reconcile to etcd and the event log, right when the control plane is under stress.

**Why not conditions:** Crossplane only writes the status when it changes, so a condition is cheaper. But it would flap
with every incident, and it would persist on XRs if the function were removed from the pipeline.

**Why bounded labels only:** XR and resource names would create a series per object. The function never learns when an
XR is deleted, so those series would stay until restart. **Why counters:** every reconcile counts each resource
again, so `rate(...{decision="preserved"})` is proportional to the number preserved right now, without the function
keeping state. A separate counter for fatal results is needed because they are successful gRPC calls.

### 10. A separate function

Upstream requests to keep resources a step stopped rendering were closed as stale or not planned
([crossplane/crossplane#4728](https://github.com/crossplane/crossplane/issues/4728),
[#6084](https://github.com/crossplane/crossplane/issues/6084),
[#6899](https://github.com/crossplane/crossplane/issues/6899),
[#7146](https://github.com/crossplane/crossplane/issues/7146)). Alternatives:

- **function-sequencer:** removes successors from the desired state until a predecessor is ready, but keeps successors
  that already exist. Enough when every template always renders. It doesn't help when a template can't render, e.g.
  because it reads observed state that is gone, or when existing templates are already gated by readiness.
- **function-deletion-protection and `Usage`:** block explicit deletes. Usages are only created for desired resources,
  so a resource omitted from the desired state is still garbage collected.
- **`managementPolicies` / `deletionPolicy: Orphan`:** keep the external resource, but the managed resource is still
  deleted and must be re-imported.
- **Function-controlled deletion (alpha):** orders deletion of a deleting XR. It doesn't keep resources of a live XR.

## Open questions

- A per-XR gauge of preserved resources (opt-in, with a TTL to expire series of deleted or recovered XRs, and
  `max by` XR across replicas)? Aggregate metrics tell that something is preserved, not where.
- Verify decision 2 on a real cluster: a co-owned annotation removed by a provider's update is re-applied. (Server-side
  apply removing the labels and annotations that a preserved resource omits is verified.)

## Changes

| Date       | Author         | Change |
|------------|----------------|--------|
| 2026-11-14 | Kirill Sushkov | Initial design: add-only invariant, allow-list rebuild, modes `All` and `Annotated`, `exclude`, annotation read from observed state. |
| 2026-11-14 | Kirill Sushkov | Added `mode: Intended` with `intendedResources` read from the pipeline context, to distinguish gated from retired resources (e.g. scaling `numInstances` down). The annotation is ignored in this mode. |
| 2026-11-15 | Kirill Sushkov | Replaced `intendedResources.contextKey` with the `source` + `context.key` union. Made `intendedResources` optional with `mode: Intended`. Moved defaulting and validation into `input/v1alpha1` with aggregated errors. |
| 2026-11-18 | Kirill Sushkov | An invalid `preserve` annotation value is a fatal error; only `"true"` and `"false"` are valid. |
| 2026-11-18 | Kirill Sushkov | Input API version `v1beta1` → `v1alpha1` while the contract settles. `exclude` → `excludeResources`; added `excludeAnnotations` and `excludeLabels`. Decision 2: copy all top-level fields except `metadata`/`status`, and labels/annotations minus a layered deny-list, because of server-side apply. |
| 2026-11-18 | Kirill Sushkov | Global deny-lists via `--exclude-annotation`/`EXCLUDE_ANNOTATIONS` and `--exclude-label`/`EXCLUDE_LABELS`. `preserveresources.fn.crossplane.io/preserve` and `crossplane.io/external-name` are protected and cannot be excluded. Decision 7: the input CRD keeps CEL rules mirroring `Validate`, for `crossplane beta validate`. |
| 2026-11-19 | Kirill Sushkov | Field names reviewed with colleagues: `excludeAnnotations`/`excludeLabels` → `strip.annotations`/`strip.labels`, and the global flags → `--strip-annotation`/`STRIP_ANNOTATIONS` and `--strip-label`/`STRIP_LABELS`. A separate verb keeps "which resources" (`excludeResources`) apart from "which keys" (`strip`). |
| 2026-11-19 | Kirill Sushkov | Decision 9: aggregate Prometheus metrics (`decisions_total`, `fatal_results_total`) instead of events or conditions; `--metrics-address`/`METRICS_ADDRESS`. Per-XR metrics moved to open questions. |
| 2026-11-19 | Kirill Sushkov | Decision 7: the input CRD is installed with the package after all, so the API server must accept it. Bounded `strip.annotations` and `strip.labels` (64 keys, 317 characters each) to keep the CEL rule within the cost budget, and `Validate` mirrors the bounds. Found on the first install in a cluster. |
| 2026-11-20 | Kirill Sushkov | Decision 3: new decision `deleting`. Nothing is preserved while the XR is being deleted, and a resource that is being deleted is not copied back, for function-controlled deletion (alpha, v2.5). Decision 10: related functions and why a separate function. |
| 2026-11-21 | Kirill Sushkov | Decision 2: `strip.annotationRegexps` and `strip.labelRegexps` strip keys matching RE2 regexps (whole key). Resolves the open question about prefixes. |
