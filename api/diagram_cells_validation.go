package api

import (
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
)

// The rules a diagram's cells must meet, shared with tmi-ux through
// api-schema/diagram-validation-cases.json. Errors name the rule and the cell,
// never a submitted value.
const (
	cellRuleSchema       = "schema"
	cellRuleUniqueID     = "unique_id"
	cellRuleEdgeEndpoint = "edge_endpoint"
	cellRuleParentExists = "parent_exists"
	cellRuleParentLoop   = "parent_loop"
)

// maxDiagramCells mirrors the maxItems of the cells arrays in the OpenAPI spec.
// shortcut: every live edit re-checks the whole diagram under the hub lock;
// revisit if diagrams reach thousands of cells
const maxDiagramCells = 10000

// validateDiagramCells checks every cell against its schema, then the
// structural rules. It returns nil or a 400 *RequestError.
func validateDiagramCells(cells []DfdDiagram_Cells_Item) error {
	if len(cells) > maxDiagramCells {
		return InvalidInputError(fmt.Sprintf("a diagram holds at most %d cells", maxDiagramCells))
	}
	if err := loadCellSchemas(); err != nil {
		return err
	}
	for i := range cells {
		if err := validateCellSchema(cells[i]); err != nil {
			return cellRuleError(cellLabel(&cells[i], i), cellRuleSchema, err.Error())
		}
	}
	return validateCellStructure(cells)
}

// validateCellStructure checks the rules that span cells: unique IDs, edge
// endpoints and parents that are nodes in the list, and no parent loop. It runs
// in linear time. It returns nil or a 400 *RequestError.
func validateCellStructure(cells []DfdDiagram_Cells_Item) error {
	// IDs are compared in extractCellID's lower-case form.
	seen := make(map[string]bool, len(cells))
	nodes := make(map[string]bool, len(cells))
	parents := make(map[string]string) // node ID -> parent ID
	var edges []Edge
	var order []string // node IDs with a parent, in cell order

	for i := range cells {
		shape, err := cells[i].Discriminator()
		if err != nil {
			return cellRuleError(cellLabel(&cells[i], i), cellRuleSchema, "cell has no readable shape")
		}
		// IDs are compared in the lower-case form a decoded UUID prints.
		var id string
		var parent *uuid.UUID
		isEdge := shape == string(EdgeShapeFlow)
		if isEdge {
			edge, err := cells[i].AsEdge()
			if err != nil {
				return cellRuleError(cellLabel(&cells[i], i), cellRuleSchema, "edge cannot be decoded")
			}
			id = edge.Id.String()
			edges = append(edges, edge)
		} else {
			node, err := cells[i].AsNode()
			if err != nil {
				return cellRuleError(cellLabel(&cells[i], i), cellRuleSchema, "node cannot be decoded")
			}
			id, parent = node.Id.String(), node.Parent
		}
		if seen[id] {
			return cellRuleError(id, cellRuleUniqueID, "another cell has the same ID")
		}
		seen[id] = true
		if isEdge {
			continue
		}
		nodes[id] = true
		if parent != nil {
			parents[id] = parent.String()
			order = append(order, id)
		}
	}

	for _, edge := range edges {
		if !nodes[edge.Source.Cell.String()] {
			return cellRuleError(edge.Id.String(), cellRuleEdgeEndpoint, "source is not a node in this diagram")
		}
		if !nodes[edge.Target.Cell.String()] {
			return cellRuleError(edge.Id.String(), cellRuleEdgeEndpoint, "target is not a node in this diagram")
		}
	}

	for _, id := range order {
		if !nodes[parents[id]] {
			return cellRuleError(id, cellRuleParentExists, "parent is not a node in this diagram")
		}
	}

	// Each node is walked once: a chain stops at a node already cleared.
	cleared := make(map[string]bool, len(parents))
	for _, start := range order {
		path := map[string]bool{}
		for id := start; id != "" && !cleared[id]; id = parents[id] {
			if path[id] {
				return cellRuleError(id, cellRuleParentLoop, "parent chain loops back to this cell")
			}
			path[id] = true
		}
		for id := range path {
			cleared[id] = true
		}
	}
	return nil
}

func cellRuleError(cell, rule, detail string) error {
	return InvalidInputError(fmt.Sprintf("cell %s: %s: %s", cell, rule, detail))
}

// cellLabel names a cell in an error: its ID when that is a UUID, else its
// position in the list, so a malformed ID is never echoed.
func cellLabel(cell *DfdDiagram_Cells_Item, index int) string {
	var head struct {
		ID string `json:"id"`
	}
	if raw, err := cell.MarshalJSON(); err == nil && json.Unmarshal(raw, &head) == nil {
		if id, err := uuid.Parse(head.ID); err == nil {
			return id.String()
		}
	}
	return fmt.Sprintf("#%d", index)
}
