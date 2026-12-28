package queue

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// deadLetterMetrics exposes the dead letter queue: how many jobs wait in it,
// computed on every scrape, and how many this process moved there.
type deadLetterMetrics struct {
	broker Broker
	count  *prometheus.Desc
	moved  *prometheus.CounterVec
}

// NewDeadLetterMetrics returns a collector for <namespace>_job_dead_letters (a
// gauge computed at scrape) and <namespace>_job_dead_letters_total (a counter
// by queue), and registers the counter with the broker. An alert should fire
// as soon as the gauge stays above zero, see the runbook.
func NewDeadLetterMetrics(namespace string, broker Broker) prometheus.Collector {
	m := &deadLetterMetrics{
		broker: broker,
		count: prometheus.NewDesc(
			prometheus.BuildFQName(namespace, "", "job_dead_letters"),
			"Number of jobs in the dead letter queue that wait to be retried or discarded.",
			nil,
			nil,
		),
		moved: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Namespace: namespace,
				Name:      "job_dead_letters_total",
				Help:      "Total number of jobs moved to the dead letter queue by this process.",
			},
			[]string{"queue"},
		),
	}

	broker.OnDeadLetter(func(queue string) {
		m.moved.WithLabelValues(queue).Inc()
	})

	return m
}

// Describe implements prometheus.Collector.
func (m *deadLetterMetrics) Describe(ch chan<- *prometheus.Desc) {
	ch <- m.count

	m.moved.Describe(ch)
}

// Collect implements prometheus.Collector.
func (m *deadLetterMetrics) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// A broker that cannot answer reports no gauge rather than a wrong zero,
	// the dependency metric tells that the queue is down.
	if count, err := m.broker.CountDead(ctx); err == nil {
		ch <- prometheus.MustNewConstMetric(m.count, prometheus.GaugeValue, float64(count))
	}

	m.moved.Collect(ch)
}
