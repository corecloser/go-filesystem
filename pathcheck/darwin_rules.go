package pathcheck

import (
	"strings"
	"unicode"
)

// validateDarwin holds a name, valid UTF-8 already, to what APFS creates.
func validateDarwin(component string) error {
	// Unicode 9.0, not the running macOS's: Apple documents that APFS refuses a
	// code point unassigned in Unicode 9.0, and documents no later version.
	if strings.ContainsFunc(component, func(r rune) bool { return !unicode.Is(unicode9, r) }) {
		return errUnassignedCodePoint
	}

	if combiningRun(component) > combiningRunMax {
		return errCombiningRun
	}

	return nil
}

// combiningRunMax is how many combining marks in a row a Darwin name holds at
// most. APFS refuses a name in which a character and the marks after it
// decompose to more than 32 code points; 28 marks stay within that after any
// character, since a character's own decomposition ends in three marks at
// most.
const combiningRunMax = 28

// combiningRun returns the longest run of combining marks in name.
//
// unicode.M is wider than what APFS counts, which is the marks of nonzero
// combining class: narrowing it to those takes Unicode's table of them, and
// buys names no file is likely to have.
func combiningRun(name string) int {
	longest, run := 0, 0

	for _, r := range name {
		switch {
		// The four marks that decompose into two.
		case r == 0x0344 || r == 0x0F73 || r == 0x0F75 || r == 0x0F81:
			run += 2
		case unicode.Is(unicode.M, r):
			run++
		default:
			run = 0
		}

		longest = max(longest, run)
	}

	return longest
}
