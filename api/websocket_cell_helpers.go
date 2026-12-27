package api

// extractCellID extracts the ID string from a DfdDiagram_Cells_Item union type.
// Returns the Node or Edge ID as a string, or empty string if neither can be extracted.
func extractCellID(cellItem *DfdDiagram_Cells_Item) string {
	if node, err := cellItem.AsNode(); err == nil {
		return node.Id.String()
	}
	if edge, err := cellItem.AsEdge(); err == nil {
		return edge.Id.String()
	}
	return ""
}

// buildCellState maps cell ID to cell; undo restores such a map.
func buildCellState(cells []DfdDiagram_Cells_Item) map[string]*DfdDiagram_Cells_Item {
	state := make(map[string]*DfdDiagram_Cells_Item)
	for i := range cells {
		cellItem := &cells[i]
		if itemID := extractCellID(cellItem); itemID != "" {
			state[itemID] = cellItem
		}
	}
	return state
}
