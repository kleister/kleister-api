package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Cert registers the flags of the certificate generator, their defaults come
// from config.CertDefaults.
func Cert(cmd *cobra.Command) {
	d := config.CertDefaults()
	flags := cmd.Flags()

	flags.StringSlice("cert-hosts", d.Hosts, "List of cert hosts")
	_ = viper.BindPFlag("cert.hosts", flags.Lookup("cert-hosts"))

	flags.String("cert-org", d.Org, "Org for certificate")
	_ = viper.BindPFlag("cert.org", flags.Lookup("cert-org"))

	flags.String("cert-name", d.Name, "Name for certificate")
	_ = viper.BindPFlag("cert.name", flags.Lookup("cert-name"))

	flags.String("ecdsa-curve", d.EcdsaCurve, "ECDSA curve to use")
	_ = viper.BindPFlag("ecdsa.curve", flags.Lookup("ecdsa-curve"))

	flags.Int("rsa-bits", d.RSABits, "Size of RSA to gen")
	_ = viper.BindPFlag("rsa.bits", flags.Lookup("rsa-bits"))

	flags.Duration("valid-for", d.ValidFor, "Duration for the cert")
	_ = viper.BindPFlag("valid.for", flags.Lookup("valid-for"))

	flags.String("output-cert", d.OutputCert, "Path to SSL cert")
	_ = viper.BindPFlag("output.cert", flags.Lookup("output-cert"))

	flags.String("output-key", d.OutputKey, "Path to SSL key")
	_ = viper.BindPFlag("output.key", flags.Lookup("output-key"))
}
