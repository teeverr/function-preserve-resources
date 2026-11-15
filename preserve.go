package main

import (
	"github.com/teeverr/function-preserve-resources/input/v1beta1"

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
//  2. in in.Exclude    -> false. An unconditional opt-out that does not
//     require touching the resource itself.
//  3. ModeIntended     -> whether name is in intended. The annotation is
//     ignored: it is read from observed state and never goes away, so it
//     cannot express "this resource was retired".
//  4. annotated        -> the annotation value decides (ModeAll, ModeAnnotated).
//  5. otherwise        -> true in ModeAll, false in ModeAnnotated.
//
// intended is the set returned by intendedResources. It is nil unless Mode is
// ModeIntended.
//
// TODO(kirill): finish. The chain below is wired up; only the intended lookup,
// the mode fallback and the helpers it calls are still placeholders.
//
// Think about:
//   - Is an unparseable annotation value ("yes", "1", "") an error, or is it
//     ignored with a log line? An error is louder but can wedge a reconcile.
//     Returning (bool, error) would let RunFunction decide; that changes this
//     signature, so decide before you write much.
//   - Should Exclude win over an explicit annotation of "true"? The chain
//     above says yes. Make sure the tests pin whichever answer you pick.
//   - Linear search over in.Exclude is fine for realistic sizes, but building
//     a set once in RunFunction reads better if Exclude can be long.
func shouldPreserve(name resource.Name, o resource.ObservedComposed, desired map[resource.Name]*resource.DesiredComposed, intended map[resource.Name]struct{}, in *v1beta1.PreserveResources) bool {
	// 1. Never override what an earlier pipeline step asked for.
	if _, ok := desired[name]; ok {
		return false
	}

	// 2. Explicit exclusion by name.
	if excluded(name, in) {
		return false
	}

	// 3. The composition's list of intended resources is the only source of
	// truth in this mode.
	if in.Mode == v1beta1.ModeIntended {
		// TODO(kirill): return whether name is a key of intended.
		_ = intended
		return false
	}

	// 4. Explicit opt-in / opt-out on the resource itself.
	if value, found := preserveAnnotation(o); found {
		return value
	}

	// 5. Fall back to the mode default.
	// TODO(kirill): return true for ModeAll, false for ModeAnnotated. Decide
	// what an empty or unrecognised Mode does here, or guarantee in
	// RunFunction that it can never reach this point.
	return false
}

// buildPreservedResource converts an observed composed resource into a desired
// one.
//
// This is deliberately *not* a deep copy of the observed object. The observed
// object carries server-populated state that must not be echoed back as
// desired state:
//
//	metadata.resourceVersion, uid, generation, creationTimestamp,
//	managedFields, ownerReferences, labels written by Crossplane, and status
//
// The go-templating `preserve-resources` pattern this function replaces keeps only:
//
//	apiVersion
//	kind
//	metadata.name
//	metadata.namespace                       (namespaced resources only)
//	metadata.annotations["crossplane.io/external-name"]
//	spec
//
// TODO(kirill): implement.
//
// Think about:
//   - Build up the result explicitly (allow-list) rather than deep-copying and
//     deleting (deny-list). An allow-list fails safe when Kubernetes or a
//     provider adds new metadata fields.
//   - The external-name annotation is the one that really matters. Losing it
//     can make a provider create a duplicate external resource. Consider
//     whether its absence should be an error rather than a silent omission.
//   - Does anything other than `spec` need carrying over? Some resources put
//     meaningful input in `data` (ConfigMap) or `stringData` (Secret). The
//     go-templating pattern only ever handles `spec`.
//   - Should other annotations and labels be preserved? The templates
//     deliberately `pick` only external-name. Widening this is a real design
//     decision, not an oversight: composition-resource-name is implied by the
//     map key, and Crossplane manages its own labels.
//   - Leave DesiredComposed.Ready as the zero value (ReadyUnspecified) so that
//     a later function-auto-ready step decides readiness.
//
// Useful helpers: o.Resource.GetAPIVersion(), GetKind(), GetName(),
// GetNamespace(), GetAnnotations(), and fieldpath.Pave(o.Resource.Object) for
// reading and writing nested fields such as "spec".
func buildPreservedResource(o resource.ObservedComposed, in *v1beta1.PreserveResources) (*resource.DesiredComposed, error) {
	cd := resource.NewDesiredComposed()

	// TODO(kirill): populate cd.Resource from o.Resource, for example:
	//
	//	cd.Resource.SetAPIVersion(o.Resource.GetAPIVersion())
	//	cd.Resource.SetKind(o.Resource.GetKind())
	//	cd.Resource.SetName(o.Resource.GetName())
	//	cd.Resource.SetNamespace(o.Resource.GetNamespace())
	//	cd.Resource.SetAnnotations(map[string]string{
	//		annotationKeyExternalName: o.Resource.GetAnnotations()[annotationKeyExternalName],
	//	})
	//	... then copy "spec"
	_ = o
	_ = in
	_ = annotationKeyExternalName

	return cd, nil
}

// excluded reports whether name appears in in.Exclude.
//
// TODO(kirill): implement, or inline into shouldPreserve and delete this.
func excluded(name resource.Name, in *v1beta1.PreserveResources) bool {
	_ = name
	_ = in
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
// TODO(kirill): implement. It assumes RunFunction already defaulted and
// validated in, so Source is Context, Context is non-nil and Context.Key is
// non-empty.
//
// Think about:
//   - request.GetContextKey(req, key) returns (*structpb.Value, bool).
//   - Key missing: return an error. Treating it as "nothing intended" would
//     let Crossplane delete every gated resource, the exact failure this
//     Function exists to prevent. A typo in context.key must fail loudly.
//   - Key present but not a list, or a list with non-string or empty
//     elements: return an error.
//   - Empty list: valid. It means nothing is intended, so nothing is
//     preserved.
//   - Duplicates: harmless in a set. Ignore them or reject them?
func intendedResources(req *fnv1.RunFunctionRequest, in *v1beta1.PreserveResources) (map[resource.Name]struct{}, error) {
	_ = req
	_ = in
	return nil, nil
}

// preserveAnnotation reads the preserveresources.fn.crossplane.io/preserve
// annotation from an observed resource. It returns the parsed value and
// whether the annotation was present at all.
//
// TODO(kirill): implement.
//
// Note the three-state result: absent, present-and-true, present-and-false.
// Collapsing this to a plain bool loses the distinction that ModeAnnotated
// depends on. strconv.ParseBool is the obvious parser, but decide what happens
// when it returns an error.
func preserveAnnotation(o resource.ObservedComposed) (value, found bool) {
	_ = o
	_ = annotationKeyPreserve
	return false, false
}
