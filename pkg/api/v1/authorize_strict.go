package v1

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/kleister/kleister-api/pkg/model"
)

var ruleObjectPattern = regexp.MustCompile(`^([a-z]+):(\{([a-z_]+)\}|[a-z]+)$`)

// strictRule holds a rule to what the contract allows: only known keys, only
// the record types and relations of the model (ruleObjectTypes), platform
// objects only for the admin relation, path parameters that the path has and a
// security that matches the rule.
func strictRule(op *openapi3.Operation, method, route string, encoded []byte, rule Rule) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("%s %s (%s): %w: %s", method, route, op.OperationID, ErrInvalidAuthz, fmt.Sprintf(format, args...))
	}

	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&Rule{}); err != nil {
		return fail("%v", err)
	}

	for _, check := range rule.checks() {
		match := ruleObjectPattern.FindStringSubmatch(check.Object)

		if match == nil {
			return fail("incomplete relation or object %q", check.Object)
		}

		if check.Object == PlatformObject {
			if check.Relation != model.AdminPerm {
				return fail("only admin of %s may be asked", PlatformObject)
			}

			continue
		}

		relations, ok := ruleObjectTypes[match[1]]

		if !ok || match[3] == "" {
			return fail("object %s is not a record of the path", check.Object)
		}

		if !slices.Contains(relations, check.Relation) {
			return fail("unknown relation %s of %s", check.Relation, match[1])
		}

		if !strings.Contains(route, "{"+match[3]+"}") {
			return fail("path parameter %s is not in the path", match[3])
		}
	}

	if rule.Public && op.Security != nil && len(*op.Security) > 0 {
		return fail("public but declares a security")
	}

	if !rule.Public && op.Security != nil && len(*op.Security) == 0 {
		return fail("drops the security without being public")
	}

	return nil
}
