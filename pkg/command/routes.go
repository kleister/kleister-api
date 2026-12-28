package command

import (
	"encoding/json"
	"fmt"
	"io"
	"path"
	"strings"
	"text/tabwriter"

	v1 "github.com/kleister/kleister-api/pkg/api/v1"
	"github.com/kleister/kleister-api/pkg/command/common"
	"github.com/kleister/kleister-api/pkg/command/flags"
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var (
	routesCmd = &cobra.Command{
		Use:   "routes",
		Short: "Print the routes of the API",
		Long: `Prints every operation of the API contract with its method, path,
operation id and what it requires: public, authenticated, or the relation to
an object (x-authz). The listing is built from the embedded contract, the
same one the server routes and authorizes by.`,
		Run:  routesAction,
		Args: cobra.NoArgs,
	}
)

func init() {
	rootCmd.AddCommand(routesCmd)

	flags.Server(routesCmd, config.Defaults())
	routesCmd.Flags().String("format", "table", "Output format, either table or json")
}

// routeRow is a line of the route listing.
type routeRow struct {
	Method         string `json:"method"`
	Path           string `json:"path"`
	OperationID    string `json:"operation_id"`
	Authentication string `json:"authentication"`
}

func routesAction(ccmd *cobra.Command, _ []string) {
	format, _ := ccmd.Flags().GetString("format")

	routes, err := v1.Routes()

	if err != nil {
		common.Fail(err, "Failed to read the routes")
	}

	if err := writeRoutes(ccmd.OutOrStdout(), format, cfg.Server.Root, routes); err != nil {
		common.Fail(err, "Failed to print the routes")
	}
}

// writeRoutes prints the routes below the root of the server.
func writeRoutes(w io.Writer, format, root string, routes []v1.Route) error {
	rows := make([]routeRow, 0, len(routes))

	for _, route := range routes {
		rows = append(rows, routeRow{
			Method:         strings.ToUpper(route.Method),
			Path:           path.Join("/", root, "api", "v1", route.Path),
			OperationID:    route.OperationID,
			Authentication: route.Rule.Kind(),
		})
	}

	switch format {
	case "json":
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")

		return encoder.Encode(rows)
	case "table":
		table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)

		_, _ = fmt.Fprintln(table, "METHOD\tPATH\tOPERATION\tAUTHENTICATION")

		for _, row := range rows {
			_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", row.Method, row.Path, row.OperationID, row.Authentication)
		}

		return table.Flush()
	}

	return fmt.Errorf("unknown format %q, use table or json", format)
}
