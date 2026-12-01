package domain

import (
	"sort"
	"strings"
)

// Design size limits (2026-12-01, board insights): over 21 days, tickets whose
// design ran past 12,000 characters needed 5.4 Windows runs and a median 33 h,
// against 2.9 runs and 12 h for designs under 6,000. A long design is a large
// change, and a large change fails verification again and again.
const (
	// MaxDesignBytes bounds a submitted design: about two pages.
	MaxDesignBytes = 12000
	// MaxDesignProductionFiles bounds the production files a submitted design
	// names; a design that changes more is several stories.
	MaxDesignProductionFiles = 12
)

// PipelinePathPrefixes are the paths whose stories change CI or verification
// for every other ticket. A story whose spec names one does not wait for an
// autonomous slot.
var PipelinePathPrefixes = []string{".ownership/", ".github/workflows/", ".forgejo/workflows/", "tools/ci/"}

// testPathParts mark a path as a test, fixture or test support file.
var testPathParts = []string{"tests/", "test/", "testdata/", "fixtures/"}

// DesignProductionFiles lists the non-test files a design names.
func DesignProductionFiles(design string) []string {
	var files []string
	for file := range DesignFiles(design) {
		isTest := false
		for _, part := range testPathParts {
			if strings.HasPrefix(file, part) || strings.Contains(file, "/"+part) {
				isTest = true
				break
			}
		}
		if !isTest {
			files = append(files, file)
		}
	}
	sort.Strings(files)
	return files
}

// CheckDesignSize refuses a design that is too long, or that changes too many
// production files, with what to do instead.
func CheckDesignSize(design string) error {
	if n := len(design); n > MaxDesignBytes {
		return Invalidf("the design is %d characters; at most %d are accepted. Keep it to the files, the approach, the tests and the risks, without restating the spec or the code; if it cannot be that short, the ticket is too big: split it with split_ticket", n, MaxDesignBytes)
	}
	if files := DesignProductionFiles(design); len(files) > MaxDesignProductionFiles {
		return Invalidf("the design changes %d production files; at most %d fit one story. Split the ticket with split_ticket (keep_spec keeps the core here) so each story changes a small file set", len(files), MaxDesignProductionFiles)
	}
	return nil
}
