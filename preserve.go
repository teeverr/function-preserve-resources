package main

import (
	"regexp"
	"slices"

	"github.com/crossplane/function-sdk-go/errors"
	"github.com/crossplane/function-sdk-go/request"
	"github.com/teeverr/function-preserve-resources/input/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

// A decision is the outcome of decide for one observed composed resource. It
// is also the decision label of the decisions_total metric.
type decision string

const (
	decisionPreserved   decision = "preserved"    // copied into the desired state
	decisionDesired     decision = "desired"      // an earlier step rendered it
	decisionDeleting    decision = "deleting"     // the composite or the resource is being deleted
	decisionExcluded    decision = "excluded"     // listed in excludeResources
	decisionOptedOut    decision = "opted_out"    // annotated preserve: "false"
	decisionNotOptedIn  decision = "not_opted_in" // ModeAnnotated without preserve: "true"
	decisionNotIntended decision = "not_intended" // ModeIntended, not in the intended list
)

// compositeDeleting reports whether the observed composite has a deletion
// timestamp.
func compositeDeleting(req *fnv1.RunFunctionRequest) bool {
	md := req.GetObserved().GetComposite().GetResource().GetFields()["metadata"].GetStructValue().GetFields()
	return md["deletionTimestamp"].GetStringValue() != ""
}

// decide reports whether the observed composed resource named name should be
// copied into the desired state, and why. Only decisionPreserved copies it.
//
// The decision is a filter chain; the first rule that matches wins:
//
//  1. already desired  -> desired. Earlier pipeline steps always win, so this
//     Function is safe to append to any pipeline.
//  2. the composite or the resource has a deletion timestamp -> deleting.
//     Preserving would fight the deletion: with the alpha
//     EnableAlphaFunctionControlledDeletion feature, Crossplane runs the
//     pipeline while the composite is being deleted and deletes composed
//     resources in the order the pipeline drops them.
//  3. in in.ExcludeResources -> excluded. An unconditional opt-out that does
//     not require touching the resource itself. It wins over an annotation
//     of "true".
//  4. ModeIntended     -> preserved if name is in intended, else
//     not_intended. The annotation is ignored: it is read from observed state
//     and never goes away, so it cannot express "this resource was retired".
//  5. annotated "false" -> opted_out (ModeAll, ModeAnnotated).
//  6. otherwise        -> preserved in ModeAll, and in ModeAnnotated only if
//     annotated "true", else not_opted_in.
//
// xrDeleting reports whether the observed composite has a deletion timestamp.
// intended is the set returned by intendedResources. It is nil unless Mode is
// ModeIntended.
//
// It returns an error if the preserve annotation has an invalid value, see
// preserveAnnotation, or if Mode is unknown.
func decide(name resource.Name, o resource.ObservedComposed, desired map[resource.Name]*resource.DesiredComposed, xrDeleting bool, intended map[resource.Name]struct{}, in *v1alpha1.PreserveResources) (decision, error) {
	// 1. Never override what an earlier pipeline step asked for.
	if _, ok := desired[name]; ok {
		return decisionDesired, nil
	}

	// 2. Never resurrect something that is going away.
	if xrDeleting || o.Resource.GetDeletionTimestamp() != nil {
		return decisionDeleting, nil
	}

	// 3. Explicit exclusion by name.
	if excluded(name, in) {
		return decisionExcluded, nil
	}

	// 4.–6. The mode decides. Intended never reads the annotation: it comes
	// from observed state and would keep a retired resource alive forever.
	// All and Annotated let the annotation win when present.
	switch mode := in.Mode; mode {
	case v1alpha1.ModeIntended:
		if _, ok := intended[name]; ok {
			return decisionPreserved, nil
		}
		return decisionNotIntended, nil
	case v1alpha1.ModeAll:
		value, found, err := preserveAnnotation(o)
		switch {
		case err != nil:
			return "", err
		case found && !value:
			return decisionOptedOut, nil
		default:
			return decisionPreserved, nil
		}
	case v1alpha1.ModeAnnotated:
		value, found, err := preserveAnnotation(o)
		switch {
		case err != nil:
			return "", err
		case !found:
			return decisionNotOptedIn, nil
		case !value:
			return decisionOptedOut, nil
		default:
			return decisionPreserved, nil
		}
	default:
		return "", errors.Errorf("unknown mode %q; must be one of %q", mode, v1alpha1.Modes)
	}
}

// withoutKeys returns m without the keys in exclude or matching excludeRegexps,
// or nil if nothing is left, so that no empty labels/annotations map is written.
func withoutKeys(m map[string]string, exclude map[string]struct{}, excludeRegexps []*regexp.Regexp) map[string]string {
	var out map[string]string
	for k, v := range m {
		if _, ok := exclude[k]; ok {
			continue
		}
		if slices.ContainsFunc(excludeRegexps, func(re *regexp.Regexp) bool { return re.MatchString(k) }) {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(m))
		}
		out[k] = v
	}
	return out
}

// buildPreservedResource converts an observed composed resource into a desired
// one.
//
// Crossplane applies desired composed resources with server-side apply. Two
// consequences shape what this function must copy:
//
//   - A field Crossplane applied last time and omits now is removed from the
//     object. So anything the composition rendered and this function does not
//     copy (a label, an annotation, a top-level field) is deleted from the real
//     object while the resource is preserved.
//   - A field this function copies is co-owned by Crossplane from then on. A
//     value written by another controller (e.g. a provider) can be re-applied
//     after that controller removed it.
//
// The rebuilt resource therefore contains:
//
//	apiVersion, kind
//	every other top-level field except metadata and status
//	    (spec for most kinds, but also data/binaryData/type for Secrets and
//	    ConfigMaps, rules for Roles, subjects/roleRef for RoleBindings, ...)
//	metadata.name, metadata.namespace (namespaced resources only)
//	metadata.labels      except keys in or matching the label strip lists
//	metadata.annotations except keys in or matching the annotation strip lists
//
// Everything else in metadata (uid, resourceVersion, generation,
// creationTimestamp, managedFields, ownerReferences, ...) and status are
// dropped. strip holds the merged strip lists, see union.
//
// Copied values are deep copies, so the result shares no maps with o. Labels
// or annotations that end up empty are omitted rather than written as {}.
// Ready is left as the zero value, which is sent as READY_UNSPECIFIED, so
// readiness is decided like for any other desired resource.
func buildPreservedResource(o resource.ObservedComposed, strip stripKeys) *resource.DesiredComposed {
	cd := resource.NewDesiredComposed()

	// Every top-level field except metadata and status: apiVersion, kind,
	// spec, and also data/binaryData/type, rules, subjects/roleRef, ...
	for k, v := range o.Resource.Object {
		if k == "metadata" || k == "status" {
			continue
		}
		cd.Resource.Object[k] = runtime.DeepCopyJSONValue(v)
	}

	cd.Resource.SetName(o.Resource.GetName())
	cd.Resource.SetNamespace(o.Resource.GetNamespace()) // "" for cluster-scoped: no field is set
	cd.Resource.SetLabels(withoutKeys(o.Resource.GetLabels(), strip.labels, strip.labelRegexps))
	cd.Resource.SetAnnotations(withoutKeys(o.Resource.GetAnnotations(), strip.annotations, strip.annotationRegexps))

	return cd
}

// builtinStripAnnotations are annotation keys that other controllers write
// and remove on their own. Copying them would make Crossplane co-own them and
// could re-apply them after the owning controller removed them. See design.md,
// decision 2.
//
//nolint:gochecknoglobals // effectively a constant; Go has no const slices.
var builtinStripAnnotations = []string{
	"crossplane.io/external-create-pending",
	"crossplane.io/external-create-succeeded",
	"crossplane.io/external-create-failed",
	"kubectl.kubernetes.io/last-applied-configuration",
}

// builtinStripLabels are label keys never copied. None are known yet.
//
//nolint:gochecknoglobals // effectively a constant; Go has no const slices.
var builtinStripLabels []string

// stripKeys holds the merged label and annotation keys, and the step input's
// regexps, that are never copied into a preserved resource.
type stripKeys struct {
	annotations       map[string]struct{}
	labels            map[string]struct{}
	annotationRegexps []*regexp.Regexp
	labelRegexps      []*regexp.Regexp
}

// union merges the strip list layers (built-in, global flags, step input) into
// one set. A layer can only add keys, never remove one. Nil and empty layers
// add nothing, and the result is never nil.
//
// A key in several layers appears once. This is not an error: the layers are
// owned by different people (function maintainers, platform team, composition
// author), who cannot see or change each other's lists. Adding a key globally
// must never break a composition that already lists it.
//
// Empty keys are skipped: a trailing comma in STRIP_ANNOTATIONS yields "",
// and no label or annotation has an empty key.
func union(layers ...[]string) map[string]struct{} {
	set := make(map[string]struct{})
	for _, layer := range layers {
		for _, k := range layer {
			if k == "" {
				continue
			}
			set[k] = struct{}{}
		}
	}
	return set
}

// excluded reports whether name appears in in.ExcludeResources.
func excluded(name resource.Name, in *v1alpha1.PreserveResources) bool {
	if in.ExcludeResources != nil {
		if slices.Contains(in.ExcludeResources, string(name)) {
			return true
		}
	}
	return false
}

// intendedResources returns the set of composition resource names that an
// earlier pipeline step declared as intended, i.e. resources that should exist
// for the current composite resource. It returns nil if Mode is not
// ModeIntended.
//
// With the defaults applied, the context is expected to look like:
//
//	preserveresources.fn.crossplane.io/intended-resources:
//	  - cluster
//	  - cluster-instance-01
//	  - cluster-instance-02
//
// It expects in to be defaulted and validated, so Source is Context, Context
// is non-nil and Context.Key is non-empty.
//
// A missing key is an error, never "nothing intended": that would let
// Crossplane delete every gated resource. A value that is not a list, or a
// list with an empty element, is an error too. An empty list is valid and
// means nothing is intended. Duplicate names are ignored. An unknown Source is
// an error; Validate rejects it first.
func intendedResources(req *fnv1.RunFunctionRequest, in *v1alpha1.PreserveResources) (map[resource.Name]struct{}, error) {
	if in.Mode != v1alpha1.ModeIntended {
		return nil, nil
	}
	if in.IntendedResources.Source == v1alpha1.IntendedResourcesSourceContext {
		key := in.IntendedResources.Context.Key
		v, found := request.GetContextKey(req, key)
		if !found {
			return nil, errors.Errorf("intended resources context key %q not found", key)
		}
		if v.GetListValue() == nil {
			return nil, errors.Errorf("intended resources context key %q is not a list", key)
		}
		intended := make(map[resource.Name]struct{})
		var errs []error
		for _, item := range v.GetListValue().GetValues() {
			if item.GetStringValue() == "" {
				errs = append(errs, errors.Errorf("intended resources context key %q contains an empty string", key))
				continue
			}
			intended[resource.Name(item.GetStringValue())] = struct{}{}
		}
		if len(errs) > 0 {
			return nil, errors.Join(errs...)
		}

		return intended, nil
	}
	return nil, errors.Errorf("unknown intended resources source %q", in.IntendedResources.Source)
}

// preserveAnnotation reads the preserveresources.fn.crossplane.io/preserve
// annotation from an observed resource. It returns the parsed value and
// whether the annotation was present at all.
//
// Only the exact values "true" and "false" are valid. Any other value,
// including "", "True" or "1", is an error: the caller fails the step instead
// of guessing, since a guess of "absent" could let Crossplane delete the
// resource in ModeAnnotated.
//
// The result has three states: absent, present-and-true, present-and-false.
// ModeAll and ModeAnnotated depend on telling absent from false.
func preserveAnnotation(o resource.ObservedComposed) (value, found bool, err error) {
	annotations := o.Resource.GetAnnotations()
	if v, ok := annotations[annotationKeyPreserve]; ok {
		switch v {
		case "true":
			return true, true, nil
		case "false":
			return false, true, nil
		default:
			return false, true, errors.Errorf("invalid preserve annotation value %q; must be \"true\" or \"false\"", v)
		}
	}

	return false, false, nil
}
