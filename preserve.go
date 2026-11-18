package main

import (
	"slices"

	"github.com/crossplane/crossplane-runtime/v2/pkg/fieldpath"
	"github.com/crossplane/function-sdk-go/errors"
	"github.com/crossplane/function-sdk-go/request"
	"github.com/teeverr/function-preserve-resources/input/v1alpha1"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

// shouldPreserve reports whether the observed composed resource named name
// should be copied into the desired state.
//
// The decision is a filter chain; the first rule that matches wins:
//
//  1. already desired  -> false. Earlier pipeline steps always win, so this
//     Function is safe to append to any pipeline.
//  2. in in.ExcludeResources -> false. An unconditional opt-out that does
//     not require touching the resource itself. It wins over an annotation
//     of "true".
//  3. ModeIntended     -> whether name is in intended. The annotation is
//     ignored: it is read from observed state and never goes away, so it
//     cannot express "this resource was retired".
//  4. annotated        -> the annotation value decides (ModeAll, ModeAnnotated).
//  5. otherwise        -> true in ModeAll, false in ModeAnnotated.
//
// intended is the set returned by intendedResources. It is nil unless Mode is
// ModeIntended.
//
// It returns an error if the preserve annotation has an invalid value, see
// preserveAnnotation, or if Mode is unknown.
func shouldPreserve(name resource.Name, o resource.ObservedComposed, desired map[resource.Name]*resource.DesiredComposed, intended map[resource.Name]struct{}, in *v1alpha1.PreserveResources) (bool, error) {
	// 1. Never override what an earlier pipeline step asked for.
	if _, ok := desired[name]; ok {
		return false, nil
	}

	// 2. Explicit exclusion by name.
	if excluded(name, in) {
		return false, nil
	}

	// 3. In this mode the intended list is the only source of truth; the
	// annotation is not even read.
	if in.Mode == v1alpha1.ModeIntended {
		_, ok := intended[name]
		return ok, nil
	}

	// 4. and 5. The annotation decides when present; otherwise the mode does.

	found, value, err := preserveAnnotation(o)
	if err != nil {
		return false, err
	}
	switch mode := in.Mode; mode {
	case v1alpha1.ModeAll:
		return !found || value, nil
	case v1alpha1.ModeAnnotated:
		return found && value, nil
	default:
		return false, errors.Errorf("unknown mode %q; must be one of %q", mode, v1alpha1.Modes)
	}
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
//	metadata.labels      except keys in ex.labels
//	metadata.annotations except keys in ex.annotations
//
// Everything else in metadata (uid, resourceVersion, generation,
// creationTimestamp, managedFields, ownerReferences, ...) is dropped.
//
// TODO(kirill): implement.
//
// ex is already merged (built-in, global flags, step input; see union), so
// only look keys up in it.
//
// Think about:
//   - Deep-copy the copied values (runtime.DeepCopyJSONValue) instead of
//     sharing the nested maps of the observed object.
//   - Do not set an annotation or label map that ends up empty, and never
//     write crossplane.io/external-name with an empty value when the observed
//     resource has none.
//   - Leave DesiredComposed.Ready as the zero value (ReadyUnspecified), so
//     readiness is decided like for any other desired resource.
func buildPreservedResource(o resource.ObservedComposed, ex excludedKeys) (*resource.DesiredComposed, error) {
	cd := resource.NewDesiredComposed()

	// TODO(kirill): populate cd.Resource from o.Resource, for example:
	//
	cd.Resource.SetAPIVersion(o.Resource.GetAPIVersion())
	cd.Resource.SetKind(o.Resource.GetKind())
	cd.Resource.SetName(o.Resource.GetName())
	cd.Resource.SetNamespace(o.Resource.GetNamespace())
	cd.Resource.SetAnnotations(map[string]string{
		annotationKeyExternalName: o.Resource.GetAnnotations()[annotationKeyExternalName],
	})
	//	... then copy "spec"
	o.Resource.Get
	if spec, ok := o.Resource.Object["spec"]; ok {
		paved, err := fieldpath.Pave(cd.Resource.Object).SetValue("spec", spec)
	}

	_ = o
	_ = ex
	_ = annotationKeyExternalName

	return cd, nil
}

// builtinExcludeAnnotations are annotation keys that other controllers write
// and remove on their own. Copying them would make Crossplane co-own them and
// could re-apply them after the owning controller removed them. See design.md,
// decision 2.
var builtinExcludeAnnotations = []string{
	"crossplane.io/external-create-pending",
	"crossplane.io/external-create-succeeded",
	"crossplane.io/external-create-failed",
	"kubectl.kubernetes.io/last-applied-configuration",
}

// builtinExcludeLabels are label keys never copied. None are known yet.
var builtinExcludeLabels []string

// excludedKeys holds the merged label and annotation keys that are never
// copied into a preserved resource.
type excludedKeys struct {
	annotations map[string]struct{}
	labels      map[string]struct{}
}

// union merges the deny-list layers (built-in, global flags, step input) into
// one set. A layer can only add keys, never remove one.
//
// TODO(kirill): implement.
//
// Think about:
//   - Nil and empty layers are fine and add nothing.
//   - A key in several layers appears once.
//   - Empty keys: a trailing comma in EXCLUDE_ANNOTATIONS yields "". Skip
//     them, or reject them at startup in main.go? The step input never has
//     them if Validate checks for it (it does not yet).
//   - Always return a non-nil map, so callers can look keys up without a nil
//     check (a lookup in a nil map works too, but tests are clearer).
func union(layers ...[]string) map[string]struct{} {
	_ = layers
	return nil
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
// means nothing is intended. Duplicate names are ignored.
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
	return nil, errors.Errorf("unknown intended resources source %q, ", in.IntendedResources.Source)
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
