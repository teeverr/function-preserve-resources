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
		"NoStrip": {
			reason: "No global strip lists are valid.",
		},
		"Strip": {
			reason: "Unprotected keys are valid.",
			cli:    CLI{StripAnnotations: []string{"example.com/a"}, StripLabels: []string{"crossplane.io/external-name"}},
		},
		"StripPreserve": {
			reason:  "The preserve annotation cannot be stripped globally.",
			cli:     CLI{StripAnnotations: []string{"example.com/a", "preserveresources.fn.crossplane.io/preserve"}},
			wantErr: true,
		},
		"StripExternalName": {
			reason:  "The external-name annotation cannot be stripped globally.",
			cli:     CLI{StripAnnotations: []string{"crossplane.io/external-name"}},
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
