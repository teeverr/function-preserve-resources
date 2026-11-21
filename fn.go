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
)

// Function preserves observed composed resources in the desired state.
type Function struct {
	fnv1.UnimplementedFunctionRunnerServiceServer

	log     logging.Logger
	metrics *metrics

	// Global strip lists from the CLI flags. See stripKeys.
	stripAnnotations []string
	stripLabels      []string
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

	xrKind := compositeKindLabel(req)
	fatal := func(r fatalReason, err error) (*fnv1.RunFunctionResponse, error) {
		response.Fatal(rsp, err)
		f.metrics.fatalResult(xrKind, r)
		return rsp, nil
	}

	in := &v1alpha1.PreserveResources{}
	if err := request.GetInput(req, in); err != nil {
		return fatal(fatalInvalidInput, errors.Wrapf(err, "cannot get Function input from %T", req))
	}

	in.Default()
	err := in.Validate()
	if err != nil {
		return fatal(fatalInvalidInput, errors.Wrapf(err, "invalid Function input %T", in))
	}

	// Only populated in ModeIntended; nil otherwise.
	intended, err := intendedResources(req, in)
	if err != nil {
		return fatal(fatalIntendedResources, errors.Wrap(err, "cannot get intended resources"))
	}

	observed, err := request.GetObservedComposedResources(req)
	if err != nil {
		return fatal(fatalInternal, errors.Wrap(err, "cannot get observed composed resources"))
	}

	desired, err := request.GetDesiredComposedResources(req)
	if err != nil {
		return fatal(fatalInternal, errors.Wrap(err, "cannot get desired composed resources"))
	}

	// Built-in, global and step-input keys, merged once per request.
	strip := stripKeys{
		annotations: union(builtinStripAnnotations, f.stripAnnotations, in.Strip.GetAnnotations()),
		labels:      union(builtinStripLabels, f.stripLabels, in.Strip.GetLabels()),
	}
	// Validate already compiled them, so errors are not expected here.
	if strip.annotationRegexps, err = v1alpha1.CompileRegexps(in.Strip.GetAnnotationRegexps()); err != nil {
		return fatal(fatalInvalidInput, errors.Wrap(err, "invalid strip.annotationRegexps"))
	}
	if strip.labelRegexps, err = v1alpha1.CompileRegexps(in.Strip.GetLabelRegexps()); err != nil {
		return fatal(fatalInvalidInput, errors.Wrap(err, "invalid strip.labelRegexps"))
	}

	f.log.Debug("Preserving resources", "mode", in.Mode, "observed", len(observed), "desired", len(desired))

	xrDeleting := compositeDeleting(req)

	preserved := 0
	for name, o := range observed {
		d, err := decide(name, o, desired, xrDeleting, intended, in)
		if err != nil {
			return fatal(fatalInvalidAnnotation, errors.Wrapf(err, "cannot decide whether to preserve resource %q", name))
		}
		f.metrics.decision(xrKind, kindLabel(o.Resource.GetAPIVersion(), o.Resource.GetKind()), in.Mode, d)
		f.log.Debug("Decided", "name", name, "decision", d, "apiVersion", o.Resource.GetAPIVersion(), "kind", o.Resource.GetKind())

		if d != decisionPreserved {
			continue
		}
		desired[name] = buildPreservedResource(o, strip)
		preserved++
	}

	if err := response.SetDesiredComposedResources(rsp, desired); err != nil {
		return fatal(fatalInternal, errors.Wrap(err, "cannot set desired composed resources"))
	}

	// Deliberately no event or condition per run: either would be written on
	// every reconcile of every XR. See the metrics instead, and design.md.

	f.log.Debug("Successfully preserved resources", "count", preserved, "desired", len(desired))

	return rsp, nil
}
