// Package v1alpha1 contains the input type for this Function.
// +kubebuilder:object:generate=true
// +groupName=preserveresources.fn.crossplane.io
// +versionName=v1alpha1
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// This isn't a custom resource, in the sense that we never install its CRD.
// It is a KRM-like object, so we generate a CRD to describe its schema.

// PreserveResources tells this Function which observed composed resources to
// copy back into the desired state.
//
// The Function is intended to run as the last step of a Composition pipeline,
// immediately before function-auto-ready. Earlier steps frequently render a
// resource only once its dependencies are ready; without this Function those
// resources would disappear from the desired state on subsequent reconciles and
// Crossplane would delete them.
//
// Crossplane never installs this CRD, so neither the defaults nor the
// validation rules below are enforced at runtime. RunFunction must apply and
// check them itself. They exist for documentation and for tools such as
// `crossplane beta validate`.
//
// +kubebuilder:object:root=true
// +kubebuilder:storageversion
// +kubebuilder:resource:categories=crossplane
// +kubebuilder:validation:XValidation:rule="!has(self.intendedResources) || (has(self.mode) && self.mode == 'Intended')",message="intendedResources may only be set when mode is Intended"
type PreserveResources struct {
	metav1.TypeMeta `json:",inline"`

	metav1.ObjectMeta `json:"metadata,omitempty"`

	// Mode selects which observed composed resources are candidates for
	// preservation.
	//
	// "All" (the default) preserves every observed resource that is not
	// already in the desired state, except those excluded by ExcludeResources or by the
	// preserveresources.fn.crossplane.io/preserve="false" annotation.
	//
	// "Annotated" inverts the logic: nothing is preserved unless the observed
	// resource carries preserveresources.fn.crossplane.io/preserve="true".
	//
	// "Intended" preserves only the observed resources whose names appear in
	// the list described by IntendedResources. The preserve annotation is
	// ignored in this mode. Use it when resources can be retired on purpose,
	// e.g. when an instance count is scaled down.
	//
	// +kubebuilder:validation:Enum=All;Annotated;Intended
	// +kubebuilder:default=All
	// +optional
	Mode Mode `json:"mode,omitempty"`

	// ExcludeResources is a list of composition resource names that are never
	// preserved, regardless of Mode. These are the keys of the desired and
	// observed resource maps, i.e. the composition resource names assigned by
	// whichever function rendered the resource, not the metadata.name of the
	// composed object.
	//
	// +listType=set
	// +optional
	ExcludeResources []string `json:"excludeResources,omitempty"`

	// Strip lists annotation and label keys that are removed from a
	// preserved resource. It does not affect which resources are preserved.
	//
	// +optional
	Strip *Strip `json:"strip,omitempty"`

	// IntendedResources tells the Function where to find the names of the
	// composed resources that should exist for the current composite
	// resource. Only allowed when Mode is Intended. Optional even then: all
	// of its fields have defaults.
	//
	// +optional
	IntendedResources *IntendedResources `json:"intendedResources,omitempty"`
}

// Strip lists metadata keys that are not copied into a preserved resource.
// Each list extends, and cannot remove entries from, a built-in list and the
// global lists set through the Function's flags. A key is stripped if it is
// in a key list or matches a regexp list.
type Strip struct {
	// Annotations is a list of annotation keys that are not copied into a
	// preserved resource. Use it for annotations that another controller,
	// such as a provider, writes and removes on its own. Copying them would
	// make Crossplane apply them too, and could re-add one the controller has
	// just removed.
	//
	// It must not contain preserveresources.fn.crossplane.io/preserve or
	// crossplane.io/external-name: these are always copied, and listing either
	// is an error.
	//
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MaxLength=317
	// +kubebuilder:validation:XValidation:rule="!self.exists(k, k in ['preserveresources.fn.crossplane.io/preserve', 'crossplane.io/external-name'])",message="strip.annotations must not contain preserveresources.fn.crossplane.io/preserve or crossplane.io/external-name"
	// +optional
	Annotations []string `json:"annotations,omitempty"`

	// Labels is a list of label keys that are not copied into a preserved
	// resource.
	//
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MaxLength=317
	// +optional
	Labels []string `json:"labels,omitempty"`

	// AnnotationRegexps is a list of regular expressions (RE2 syntax). An
	// annotation whose key matches any of them is not copied into a preserved
	// resource. Each expression must match the whole key, as if wrapped in
	// ^(?:...)$, so example\.com/.* strips every key with that prefix.
	//
	// No expression may match preserveresources.fn.crossplane.io/preserve or
	// crossplane.io/external-name: these are always copied.
	//
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MaxLength=1024
	// +optional
	AnnotationRegexps []string `json:"annotationRegexps,omitempty"`

	// LabelRegexps is a list of regular expressions (RE2 syntax). A label
	// whose key matches any of them is not copied into a preserved resource.
	// Each expression must match the whole key, as if wrapped in ^(?:...)$.
	//
	// +listType=set
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MaxLength=1024
	// +optional
	LabelRegexps []string `json:"labelRegexps,omitempty"`
}

// GetAnnotations returns s.Annotations, or nil if s is nil.
func (s *Strip) GetAnnotations() []string {
	if s == nil {
		return nil
	}
	return s.Annotations
}

// GetLabels returns s.Labels, or nil if s is nil.
func (s *Strip) GetLabels() []string {
	if s == nil {
		return nil
	}
	return s.Labels
}

// GetAnnotationRegexps returns s.AnnotationRegexps, or nil if s is nil.
func (s *Strip) GetAnnotationRegexps() []string {
	if s == nil {
		return nil
	}
	return s.AnnotationRegexps
}

// GetLabelRegexps returns s.LabelRegexps, or nil if s is nil.
func (s *Strip) GetLabelRegexps() []string {
	if s == nil {
		return nil
	}
	return s.LabelRegexps
}

// A Mode determines which observed resources are candidates for preservation.
type Mode string

const (
	// ModeAll preserves every observed resource missing from the desired
	// state unless it is explicitly excluded. This is the default: it is what
	// makes a bare invocation of this Function "preserve everything".
	ModeAll Mode = "All"

	// ModeAnnotated preserves only observed resources that explicitly opt in
	// via annotation. This is the reverse of ModeAll.
	ModeAnnotated Mode = "Annotated"

	// ModeIntended preserves only observed resources that an earlier pipeline
	// step listed as intended. It distinguishes a resource that is
	// temporarily not rendered (gated, so preserve it) from one that was
	// removed on purpose (retired, so let Crossplane delete it).
	ModeIntended Mode = "Intended"
)

// IntendedResources describes where the list of intended composition resource
// names comes from.
//
// It is a discriminated union: Source selects the source, and only the
// matching sub-block (e.g. Context for Source Context) may be set. New sources
// add a new enum value and a new sub-block instead of new top-level fields.
//
// +kubebuilder:validation:XValidation:rule="!has(self.context) || !has(self.source) || self.source == 'Context'",message="context may only be set when source is Context"
type IntendedResources struct {
	// Source of the list. Only Context is supported.
	//
	// "Context" reads a list of strings from the pipeline context. An earlier
	// step, e.g. function-go-templating with a `kind: Context` output, is
	// expected to write it. Configure it with the Context block.
	//
	// +kubebuilder:validation:Enum=Context
	// +kubebuilder:default=Context
	// +optional
	Source IntendedResourcesSource `json:"source,omitempty"`

	// Context configures the Context source. Only allowed when Source is
	// Context. Optional: all of its fields have defaults.
	//
	// +optional
	Context *ContextSource `json:"context,omitempty"`
}

// An IntendedResourcesSource is where the intended resource names are read
// from.
type IntendedResourcesSource string

const (
	// IntendedResourcesSourceContext reads the names from the pipeline
	// context.
	IntendedResourcesSourceContext IntendedResourcesSource = "Context"
)

// ContextSource reads the intended resource names from the pipeline context.
type ContextSource struct {
	// Key is the pipeline context key holding the list of intended
	// composition resource names.
	//
	// +kubebuilder:default="preserveresources.fn.crossplane.io/intended-resources"
	// +optional
	Key string `json:"key,omitempty"`
}

// DefaultContextKey is the context key used when the Context block or its Key
// is omitted.
const DefaultContextKey = "preserveresources.fn.crossplane.io/intended-resources"
