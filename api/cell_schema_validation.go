package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"
)

// Cell schema validation. The Node and Edge component schemas are closed and are
// the only definition of a valid cell: a member they do not declare is rejected.
// validateDiagramCells applies them to every stored diagram; the WebSocket cell
// operations apply them to each added or updated cell.

var (
	cellSchemaOnce sync.Once
	cellNodeSchema *openapi3.Schema
	cellEdgeSchema *openapi3.Schema
	cellSchemaErr  error
)

func loadCellSchemas() error {
	cellSchemaOnce.Do(func() {
		swagger, err := GetSwagger()
		if err != nil {
			cellSchemaErr = fmt.Errorf("embedded OpenAPI spec unavailable for cell validation: %w", err)
			return
		}
		for name, dst := range map[string]**openapi3.Schema{"Node": &cellNodeSchema, "Edge": &cellEdgeSchema} {
			ref, ok := swagger.Components.Schemas[name]
			if !ok || ref.Value == nil {
				cellSchemaErr = fmt.Errorf("schema %q not found for cell validation", name)
				return
			}
			*dst = ref.Value
		}
	})
	return cellSchemaErr
}

// shapeEnumContains reports whether the schema's shape property lists shape.
func shapeEnumContains(s *openapi3.Schema, shape string) bool {
	p := patchSchemaProperty(s, "shape", 0)
	if p == nil || p.Value == nil {
		return false
	}
	return slices.Contains(p.Value.Enum, any(shape))
}

// validateCellSchema checks one diagram cell's bytes and then the Node or Edge
// schema selected by its shape. An unknown shape is rejected. Errors never name
// a submitted value or member.
func validateCellSchema(cell DfdDiagram_Cells_Item) error {
	if err := loadCellSchemas(); err != nil {
		return err
	}
	shape, err := cell.Discriminator()
	if err != nil {
		return fmt.Errorf("cell has no readable shape")
	}
	var schema *openapi3.Schema
	switch {
	case shapeEnumContains(cellEdgeSchema, shape):
		schema = cellEdgeSchema
	case shapeEnumContains(cellNodeSchema, shape):
		schema = cellNodeSchema
	default:
		return fmt.Errorf("unknown cell shape")
	}
	raw, err := cell.MarshalJSON()
	if err != nil {
		return fmt.Errorf("cell cannot be serialized: %w", err)
	}
	// The sanitizer's struct decode merges repeated members that a map decode
	// drops, so either of these would let what is checked differ from what is
	// stored.
	if !utf8.Valid(raw) {
		return fmt.Errorf("cell is not valid UTF-8")
	}
	if validateNoDuplicateKeys(raw) != nil {
		return fmt.Errorf("cell has a repeated member name or cannot be parsed")
	}
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("cell is not a JSON object")
	}
	if hasProblematicUnicodeDeep(value) {
		return fmt.Errorf("cell contains unsupported Unicode characters")
	}
	if err := schema.VisitJSON(value); err != nil {
		reason := patchSchemaReason(err)
		// kin-openapi names the member, which the sender chose.
		if strings.HasSuffix(reason, " is unsupported") {
			reason = "undeclared member"
		}
		return fmt.Errorf("cell does not match the %s schema: %s", shape, reason)
	}
	// The Node schema cannot require one of its two geometry forms.
	if schema == cellNodeSchema && !hasMembers(value, "x", "y", "width", "height") && !hasMembers(value, "position", "size") {
		return fmt.Errorf("node must have x, y, width and height, or position and size")
	}
	return nil
}

// hasMembers reports whether every named member is present.
func hasMembers(object map[string]any, names ...string) bool {
	for _, name := range names {
		if _, ok := object[name]; !ok {
			return false
		}
	}
	return true
}
