package clientkit

import "testing"

func TestCompareLoadSpreadsLightNodes(t *testing.T) {
	t.Cleanup(func() { loadSpread.Store(nil) })
	if CompareLoad("honest", 12, "hostile", 0) <= 0 {
		t.Fatal("unseeded, the lightest comes first")
	}
	first := map[bool]int{}
	for range 200 {
		SpreadLightLoad()
		order := CompareLoad("honest", 12, "hostile", 0)
		if order != CompareLoad("honest", 12, "hostile", 0) || order != -CompareLoad("hostile", 0, "honest", 12) {
			t.Fatal("the order must hold for the process")
		}
		first[order < 0]++
		if CompareLoad("hostile", 0, "busy", 80) >= 0 {
			t.Fatal("a light node must still beat a busy one")
		}
	}
	if first[true] == 0 || first[false] == 0 {
		t.Fatalf("light nodes were not divided: %v", first)
	}
}
