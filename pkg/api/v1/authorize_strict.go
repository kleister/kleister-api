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

// ruleObjectTypes are the record types a rule may name and their relations.
var ruleObjectTypes = map[string][]string{
	"pack":    {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"mod":     {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"build":   {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"version": {model.OwnerPerm, model.AdminPerm, model.UserPerm},
	"group":   {model.OwnerPerm, model.AdminPerm, model.UserPerm},
}

var ruleObjectPattern = regexp.MustCompile(`^([a-z]+):(\{([a-z_]+)\}|[a-z]+)$`)

// strictRule holds a rule to what this contract allows: only known keys, only
// the record types and relations of the model, platform objects only for the
// admin relation, path parameters that the path has and a security that
// matches the rule.
func strictRule(op *openapi3.Operation, route string, encoded []byte, rule Rule) error {
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&Rule{}); err != nil {
		return fmt.Errorf("operation %s: %w: %v", op.OperationID, ErrInvalidAuthz, err)
	}

	for _, check := range rule.checks() {
		match := ruleObjectPattern.FindStringSubmatch(check.Object)

		if match == nil {
			return fmt.Errorf("operation %s: %w: incomplete relation or object", op.OperationID, ErrInvalidAuthz)
		}

		if check.Object == PlatformObject {
			if check.Relation != model.AdminPerm {
				return fmt.Errorf("operation %s: %w: only admin of %s may be asked", op.OperationID, ErrInvalidAuthz, PlatformObject)
			}

			continue
		}

		relations, ok := ruleObjectTypes[match[1]]

		if !ok || match[3] == "" {
			return fmt.Errorf("operation %s: %w: object %s is not a record of the path", op.OperationID, ErrInvalidAuthz, check.Object)
		}

		if !slices.Contains(relations, check.Relation) {
			return fmt.Errorf("operation %s: %w: unknown relation %s of %s", op.OperationID, ErrInvalidAuthz, check.Relation, match[1])
		}

		if !strings.Contains(route, "{"+match[3]+"}") {
			return fmt.Errorf("operation %s: %w: path parameter %s is not in the path", op.OperationID, ErrInvalidAuthz, match[3])
		}
	}

	if rule.Public && op.Security != nil && len(*op.Security) > 0 {
		return fmt.Errorf("operation %s: %w: public but declares a security", op.OperationID, ErrInvalidAuthz)
	}

	if !rule.Public && op.Security != nil && len(*op.Security) == 0 {
		return fmt.Errorf("operation %s: %w: drops the security without being public", op.OperationID, ErrInvalidAuthz)
	}

	return nil
}
