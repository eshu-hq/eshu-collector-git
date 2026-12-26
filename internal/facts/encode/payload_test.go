// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package encode

import (
	"testing"
)

func TestPayloadHelpersAndJSONShapeMap(t *testing.T) {
	t.Parallel()

	if IntPtr(0) != nil || *IntPtr(7) != 7 {
		t.Fatal("IntPtr mismatch")
	}
	if StringPtr("") != nil || *StringPtr("ok") != "ok" {
		t.Fatal("StringPtr mismatch")
	}
	if BoolPtr(false) != nil || !*BoolPtr(true) {
		t.Fatal("BoolPtr mismatch")
	}
	m := map[string]any{
		"s":     "val",
		"empty": "",
		"i":     int(3),
		"i64":   int64(4),
		"f":     float64(5),
		"frac":  float64(5.5),
		"bad":   "not-int",
	}
	if StringValue(m, "s") != "val" || StringValue(m, "missing") != "" {
		t.Fatal("StringValue mismatch")
	}
	if StringPtrFromMap(m, "s") == nil || StringPtrFromMap(m, "empty") != nil {
		t.Fatal("StringPtrFromMap mismatch")
	}
	if *IntPtrFromMap(m, "i") != 3 || *IntPtrFromMap(m, "i64") != 4 || *IntPtrFromMap(m, "f") != 5 || IntPtrFromMap(m, "frac") != nil || IntPtrFromMap(m, "bad") != nil {
		t.Fatal("IntPtrFromMap mismatch")
	}

	shaped := JSONShapeMap(map[string]any{
		"map_str":   map[string]string{"a": "b"},
		"nested":    map[string]any{"x": int32(2), "u": uint64(9)},
		"slice_str": []string{"a"},
		"slice_int": []int{1, 2},
		"slice_any": []any{int8(1), int16(2), uint(3), uint8(4), uint16(5), uint32(6), nil},
		"slice_f64": []float64{1.5},
	})
	if shaped["map_str"].(map[string]any)["a"] != "b" {
		t.Fatalf("JSONShapeMap map_str = %#v", shaped["map_str"])
	}
}
