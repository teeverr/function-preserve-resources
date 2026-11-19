// Package main implements a Composition Function that preserves observed
// composed resources in the desired state.
package main

import (
	"github.com/alecthomas/kong"
	"github.com/prometheus/client_golang/prometheus"

	function "github.com/crossplane/function-sdk-go"
	"github.com/crossplane/function-sdk-go/errors"

	"github.com/teeverr/function-preserve-resources/input/v1alpha1"
)

// CLI of this Function.
//
// In a cluster, set flags (container args) or environment variables through a
// DeploymentRuntimeConfig referenced by the Function's spec.runtimeConfigRef.
type CLI struct {
	Debug bool `help:"Emit debug logs in addition to info logs." name:"debug" short:"d"`

	Network            string `default:"tcp"   help:"Network on which to listen for gRPC connections."                                                                         name:"network"`
	Address            string `default:":9443" help:"Address at which to listen for gRPC connections."                                                                         name:"address"`
	TLSCertsDir        string `env:"TLS_SERVER_CERTS_DIR" help:"Directory containing server certs (tls.key, tls.crt) and the CA used to verify client certificates (ca.crt)"   name:"tls-certs-dir"`
	Insecure           bool   `help:"Run without mTLS credentials. If you supply this flag --tls-certs-dir will be ignored."                                                   name:"insecure"`
	MaxRecvMessageSize int    `default:"4" env:"MAX_RECV_MESSAGE_SIZE" help:"Maximum size of received messages in MB."                                                         name:"max-recv-message-size"`
	MetricsAddress     string `default:":8080" env:"METRICS_ADDRESS" help:"Address at which to serve Prometheus metrics on /metrics. Empty disables the metrics server."   name:"metrics-address"`

	// Global strip lists for every pipeline step that uses this Function. They
	// only add to the built-in lists and are merged with the step input's
	// strip lists.
	StripAnnotations []string `env:"STRIP_ANNOTATIONS" help:"Annotation keys never copied to preserved resources, in addition to the built-in ones. Repeat the flag or separate keys with commas." name:"strip-annotation" sep:","`
	StripLabels      []string `env:"STRIP_LABELS"      help:"Label keys never copied to preserved resources, in addition to the built-in ones. Repeat the flag or separate keys with commas."      name:"strip-label"      sep:","`
}

// Validate is called by kong after parsing the flags.
func (c *CLI) Validate() error {
	if p := v1alpha1.Protected(c.StripAnnotations); len(p) > 0 {
		return errors.Errorf("--strip-annotation must not contain protected annotations: %q", p)
	}
	return nil
}

// Run this Function.
func (c *CLI) Run() error {
	log, err := function.NewLogger(c.Debug)
	if err != nil {
		return err
	}

	return function.Serve(
		&Function{
			log:              log,
			metrics:          newMetrics(prometheus.DefaultRegisterer),
			stripAnnotations: c.StripAnnotations,
			stripLabels:      c.StripLabels,
		},
		function.Listen(c.Network, c.Address),
		function.MTLSCertificates(c.TLSCertsDir),
		function.Insecure(c.Insecure),
		function.MaxRecvMessageSize(c.MaxRecvMessageSize*1024*1024),
		// The SDK serves prometheus.DefaultRegisterer, where newMetrics
		// registers too.
		function.WithMetricsServer(c.MetricsAddress))
}

func main() {
	ctx := kong.Parse(
		&CLI{},
		kong.Description("A Crossplane Composition Function that preserves observed composed resources."),
	)
	ctx.FatalIfErrorf(ctx.Run())
}
