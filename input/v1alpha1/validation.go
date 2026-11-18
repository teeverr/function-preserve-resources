package v1alpha1

import (
	"maps"
	"slices"

	"github.com/crossplane/crossplane-runtime/v2/pkg/meta"
	"github.com/crossplane/function-sdk-go/errors"
)

const (
	// defaultMode is applied by Default when Mode is empty.
	defaultMode = ModeAll

	// AnnotationKeyPreserve opts a single composed resource in or out of
	// preservation in ModeAll and ModeAnnotated. Its value must be exactly
	// "true" or "false".
	AnnotationKeyPreserve = "preserveresources.fn.crossplane.io/preserve"
)

// ProtectedAnnotations are annotation keys that are always copied into a
// preserved resource and cannot be excluded. Keep the CEL rule on
// PreserveResources.ExcludeAnnotations in sync:
//
//   - AnnotationKeyPreserve: Crossplane applies composed resources with
//     server-side apply, so omitting it would remove it from the resource. In
//     ModeAnnotated the resource would then stop being preserved.
//   - crossplane.io/external-name: without it, a provider can lose track of
//     the external resource and create a duplicate.
//
//nolint:gochecknoglobals // effectively a constant; Go has no const slices.
var ProtectedAnnotations = []string{AnnotationKeyPreserve, meta.AnnotationKeyExternalName}

// Protected returns the keys in keys that are ProtectedAnnotations, in the
// order they appear.
func Protected(keys []string) []string {
	var found []string
	for _, k := range keys {
		if slices.Contains(ProtectedAnnotations, k) {
			found = append(found, k)
		}
	}
	return found
}

// Modes lists every valid Mode. Add new Mode constants here too.
//
//nolint:gochecknoglobals // effectively a constant; Go has no const slices.
var Modes = []Mode{ModeAll, ModeAnnotated, ModeIntended}

// IsValid reports whether m is one of Modes.
func (m Mode) IsValid() bool { return slices.Contains(Modes, m) }

// sourceBlock describes the sub-block of IntendedResources that belongs to a
// single IntendedResourcesSource.
//
// +kubebuilder:object:generate=false
type sourceBlock struct {
	field string                        // name of the sub-block, used in error messages
	isSet func(*IntendedResources) bool // whether the user set that block
}

// sourceBlocks maps every supported IntendedResourcesSource to its sub-block.
// It is the single source of truth for valid sources: adding a source means
// adding an enum value, a sub-block field on IntendedResources and an entry
// here.
//
//nolint:gochecknoglobals // lookup table
var sourceBlocks = map[IntendedResourcesSource]sourceBlock{
	IntendedResourcesSourceContext: {field: "context", isSet: func(ir *IntendedResources) bool { return ir.Context != nil }},
	// For example somethig like this would be added when we support reading the intended resources from an inline list:
	// IntendedResourcesSourceInline: {field: "inline", isSet: func(ir *IntendedResources) bool { return ir.Inline != nil }},
}

// IsValid reports whether s is a supported source, i.e. a key of sourceBlocks.
func (s IntendedResourcesSource) IsValid() bool { _, ok := sourceBlocks[s]; return ok }

// Default fills in the defaults that the input CRD declares but Crossplane
// never applies, because it does not install the CRD. An empty Mode becomes
// ModeAll. In ModeIntended a missing IntendedResources block is created, since
// all of its fields have defaults.
//
// Call Default before Validate.
func (in *PreserveResources) Default() {
	if in.Mode == "" {
		in.Mode = defaultMode
	}
	if in.Mode == ModeIntended && in.IntendedResources == nil {
		in.IntendedResources = &IntendedResources{}
	}
	if in.IntendedResources != nil {
		in.IntendedResources.Default()
	}
}

// Validate reports whether the input is consistent: Mode is known,
// IntendedResources is only set in ModeIntended, IntendedResources itself is
// valid, no exclude list has duplicates, and ExcludeAnnotations contains no
// ProtectedAnnotations. It enforces at runtime the
// enums and CEL rules of the input CRD.
//
// Those CRD rules never run in a cluster, but `crossplane beta validate`
// evaluates them on pipeline inputs, so keep both in sync.
//
// Validate expects Default to have been called; an empty Mode is invalid.
func (in *PreserveResources) Validate() error {
	var errs []error

	if !in.Mode.IsValid() {
		errs = append(errs, errors.Errorf("unknown mode %q; must be one of %q", in.Mode, Modes))
	} else if in.Mode != ModeIntended && in.IntendedResources != nil {
		errs = append(errs, errors.Errorf("intendedResources must not be set when mode is %q", in.Mode))
	}

	if in.IntendedResources != nil {
		// Append the individual errors rather than a joined one, so that the
		// final message stays flat: [a, b, c] rather than [a, [b, c]].
		errs = append(errs, in.IntendedResources.validate()...)
	}
	for _, l := range []struct {
		field string
		items []string
	}{
		{field: "excludeResources", items: in.ExcludeResources},
		{field: "excludeAnnotations", items: in.ExcludeAnnotations},
		{field: "excludeLabels", items: in.ExcludeLabels},
	} {
		if dups := duplicates(l.items); len(dups) > 0 {
			errs = append(errs, errors.Errorf("duplicates in %s: %q", l.field, dups))
		}
	}
	if p := Protected(in.ExcludeAnnotations); len(p) > 0 {
		errs = append(errs, errors.Errorf("excludeAnnotations must not contain protected annotations: %q", p))
	}

	return errors.Join(errs...)
}

// duplicates returns every item that appears more than once in items, each
// reported once, in the order of its second occurrence.
func duplicates(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	var dups []string
	for _, n := range items {
		if _, ok := seen[n]; ok && !slices.Contains(dups, n) {
			dups = append(dups, n)
		}
		seen[n] = struct{}{}
	}
	return dups
}

// Default sets an empty Source to IntendedResourcesSourceContext. For the
// Context source it creates a missing Context block and sets an empty
// Context.Key to DefaultContextKey.
func (ir *IntendedResources) Default() {
	if ir.Source == "" {
		ir.Source = IntendedResourcesSourceContext
	}
	if ir.Source == IntendedResourcesSourceContext && ir.Context == nil {
		ir.Context = &ContextSource{}
	}
	if ir.Source == IntendedResourcesSourceContext && ir.Context.Key == "" {
		ir.Context.Key = DefaultContextKey
	}
}

// validate reports whether Source is supported and whether only the sub-block
// that belongs to Source is set. It returns the problems unjoined, so that
// PreserveResources.Validate can merge them into a single flat list.
//
// validate expects Default to have been called; an empty Source is invalid.
func (ir *IntendedResources) validate() []error {
	var errs []error
	sources := slices.Sorted(maps.Keys(sourceBlocks)) // deterministic order
	if !ir.Source.IsValid() {
		errs = append(errs, errors.Errorf("unknown intendedResources.source %q; must be one of %q", ir.Source, sources))
	} else {
		for _, src := range sources {
			if b := sourceBlocks[src]; src != ir.Source && b.isSet(ir) {
				errs = append(errs, errors.Errorf("intendedResources.%s may only be set when source is %q", b.field, src))
			}
		}
	}

	return errs
}
