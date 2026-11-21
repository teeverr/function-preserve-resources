package main

import (
	"regexp"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/teeverr/function-preserve-resources/input/v1alpha1"
	"google.golang.org/protobuf/types/known/structpb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
	"github.com/crossplane/function-sdk-go/resource/composed"
)

// These unit tests cover the decision and conversion logic in isolation, which
// is easier to exhaust than going through RunFunction for every combination.

// observedWith returns an observed composed resource carrying annotations. A
// nil map means no annotations at all.
func observedWith(annotations map[string]string) resource.ObservedComposed {
	r := composed.New()
	r.SetAPIVersion("s3.aws.upbound.io/v1beta1")
	r.SetKind("Bucket")
	r.SetName("bucket")
	if annotations != nil {
		r.SetAnnotations(annotations)
	}
	return resource.ObservedComposed{Resource: r}
}

func preserveAnnotated(value string) resource.ObservedComposed {
	return observedWith(map[string]string{annotationKeyPreserve: value})
}

func set(names ...resource.Name) map[resource.Name]struct{} {
	s := make(map[resource.Name]struct{}, len(names))
	for _, n := range names {
		s[n] = struct{}{}
	}
	return s
}

func TestDecide(t *testing.T) {
	type args struct {
		name       resource.Name
		o          resource.ObservedComposed
		desired    map[resource.Name]*resource.DesiredComposed
		xrDeleting bool
		intended   map[resource.Name]struct{}
		in         *v1alpha1.PreserveResources
	}

	deletingResource := observedWith(nil)
	deletingResource.Resource.SetDeletionTimestamp(&metav1.Time{Time: time.Unix(0, 0)})

	alreadyDesired := map[resource.Name]*resource.DesiredComposed{"bucket": resource.NewDesiredComposed()}

	cases := map[string]struct {
		reason  string
		args    args
		want    decision
		wantErr bool
	}{
		// ModeAll
		"AllNoAnnotation": {
			reason: "ModeAll preserves a resource without the annotation.",
			args:   args{name: "bucket", o: observedWith(nil), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}},
			want:   decisionPreserved,
		},
		"AllAnnotatedTrue": {
			reason: "ModeAll preserves a resource annotated \"true\".",
			args:   args{name: "bucket", o: preserveAnnotated("true"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}},
			want:   decisionPreserved,
		},
		"AllAnnotatedFalse": {
			reason: "In ModeAll, the annotation \"false\" opts a resource out.",
			args:   args{name: "bucket", o: preserveAnnotated("false"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}},
			want:   decisionOptedOut,
		},
		"AllOtherAnnotationsOnly": {
			reason: "Unrelated annotations do not count as the preserve annotation.",
			args:   args{name: "bucket", o: observedWith(map[string]string{"example.com/a": "false"}), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}},
			want:   decisionPreserved,
		},

		// ModeAnnotated
		"AnnotatedNoAnnotation": {
			reason: "ModeAnnotated does not preserve a resource without the annotation.",
			args:   args{name: "bucket", o: observedWith(nil), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAnnotated}},
			want:   decisionNotOptedIn,
		},
		"AnnotatedAnnotatedTrue": {
			reason: "In ModeAnnotated, the annotation \"true\" opts a resource in.",
			args:   args{name: "bucket", o: preserveAnnotated("true"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAnnotated}},
			want:   decisionPreserved,
		},
		"AnnotatedAnnotatedFalse": {
			reason: "ModeAnnotated does not preserve a resource annotated \"false\".",
			args:   args{name: "bucket", o: preserveAnnotated("false"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAnnotated}},
			want:   decisionOptedOut,
		},

		// ModeIntended
		"IntendedListed": {
			reason: "ModeIntended preserves a resource in the intended list.",
			args:   args{name: "bucket", o: observedWith(nil), intended: set("bucket"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}},
			want:   decisionPreserved,
		},
		"IntendedNotListed": {
			reason: "ModeIntended does not preserve a retired resource, i.e. one missing from the intended list.",
			args:   args{name: "bucket", o: observedWith(nil), intended: set("other"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}},
			want:   decisionNotIntended,
		},
		"IntendedEmptyList": {
			reason: "An empty intended list preserves nothing.",
			args:   args{name: "bucket", o: observedWith(nil), intended: set(), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}},
			want:   decisionNotIntended,
		},
		"IntendedNotListedAnnotatedTrue": {
			reason: "A stale \"true\" annotation must not keep a retired resource alive in ModeIntended.",
			args:   args{name: "bucket", o: preserveAnnotated("true"), intended: set("other"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}},
			want:   decisionNotIntended,
		},
		"IntendedListedAnnotatedFalse": {
			reason: "ModeIntended ignores the annotation in both directions, so \"false\" does not opt out.",
			args:   args{name: "bucket", o: preserveAnnotated("false"), intended: set("bucket"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}},
			want:   decisionPreserved,
		},
		"IntendedInvalidAnnotation": {
			reason: "ModeIntended does not read the annotation, so an invalid value is not an error (design decision 8).",
			args:   args{name: "bucket", o: preserveAnnotated("yes"), intended: set("bucket"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}},
			want:   decisionPreserved,
		},

		// Precedence
		"DesiredWinsOverAnnotation": {
			reason: "A resource an earlier step already desires is never preserved, even when annotated \"true\".",
			args:   args{name: "bucket", o: preserveAnnotated("true"), desired: alreadyDesired, in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAnnotated}},
			want:   decisionDesired,
		},
		"DesiredWinsInIntended": {
			reason: "A resource an earlier step already desires is never preserved, even when intended.",
			args:   args{name: "bucket", o: observedWith(nil), desired: alreadyDesired, intended: set("bucket"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}},
			want:   decisionDesired,
		},
		"OtherResourceDesired": {
			reason: "Only the resource's own name in desired matters.",
			args:   args{name: "bucket", o: observedWith(nil), desired: map[resource.Name]*resource.DesiredComposed{"other": resource.NewDesiredComposed()}, in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}},
			want:   decisionPreserved,
		},
		"ExcludeWinsOverAnnotation": {
			reason: "excludeResources wins over the annotation \"true\".",
			args:   args{name: "bucket", o: preserveAnnotated("true"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAnnotated, ExcludeResources: []string{"bucket"}}},
			want:   decisionExcluded,
		},
		"ExcludeInAll": {
			reason: "excludeResources applies in ModeAll.",
			args:   args{name: "bucket", o: observedWith(nil), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll, ExcludeResources: []string{"other", "bucket"}}},
			want:   decisionExcluded,
		},
		"ExcludeWinsInIntended": {
			reason: "excludeResources applies in ModeIntended too, even to an intended resource.",
			args:   args{name: "bucket", o: observedWith(nil), intended: set("bucket"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended, ExcludeResources: []string{"bucket"}}},
			want:   decisionExcluded,
		},

		"CompositeDeleting": {
			reason: "Nothing is preserved while the composite is being deleted, even when intended.",
			args:   args{name: "bucket", o: observedWith(nil), xrDeleting: true, intended: set("bucket"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}},
			want:   decisionDeleting,
		},
		"ResourceDeleting": {
			reason: "A resource that is being deleted is not resurrected.",
			args:   args{name: "bucket", o: deletingResource, in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}},
			want:   decisionDeleting,
		},
		"DeletingWinsOverAnnotation": {
			reason: "Deletion wins over the annotation \"true\".",
			args:   args{name: "bucket", o: preserveAnnotated("true"), xrDeleting: true, in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAnnotated}},
			want:   decisionDeleting,
		},
		"DesiredWinsOverDeleting": {
			reason: "What an earlier step rendered is left alone, even while deleting.",
			args:   args{name: "bucket", o: observedWith(nil), desired: alreadyDesired, xrDeleting: true, in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}},
			want:   decisionDesired,
		},

		// Errors
		"InvalidAnnotationInAll": {
			reason:  "An invalid annotation value is an error rather than a guess.",
			args:    args{name: "bucket", o: preserveAnnotated("yes"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}},
			wantErr: true,
		},
		"InvalidAnnotationInAnnotated": {
			reason:  "An invalid annotation value is an error rather than a guess.",
			args:    args{name: "bucket", o: preserveAnnotated("True"), in: &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAnnotated}},
			wantErr: true,
		},
		"UnknownMode": {
			reason:  "An unknown mode is an error. RunFunction validates first, so this is a safety net.",
			args:    args{name: "bucket", o: observedWith(nil), in: &v1alpha1.PreserveResources{Mode: "Bogus"}},
			wantErr: true,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := decide(tc.args.name, tc.args.o, tc.args.desired, tc.args.xrDeleting, tc.args.intended, tc.args.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("%s\ndecide(...): unexpected error state: %v", tc.reason, err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("%s\ndecide(...): -want, +got:\n%s", tc.reason, diff)
			}
		})
	}
}

func TestExcluded(t *testing.T) {
	cases := map[string]struct {
		reason string
		name   resource.Name
		in     *v1alpha1.PreserveResources
		want   bool
	}{
		"NilList": {
			reason: "Nothing is excluded without excludeResources.",
			name:   "bucket",
			in:     &v1alpha1.PreserveResources{},
			want:   false,
		},
		"Listed": {
			reason: "A listed name is excluded.",
			name:   "bucket",
			in:     &v1alpha1.PreserveResources{ExcludeResources: []string{"other", "bucket"}},
			want:   true,
		},
		"NotListed": {
			reason: "An unlisted name is not excluded.",
			name:   "bucket",
			in:     &v1alpha1.PreserveResources{ExcludeResources: []string{"other"}},
			want:   false,
		},
		"ExactMatchOnly": {
			reason: "Names match exactly, not by prefix.",
			name:   "bucket",
			in:     &v1alpha1.PreserveResources{ExcludeResources: []string{"buck", "bucket-2"}},
			want:   false,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := excluded(tc.name, tc.in); got != tc.want {
				t.Errorf("%s\nexcluded(...): want %v, got %v", tc.reason, tc.want, got)
			}
		})
	}
}

// fromJSON returns a composed resource parsed from JSON, with the same value
// types (e.g. int64 for integers) as resources decoded from a request.
func fromJSON(t *testing.T, j string) *composed.Unstructured {
	t.Helper()
	r := composed.New()
	if err := r.UnmarshalJSON([]byte(j)); err != nil {
		t.Fatalf("cannot parse %s: %v", j, err)
	}
	return r
}

func TestBuildPreservedResource(t *testing.T) {
	defaults := stripKeys{annotations: union(builtinStripAnnotations), labels: union(builtinStripLabels)}

	cases := map[string]struct {
		reason string
		o      string
		strip  stripKeys
		want   string
	}{
		"ManagedResource": {
			reason: "Server-populated metadata and status are dropped; the rest is kept, including external-name and the preserve annotation.",
			o: `{
				"apiVersion": "s3.aws.upbound.io/v1beta1",
				"kind": "Bucket",
				"metadata": {
					"name": "cool-bucket",
					"uid": "9f7a2c1e-0000-0000-0000-000000000000",
					"resourceVersion": "12345",
					"generation": 3,
					"creationTimestamp": "2026-01-01T00:00:00Z",
					"managedFields": [{"manager": "apiextensions.crossplane.io/composed/abc", "operation": "Apply"}],
					"ownerReferences": [{"apiVersion": "example.crossplane.io/v1", "kind": "XR", "name": "xr", "uid": "1"}],
					"labels": {"team": "a"},
					"annotations": {
						"crossplane.io/external-name": "cool-bucket-abc123",
						"preserveresources.fn.crossplane.io/preserve": "true"
					}
				},
				"spec": {"forProvider": {"region": "eu-central-1", "tags": {"a": "b"}}},
				"status": {"atProvider": {"arn": "arn:aws:s3:::cool-bucket-abc123"}}
			}`,
			strip: defaults,
			want: `{
				"apiVersion": "s3.aws.upbound.io/v1beta1",
				"kind": "Bucket",
				"metadata": {
					"name": "cool-bucket",
					"labels": {"team": "a"},
					"annotations": {
						"crossplane.io/external-name": "cool-bucket-abc123",
						"preserveresources.fn.crossplane.io/preserve": "true"
					}
				},
				"spec": {"forProvider": {"region": "eu-central-1", "tags": {"a": "b"}}}
			}`,
		},
		"ConfigMapWithoutSpec": {
			reason: "Top-level fields other than spec are copied, and namespaced resources keep their namespace.",
			o: `{
				"apiVersion": "v1",
				"kind": "ConfigMap",
				"metadata": {"name": "cm", "namespace": "ns", "uid": "1"},
				"data": {"endpoint": "https://example.com"},
				"binaryData": {"blob": "AAE="},
				"immutable": true
			}`,
			strip: defaults,
			want: `{
				"apiVersion": "v1",
				"kind": "ConfigMap",
				"metadata": {"name": "cm", "namespace": "ns"},
				"data": {"endpoint": "https://example.com"},
				"binaryData": {"blob": "AAE="},
				"immutable": true
			}`,
		},
		"RoleRules": {
			reason: "List-valued top-level fields such as a Role's rules are copied.",
			o: `{
				"apiVersion": "rbac.authorization.k8s.io/v1",
				"kind": "Role",
				"metadata": {"name": "r", "namespace": "ns"},
				"rules": [{"apiGroups": [""], "resources": ["pods"], "verbs": ["get"]}]
			}`,
			strip: defaults,
			want: `{
				"apiVersion": "rbac.authorization.k8s.io/v1",
				"kind": "Role",
				"metadata": {"name": "r", "namespace": "ns"},
				"rules": [{"apiGroups": [""], "resources": ["pods"], "verbs": ["get"]}]
			}`,
		},
		"DropsBuiltInAnnotations": {
			reason: "Annotations other controllers manage, such as a provider's external-create-*, are not copied.",
			o: `{
				"apiVersion": "s3.aws.upbound.io/v1beta1",
				"kind": "Bucket",
				"metadata": {"name": "b", "annotations": {
					"crossplane.io/external-name": "b",
					"crossplane.io/external-create-pending": "2026-01-01T00:00:00Z",
					"crossplane.io/external-create-succeeded": "2026-01-01T00:00:00Z",
					"crossplane.io/external-create-failed": "2026-01-01T00:00:00Z",
					"kubectl.kubernetes.io/last-applied-configuration": "{}"
				}},
				"spec": {}
			}`,
			strip: defaults,
			want: `{
				"apiVersion": "s3.aws.upbound.io/v1beta1",
				"kind": "Bucket",
				"metadata": {"name": "b", "annotations": {"crossplane.io/external-name": "b"}},
				"spec": {}
			}`,
		},
		"DropsStrippedAnnotationsAndLabels": {
			reason: "Keys in the merged strip lists are not copied; the others are.",
			o: `{
				"apiVersion": "v1",
				"kind": "ConfigMap",
				"metadata": {
					"name": "cm",
					"labels": {"keep": "1", "drop": "1"},
					"annotations": {"example.com/keep": "1", "example.com/drop": "1"}
				}
			}`,
			strip: stripKeys{
				annotations: union(builtinStripAnnotations, []string{"example.com/drop"}),
				labels:      union(builtinStripLabels, []string{"drop"}),
			},
			want: `{
				"apiVersion": "v1",
				"kind": "ConfigMap",
				"metadata": {"name": "cm", "labels": {"keep": "1"}, "annotations": {"example.com/keep": "1"}}
			}`,
		},
		"DropsKeysMatchingRegexps": {
			reason: "Keys matching a strip regexp are not copied. A regexp must match the whole key.",
			o: `{
				"apiVersion": "v1",
				"kind": "ConfigMap",
				"metadata": {
					"name": "cm",
					"labels": {"keep": "1", "team.example.com/a": "1", "team.example.com/b": "1"},
					"annotations": {"example.com/a": "1", "example.com/b": "1", "other.example.com/a": "1", "keep": "1"}
				}
			}`,
			strip: stripKeys{
				annotations:       union(builtinStripAnnotations),
				labels:            union(builtinStripLabels),
				annotationRegexps: mustCompile(t, `example\.com/.*`),
				labelRegexps:      mustCompile(t, `team\.example\.com/.*`),
			},
			want: `{
				"apiVersion": "v1",
				"kind": "ConfigMap",
				"metadata": {"name": "cm", "labels": {"keep": "1"}, "annotations": {"other.example.com/a": "1", "keep": "1"}}
			}`,
		},
		"NoEmptyMetadataMaps": {
			reason: "Labels or annotations that end up empty are omitted, not written as {}.",
			o: `{
				"apiVersion": "v1",
				"kind": "ConfigMap",
				"metadata": {
					"name": "cm",
					"labels": {"drop": "1"},
					"annotations": {"crossplane.io/external-create-pending": "2026-01-01T00:00:00Z"}
				}
			}`,
			strip: stripKeys{annotations: union(builtinStripAnnotations), labels: union([]string{"drop"})},
			want: `{
				"apiVersion": "v1",
				"kind": "ConfigMap",
				"metadata": {"name": "cm"}
			}`,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			o := resource.ObservedComposed{Resource: fromJSON(t, tc.o)}
			// Ready stays the zero value, which the SDK sends as READY_UNSPECIFIED.
			want := &resource.DesiredComposed{Resource: fromJSON(t, tc.want)}

			got := buildPreservedResource(o, tc.strip)
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("%s\nbuildPreservedResource(...): -want, +got:\n%s", tc.reason, diff)
			}
		})
	}
}

func TestBuildPreservedResourceDeepCopies(t *testing.T) {
	o := resource.ObservedComposed{Resource: fromJSON(t, `{
		"apiVersion": "v1",
		"kind": "ConfigMap",
		"metadata": {"name": "cm", "labels": {"a": "1"}},
		"data": {"key": "observed"}
	}`)}
	before := o.Resource.DeepCopy()

	got := buildPreservedResource(o, stripKeys{})
	if err := got.Resource.SetString("data.key", "changed"); err != nil {
		t.Fatalf("cannot change preserved resource: %v", err)
	}
	got.Resource.SetLabels(map[string]string{"a": "changed"})

	if diff := cmp.Diff(before.Object, o.Resource.Object); diff != "" {
		t.Errorf("changing the preserved resource must not change the observed one: -before, +after:\n%s", diff)
	}
}

func TestUnion(t *testing.T) {
	cases := map[string]struct {
		reason string
		layers [][]string
		want   map[string]struct{}
	}{
		"NoLayers": {
			reason: "No layers give an empty, non-nil set.",
			want:   map[string]struct{}{},
		},
		"NilAndEmptyLayers": {
			reason: "Nil and empty layers add nothing.",
			layers: [][]string{nil, {}, nil},
			want:   map[string]struct{}{},
		},
		"AllLayersAdd": {
			reason: "Keys from every layer are in the result.",
			layers: [][]string{{"builtin.io/a"}, {"global.io/b"}, {"step.io/c"}},
			want:   map[string]struct{}{"builtin.io/a": {}, "global.io/b": {}, "step.io/c": {}},
		},
		"Overlap": {
			reason: "A key in several layers appears once.",
			layers: [][]string{{"example.com/a"}, {"example.com/a", "example.com/b"}},
			want:   map[string]struct{}{"example.com/a": {}, "example.com/b": {}},
		},
		"EmptyKeysSkipped": {
			reason: "Empty keys, e.g. from a trailing comma in STRIP_ANNOTATIONS, are skipped.",
			layers: [][]string{{"example.com/a", ""}, {""}},
			want:   map[string]struct{}{"example.com/a": {}},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := union(tc.layers...)
			if got == nil {
				t.Fatalf("%s\nunion(...): want a non-nil map", tc.reason)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("%s\nunion(...): -want, +got:\n%s", tc.reason, diff)
			}
		})
	}
}

func TestPreserveAnnotation(t *testing.T) {
	cases := map[string]struct {
		reason    string
		o         resource.ObservedComposed
		wantValue bool
		wantFound bool
		wantErr   bool
	}{
		"NoAnnotations": {
			reason: "A resource without any annotations has no preserve annotation.",
			o:      observedWith(nil),
		},
		"Absent": {
			reason: "Other annotations do not count.",
			o:      observedWith(map[string]string{"crossplane.io/external-name": "x"}),
		},
		"True": {
			reason:    "\"true\" is parsed as true.",
			o:         preserveAnnotated("true"),
			wantValue: true,
			wantFound: true,
		},
		"False": {
			reason:    "\"false\" is parsed as false, and found.",
			o:         preserveAnnotated("false"),
			wantFound: true,
		},
		"InvalidYes": {
			reason:    "Only \"true\" and \"false\" are valid.",
			o:         preserveAnnotated("yes"),
			wantFound: true,
			wantErr:   true,
		},
		"InvalidCapitalized": {
			reason:    "Values are case-sensitive, unlike strconv.ParseBool.",
			o:         preserveAnnotated("True"),
			wantFound: true,
			wantErr:   true,
		},
		"InvalidOne": {
			reason:    "\"1\" is not accepted, unlike strconv.ParseBool.",
			o:         preserveAnnotated("1"),
			wantFound: true,
			wantErr:   true,
		},
		"InvalidEmpty": {
			reason:    "An empty value is present but invalid.",
			o:         preserveAnnotated(""),
			wantFound: true,
			wantErr:   true,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			value, found, err := preserveAnnotation(tc.o)
			if (err != nil) != tc.wantErr {
				t.Fatalf("%s\npreserveAnnotation(...): unexpected error state: %v", tc.reason, err)
			}
			if value != tc.wantValue || found != tc.wantFound {
				t.Errorf("%s\npreserveAnnotation(...): want (%v, %v), got (%v, %v)",
					tc.reason, tc.wantValue, tc.wantFound, value, found)
			}
		})
	}
}

func TestIntendedResources(t *testing.T) {
	type want struct {
		intended map[resource.Name]struct{}
		err      bool
	}

	// intendedInput returns a defaulted Intended-mode input reading key.
	intendedInput := func(key string) *v1alpha1.PreserveResources {
		in := &v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}
		if key != "" {
			in.IntendedResources = &v1alpha1.IntendedResources{Context: &v1alpha1.ContextSource{Key: key}}
		}
		in.Default()
		return in
	}
	// reqWith returns a request whose pipeline context holds fields.
	reqWith := func(fields map[string]*structpb.Value) *fnv1.RunFunctionRequest {
		return &fnv1.RunFunctionRequest{Context: &structpb.Struct{Fields: fields}}
	}
	list := func(vs ...*structpb.Value) *structpb.Value {
		return structpb.NewListValue(&structpb.ListValue{Values: vs})
	}
	str := structpb.NewStringValue

	cases := map[string]struct {
		reason string
		req    *fnv1.RunFunctionRequest
		in     *v1alpha1.PreserveResources
		want   want
	}{
		"ModeAll": {
			reason: "Outside ModeIntended there is no intended list, and the context is not read.",
			req:    &fnv1.RunFunctionRequest{},
			in:     &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll},
		},
		"ModeAnnotated": {
			reason: "Outside ModeIntended there is no intended list, and the context is not read.",
			req:    &fnv1.RunFunctionRequest{},
			in:     &v1alpha1.PreserveResources{Mode: v1alpha1.ModeAnnotated},
		},
		"ListFromDefaultKey": {
			reason: "Names under the default context key form the intended set.",
			req:    reqWith(map[string]*structpb.Value{v1alpha1.DefaultContextKey: list(str("cluster"), str("cluster-instance-01"))}),
			in:     intendedInput(""),
			want:   want{intended: set("cluster", "cluster-instance-01")},
		},
		"ListFromCustomKey": {
			reason: "A custom context.key is honoured, and other keys are ignored.",
			req: reqWith(map[string]*structpb.Value{
				"example.com/names":        list(str("cluster")),
				v1alpha1.DefaultContextKey: list(str("ignored")),
			}),
			in:   intendedInput("example.com/names"),
			want: want{intended: set("cluster")},
		},
		"EmptyList": {
			reason: "An empty list is valid and means nothing is intended.",
			req:    reqWith(map[string]*structpb.Value{v1alpha1.DefaultContextKey: list()}),
			in:     intendedInput(""),
			want:   want{intended: set()},
		},
		"Duplicates": {
			reason: "Duplicate names are ignored.",
			req:    reqWith(map[string]*structpb.Value{v1alpha1.DefaultContextKey: list(str("a"), str("a"))}),
			in:     intendedInput(""),
			want:   want{intended: set("a")},
		},
		"MissingKey": {
			reason: "A missing key is an error, never \"nothing intended\".",
			req:    reqWith(map[string]*structpb.Value{"example.com/other": list(str("a"))}),
			in:     intendedInput(""),
			want:   want{err: true},
		},
		"NoContext": {
			reason: "A request without any context is a missing key.",
			req:    &fnv1.RunFunctionRequest{},
			in:     intendedInput(""),
			want:   want{err: true},
		},
		"NotAListString": {
			reason: "A string is not a list.",
			req:    reqWith(map[string]*structpb.Value{v1alpha1.DefaultContextKey: str("cluster")}),
			in:     intendedInput(""),
			want:   want{err: true},
		},
		"NotAListMap": {
			reason: "A map is not a list.",
			req: reqWith(map[string]*structpb.Value{v1alpha1.DefaultContextKey: structpb.NewStructValue(&structpb.Struct{
				Fields: map[string]*structpb.Value{"cluster": str("x")},
			})}),
			in:   intendedInput(""),
			want: want{err: true},
		},
		"NonStringElement": {
			reason: "Every element must be a string.",
			req:    reqWith(map[string]*structpb.Value{v1alpha1.DefaultContextKey: list(structpb.NewNumberValue(1), str("cluster"))}),
			in:     intendedInput(""),
			want:   want{err: true},
		},
		"EmptyStringElement": {
			reason: "An empty name is an error.",
			req:    reqWith(map[string]*structpb.Value{v1alpha1.DefaultContextKey: list(str("cluster"), str(""))}),
			in:     intendedInput(""),
			want:   want{err: true},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := intendedResources(tc.req, tc.in)
			if (err != nil) != tc.want.err {
				t.Fatalf("%s\nintendedResources(...): unexpected error state: %v", tc.reason, err)
			}
			if diff := cmp.Diff(tc.want.intended, got); diff != "" {
				t.Errorf("%s\nintendedResources(...): -want, +got:\n%s", tc.reason, diff)
			}
		})
	}
}

func mustCompile(t *testing.T, exprs ...string) []*regexp.Regexp {
	t.Helper()
	res, err := v1alpha1.CompileRegexps(exprs)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
