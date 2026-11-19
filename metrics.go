package main

import (
	"strings"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/teeverr/function-preserve-resources/input/v1alpha1"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
)

const metricsNamespace = "function_preserve_resources"

// unknownKind is the kind label value when apiVersion or kind is missing.
const unknownKind = "unknown"

// A fatalReason is the reason label of the fatal_results_total metric.
type fatalReason string

const (
	fatalInvalidInput      fatalReason = "invalid_input"      // the step input cannot be read or is invalid
	fatalIntendedResources fatalReason = "intended_resources" // the intended resources cannot be read
	fatalInvalidAnnotation fatalReason = "invalid_annotation" // a preserve annotation has an invalid value
	fatalInternal          fatalReason = "internal"           // the request or response cannot be processed
)

// metrics are the Prometheus metrics of this Function. They are served by the
// SDK's metrics server, next to its gRPC metrics. A nil *metrics records
// nothing.
//
// Labels are deliberately bounded: kinds, modes and reasons, never names. XR
// or resource names would create a series per object, which never goes away
// because the Function does not learn when an XR is deleted.
//
// TODO(kirill): think about a per-XR gauge of preserved resources (opt-in,
// with a TTL to expire series of deleted or recovered XRs, and max by XR
// across replicas). See design.md, open questions.
type metrics struct {
	decisions    *prometheus.CounterVec
	fatalResults *prometheus.CounterVec
}

// newMetrics creates the metrics and registers them with reg.
func newMetrics(reg prometheus.Registerer) *metrics {
	m := &metrics{
		decisions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "decisions_total",
			Help:      "Observed composed resources by preservation decision. Every reconcile counts each resource again, so the rate of decision=\"preserved\" tracks how many resources are currently preserved.",
		}, []string{"composite_kind", "composed_kind", "mode", "decision"}),
		fatalResults: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "fatal_results_total",
			Help:      "Runs that returned a fatal result. The gRPC call itself succeeds, so these are not visible in the gRPC metrics.",
		}, []string{"composite_kind", "reason"}),
	}
	reg.MustRegister(m.decisions, m.fatalResults)
	return m
}

// decision counts one decision about one observed composed resource.
func (m *metrics) decision(compositeKind, composedKind string, mode v1alpha1.Mode, d decision) {
	if m == nil {
		return
	}
	m.decisions.WithLabelValues(compositeKind, composedKind, string(mode), string(d)).Inc()
}

// fatalResult counts one run that returned a fatal result.
func (m *metrics) fatalResult(compositeKind string, r fatalReason) {
	if m == nil {
		return
	}
	m.fatalResults.WithLabelValues(compositeKind, string(r)).Inc()
}

// kindLabel returns kind.group, e.g. "Bucket.s3.aws.upbound.io", or just kind
// for the core group, e.g. "ConfigMap". Versions are left out so that a
// version bump does not start new series.
func kindLabel(apiVersion, kind string) string {
	if kind == "" {
		return unknownKind
	}
	if group, _, ok := strings.Cut(apiVersion, "/"); ok {
		return kind + "." + group
	}
	return kind
}

// compositeKindLabel returns the kindLabel of the observed composite resource.
// It reads the two fields directly, so it works even when the rest of the
// request cannot be parsed.
func compositeKindLabel(req *fnv1.RunFunctionRequest) string {
	f := req.GetObserved().GetComposite().GetResource().GetFields()
	return kindLabel(f["apiVersion"].GetStringValue(), f["kind"].GetStringValue())
}
