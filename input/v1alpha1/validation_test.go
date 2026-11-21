package v1alpha1

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/crossplane/function-sdk-go/errors"
)

// keys returns n distinct keys.
func keys(n int) []string {
	k := make([]string, n)
	for i := range k {
		k[i] = fmt.Sprintf("example.com/key-%d", i)
	}
	return k
}

// errString returns err.Error(), or "" for a nil error. Error messages are part
// of the contract: they end up in the XR's conditions, so tests pin them.
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestModeIsValid(t *testing.T) {
	cases := map[string]struct {
		m    Mode
		want bool
	}{
		"All":       {m: ModeAll, want: true},
		"Annotated": {m: ModeAnnotated, want: true},
		"Intended":  {m: ModeIntended, want: true},
		"Empty":     {m: "", want: false},
		"Unknown":   {m: "Bogus", want: false},
		"WrongCase": {m: "all", want: false},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.m.IsValid(); got != tc.want {
				t.Errorf("Mode(%q).IsValid(): want %v, got %v", tc.m, tc.want, got)
			}
		})
	}
}

func TestIntendedResourcesSourceIsValid(t *testing.T) {
	cases := map[string]struct {
		s    IntendedResourcesSource
		want bool
	}{
		"Context": {s: IntendedResourcesSourceContext, want: true},
		"Empty":   {s: "", want: false},
		"Unknown": {s: "Inline", want: false},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := tc.s.IsValid(); got != tc.want {
				t.Errorf("IntendedResourcesSource(%q).IsValid(): want %v, got %v", tc.s, tc.want, got)
			}
		})
	}
}

func TestPreserveResourcesDefault(t *testing.T) {
	cases := map[string]struct {
		reason string
		in     *PreserveResources
		want   *PreserveResources
	}{
		"EmptyModeDefaultsToAll": {
			reason: "An omitted mode should default to All.",
			in:     &PreserveResources{},
			want:   &PreserveResources{Mode: ModeAll},
		},
		"ExplicitModeIsKept": {
			reason: "An explicit mode should not be overwritten.",
			in:     &PreserveResources{Mode: ModeAnnotated},
			want:   &PreserveResources{Mode: ModeAnnotated},
		},
		"UnknownModeIsKept": {
			reason: "Default should not hide an invalid mode; Validate reports it.",
			in:     &PreserveResources{Mode: "Bogus"},
			want:   &PreserveResources{Mode: "Bogus"},
		},
		"NonIntendedModeDoesNotCreateBlock": {
			reason: "intendedResources should only be created in Intended mode.",
			in:     &PreserveResources{Mode: ModeAll},
			want:   &PreserveResources{Mode: ModeAll},
		},
		"IntendedModeCreatesBlock": {
			reason: "mode: Intended alone should be a complete configuration.",
			in:     &PreserveResources{Mode: ModeIntended},
			want: &PreserveResources{
				Mode: ModeIntended,
				IntendedResources: &IntendedResources{
					Source:  IntendedResourcesSourceContext,
					Context: &ContextSource{Key: DefaultContextKey},
				},
			},
		},
		"EmptyBlockIsDefaulted": {
			reason: "intendedResources: {} should get every default.",
			in:     &PreserveResources{Mode: ModeIntended, IntendedResources: &IntendedResources{}},
			want: &PreserveResources{
				Mode: ModeIntended,
				IntendedResources: &IntendedResources{
					Source:  IntendedResourcesSourceContext,
					Context: &ContextSource{Key: DefaultContextKey},
				},
			},
		},
		"EmptyContextBlockGetsDefaultKey": {
			reason: "context: {} should get the default key.",
			in: &PreserveResources{
				Mode:              ModeIntended,
				IntendedResources: &IntendedResources{Source: IntendedResourcesSourceContext, Context: &ContextSource{}},
			},
			want: &PreserveResources{
				Mode: ModeIntended,
				IntendedResources: &IntendedResources{
					Source:  IntendedResourcesSourceContext,
					Context: &ContextSource{Key: DefaultContextKey},
				},
			},
		},
		"CustomKeyIsKept": {
			reason: "An explicit context key should not be overwritten.",
			in: &PreserveResources{
				Mode:              ModeIntended,
				IntendedResources: &IntendedResources{Context: &ContextSource{Key: "custom"}},
			},
			want: &PreserveResources{
				Mode: ModeIntended,
				IntendedResources: &IntendedResources{
					Source:  IntendedResourcesSourceContext,
					Context: &ContextSource{Key: "custom"},
				},
			},
		},
		"UnknownSourceGetsNoContextBlock": {
			reason: "Context defaults only apply to the Context source.",
			in: &PreserveResources{
				Mode:              ModeIntended,
				IntendedResources: &IntendedResources{Source: "Inline"},
			},
			want: &PreserveResources{
				Mode:              ModeIntended,
				IntendedResources: &IntendedResources{Source: "Inline"},
			},
		},
		"BlockWithOtherModeIsStillDefaulted": {
			reason: "A misplaced block is defaulted too; Validate rejects it afterwards.",
			in:     &PreserveResources{Mode: ModeAll, IntendedResources: &IntendedResources{}},
			want: &PreserveResources{
				Mode: ModeAll,
				IntendedResources: &IntendedResources{
					Source:  IntendedResourcesSourceContext,
					Context: &ContextSource{Key: DefaultContextKey},
				},
			},
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tc.in.Default()
			if diff := cmp.Diff(tc.want, tc.in); diff != "" {
				t.Errorf("%s\nDefault(): -want, +got:\n%s", tc.reason, diff)
			}
		})
	}
}

func TestPreserveResourcesValidate(t *testing.T) {
	validIntended := func() *IntendedResources {
		return &IntendedResources{
			Source:  IntendedResourcesSourceContext,
			Context: &ContextSource{Key: DefaultContextKey},
		}
	}

	cases := map[string]struct {
		reason string
		in     *PreserveResources
		want   string
	}{
		"ValidAll": {
			reason: "Mode All with no other fields is valid.",
			in:     &PreserveResources{Mode: ModeAll},
		},
		"ValidAnnotatedWithLists": {
			reason: "Unique entries in every list are valid.",
			in: &PreserveResources{
				Mode:             ModeAnnotated,
				ExcludeResources: []string{"a", "b"},
				Strip:            &Strip{Annotations: []string{"example.com/a", "example.com/b"}, Labels: []string{"example.com/a"}},
			},
		},
		"ValidIntended": {
			reason: "Mode Intended with a defaulted block is valid.",
			in:     &PreserveResources{Mode: ModeIntended, IntendedResources: validIntended()},
		},
		"EmptyMode": {
			reason: "Validate expects Default to have run, so an empty mode is invalid.",
			in:     &PreserveResources{},
			want:   `unknown mode ""; must be one of ["All" "Annotated" "Intended"]`,
		},
		"UnknownMode": {
			reason: "An unknown mode should list the valid ones.",
			in:     &PreserveResources{Mode: "Bogus"},
			want:   `unknown mode "Bogus"; must be one of ["All" "Annotated" "Intended"]`,
		},
		"UnknownModeSkipsModeDependentCheck": {
			reason: "With an unknown mode, 'must not be set when mode is Bogus' would only be noise.",
			in:     &PreserveResources{Mode: "Bogus", IntendedResources: validIntended()},
			want:   `unknown mode "Bogus"; must be one of ["All" "Annotated" "Intended"]`,
		},
		"IntendedResourcesWithModeAll": {
			reason: "intendedResources is only allowed in Intended mode.",
			in:     &PreserveResources{Mode: ModeAll, IntendedResources: validIntended()},
			want:   `intendedResources must not be set when mode is "All"`,
		},
		"IntendedResourcesWithModeAnnotated": {
			reason: "intendedResources is only allowed in Intended mode.",
			in:     &PreserveResources{Mode: ModeAnnotated, IntendedResources: validIntended()},
			want:   `intendedResources must not be set when mode is "Annotated"`,
		},
		"UnknownSource": {
			reason: "Errors from validating intendedResources should be surfaced.",
			in:     &PreserveResources{Mode: ModeIntended, IntendedResources: &IntendedResources{Source: "Inline"}},
			want:   `unknown intendedResources.source "Inline"; must be one of ["Context"]`,
		},
		"DuplicateExcludeResources": {
			reason: "All duplicate entries should be reported in one error, each name once.",
			in:     &PreserveResources{Mode: ModeAll, ExcludeResources: []string{"a", "b", "a", "c", "b", "a"}},
			want:   `duplicates in excludeResources: ["a" "b"]`,
		},
		"DuplicateStripAnnotations": {
			reason: "Duplicates in strip.annotations should be reported.",
			in:     &PreserveResources{Mode: ModeAll, Strip: &Strip{Annotations: []string{"example.com/a", "example.com/a"}}},
			want:   `duplicates in strip.annotations: ["example.com/a"]`,
		},
		"DuplicateStripLabels": {
			reason: "Duplicates in strip.labels should be reported.",
			in:     &PreserveResources{Mode: ModeAll, Strip: &Strip{Labels: []string{"example.com/a", "example.com/a"}}},
			want:   `duplicates in strip.labels: ["example.com/a"]`,
		},
		"EmptyStrip": {
			reason: "An empty strip block is valid.",
			in:     &PreserveResources{Mode: ModeAll, Strip: &Strip{}},
		},
		"SameKeyInDifferentLists": {
			reason: "The lists are independent: the same string in two of them is not a duplicate.",
			in: &PreserveResources{
				Mode:  ModeAll,
				Strip: &Strip{Annotations: []string{"example.com/a"}, Labels: []string{"example.com/a"}},
			},
		},
		"StripProtectedAnnotations": {
			reason: "The preserve and external-name annotations must always be copied, so they cannot be stripped.",
			in: &PreserveResources{
				Mode:  ModeAnnotated,
				Strip: &Strip{Annotations: []string{"crossplane.io/external-name", "example.com/a", AnnotationKeyPreserve}},
			},
			want: `strip.annotations must not contain protected annotations: ` +
				`["crossplane.io/external-name" "preserveresources.fn.crossplane.io/preserve"]`,
		},
		"StripTooManyKeys": {
			reason: "The strip lists are bounded, so that the input CRD's CEL rule stays within the API server's cost budget.",
			in:     &PreserveResources{Mode: ModeAll, Strip: &Strip{Labels: keys(MaxStripKeys + 1)}},
			want:   `strip.labels has 65 keys; must have at most 64`,
		},
		"StripMaxKeys": {
			reason: "Exactly MaxStripKeys keys of MaxKeyLength characters are valid.",
			in: &PreserveResources{Mode: ModeAll, Strip: &Strip{
				Annotations: append(keys(MaxStripKeys-1), strings.Repeat("a", MaxKeyLength)),
			}},
		},
		"StripKeyTooLong": {
			reason: "A key longer than any valid label or annotation key is rejected.",
			in:     &PreserveResources{Mode: ModeAll, Strip: &Strip{Annotations: []string{strings.Repeat("a", MaxKeyLength+1)}}},
			want:   `strip.annotations contains a key longer than 317 characters: "` + strings.Repeat("a", MaxKeyLength+1) + `"`,
		},
		"StripRegexps": {
			reason: "Valid regexps that match no protected annotation are valid.",
			in: &PreserveResources{Mode: ModeAll, Strip: &Strip{
				AnnotationRegexps: []string{`example\.com/.*`, `.*\.internal`},
				LabelRegexps:      []string{`.*`},
			}},
		},
		"StripRegexpInvalid": {
			reason: "A regexp that does not compile is rejected.",
			in:     &PreserveResources{Mode: ModeAll, Strip: &Strip{LabelRegexps: []string{`example.com/(`}}},
			want:   "strip.labelRegexps: invalid regexp \"example.com/(\": error parsing regexp: missing closing ): `^(?:example.com/()$`",
		},
		"StripRegexpMatchesProtected": {
			reason: "A regexp may not strip a protected annotation, just like an exact key.",
			in: &PreserveResources{Mode: ModeAll, Strip: &Strip{
				AnnotationRegexps: []string{`example\.com/.*`, `crossplane\.io/.*`, `.*`},
			}},
			want: `[strip.annotationRegexps: regexp "crossplane\\.io/.*" matches protected annotations: ["crossplane.io/external-name"], ` +
				`strip.annotationRegexps: regexp ".*" matches protected annotations: ` +
				`["preserveresources.fn.crossplane.io/preserve" "crossplane.io/external-name"]]`,
		},
		"StripRegexpIsAnchored": {
			reason: "Regexps must match the whole key, so a regexp that only matches part of a protected key is valid.",
			in:     &PreserveResources{Mode: ModeAll, Strip: &Strip{AnnotationRegexps: []string{`external-name`, `crossplane\.io`}}},
		},
		"DuplicateStripRegexps": {
			reason: "Duplicates in a regexp list should be reported.",
			in:     &PreserveResources{Mode: ModeAll, Strip: &Strip{AnnotationRegexps: []string{`a.*`, `a.*`}}},
			want:   `duplicates in strip.annotationRegexps: ["a.*"]`,
		},
		"StripTooManyRegexps": {
			reason: "The regexp lists are bounded like the key lists.",
			in:     &PreserveResources{Mode: ModeAll, Strip: &Strip{LabelRegexps: keys(MaxStripKeys + 1)}},
			want:   `strip.labelRegexps has 65 regexps; must have at most 64`,
		},
		"StripRegexpTooLong": {
			reason: "A regexp longer than MaxRegexpLength is rejected.",
			in:     &PreserveResources{Mode: ModeAll, Strip: &Strip{LabelRegexps: []string{strings.Repeat("a", MaxRegexpLength+1)}}},
			want:   `strip.labelRegexps contains a regexp longer than 1024 characters: "` + strings.Repeat("a", MaxRegexpLength+1) + `"`,
		},
		"ProtectedKeyAsLabel": {
			reason: "Only annotations are protected; a label with the same key may be stripped.",
			in:     &PreserveResources{Mode: ModeAll, Strip: &Strip{Labels: []string{AnnotationKeyPreserve}}},
		},
		"MultipleErrors": {
			reason: "Independent errors should all be reported at once, in order.",
			in: &PreserveResources{
				Mode:              "Bogus",
				IntendedResources: &IntendedResources{Source: "Inline"},
				ExcludeResources:  []string{"x", "x"},
				Strip:             &Strip{Labels: []string{"y", "y"}},
			},
			want: `[unknown mode "Bogus"; must be one of ["All" "Annotated" "Intended"], ` +
				`unknown intendedResources.source "Inline"; must be one of ["Context"], ` +
				`duplicates in excludeResources: ["x"], ` +
				`duplicates in strip.labels: ["y"]]`,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := errString(tc.in.Validate())
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("%s\nValidate(): -want, +got error:\n%s", tc.reason, diff)
			}
		})
	}
}

func TestIntendedResourcesvalidate(t *testing.T) {
	cases := map[string]struct {
		reason string
		ir     *IntendedResources
		want   string
	}{
		"ValidContext": {
			reason: "Source Context with its block is valid.",
			ir:     &IntendedResources{Source: IntendedResourcesSourceContext, Context: &ContextSource{Key: "k"}},
		},
		"ValidContextWithoutBlock": {
			reason: "The source's own block is optional.",
			ir:     &IntendedResources{Source: IntendedResourcesSourceContext},
		},
		"EmptySource": {
			reason: "validate expects Default to have run, so an empty source is invalid.",
			ir:     &IntendedResources{},
			want:   `unknown intendedResources.source ""; must be one of ["Context"]`,
		},
		"UnknownSourceSkipsBlockCheck": {
			reason: "With an unknown source, 'context may only be set ...' would only be noise.",
			ir:     &IntendedResources{Source: "Inline", Context: &ContextSource{Key: "k"}},
			want:   `unknown intendedResources.source "Inline"; must be one of ["Context"]`,
		},
		// A "block of another source is set" case needs a second valid source;
		// add it together with IntendedResourcesSourceInline.
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := errString(errors.Join(tc.ir.validate()...))
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("%s\nvalidate(): -want, +got error:\n%s", tc.reason, diff)
			}
		})
	}
}

// TestDefaultedInputIsValid checks that every minimal configuration documented
// in the README is valid once defaulted.
func TestDefaultedInputIsValid(t *testing.T) {
	cases := map[string]*PreserveResources{
		"Empty":                   {},
		"Annotated":               {Mode: ModeAnnotated},
		"IntendedOnly":            {Mode: ModeIntended},
		"IntendedWithEmptyBlock":  {Mode: ModeIntended, IntendedResources: &IntendedResources{}},
		"IntendedWithCustomKey":   {Mode: ModeIntended, IntendedResources: &IntendedResources{Context: &ContextSource{Key: "custom"}}},
		"IntendedWithExplicitAll": {Mode: ModeIntended, IntendedResources: &IntendedResources{Source: IntendedResourcesSourceContext, Context: &ContextSource{Key: DefaultContextKey}}},
	}

	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			in.Default()
			if err := in.Validate(); err != nil {
				t.Errorf("Default() then Validate(): unexpected error: %v", err)
			}
		})
	}
}
