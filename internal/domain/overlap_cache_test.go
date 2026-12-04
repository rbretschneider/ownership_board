package domain

import (
	"reflect"
	"testing"
)

func TestDesignFilesCachedMatchesUncached(t *testing.T) {
	design := "Touch `src/a/One.cpp` and src/b/Two.hpp, then docs/x.md and ./src/c/Three.cpp."
	first := DesignFiles(design)
	second := DesignFiles(design)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("cached result %v differs from first %v", second, first)
	}
	want := map[string]bool{"src/a/One.cpp": true, "src/b/Two.hpp": true, "src/c/Three.cpp": true}
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("DesignFiles = %v, want %v", first, want)
	}
	// The ignore list is applied after the cache, so it still takes effect.
	if got := DesignFiles(design, "src/b/*"); got["src/b/Two.hpp"] {
		t.Fatalf("ignored path returned from cache: %v", got)
	}
	// Callers get their own map, so changing one result never changes the next.
	first["src/z/Extra.cpp"] = true
	if DesignFiles(design)["src/z/Extra.cpp"] {
		t.Fatal("a caller's change leaked into the cache")
	}
}
