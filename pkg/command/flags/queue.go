package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var queueTexts = map[string]string{
	"queue.address":         "Address of an external queue",
	"queue.dlq_max_age":     "How long the dead letter queue keeps a job that failed for good",
	"queue.driver":          "Queue driver, embedded or nats",
	"queue.embedded.path":   "Directory of the embedded queue state",
	"queue.embedded.store":  "Store of the embedded queue, file or memory",
	"queue.password":        "Password of an external queue",
	"queue.tls.ca":          "CA bundle for an external queue",
	"queue.tls.cert":        "Client certificate for an external queue",
	"queue.tls.enabled":     "Enable TLS for an external queue",
	"queue.tls.key":         "Client key for an external queue",
	"queue.tls.skip_verify": "Skip TLS verification for an external queue",
	"queue.token":           "Token of an external queue",
	"queue.username":        "Username of an external queue",
}

// Queue registers the flags of the queue section.
func Queue(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "queue", queueTexts)
}
