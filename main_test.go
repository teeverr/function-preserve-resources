package main

import (
	"testing"
)

func TestCLIValidate(t *testing.T) {
	cases := map[string]struct {
		reason  string
		cli     CLI
		wantErr bool
	}{
		"NoExcludes": {
			reason: "No global excludes are valid.",
		},
		"Excludes": {
			reason: "Unprotected keys are valid.",
			cli:    CLI{ExcludeAnnotations: []string{"example.com/a"}, ExcludeLabels: []string{"crossplane.io/external-name"}},
		},
		"ExcludePreserve": {
			reason:  "The preserve annotation cannot be excluded globally.",
			cli:     CLI{ExcludeAnnotations: []string{"example.com/a", "preserveresources.fn.crossplane.io/preserve"}},
			wantErr: true,
		},
		"ExcludeExternalName": {
			reason:  "The external-name annotation cannot be excluded globally.",
			cli:     CLI{ExcludeAnnotations: []string{"crossplane.io/external-name"}},
			wantErr: true,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := tc.cli.Validate(); (err != nil) != tc.wantErr {
				t.Errorf("%s\nValidate(): unexpected error state: %v", tc.reason, err)
			}
		})
	}
}
