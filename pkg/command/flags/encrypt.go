package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var encryptTexts = map[string]string{
	"encrypt.passphrase": "Passphrase of 32 characters to encrypt secrets at rest",
}

// Encrypt registers the flags of the encrypt section.
func Encrypt(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "encrypt", encryptTexts)
}
