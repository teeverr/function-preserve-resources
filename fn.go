package main

import (
	"context"

	"github.com/teeverr/function-preserve-resources/input/v1alpha1"

	"github.com/crossplane/function-sdk-go/errors"
	"github.com/crossplane/function-sdk-go/logging"
	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/request"
	"github.com/crossplane/function-sdk-go/response"
)

const (
	// annotationKeyPreserve opts a single composed resource in or out of
	// preservation. It is read from the *observed* resource, so it must have
	// been written by whichever earlier pipeline step created the resource.
	//
	//   preserveresources.fn.crossplane.io/preserve: "false"  // never preserve
	//   preserveresources.fn.crossplane.io/preserve: "true"   // always preserve
	//
	// In ModeAll, "false" excludes a resource that would otherwise be kept.
	// In ModeAnnotated, "true" is required for a resource to be kept at all.
	// In ModeIntended, the annotation is ignored: it is read from observed
	// state, so it would keep a retired resource alive forever.
	annotationKeyPreserve = v1alpha1.AnnotationKeyPreserve

	// annotationKeyExternalName is the Crossplane external-name annotation. It
	// records the identity of the external resource and must survive
	// preservation, otherwise the provider may create a duplicate.
	annotationKeyExternalName = "crossplane.io/external-name"
)

// Function preserves observed composed resources in the desired state.
type Function struct {
	fnv1.UnimplementedFunctionRunnerServiceServer

	log logging.Logger

	// Global deny-lists from the CLI flags. See excludedKeys.
	excludeAnnotations []string
	excludeLabels      []string
}

// RunFunction observes the composed resources Crossplane already created for
// this composite, and copies the ones missing from the desired state back into
// it, so that Crossplane does not garbage collect them.
//
// Ordering note: this Function only ever *adds* to the desired state. A
// resource already present in the desired state is never touched, so earlier
// pipeline steps always win. That is what makes it safe to append at the end of
// any pipeline.
func (f *Function) RunFunction(_ context.Context, req *fnv1.RunFunctionRequest) (*fnv1.RunFunctionResponse, error) {
	f.log.Debug("Running Function", "tag", req.GetMeta().GetTag())

	// Seed the response from the request. This carries forward the desired
	// state and context produced by earlier pipeline steps. Never build a
	// response from scratch.
	rsp := response.To(req, response.DefaultTTL)

	in := &v1alpha1.PreserveResources{}
	if err := request.GetInput(req, in); err != nil {
		response.Fatal(rsp, errors.Wrapf(err, "cannot get Function input from %T", req))
		return rsp, nil
	}

	in.Default()
	err := in.Validate()
	if err != nil {
		response.Fatal(rsp, errors.Wrapf(err, "invalid Function input %T", in))
		return rsp, nil
	}

	// Only populated in ModeIntended; nil otherwise.
	intended, err := intendedResources(req, in)
	if err != nil {
		response.Fatal(rsp, errors.Wrap(err, "cannot get intended resources"))
		return rsp, nil
	}

	observed, err := request.GetObservedComposedResources(req)
	if err != nil {
		response.Fatal(rsp, errors.Wrap(err, "cannot get observed composed resources"))
		return rsp, nil
	}

	desired, err := request.GetDesiredComposedResources(req)
	if err != nil {
		response.Fatal(rsp, errors.Wrap(err, "cannot get desired composed resources"))
		return rsp, nil
	}

	// Built-in, global and step-input keys, merged once per request.
	ex := excludedKeys{
		annotations: union(builtinExcludeAnnotations, f.excludeAnnotations, in.ExcludeAnnotations),
		labels:      union(builtinExcludeLabels, f.excludeLabels, in.ExcludeLabels),
	}

	f.log.Debug("Preserving resources", "mode", in.Mode, "observed", len(observed), "desired", len(desired))

	preserved := 0
	for name, o := range observed {
		// TODO(kirill): consider whether an observed resource with no
		// apiVersion/kind (i.e. one Crossplane has not created yet) should be
		// skipped defensively.
		preserve, err := shouldPreserve(name, o, desired, intended, in)
		if err != nil {
			response.Fatal(rsp, errors.Wrapf(err, "cannot decide whether to preserve resource %q", name))
			return rsp, nil
		}
		if !preserve {
			continue
		}

		cd, err := buildPreservedResource(o, ex)
		if err != nil {
			response.Fatal(rsp, errors.Wrapf(err, "cannot build preserved resource %q", name))
			return rsp, nil
		}

		desired[name] = cd
		preserved++

		f.log.Debug("Preserved resource", "name", name, "apiVersion", o.Resource.GetAPIVersion(), "kind", o.Resource.GetKind())
	}

	if err := response.SetDesiredComposedResources(rsp, desired); err != nil {
		response.Fatal(rsp, errors.Wrap(err, "cannot set desired composed resources"))
		return rsp, nil
	}

	// TODO(kirill): consider surfacing a non-fatal result so users can see what
	// happened in `kubectl describe` of the XR, e.g.:
	//
	//   response.Normalf(rsp, "Preserved %d resource(s)", preserved)
	//
	// Be careful: this produces an event on every reconcile, which is noisy.
	// Maybe only emit when preserved > 0.

	f.log.Debug("Successfully preserved resources", "count", preserved, "desired", len(desired))

	return rsp, nil
}
