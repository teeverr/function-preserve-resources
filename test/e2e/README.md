# End-to-end test: preserving gated resources

A small composition that mimics a typical database composition: a cluster, and instances that are only rendered once
the cluster is Ready. It uses ConfigMaps (wrapped in provider-kubernetes `Object`s) instead of cloud resources, so it is
free and reacts in seconds.

| Composed resource | Rendered by `cluster-instances` when | Preserved during an outage |
|-------------------|--------------------------------------|----------------------------|
| `cluster`         | always (step `cluster`)              | not needed                 |
| `instance-NN`     | the cluster is Ready                 | yes, up to `numInstances`  |
| `monitor`         | the cluster is Ready                 | no, in `excludeResources`  |

The cluster is Ready while its ConfigMap has `data.ready: "true"`. Its `Object` has no `Update` management policy, so
patching the ConfigMap by hand simulates an outage, and the provider does not revert it.

The instances carry labels and annotations to check the strip lists:

| Key                                | Where it is stripped              |
|------------------------------------|-----------------------------------|
| annotation `example.com/owner`     | `--strip-annotation` (function)   |
| label `example.com/tier`           | `--strip-label` (function)        |
| annotation `example.com/step-only` | `strip.annotations` (step input)  |
| annotation `debug.example.com/trace` | `strip.annotationRegexps` (step input) |
| label `team.example.com/name`      | `strip.labelRegexps` (step input) |
| annotation `example.com/kept`, label `example.com/kept-label` | never  |
| annotation `not-debug.example.com/trace` | never: a regexp must match the whole key |

## Files

| File                  | Content                                                                                 |
|-----------------------|-----------------------------------------------------------------------------------------|
| `00-function.yaml`    | `Function` and `DeploymentRuntimeConfig`. Set `spec.package` to your build first.       |
| `01-definition.yaml`  | XRD `PreservingTest` (namespaced), with `spec.resourceParameters.numInstances`.         |
| `02-composition.yaml` | The pipeline: setup-context, cluster, cluster-instances, preserve-resources, auto-ready.|
| `03-xr.yaml`          | Namespace `preserving-test` and XR `demo` with 3 instances.                             |
| `render/`             | Inputs to check the composition offline with `crossplane render`.                       |

## Before the cluster: render offline

```shell
make run   # in another terminal, with:  go run . --insecure --debug --strip-annotation=example.com/owner --strip-label=example.com/tier
cd test/e2e
crossplane render render/xr.yaml             02-composition.yaml render/functions.yaml --observed-resources=render/observed-ready.yaml  -r
crossplane render render/xr.yaml             02-composition.yaml render/functions.yaml --observed-resources=render/observed-outage.yaml -r
crossplane render render/xr-scaled-down.yaml 02-composition.yaml render/functions.yaml --observed-resources=render/observed-outage.yaml -r
```

Expected: healthy renders everything with all keys. The outage renders `cluster` and the instances without the
stripped keys, and no `monitor`. Outage plus scale-down renders only `instance-01` and `instance-02`.

## Prerequisites in the cluster

- `function-go-templating` and `function-auto-ready`.
- provider-kubernetes with the `ClusterProviderConfig` `providerconfig-k8s`, allowed to manage ConfigMaps in namespace
  `preserving-test`, and started with `--enable-watches` (otherwise outages are noticed only after the poll interval).
- function-preserve-resources, built and pushed to a registry the cluster can pull from: `make xpkg push
  XPKG=<registry>/function-preserve-resources VERSION=<tag>`. Put that package in `00-function.yaml`.

```shell
kubectl get functions.pkg function-go-templating function-auto-ready function-preserve-resources
kubectl get clusterproviderconfigs.kubernetes.m.crossplane.io providerconfig-k8s
kubectl get mrd | grep kubernetes    # all must be ESTABLISHED=True, see below
```

If a provider-kubernetes `ManagedResourceDefinition` is not Established after a provider upgrade (event: "Only one
reference can have Controller set to true", crossplane/crossplane#7311), its CRD keeps the old schema. Deleting an
Object then fails with `propagationPolicy: Unsupported value: ""`, and the scenarios that delete resources hang. Fix:
set `controller: false` on the CRD's ownerReference to the inactive `ProviderRevision`.

## Setup

```shell
kubectl apply -f 00-function.yaml
kubectl wait functions.pkg function-preserve-resources --for=condition=Healthy --timeout=5m
kubectl apply -f 01-definition.yaml
kubectl wait xrd preservingtests.test.example.org --for=condition=Established
kubectl apply -f 02-composition.yaml -f 03-xr.yaml
```

Keep these running in separate terminals:

```shell
watch -n2 kubectl -n preserving-test get preservingtest,objects.kubernetes.m.crossplane.io,configmaps
kubectl -n crossplane-system logs -f deploy/$(kubectl -n crossplane-system get deploy -o name | grep preserve-resources | cut -d/ -f2)
kubectl -n crossplane-system port-forward deploy/$(kubectl -n crossplane-system get deploy -o name | grep preserve-resources | cut -d/ -f2) 8080
```

Metrics: `curl -s localhost:8080/metrics | grep ^function_preserve_resources`.

## Scenarios

Run them in order: each one starts from the state the previous one left.

### 1. Gating: instances follow the cluster

The XR is created with `numInstances: 3`.

Expect:
- First `demo-cluster`, then, once it is Ready, `demo-monitor` and `demo-instance-01..03`, each with a ConfigMap.
- XR `demo` becomes `READY=True`.
- The instance Objects have all eight `example.com` keys.
- Metrics: `decision="desired"` for every resource. Nothing is preserved yet.

Record the UIDs, to prove later that nothing was recreated:

```shell
kubectl -n preserving-test get objects.kubernetes.m.crossplane.io,configmaps -o custom-columns=KIND:.kind,NAME:.metadata.name,UID:.metadata.uid
```

### 2. Outage: instances are preserved

```shell
kubectl -n preserving-test patch configmap demo-cluster --type merge -p '{"data":{"ready":"false"}}'
```

Expect:
- Object `demo-cluster` becomes `READY=False`, then XR `demo` too (`Unready resources: cluster`).
- `demo-instance-01..03` and their ConfigMaps stay, with the **same UIDs**.
- `demo-monitor` and its ConfigMap are **deleted** (`excludeResources`).
- The instance Objects keep `example.com/kept`, `example.com/kept-label` and `not-debug.example.com/trace`.
- `example.com/owner`, `example.com/step-only`, `example.com/tier`, `debug.example.com/trace` and
  `team.example.com/name` are removed by server-side apply, because the
  preserved desired state no longer contains them (verified, see decision 2 in `design.md`). The keys are on the
  Objects, not on the ConfigMaps.
- Logs: `decision=preserved` for the instances, `decision=excluded` for `monitor`.
- Metrics: `decision="preserved"` grows by 3 per reconcile, `decision="excluded"` by 1.

```shell
kubectl -n preserving-test get objects.kubernetes.m.crossplane.io demo-instance-01 -o jsonpath='{.metadata.annotations}{"\n"}{.metadata.labels}{"\n"}'
```

### 3. Scale down during the outage: the retired instance goes

```shell
kubectl -n preserving-test patch preservingtest demo --type merge -p '{"spec":{"resourceParameters":{"numInstances":2}}}'
```

Expect:
- `demo-instance-03` and its ConfigMap are deleted.
- `demo-instance-01` and `demo-instance-02` stay, with the same UIDs.
- Logs: `decision=not_intended` for `instance-03`. Afterwards it is no longer observed, so it disappears from the logs.

### 4. Scale up during the outage: nothing new is created

```shell
kubectl -n preserving-test patch preservingtest demo --type merge -p '{"spec":{"resourceParameters":{"numInstances":3}}}'
```

Expect: no `demo-instance-03`. It is intended, but it is neither rendered (gated) nor observed, so there is nothing
to preserve.

### 5. Recovery

```shell
kubectl -n preserving-test patch configmap demo-cluster --type merge -p '{"data":{"ready":"true"}}'
```

Expect:
- XR `demo` becomes `READY=True` again.
- `demo-monitor` and `demo-instance-03` are created, with new UIDs.
- `demo-instance-01` and `demo-instance-02` keep their UIDs from scenario 1 and get the stripped keys back.
- Logs: only `decision=desired`.

### 6. Scale down while healthy

```shell
kubectl -n preserving-test patch preservingtest demo --type merge -p '{"spec":{"resourceParameters":{"numInstances":1}}}'
```

Expect: `demo-instance-02` and `demo-instance-03` are deleted (`decision=not_intended`), exactly as without the
function.

### 7. Fatal result: nothing is deleted

Make the context key wrong, during an outage, to check that a failing step does not delete the gated resources:

```shell
kubectl -n preserving-test patch configmap demo-cluster --type merge -p '{"data":{"ready":"false"}}'
kubectl edit composition preservingtests.test.example.org
#   in step preserve-resources add:
#     intendedResources:
#       source: Context
#       context:
#         key: example.com/does-not-exist
```

Expect:
- XR `demo` reports the fatal error (`kubectl describe`: `Synced=False`, message about the missing context key).
- `demo-instance-01` is **not** deleted: Crossplane applies nothing from a failed pipeline.
- Metrics: `function_preserve_resources_fatal_results_total{reason="intended_resources"}` grows.

Undo the edit with `kubectl apply -f 02-composition.yaml`, then set `ready` back to `"true"`.

### 8. Invalid input: a regexp may not strip a protected annotation

During an outage, add a strip regexp that matches `crossplane.io/external-name`:

```shell
kubectl -n preserving-test patch configmap demo-cluster --type merge -p '{"data":{"ready":"false"}}'
kubectl patch composition preservingtests.test.example.org --type json \
  -p '[{"op":"add","path":"/spec/pipeline/3/input/strip/annotationRegexps/-","value":"crossplane\\.io/.*"}]'
```

Expect:
- XR `demo` is `Synced=False`: `strip.annotationRegexps: regexp "crossplane\\.io/.*" matches protected annotations:
  ["crossplane.io/external-name"]`.
- Nothing is deleted.
- Metrics: `function_preserve_resources_fatal_results_total{reason="invalid_input"}` grows.

Undo the edit with `kubectl apply -f 02-composition.yaml`, then set `ready` back to `"true"`.

## Cleanup

```shell
kubectl delete -f 03-xr.yaml          # deletes the XR, the Objects and their ConfigMaps
kubectl delete -f 02-composition.yaml -f 01-definition.yaml
kubectl delete -f 00-function.yaml
```
