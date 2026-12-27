package api

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func makeNodeCellItem(id uuid.UUID) DfdDiagram_Cells_Item {
	var item DfdDiagram_Cells_Item
	node := Node{Id: id}
	_ = SafeFromNode(&item, node)
	return item
}

func makeEdgeCellItem(id uuid.UUID) DfdDiagram_Cells_Item {
	var item DfdDiagram_Cells_Item
	edge := Edge{Id: id}
	_ = SafeFromEdge(&item, edge)
	return item
}

func TestExtractCellID(t *testing.T) {
	nodeID := uuid.New()
	edgeID := uuid.New()

	tests := []struct {
		name     string
		item     DfdDiagram_Cells_Item
		expected string
	}{
		{"node cell", makeNodeCellItem(nodeID), nodeID.String()},
		{"edge cell", makeEdgeCellItem(edgeID), edgeID.String()},
		{"empty cell item", DfdDiagram_Cells_Item{}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := extractCellID(&tt.item)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestBuildCellState(t *testing.T) {
	id1 := uuid.New()
	id2 := uuid.New()

	t.Run("builds state from cells", func(t *testing.T) {
		cells := []DfdDiagram_Cells_Item{
			makeNodeCellItem(id1),
			makeEdgeCellItem(id2),
		}
		state := buildCellState(cells)
		assert.Len(t, state, 2)
		assert.NotNil(t, state[id1.String()])
		assert.NotNil(t, state[id2.String()])
	})

	t.Run("empty cells", func(t *testing.T) {
		state := buildCellState([]DfdDiagram_Cells_Item{})
		assert.Empty(t, state)
	})

	t.Run("skips cells with no extractable ID", func(t *testing.T) {
		cells := []DfdDiagram_Cells_Item{
			makeNodeCellItem(id1),
			{}, // empty item - no node or edge
		}
		state := buildCellState(cells)
		assert.Len(t, state, 1)
		assert.NotNil(t, state[id1.String()])
	})
}
