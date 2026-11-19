package main

import (
	"context"
	"strings"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/teeverr/function-preserve-resources/input/v1alpha1"
	"google.golang.org/protobuf/types/known/structpb"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

func TestKindLabel(t *testing.T) {
	cases := map[string]struct {
		apiVersion string
		kind       string
		want       string
	}{
		"Grouped":     {apiVersion: "s3.aws.upbound.io/v1beta1", kind: "Bucket", want: "Bucket.s3.aws.upbound.io"},
		"CoreGroup":   {apiVersion: "v1", kind: "ConfigMap", want: "ConfigMap"},
		"NoKind":      {apiVersion: "v1", want: unknownKind},
		"NoAnything":  {want: unknownKind},
		"NoVersion":   {kind: "Bucket", want: "Bucket"},
		"GroupedNoV1": {apiVersion: "example.org/", kind: "XDB", want: "XDB.example.org"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := kindLabel(tc.apiVersion, tc.kind); got != tc.want {
				t.Errorf("kindLabel(%q, %q) = %q, want %q", tc.apiVersion, tc.kind, got, tc.want)
			}
		})
	}
}

func TestRunFunctionMetrics(t *testing.T) {
	xr := resource.MustStructJSON(`{"apiVersion": "example.org/v1alpha1", "kind": "XDocumentDB", "metadata": {"name": "db"}}`)

	cases := map[string]struct {
		reason string
		req    *fnv1.RunFunctionRequest
		want   string
	}{
		"Decisions": {
			reason: "Every observed composed resource is counted with its decision.",
			req: &fnv1.RunFunctionRequest{
				Input:   resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeIntended}),
				Context: intendedContext(v1alpha1.DefaultContextKey, "instance-01", "instance-02"),
				Observed: &fnv1.State{
					Composite: &fnv1.Resource{Resource: xr},
					Resources: map[string]*fnv1.Resource{
						"instance-01": {Resource: instance("instance-01", nil)},
						"instance-02": {Resource: instance("instance-02", nil)},
						"instance-03": {Resource: instance("instance-03", nil)},
					},
				},
				Desired: &fnv1.State{
					Resources: map[string]*fnv1.Resource{
						"instance-02": {Resource: instance("instance-02", nil)},
					},
				},
			},
			want: `
# HELP function_preserve_resources_decisions_total Observed composed resources by preservation decision. Every reconcile counts each resource again, so the rate of decision="preserved" tracks how many resources are currently preserved.
# TYPE function_preserve_resources_decisions_total counter
function_preserve_resources_decisions_total{composed_kind="ClusterInstance.docdb.aws.upbound.io",composite_kind="XDocumentDB.example.org",decision="desired",mode="Intended"} 1
function_preserve_resources_decisions_total{composed_kind="ClusterInstance.docdb.aws.upbound.io",composite_kind="XDocumentDB.example.org",decision="not_intended",mode="Intended"} 1
function_preserve_resources_decisions_total{composed_kind="ClusterInstance.docdb.aws.upbound.io",composite_kind="XDocumentDB.example.org",decision="preserved",mode="Intended"} 1
`,
		},
		"FatalInvalidInput": {
			reason: "A fatal result is counted with its reason.",
			req: &fnv1.RunFunctionRequest{
				Input:    resource.MustStructObject(&v1alpha1.PreserveResources{Mode: "Bogus"}),
				Observed: &fnv1.State{Composite: &fnv1.Resource{Resource: xr}},
			},
			want: `
# HELP function_preserve_resources_fatal_results_total Runs that returned a fatal result. The gRPC call itself succeeds, so these are not visible in the gRPC metrics.
# TYPE function_preserve_resources_fatal_results_total counter
function_preserve_resources_fatal_results_total{composite_kind="XDocumentDB.example.org",reason="invalid_input"} 1
`,
		},
		"FatalInvalidAnnotation": {
			reason: "An invalid preserve annotation is a fatal result.",
			req: &fnv1.RunFunctionRequest{
				Input: resource.MustStructObject(&v1alpha1.PreserveResources{Mode: v1alpha1.ModeAll}),
				Observed: &fnv1.State{
					Composite: &fnv1.Resource{Resource: xr},
					Resources: map[string]*fnv1.Resource{
						"instance-01": {Resource: instance("instance-01", map[string]string{v1alpha1.AnnotationKeyPreserve: "maybe"})},
					},
				},
			},
			want: `
# HELP function_preserve_resources_fatal_results_total Runs that returned a fatal result. The gRPC call itself succeeds, so these are not visible in the gRPC metrics.
# TYPE function_preserve_resources_fatal_results_total counter
function_preserve_resources_fatal_results_total{composite_kind="XDocumentDB.example.org",reason="invalid_annotation"} 1
`,
		},
		"UnknownCompositeKind": {
			reason: "Without an observed composite the composite_kind is unknown.",
			req: &fnv1.RunFunctionRequest{
				Input: &structpb.Struct{Fields: map[string]*structpb.Value{"mode": structpb.NewNumberValue(1)}},
			},
			want: `
# HELP function_preserve_resources_fatal_results_total Runs that returned a fatal result. The gRPC call itself succeeds, so these are not visible in the gRPC metrics.
# TYPE function_preserve_resources_fatal_results_total counter
function_preserve_resources_fatal_results_total{composite_kind="unknown",reason="invalid_input"} 1
`,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			reg := prometheus.NewPedanticRegistry()
			f := &Function{log: logging.NewNopLogger(), metrics: newMetrics(reg)}

			if _, err := f.RunFunction(context.Background(), tc.req); err != nil {
				t.Fatalf("%s\nf.RunFunction(...): unexpected error: %v", tc.reason, err)
			}
			if err := testutil.GatherAndCompare(reg, strings.NewReader(tc.want)); err != nil {
				t.Errorf("%s\nmetrics mismatch:\n%v", tc.reason, err)
			}
		})
	}
}

// TestMetricsNil checks that a nil *metrics, as in a Function without metrics,
// records nothing instead of panicking.
func TestMetricsNil(_ *testing.T) {
	var m *metrics
	m.decision("a", "b", v1alpha1.ModeAll, decisionPreserved)
	m.fatalResult("a", fatalInternal)
}
