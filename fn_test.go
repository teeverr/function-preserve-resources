package main

import (
	"context"
	"testing"

	"github.com/crossplane/crossplane-runtime/v2/pkg/logging"
	"github.com/google/go-cmp/cmp"
	"github.com/teeverr/function-preserve-resources/input/v1alpha1"
	"google.golang.org/protobuf/testing/protocmp"
	"google.golang.org/protobuf/types/known/durationpb"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
	"github.com/crossplane/function-sdk-go/response"
)

// Fixtures. Keeping resources as raw JSON strings (rather than building
// structpb by hand) makes the test table readable. resource.MustStructJSON
// parses them.
//
//nolint:unused // observedOptedOut is referenced by the TODO cases below.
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
	// preserved: apiVersion, kind, name, external-name annotation and spec.
	desiredBucket = `{
		"apiVersion": "s3.aws.upbound.io/v1beta1",
		"kind": "Bucket",
		"metadata": {
			"name": "cool-bucket",
			"annotations": {"crossplane.io/external-name": "cool-bucket-abc123"}
		},
		"spec": {"forProvider": {"region": "eu-central-1"}}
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

		// TODO(kirill): fill in the remaining cases. Suggested coverage:
		//
		//   "DoesNotOverrideDesired"
		//       observed["bucket"] and desired["bucket"] both present, with
		//       DIFFERENT spec. Assert the desired one survives untouched.
		//       This is the most important guarantee of the whole Function.
		//
		//   "SkipsExcludedByName"
		//       ExcludeResources: []string{"bucket"}. Assert desired stays empty.
		//
		//   "SkipsOptedOutByAnnotation"
		//       observedOptedOut in ModeAll. Assert desired stays empty.
		//
		//   "InvalidPreserveAnnotation"
		//       Observed resource annotated preserve "yes". Assert a
		//       SEVERITY_FATAL result and that desired is untouched.
		//
		//   "StripsServerPopulatedMetadata"
		//       Arguably covered by the case above, but worth asserting
		//       explicitly that uid/resourceVersion/generation/status are gone,
		//       because that is the subtle part of buildPreservedResource.
		//
		//   "ModeAnnotatedPreservesOnlyOptedIn"
		//       Two observed resources, one annotated "true". Assert only that
		//       one lands in desired.
		//
		//   "ModeAnnotatedIgnoresUnannotated"
		//       Mode: Annotated, plain observed resource. Assert no-op.
		//
		//   "PreservesMultipleResources"
		//       Sanity check that the loop handles more than one.
		//
		//   "InvalidInput"
		//       Mode: "Bogus". Assert a SEVERITY_FATAL result and that the
		//       desired state is untouched.
		//
		//   "ModeIntendedPreservesOnlyIntended"
		//       Context lists "cluster-instance-01" and "-02"; observed has
		//       -01, -02 and -03; desired is empty (gate closed). Assert -01
		//       and -02 are preserved and -03 is not (scale-down 3 -> 2).
		//
		//   "ModeIntendedIgnoresAnnotation"
		//       Observed resource annotated preserve "true" but not intended.
		//       Assert it is not preserved.
		//
		//   "ModeIntendedMissingContextKey"
		//       Mode: Intended, context has no such key. Assert
		//       SEVERITY_FATAL and that desired is untouched.
		//
		//   "ModeIntendedWithoutIntendedResources"
		//       Mode: Intended, IntendedResources nil, list under the default
		//       context key. Assert the defaults apply and intended resources
		//       are preserved.
		//
		//   "IntendedResourcesWithOtherMode"
		//       Mode: All, IntendedResources set. Assert SEVERITY_FATAL.
		//
		//   Note: response.To copies req.Context into rsp.Context, so the
		//   expected response in Intended cases must include the context.
		//
		//   "MissingExternalNameAnnotation"
		//       Decide the contract and pin it down: silently preserve, or
		//       fail loudly? See the TODO in buildPreservedResource.
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Skip("TODO(kirill): remove once RunFunction is implemented")
			f := &Function{log: logging.NewNopLogger()}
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
