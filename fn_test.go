package main

import (
	"context"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	"github.com/google/go-cmp/cmp"
	"github.com/teeverr/function-preserve-resources/input/v1alpha1"
	"google.golang.org/protobuf/testing/protocmp"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
	"github.com/crossplane/function-sdk-go/response"
)

// Fixtures. Keeping resources as raw JSON strings (rather than building
// structpb by hand) makes the test table readable. resource.MustStructJSON
// parses them.
var (
	// A composed resource as Crossplane observes it: full of server-populated
	// state that must NOT be echoed back into the desired state.
	observedBucket = `{
		"apiVersion": "s3.aws.upbound.io/v1beta1",
		"kind": "Bucket",
		"metadata": {
			"name": "cool-bucket",
			"uid": "9f7a2c1e-0000-0000-0000-000000000000",
			"resourceVersion": "12345",
			"generation": 3,
			"creationTimestamp": "2026-01-01T00:00:00Z",
			"annotations": {
				"crossplane.io/external-name": "cool-bucket-abc123",
				"crossplane.io/composition-resource-name": "bucket"
			}
		},
		"spec": {"forProvider": {"region": "eu-central-1"}},
		"status": {"atProvider": {"arn": "arn:aws:s3:::cool-bucket-abc123"}}
	}`

	// The same resource as it should appear in the desired state once
	// preserved: server-populated metadata and status are gone, everything
	// else (including all annotations not on a strip list) is kept.
	desiredBucket = `{
		"apiVersion": "s3.aws.upbound.io/v1beta1",
		"kind": "Bucket",
		"metadata": {
			"name": "cool-bucket",
			"annotations": {
				"crossplane.io/external-name": "cool-bucket-abc123",
				"crossplane.io/composition-resource-name": "bucket"
			}
		},
		"spec": {"forProvider": {"region": "eu-central-1"}}
	}`

	// The bucket as an earlier pipeline step renders it, with a different
	// region than observed.
	renderedBucket = `{
		"apiVersion": "s3.aws.upbound.io/v1beta1",
		"kind": "Bucket",
		"metadata": {"name": "cool-bucket"},
		"spec": {"forProvider": {"region": "eu-west-1"}}
	}`

	// An observed resource that has explicitly opted out of preservation.
	observedOptedOut = `{
		"apiVersion": "s3.aws.upbound.io/v1beta1",
		"kind": "BucketPolicy",
		"metadata": {
			"name": "cool-policy",
			"annotations": {"preserveresources.fn.crossplane.io/preserve": "false"}
		},
		"spec": {"forProvider": {}}
	}`
)

// instance returns a minimal composed resource named name, with the given
// annotations. Observed and preserved forms are identical, so it serves as
// both.
func instance(name string, annotations map[string]string) *structpb.Struct {
	u := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "docdb.aws.upbound.io/v1beta1",
		"kind":       "ClusterInstance",
		"metadata":   map[string]any{"name": name},
		"spec":       map[string]any{"forProvider": map[string]any{"region": "eu-central-1"}},
	}}
	if len(annotations) > 0 {
		u.SetAnnotations(annotations)
	}
	return resource.MustStructObject(u)
}

// intendedContext returns a pipeline context listing names under key.
func intendedContext(key string, names ...string) *structpb.Struct {
	l := make([]any, len(names))
	for i, n := range names {
		l[i] = n
	}
	s, err := structpb.NewStruct(map[string]any{key: l})
	if err != nil {
		panic(err)
	}
	return s
}

// fatal returns a result with SEVERITY_FATAL, as response.Fatal adds it.
func fatal(msg string) *fnv1.Result {
	return &fnv1.Result{
		Severity: fnv1.Severity_SEVERITY_FATAL,
		Message:  msg,
		Target:   fnv1.Target_TARGET_COMPOSITE.Enum(),
	}
}

func TestRunFunction(t *testing.T) {
	type args struct {
		ctx context.Context
		req *fnv1.RunFunctionRequest
	}
	type want struct {
		rsp *fnv1.RunFunctionResponse
		err error
	}

	cases := map[string]struct {
		reason string
		args   args
		want   want
	}{
		// ── Baseline ────────────────────────────────────────────────────────
		"NoObservedResources": {
			reason: "The Function should be a no-op when nothing has been observed yet.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input:    resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}),
					Observed: &fnv1.State{},
					Desired:  &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta:    &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{},
				},
			},
		},

		// ── The core behaviour ──────────────────────────────────────────────
		"PreservesObservedResourceMissingFromDesired": {
			reason: "An observed resource absent from the desired state should be copied into it.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{
							"bucket": {Resource: resource.MustStructJSON(observedBucket)},
						},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta: &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{
						Resources: map[string]*fnv1.Resource{
							"bucket": {Resource: resource.MustStructJSON(desiredBucket)},
						},
					},
				},
			},
		},

		"CompositeDeleting": {
			reason: "Nothing should be preserved while the composite is being deleted, so Crossplane can delete in pipeline order.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}),
					Observed: &fnv1.State{
						Composite: &fnv1.Resource{Resource: resource.MustStructJSON(`{
							"apiVersion": "example.org/v1alpha1",
							"kind": "XDocumentDB",
							"metadata": {"name": "demo", "deletionTimestamp": "2026-01-01T00:00:00Z"}
						}`)},
						Resources: map[string]*fnv1.Resource{
							"bucket": {Resource: resource.MustStructJSON(observedBucket)},
						},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta:    &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{},
				},
			},
		},

		"DoesNotOverrideDesired": {
			reason: "A resource an earlier step rendered must be left exactly as rendered, even if observed differs.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"bucket": {Resource: resource.MustStructJSON(observedBucket)}},
					},
					Desired: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"bucket": {Resource: resource.MustStructJSON(renderedBucket)}},
					},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta: &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"bucket": {Resource: resource.MustStructJSON(renderedBucket)}},
					},
				},
			},
		},
		"PreservesMultipleResources": {
			reason: "Every observed resource missing from desired is preserved, next to the ones already desired.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{
							"a": {Resource: instance("a", nil)},
							"b": {Resource: instance("b", nil)},
							"c": {Resource: instance("c", nil)},
						},
					},
					Desired: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"a": {Resource: instance("a", nil)}},
					},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta: &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{
						Resources: map[string]*fnv1.Resource{
							"a": {Resource: instance("a", nil)},
							"b": {Resource: instance("b", nil)},
							"c": {Resource: instance("c", nil)},
						},
					},
				},
			},
		},
		"SkipsExcludedByName": {
			reason: "A resource listed in excludeResources is not preserved.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{
						Mode:             v1alpha1.ModeAll,
						ExcludeResources: []string{"bucket"},
					}),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"bucket": {Resource: resource.MustStructJSON(observedBucket)}},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta:    &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{},
				},
			},
		},
		"SkipsOptedOutByAnnotation": {
			reason: "In ModeAll, a resource annotated preserve \"false\" is not preserved.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"policy": {Resource: resource.MustStructJSON(observedOptedOut)}},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta:    &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{},
				},
			},
		},
		"ModeAnnotatedPreservesOnlyOptedIn": {
			reason: "In ModeAnnotated, only resources annotated preserve \"true\" are preserved.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeAnnotated}),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{
							"in":  {Resource: instance("in", map[string]string{v1alpha1.AnnotationKeyPreserve: "true"})},
							"out": {Resource: instance("out", nil)},
						},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta: &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{
						Resources: map[string]*fnv1.Resource{
							"in": {Resource: instance("in", map[string]string{v1alpha1.AnnotationKeyPreserve: "true"})},
						},
					},
				},
			},
		},
		"MergesStripListLayers": {
			reason: "Built-in, global (flag) and step-input strip lists all apply.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{
						Mode:  v1alpha1.ModeAll,
						Strip: &v1alpha1.Strip{Annotations: []string{"example.com/step"}},
					}),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"a": {Resource: instance("a", map[string]string{
							"crossplane.io/external-create-pending": "2026-01-01T00:00:00Z",
							"example.com/global":                    "1",
							"example.com/step":                      "1",
							"example.com/keep":                      "1",
						})}},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta: &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"a": {Resource: instance("a", map[string]string{"example.com/keep": "1"})}},
					},
				},
			},
		},

		"StripRegexps": {
			reason: "Keys matching a step-input regexp are not copied.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{
						Mode:  v1alpha1.ModeAll,
						Strip: &v1alpha1.Strip{AnnotationRegexps: []string{`example\.com/.*`}},
					}),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"a": {Resource: instance("a", map[string]string{
							"example.com/a":       "1",
							"example.com/b":       "1",
							"other.example.com/a": "1",
						})}},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta: &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"a": {Resource: instance("a", map[string]string{"other.example.com/a": "1"})}},
					},
				},
			},
		},

		// ── Intended mode ───────────────────────────────────────────────────
		"ModeIntendedPreservesOnlyIntended": {
			reason: "Only intended resources are preserved, so a scale-down (3 -> 2) lets the third go.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input:   resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}),
					Context: intendedContext(v1alpha1.DefaultContextKey, "instance-01", "instance-02"),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{
							"instance-01": {Resource: instance("instance-01", nil)},
							"instance-02": {Resource: instance("instance-02", nil)},
							"instance-03": {Resource: instance("instance-03", nil)},
						},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta:    &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Context: intendedContext(v1alpha1.DefaultContextKey, "instance-01", "instance-02"),
					Desired: &fnv1.State{
						Resources: map[string]*fnv1.Resource{
							"instance-01": {Resource: instance("instance-01", nil)},
							"instance-02": {Resource: instance("instance-02", nil)},
						},
					},
				},
			},
		},
		"ModeIntendedIgnoresAnnotation": {
			reason: "In ModeIntended the preserve annotation is ignored: \"true\" does not keep a retired resource.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input:   resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}),
					Context: intendedContext(v1alpha1.DefaultContextKey),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{
							"retired": {Resource: instance("retired", map[string]string{v1alpha1.AnnotationKeyPreserve: "true"})},
						},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta:    &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Context: intendedContext(v1alpha1.DefaultContextKey),
					Desired: &fnv1.State{},
				},
			},
		},
		"ModeIntendedCustomContextKey": {
			reason: "The intended list is read from the configured context key.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{
						Mode: v1alpha1.ModeIntended,
						IntendedResources: &v1alpha1.IntendedResources{
							Source:  v1alpha1.IntendedResourcesSourceContext,
							Context: &v1alpha1.ContextSource{Key: "example.com/instances"},
						},
					}),
					Context: intendedContext("example.com/instances", "a"),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"a": {Resource: instance("a", nil)}},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta:    &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Context: intendedContext("example.com/instances", "a"),
					Desired: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"a": {Resource: instance("a", nil)}},
					},
				},
			},
		},

		// ── Errors: the desired state passes through untouched ──────────────
		"InvalidPreserveAnnotation": {
			reason: "An invalid preserve annotation value fails the step instead of guessing.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{
							"a": {Resource: instance("a", map[string]string{v1alpha1.AnnotationKeyPreserve: "yes"})},
						},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta:    &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{},
					Results: []*fnv1.Result{fatal(`cannot decide whether to preserve resource "a": invalid preserve annotation value "yes"; must be "true" or "false"`)},
				},
			},
		},
		"InvalidInput": {
			reason: "An invalid input fails the step.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input:   resource.MustStructObject(&v1alpha1.PreserveResources{Mode: "Bogus"}),
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta:    &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{},
					Results: []*fnv1.Result{fatal(`invalid Function input *v1alpha1.PreserveResources: unknown mode "Bogus"; must be one of ["All" "Annotated" "Intended"]`)},
				},
			},
		},
		"IntendedResourcesWithOtherMode": {
			reason: "intendedResources is only allowed with ModeIntended.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{
						Mode:              v1alpha1.ModeAll,
						IntendedResources: &v1alpha1.IntendedResources{Source: v1alpha1.IntendedResourcesSourceContext},
					}),
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta:    &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{},
					Results: []*fnv1.Result{fatal(`invalid Function input *v1alpha1.PreserveResources: intendedResources must not be set when mode is "All"`)},
				},
			},
		},
		"ModeIntendedMissingContextKey": {
			reason: "A missing context key fails the step: an empty list would let Crossplane delete every gated resource.",
			args: args{
				req: &fnv1.RunFunctionRequest{
					Input: resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}),
					Observed: &fnv1.State{
						Resources: map[string]*fnv1.Resource{"a": {Resource: instance("a", nil)}},
					},
					Desired: &fnv1.State{},
				},
			},
			want: want{
				rsp: &fnv1.RunFunctionResponse{
					Meta:    &fnv1.ResponseMeta{Ttl: durationpb.New(response.DefaultTTL)},
					Desired: &fnv1.State{},
					Results: []*fnv1.Result{fatal(`cannot get intended resources: intended resources context key "preserveresources.fn.crossplane.io/intended-resources" not found`)},
				},
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := &Function{log: logging.NewNopLogger(), stripAnnotations: []string{"example.com/global"}}
			rsp, err := f.RunFunction(tc.args.ctx, tc.args.req)

			if diff := cmp.Diff(tc.want.rsp, rsp, protocmp.Transform()); diff != "" {
				t.Errorf("%s\nf.RunFunction(...): -want rsp, +got rsp:\n%s", tc.reason, diff)
			}
			if diff := cmp.Diff(tc.want.err, err, cmp.Comparer(func(a, b error) bool {
				if a == nil || b == nil {
					return a == nil && b == nil
				}
				return a.Error() == b.Error()
			})); diff != "" {
				t.Errorf("%s\nf.RunFunction(...): -want err, +got err:\n%s", tc.reason, diff)
			}
		})
	}
}
