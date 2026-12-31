package unrealloc

import "testing"

func TestVoicePatchPairs(t *testing.T) {
	asset := patchChunk{id: [12]byte{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}, path: "Audio/Voice/Line.uasset"}
	bulk := patchChunk{id: [12]byte{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2}, path: "Audio/Voice/Line.ubulk"}
	if err := validateVoicePairs([]patchChunk{asset, bulk}); err != nil {
		t.Fatal(err)
	}
	if err := validateVoicePairs([]patchChunk{asset}); err == nil {
		t.Fatal("accepted a replacement without its bulk audio")
	}
	bulk.id[0] = 2
	if err := validateVoicePairs([]patchChunk{asset, bulk}); err == nil {
		t.Fatal("accepted bulk audio belonging to another package")
	}
}
