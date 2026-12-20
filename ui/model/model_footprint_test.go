package model

import (
	"testing"
	"unsafe"
)

// TestModelCopyFootprint guards the value-copy size of Model, which Bubbletea
// passes by value on every Update and View. Keep render caches consolidated
// behind renderCaches and large rarely-populated state behind pointers rather
// than adding bulky inline structs directly to Model.
func TestModelCopyFootprint(t *testing.T) {
	const maxModelBytes = 5600
	if got := unsafe.Sizeof(Model{}); got > maxModelBytes {
		t.Fatalf("unsafe.Sizeof(Model{}) = %d bytes, exceeds budget of %d bytes", got, maxModelBytes)
	}
}
