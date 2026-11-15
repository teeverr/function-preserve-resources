package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/teeverr/function-preserve-resources/input/v1beta1"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

// These unit tests cover the decision and conversion logic in isolation, which
// is easier to exhaust than going through RunFunction for every combination.

func TestShouldPreserve(t *testing.T) {
	type args struct {
		name     resource.Name
		o        resource.ObservedComposed
		desired  map[resource.Name]*resource.DesiredComposed
		intended map[resource.Name]struct{}
		in       *v1beta1.PreserveResources
	}

	cases := map[string]struct {
		reason string
		args   args
		want   bool
	}{
		// TODO(kirill): build out the truth table. The interesting axes are:
		//
		//   mode        ∈ {All, Annotated, Intended}
		//   annotation  ∈ {absent, "true", "false"}
		//   in desired  ∈ {yes, no}
		//   in exclude  ∈ {yes, no}
		//   in intended ∈ {yes, no}            (Intended mode only)
		//
		// You do not need every combination, but do pin down the precedence
		// explicitly, especially:
		//
		//   - desired wins over annotation "true"   (ordering guarantee)
		//   - exclude wins over annotation "true"   (is that what you want?)
		//   - annotation "false" wins over ModeAll  (opt-out works)
		//   - annotation "true" is required in ModeAnnotated
		//   - ModeIntended, not intended, annotation "true"  -> false
		//       (a retired resource is not kept alive by a stale annotation)
		//   - ModeIntended, intended, annotation "false"     -> true
		//       (the annotation is ignored in both directions)
		//   - ModeIntended, intended but excluded            -> false
		//   - ModeIntended, intended but already desired     -> false
		//
		// A table with a `reason` string per row doubles as the spec for this
		// Function's behaviour, so write the reasons carefully.
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Skip("TODO(kirill): remove once shouldPreserve is implemented")

			got := shouldPreserve(tc.args.name, tc.args.o, tc.args.desired, tc.args.intended, tc.args.in)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("%s\nshouldPreserve(...): -want, +got:\n%s", tc.reason, diff)
			}
		})
	}
}

func TestBuildPreservedResource(t *testing.T) {
	cases := map[string]struct {
		reason  string
		o       resource.ObservedComposed
		in      *v1beta1.PreserveResources
		want    *resource.DesiredComposed
		wantErr bool
	}{
		// TODO(kirill): cover at minimum:
		//
		//   "StripsServerState"
		//       uid, resourceVersion, generation, creationTimestamp,
		//       managedFields, ownerReferences and status must all be gone.
		//
		//   "KeepsExternalName"
		//       the crossplane.io/external-name annotation survives.
		//
		//   "DropsOtherAnnotations"
		//       everything else is dropped. Assert this deliberately so that
		//       widening the policy later is a conscious, test-breaking change.
		//
		//   "KeepsNamespace"
		//       namespaced resources keep metadata.namespace.
		//
		//   "LeavesReadyUnspecified"
		//       so that function-auto-ready remains in charge of readiness.
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Skip("TODO(kirill): remove once buildPreservedResource is implemented")

			got, err := buildPreservedResource(tc.o, tc.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("%s\nbuildPreservedResource(...): unexpected error state: %v", tc.reason, err)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("%s\nbuildPreservedResource(...): -want, +got:\n%s", tc.reason, diff)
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
	}{
		// TODO(kirill): absent / "true" / "false" / garbage value.
		// Decide and pin down what a garbage value does.
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Skip("TODO(kirill): remove once preserveAnnotation is implemented")

			value, found := preserveAnnotation(tc.o)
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

	cases := map[string]struct {
		reason string
		req    *fnv1.RunFunctionRequest
		in     *v1beta1.PreserveResources
		want   want
	}{
		// TODO(kirill): cover at minimum:
		//
		//   "NotIntendedMode"        Mode All/Annotated -> nil, no error.
		//   "ListFromDefaultKey"     names under the default key -> set.
		//   "ListFromCustomKey"      names under a custom Context.Key -> set.
		//   "EmptyList"              [] -> empty set, no error.
		//   "MissingKey"             key absent -> error (never "nothing").
		//   "NotAList"               e.g. a string or a map -> error.
		//   "NonStringElement"       e.g. [1, "cluster"] -> error.
		//   "EmptyStringElement"     [""] -> error?
		//   "Duplicates"             ["a", "a"] -> decide and pin down.
		//
		// Build the context with structpb, e.g. resource.MustStructJSON(`{...}`)
		// assigned to req.Context.
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Skip("TODO(kirill): remove once intendedResources is implemented")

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
