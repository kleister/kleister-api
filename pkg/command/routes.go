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
	"github.com/spf13/cobra"
)

var (
	routesCmd = &cobra.Command{
		Use:   "routes",
		Short: "Print the routes of the API",
		Long: `Prints every route of the API with its operation and the authorization rule
(x-authz) that protects it. The list is built from the same OpenAPI contract
the server registers its routes from, so it cannot drift from what is served.`,
		Run:  routesAction,
		Args: cobra.NoArgs,
	}
)

func init() {
	rootCmd.AddCommand(routesCmd)

	routesCmd.Flags().String("format", "table", "Output format, table or json")
}

func routesAction(cmd *cobra.Command, _ []string) {
	format, _ := cmd.Flags().GetString("format")

	spec, err := v1.GetSpec()

	if err != nil {
		common.Fail(err, "Failed to load the openapi spec")
	}

	operations, err := v1.LoadOperations(spec)

	if err != nil {
		common.Fail(err, "Failed to load the authorization of the openapi spec")
	}

	base := path.Join(cfg.Server.Root, "api", "v1")

	if err := printRoutes(cmd.OutOrStdout(), operations, base, format); err != nil {
		common.Fail(err, "Failed to print the routes")
	}
}

// route is one line of the routes output.
type route struct {
	Method         string   `json:"method"`
	Path           string   `json:"path"`
	Operation      string   `json:"operation"`
	Authentication string   `json:"authentication"`
	Relation       string   `json:"relation,omitempty"`
	Object         string   `json:"object,omitempty"`
	List           string   `json:"list,omitempty"`
	Tags           []string `json:"tags,omitempty"`
}

func printRoutes(w io.Writer, operations v1.Operations, base, format string) error {
	routes := make([]route, 0, len(operations))

	for _, op := range operations.Sorted() {
		item := route{
			Method:    op.Method,
			Path:      path.Join(base, op.Path),
			Operation: op.ID,
			Tags:      op.Tags,
			List:      op.Rule.List,
		}

		switch {
		case op.Rule.Public:
			item.Authentication = "public"
		case op.Rule.Authenticated:
			item.Authentication = "authenticated"
		default:
			item.Authentication = op.Rule.Relation + " " + op.Rule.Object
			item.Relation = op.Rule.Relation
			item.Object = op.Rule.Object
		}

		routes = append(routes, item)
	}

	switch format {
	case "json":
		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")

		return encoder.Encode(routes)
	case "table":
		table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)

		_, _ = fmt.Fprintln(table, "METHOD\tPATH\tOPERATION\tAUTHENTICATION\tTAGS")

		for _, item := range routes {
			authentication := item.Authentication

			if item.List != "" {
				authentication += " (list " + item.List + ")"
			}

			_, _ = fmt.Fprintf(
				table,
				"%s\t%s\t%s\t%s\t%s\n",
				item.Method,
				item.Path,
				item.Operation,
				authentication,
				strings.Join(item.Tags, ","),
			)
		}

		return table.Flush()
	default:
		return fmt.Errorf("unknown format %q, use table or json", format)
	}
}
