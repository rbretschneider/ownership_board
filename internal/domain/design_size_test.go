package domain

import (
	"fmt"
	"strings"
	"testing"
)

func TestCheckDesignSize(t *testing.T) {
	if err := CheckDesignSize("Change `src/app/Widget.cpp` and test it in `tests/ui/WidgetTests.cpp`."); err != nil {
		t.Fatal(err)
	}
	if err := CheckDesignSize(strings.Repeat("x", MaxDesignBytes+1)); KindOf(err) != KindInvalid {
		t.Fatalf("an over-long design: %v", err)
	}
	var many, tests []string
	for i := 0; i <= MaxDesignProductionFiles; i++ {
		many = append(many, fmt.Sprintf("`src/m%d/File%d.cpp`", i, i))
		tests = append(tests, fmt.Sprintf("`tests/m%d/File%dTests.cpp`", i, i))
	}
	if err := CheckDesignSize(strings.Join(many, "\n")); KindOf(err) != KindInvalid || !strings.Contains(err.Error(), "split_ticket") {
		t.Fatalf("too many production files: %v", err)
	}
	if err := CheckDesignSize(strings.Join(append(many[:MaxDesignProductionFiles], tests...), "\n")); err != nil {
		t.Fatalf("test files must not count: %v", err)
	}
}
