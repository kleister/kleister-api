package health

import (
	"context"

	"github.com/prometheus/client_golang/prometheus"
)

// collector reports the state of the checks as a metric, so a dependency that
// is down can be alerted on although the readiness probe stays green.
type collector struct {
	checks []Check
	up     *prometheus.Desc
}

// NewCollector returns a Prometheus collector that runs the checks on every
// scrape and exposes <namespace>_dependency_up per check, 1 for usable, 0 for
// failing.
func NewCollector(namespace string, checks ...Check) prometheus.Collector {
	return &collector{
		checks: checks,
		up: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "", "dependency_up"),
			"Whether a dependency of the process is usable, 1 for yes and 0 for no.",
			[]string{"name"},
			nil,
		),
	}
}

// Describe implements prometheus.Collector.
func (c *collector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.up
}

// Collect implements prometheus.Collector.
func (c *collector) Collect(ch chan<- prometheus.Metric) {
	failed := map[string]bool{}

	for _, failure := range Run(context.Background(), DefaultTimeout, c.checks) {
		failed[failure.Name] = true
	}

	for _, check := range c.checks {
		value := 1.0

		if failed[check.Name] {
			value = 0
		}

		ch <- prometheus.MustNewConstMetric(c.up, prometheus.GaugeValue, value, check.Name)
	}
}
